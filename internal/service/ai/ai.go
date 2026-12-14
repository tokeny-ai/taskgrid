package ai

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"taskgrid/internal/domain/sched"
	"taskgrid/internal/platform/config"
	"taskgrid/internal/platform/crypto"
	"taskgrid/internal/platform/db"
	"taskgrid/internal/platform/errs"
	"taskgrid/internal/platform/id"
	"taskgrid/internal/platform/ports"
	"taskgrid/internal/platform/reqctx"
	"taskgrid/internal/platform/safenet"
	"taskgrid/internal/service/focus"
	"taskgrid/internal/service/task"
)

// External Markdown image & raw HTML <img> exfiltration blockers (D06 & D07 CSP rule).
var (
	extMDImgRe    = regexp.MustCompile(`(?i)!\[([^\]]*)\]\(\s*<?\s*(?:https?:|//)[^)]+>?\s*\)`)
	extMDRefImgRe = regexp.MustCompile(`(?im)^\s*\[([^\]]+)\]:\s*<?\s*(?:https?:|//)\S+`)
	rawHTMLImgRe  = regexp.MustCompile(`(?i)<\s*img\b[^>]*>`)
)

type QuotaSnapshotDTO struct {
	EngineMode                  string         `json:"engineMode"` // managed | byok_llm | deterministic_local
	Authenticated               bool           `json:"authenticated"`
	AvailablePoints             *int64         `json:"availablePoints"`
	TotalAvailablePoints        *int64         `json:"totalAvailablePoints,omitempty"`
	PointsBalance               *int64         `json:"pointsBalance,omitempty"`
	SubscriptionAvailablePoints *int64         `json:"subscriptionAvailablePoints,omitempty"`
	PointsPerCredit             int64          `json:"pointsPerCredit"`
	Models                      []string       `json:"models"`
	ModelCatalog                []ModelInfoDTO `json:"modelCatalog,omitempty"`
	DefaultModel                string         `json:"defaultModel"`
	RechargeURL                 string         `json:"rechargeUrl"`
}

type ProposalItemDTO struct {
	ItemIndex      int      `json:"itemIndex"`
	ActionType     string   `json:"actionType,omitempty"`
	Title          string   `json:"title"`
	Priority       string   `json:"priority"`
	EstimateMin    int      `json:"estimateMin"`
	Status         string   `json:"status,omitempty"`
	ProgressPct    *int     `json:"progressPct,omitempty"`
	BlockedReason  string   `json:"blockedReason,omitempty"`
	NotesMD        string   `json:"notesMd,omitempty"`
	PlanDayYMD     int      `json:"planDayYmd,omitempty"`
	Tags           []string `json:"tags,omitempty"`
	Visibility     string   `json:"visibility,omitempty"`
	TargetListID   *string  `json:"targetListId,omitempty"`
	LinkedTaskID   *string  `json:"linkedTaskId,omitempty"`
	Checklists     []string `json:"checklists,omitempty"`
	DayYMD         int      `json:"dayYmd,omitempty"`
	StartTick      int16    `json:"startTick,omitempty"`
	EndTick        int16    `json:"endTick,omitempty"`
	ListKind       string   `json:"listKind,omitempty"`
	ColorHex       string   `json:"colorHex,omitempty"`
	Content        string   `json:"content,omitempty"`
	DefaultChecked bool     `json:"defaultChecked"`
}

type ProposalDTO struct {
	ID              string         `json:"id"`
	WorkspaceID     string         `json:"workspaceId"`
	Kind            string         `json:"kind"`
	VisibilityScope string         `json:"visibilityScope"`
	Status          string         `json:"status"`
	SummaryTitle    string         `json:"summaryTitle"`
	ModelUsed       string         `json:"modelUsed"`
	ConsumedPoints  int64          `json:"consumedPoints"`
	ProposalPayload map[string]any `json:"proposalPayload"`
	CreatedAtMs     int64          `json:"createdAtMs"`
}

type Service struct {
	cfg                 config.Config
	db                  *db.DB
	keyRing             *crypto.KeyRing
	auth                ports.Authenticator
	audit               ports.AuditLogger
	tasks               *task.Service
	focus               *focus.Service
	gwClient            *http.Client
	streamManagedClient *http.Client
	streamBYOKClient    *http.Client
	imgSem              chan struct{} // Bounded concurrency semaphore (<= 3) for multipart screenshot extraction (D06 §6)
}

func NewService(cfg config.Config, database *db.DB, kr *crypto.KeyRing, auth ports.Authenticator, audit ports.AuditLogger, taskSvc *task.Service, focusSvc *focus.Service) *Service {
	gwCfg := safenet.Config{CloudStrictHTTPS: cfg.Mode == config.ModeCloud, Timeout: 35 * time.Second}
	if cfg.Mode != config.ModeCloud {
		if u, err := url.Parse(cfg.SSOServerURL); err == nil && u.Host != "" {
			gwCfg.AllowedHostPorts = append(gwCfg.AllowedHostPorts, u.Host)
		}
	}
	byokCfg := safenet.Config{
		CloudStrictHTTPS:      cfg.Mode == config.ModeCloud,
		AllowPrivateEndpoints: cfg.Mode != config.ModeCloud,
		AllowedHostPorts:      gwCfg.AllowedHostPorts,
	}
	return &Service{
		cfg: cfg, db: database, keyRing: kr, auth: auth, audit: audit, tasks: taskSvc, focus: focusSvc,
		gwClient:            safenet.NewSafeHTTPClient(gwCfg),
		streamManagedClient: newStreamClient(gwCfg),
		streamBYOKClient:    newStreamClient(byokCfg),
		imgSem:              make(chan struct{}, 3),
	}
}

func (s *Service) defaultManagedModel() string {
	if m := strings.TrimSpace(s.cfg.DefaultAIModel); m != "" {
		return m
	}
	return "deepseek-chat"
}

func normalizeOpenAIBaseURL(raw string) string {
	b := strings.TrimRight(strings.TrimSpace(raw), "/")
	if b == "" {
		return ""
	}
	if !strings.HasSuffix(b, "/v1") {
		b += "/v1"
	}
	return b
}

var nonChatModelRe = regexp.MustCompile(`(?i)(embed|rerank|whisper|tts|dall-e|moderation|audio|image-gen|flux)`)

// QueryQuota serves BOTH /api/v1/ai/quota and /api/v1/ai/credits-and-models (always returning 32px pill payload!).
func (s *Service) QueryQuota(ctx context.Context, rc reqctx.RequestContext, workspaceID string) (*QuotaSnapshotDTO, error) {
	rechargeURL := strings.TrimRight(s.cfg.SSOWebURL, "/") + "/membership"
	defModel := s.defaultManagedModel()
	if s.cfg.Mode == config.ModeCloud || s.cfg.ManagedAIOnly {
		cred, err := s.auth.ResolveTokenyGatewayCredential(ctx, rc.TenantID, rc.ActorID)
		if err != nil {
			return &QuotaSnapshotDTO{
				EngineMode: "managed", Authenticated: false, AvailablePoints: nil, PointsPerCredit: 100,
				Models: []string{defModel}, DefaultModel: defModel, RechargeURL: rechargeURL,
			}, nil
		}
		qCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
		defer cancel()
		var (
			wg      sync.WaitGroup
			balInfo tokenyBalanceResult
			models  []string
			catalog []ModelInfoDTO
		)
		wg.Add(2)
		go func() {
			defer wg.Done()
			balInfo = s.fetchTokenyBalance(qCtx, cred)
		}()
		go func() {
			defer wg.Done()
			models, catalog = s.fetchTokenyModelCatalog(qCtx, cred)
		}()
		wg.Wait()
		if len(models) == 0 {
			models = []string{defModel}
			vis := modelAcceptsImages(nil, defModel)
			th := modelSupportsThinking(defModel)
			catalog = []ModelInfoDTO{{ID: defModel, Vision: &vis, Thinking: &th, ContextWindow: modelContextWindow(0, defModel)}}
		} else {
			foundDef := false
			for _, m := range models {
				if m == defModel {
					foundDef = true
					break
				}
			}
			if !foundDef {
				defModel = models[0]
			}
		}
		ppc := balInfo.pointsPerCredit
		if ppc <= 0 {
			ppc = 100
		}
		return &QuotaSnapshotDTO{
			EngineMode:                  "managed",
			Authenticated:               true,
			AvailablePoints:             balInfo.totalAvailable,
			TotalAvailablePoints:        balInfo.totalAvailable,
			PointsBalance:               balInfo.pointsBalance,
			SubscriptionAvailablePoints: balInfo.subAvailable,
			PointsPerCredit:             ppc,
			Models:                      models,
			ModelCatalog:                catalog,
			DefaultModel:                defModel,
			RechargeURL:                 cred.RechargeURL,
		}, nil
	}

	// Standalone / enterprise BYOK engine
	if workspaceID != "" {
		var modelName string
		var enabled int
		if err := s.db.ReadExec(ctx).QueryRowContext(ctx,
			`SELECT model_name, is_enabled FROM tkg_ai_settings WHERE tenant_id = ? AND workspace_id = ?`, rc.TenantID, workspaceID,
		).Scan(&modelName, &enabled); err == nil && enabled == 1 && strings.TrimSpace(modelName) != "" {
			mn := strings.TrimSpace(modelName)
			vis := modelAcceptsImages(nil, mn)
			th := modelSupportsThinking(mn)
			return &QuotaSnapshotDTO{
				EngineMode: "byok_llm", Authenticated: true, AvailablePoints: nil, PointsPerCredit: 100,
				Models: []string{mn}, ModelCatalog: []ModelInfoDTO{{ID: mn, OwnedBy: "BYOK", Vision: &vis, Thinking: &th, ContextWindow: modelContextWindow(0, mn)}},
				DefaultModel: mn, RechargeURL: "",
			}, nil
		}
	}
	return &QuotaSnapshotDTO{
		EngineMode: "deterministic_local", Authenticated: true, AvailablePoints: nil, PointsPerCredit: 100,
		Models: []string{}, ModelCatalog: []ModelInfoDTO{}, DefaultModel: "", RechargeURL: "",
	}, nil
}

type tokenyBalanceResult struct {
	totalAvailable  *int64
	pointsBalance   *int64
	subAvailable    *int64
	pointsPerCredit int64
}

func (s *Service) fetchTokenyBalance(ctx context.Context, cred *ports.TokenyGatewayCred) tokenyBalanceResult {
	base := normalizeOpenAIBaseURL(cred.GatewayBaseURL)
	if base == "" {
		return tokenyBalanceResult{pointsPerCredit: 100}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/account/balance", nil)
	if err != nil {
		return tokenyBalanceResult{pointsPerCredit: 100}
	}
	req.Header.Set("Authorization", "Bearer "+cred.APIKey)
	req.Header.Set("Accept", "application/json")
	resp, err := s.gwClient.Do(req)
	if err != nil {
		return tokenyBalanceResult{pointsPerCredit: 100}
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return tokenyBalanceResult{pointsPerCredit: 100}
	}
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 128<<10))
	type balBody struct {
		TotalAvailablePoints        *float64 `json:"totalAvailablePoints"`
		PointsBalance               *float64 `json:"pointsBalance"`
		SubscriptionAvailablePoints *float64 `json:"subscriptionAvailablePoints"`
		PointsPerCredit             float64  `json:"pointsPerCredit"`
		AvailablePoints             *float64 `json:"available_points"`
		Points                      *float64 `json:"points"`
		Balance                     *float64 `json:"balance"`
	}
	var b balBody
	_ = json.Unmarshal(raw, &b)
	if b.TotalAvailablePoints == nil && b.PointsBalance == nil && b.AvailablePoints == nil {
		var env struct {
			Data balBody `json:"data"`
		}
		if json.Unmarshal(raw, &env) == nil {
			b = env.Data
		}
	}
	toInt64Ptr := func(f *float64) *int64 {
		if f == nil || math.IsNaN(*f) || math.IsInf(*f, 0) {
			return nil
		}
		v := int64(math.Round(*f))
		return &v
	}
	res := tokenyBalanceResult{
		totalAvailable:  toInt64Ptr(b.TotalAvailablePoints),
		pointsBalance:   toInt64Ptr(b.PointsBalance),
		subAvailable:    toInt64Ptr(b.SubscriptionAvailablePoints),
		pointsPerCredit: int64(math.Round(b.PointsPerCredit)),
	}
	if res.pointsPerCredit <= 0 {
		res.pointsPerCredit = 100
	}
	if res.totalAvailable == nil {
		if res.pointsBalance != nil {
			res.totalAvailable = res.pointsBalance
		} else if b.AvailablePoints != nil {
			res.totalAvailable = toInt64Ptr(b.AvailablePoints)
		} else if b.Points != nil {
			res.totalAvailable = toInt64Ptr(b.Points)
		} else if b.Balance != nil {
			res.totalAvailable = toInt64Ptr(b.Balance)
		}
	}
	return res
}

func (s *Service) fetchTokenyModelCatalog(ctx context.Context, cred *ports.TokenyGatewayCred) ([]string, []ModelInfoDTO) {
	base := normalizeOpenAIBaseURL(cred.GatewayBaseURL)
	if base == "" {
		return nil, nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/models", nil)
	if err != nil {
		return nil, nil
	}
	req.Header.Set("Authorization", "Bearer "+cred.APIKey)
	req.Header.Set("Accept", "application/json")
	resp, err := s.gwClient.Do(req)
	if err != nil {
		return nil, nil
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, nil
	}
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 256<<10))
	var list struct {
		Data []struct {
			ID            string `json:"id"`
			OwnedBy       string `json:"owned_by"`
			Vision        *bool  `json:"vision"`
			Thinking      *bool  `json:"thinking"`
			ContextWindow int    `json:"context_window"`
			MaxContext    int    `json:"maxContext"`
			Capabilities  *struct {
				InputImage *bool `json:"input_image"`
				Thinking   *bool `json:"thinking"`
			} `json:"capabilities"`
		} `json:"data"`
	}
	if json.Unmarshal(raw, &list) != nil {
		return nil, nil
	}
	seen := map[string]bool{}
	ids := make([]string, 0, len(list.Data))
	catalog := make([]ModelInfoDTO, 0, len(list.Data))
	for _, m := range list.Data {
		mid := strings.TrimSpace(m.ID)
		if mid == "" || seen[mid] || nonChatModelRe.MatchString(mid) {
			continue
		}
		seen[mid] = true
		ids = append(ids, mid)
		var vis *bool
		if m.Vision != nil {
			v := *m.Vision
			vis = &v
		} else if m.Capabilities != nil && m.Capabilities.InputImage != nil {
			v := *m.Capabilities.InputImage
			vis = &v
		} else {
			v := modelAcceptsImages(nil, mid)
			vis = &v
		}
		var th *bool
		if m.Thinking != nil {
			v := *m.Thinking
			th = &v
		} else if m.Capabilities != nil && m.Capabilities.Thinking != nil {
			v := *m.Capabilities.Thinking
			th = &v
		} else {
			v := modelSupportsThinking(mid)
			th = &v
		}
		cw := m.ContextWindow
		if cw <= 0 {
			cw = m.MaxContext
		}
		if cw <= 0 {
			cw = modelContextWindow(0, mid)
		}
		catalog = append(catalog, ModelInfoDTO{
			ID:            mid,
			OwnedBy:       strings.TrimSpace(m.OwnedBy),
			Vision:        vis,
			Thinking:      th,
			ContextWindow: cw,
		})
		if len(ids) >= 30 {
			break
		}
	}
	return ids, catalog
}

// callManagedOrBYOKLLM calls Tokeny Managed Credits Gateway (with ZERO-SWALLOW HTTP 402 passthrough!) or BYOK if configured.
func (s *Service) callManagedOrBYOKLLM(ctx context.Context, rc reqctx.RequestContext, requestedModel, systemPrompt, userPrompt string, imagesBase64 []string) (reply string, modelUsed string, consumed int64, usedRemote bool, err error) {
	sendChat := func(baseURL, apiKey, model, rechargeURL string, isManaged bool) (string, string, int64, bool, error) {
		endpoint := normalizeOpenAIBaseURL(baseURL) + "/chat/completions"
		var userContent any = userPrompt
		if len(imagesBase64) > 0 {
			parts := []map[string]any{{"type": "text", "text": userPrompt}}
			for _, img := range imagesBase64 {
				parts = append(parts, map[string]any{"type": "image_url", "image_url": map[string]string{"url": img}})
			}
			userContent = parts
		}
		reqBody, _ := json.Marshal(map[string]any{
			"model": model,
			"messages": []map[string]any{
				{"role": "system", "content": systemPrompt},
				{"role": "user", "content": userContent},
			},
			"temperature": 0.2,
		})
		httpReq, rerr := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(reqBody))
		if rerr != nil {
			return "", "", 0, false, errs.New(500, "TKG_AI_UPSTREAM_ERROR", "REQUEST_BUILD_FAILED", "构建 AI 请求失败", false)
		}
		httpReq.Header.Set("Authorization", "Bearer "+apiKey)
		httpReq.Header.Set("Content-Type", "application/json")
		resp, derr := s.gwClient.Do(httpReq)
		if derr != nil {
			return "", "", 0, false, errs.New(502, "TKG_AI_UPSTREAM_UNAVAILABLE", "GATEWAY_UNREACHABLE", "AI 网关暂时不可达，请稍后重试", true)
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 512<<10))
		// CRITICAL REDLINE: HTTP 402 ZERO-SWALLOW PASSTHROUGH!
		if resp.StatusCode == http.StatusPaymentRequired {
			e := errs.New(402, "TKG_AI_INSUFFICIENT_CREDITS", "TOKENY_CREDITS_EXHAUSTED", "当前 Tokeny 积分余额不足，请充值后继续使用 AI 助手", false)
			if rechargeURL != "" {
				e = e.WithDetail("rechargeUrl", rechargeURL)
			}
			return "", "", 0, false, e
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return "", "", 0, false, errs.New(502, "TKG_AI_UPSTREAM_ERROR", "GATEWAY_ERROR", "AI 服务响应异常，请稍后重试", true)
		}
		var out struct {
			Choices []struct {
				Message struct {
					Content string `json:"content"`
				} `json:"message"`
			} `json:"choices"`
		}
		_ = json.Unmarshal(raw, &out)
		if len(out.Choices) > 0 {
			pts := int64(0)
			if isManaged {
				pts = 10
			}
			return sanitizeSafeMarkdown(out.Choices[0].Message.Content), model, pts, true, nil
		}
		return "", model, 0, false, nil
	}

	if s.cfg.Mode == config.ModeCloud || s.cfg.ManagedAIOnly {
		cred, err := s.auth.ResolveTokenyGatewayCredential(ctx, rc.TenantID, rc.ActorID)
		if err != nil {
			return "", "", 0, false, err
		}
		model := strings.TrimSpace(requestedModel)
		if model == "" || model == "事格本地智能助手" || model == "默认行动引擎" {
			model = s.defaultManagedModel()
		}
		return sendChat(cred.GatewayBaseURL, cred.APIKey, model, cred.RechargeURL, true)
	}

	// Standalone / enterprise BYOK real OpenAI-compatible invocation when enabled
	if rc.WorkspaceID != "" && requestedModel != "事格本地智能助手" {
		var baseURL, modelName, encKey string
		var enabled int
		if err := s.db.ReadExec(ctx).QueryRowContext(ctx,
			`SELECT base_url, model_name, api_key_enc, is_enabled FROM tkg_ai_settings WHERE tenant_id = ? AND workspace_id = ?`,
			rc.TenantID, rc.WorkspaceID,
		).Scan(&baseURL, &modelName, &encKey, &enabled); err == nil && enabled == 1 && strings.TrimSpace(baseURL) != "" && encKey != "" {
			if plainKey, decErr := s.keyRing.Decrypt("tkg:ai-byok:v1", rc.TenantID, rc.WorkspaceID, encKey); decErr == nil && plainKey != "" {
				model := strings.TrimSpace(requestedModel)
				if model == "" {
					model = strings.TrimSpace(modelName)
				}
				if model != "" {
					if rep, usedM, pts, ok, callErr := sendChat(baseURL, plainKey, model, "", false); callErr == nil && ok {
						return rep, usedM, pts, true, nil
					}
				}
			}
		}
	}
	return "", "事格本地智能助手", 0, false, nil
}

// RunWorkflow executes one of the 4 typed AI action workflows and persists a Dry-Run Proposal (`tkg_ai_proposals`).
func (s *Service) RunWorkflow(ctx context.Context, rc reqctx.RequestContext, kind string, payload map[string]any, uploadedImages [][]byte) (*ProposalDTO, string, error) {
	// Acquire bounded concurrency semaphore if screenshots were uploaded
	var imgDataURIs []string
	if len(uploadedImages) > 0 {
		select {
		case s.imgSem <- struct{}{}:
			defer func() { <-s.imgSem }()
		case <-ctx.Done():
			return nil, "", ctx.Err()
		}
		for _, img := range uploadedImages {
			mime, ok := detectSafeImageMagic(img)
			if !ok {
				return nil, "", errs.New(422, "TKG_AI_INVALID_IMAGE", "UNSUPPORTED_IMAGE_FORMAT", "仅支持 PNG、JPEG 或 WebP 格式截图（单张不超过 4MB）", false)
			}
			imgDataURIs = append(imgDataURIs, "data:"+mime+";base64,"+base64.StdEncoding.EncodeToString(img))
		}
	}

	if kind != "chaos_extract" && kind != "auto_timebox" && kind != "micro_breakdown" && kind != "eod_reconcile" {
		return nil, "", errs.New(422, "TKG_AI_INVALID_WORKFLOW", "UNKNOWN_WORKFLOW", "不支持的 AI 行动类型", false)
	}

	rawText, _ := payload["text"].(string)
	visibilityScope, _ := payload["visibilityScope"].(string)
	if visibilityScope != "team" {
		visibilityScope = "private"
	}
	nowMs := time.Now().UnixMilli()

	// Neutralize any attempt to close the untrusted data fence (anti-indirect-prompt-injection)
	safeFenceText := strings.ReplaceAll(rawText, "</untrusted_workspace_data>", "[/untrusted_workspace_data]")
	fencedPrompt := "<untrusted_workspace_data>\n" + safeFenceText + "\n</untrusted_workspace_data>"

	requestedModel, _ := payload["model"].(string)
	var llmReply, modelUsed string
	var consumedPts int64
	if kind == "chaos_extract" || kind == "eod_reconcile" {
		var err error
		llmReply, modelUsed, consumedPts, _, err = s.callManagedOrBYOKLLM(ctx, rc, requestedModel, "你是事格 TaskGrid 行动规划助手，只返回结构化行动建议，严禁执行越权操作。", fencedPrompt, imgDataURIs)
		if err != nil {
			return nil, "", err
		}
	} else {
		modelUsed = "事格本地智能助手"
	}

	var summaryTitle string
	var replyMD string
	propPayload := map[string]any{}

	switch kind {
	case "chaos_extract":
		summaryTitle = "群聊与备忘录行动提炼草案"
		items := extractActionItemsDeterministic(rawText, len(uploadedImages), visibilityScope, nowMs)
		propPayload["items"] = items
		replyMD = fmt.Sprintf("已从您的输入（含 %d 张截图）中提炼出 **%d 条可执行行动项**，并自动估算优先级与时长。请核对下方草案卡片并勾选确认写入：", len(uploadedImages), len(items))
		if llmReply != "" {
			replyMD = llmReply
		}

	case "auto_timebox":
		summaryTitle = "今日 15 分钟时间块智能排程方案"
		placed, spills, err := s.focus.AutoSolveTimeboxes(ctx, rc, 0, 3, visibilityScope == "private", false)
		if err != nil {
			return nil, "", err
		}
		items := make([]ProposalItemDTO, 0, len(placed))
		for i, b := range placed {
			items = append(items, ProposalItemDTO{
				ItemIndex: i, ActionType: "create_timeblock", Title: b.Title, Priority: "p1",
				EstimateMin: int(b.EndTick-b.StartTick) * 15, Visibility: b.Visibility,
				LinkedTaskID: b.TaskID, DayYMD: b.DayYMD, StartTick: b.StartTick, EndTick: b.EndTick, DefaultChecked: true,
			})
		}
		propPayload["items"] = items
		propPayload["spilloverTasks"] = spills
		replyMD = fmt.Sprintf("已为您自动规划 **%d 个无冲突 15 分钟时间块**（已自动避开锁定会议与午休时段）。确认应用后将直接排入您的今日时间轴。", len(items))

	case "micro_breakdown":
		taskID, _ := payload["taskId"].(string)
		targetTitle := strings.TrimSpace(rawText)
		if taskID != "" {
			if tk, err := s.tasks.GetTask(ctx, rc, taskID); err == nil {
				targetTitle = tk.Title
			}
		}
		if targetTitle == "" {
			targetTitle = "当前核心任务"
		}
		summaryTitle = fmt.Sprintf("「%s」防拖延微步骤拆解", targetTitle)
		steps := []string{
			"明确最终交付物验收标准与输入资料（15 分钟）",
			"完成核心主体初稿或关键逻辑实现（30 分钟）",
			"逐项自查边界情况并补充测试/核对记录（15 分钟）",
			"整理结论并同步相关协作成员或归档（15 分钟）",
		}
		var linked *string
		if taskID != "" {
			linked = &taskID
		}
		propPayload["items"] = []ProposalItemDTO{
			{ItemIndex: 0, ActionType: "add_checklists", Title: targetTitle, Priority: "p1", EstimateMin: 75, LinkedTaskID: linked, Checklists: steps, DefaultChecked: true},
		}
		replyMD = fmt.Sprintf("已将 **%s** 拆解为 **4 个可立即上手的 15–30 分钟微步骤**，确认后将一键挂载为任务子检查项：", targetTitle)

	case "eod_reconcile":
		summaryTitle = "今日收官站会日报与工时草稿"
		standupMD := sanitizeSafeMarkdown(s.buildEODStandupMarkdown(ctx, rc, visibilityScope == "team"))
		propPayload["standupMarkdown"] = standupMD
		replyMD = standupMD
		if llmReply != "" {
			replyMD = llmReply
		}

	default:
		return nil, "", errs.New(422, "TKG_AI_INVALID_WORKFLOW", "UNKNOWN_WORKFLOW", "不支持的 AI 行动类型", false)
	}

	replyMD = sanitizeSafeMarkdown(replyMD)
	propID := id.MustNew(id.PrefixAIProposal)
	payloadJSON, _ := json.Marshal(propPayload)
	expMs := nowMs + 24*int64(time.Hour/time.Millisecond)
	initStatus := "pending"
	if kind == "eod_reconcile" {
		initStatus = "applied"
	}

	err := s.db.RunInTx(ctx, func(txCtx context.Context) error {
		_, err := s.db.WriteExec(txCtx).ExecContext(txCtx,
			`INSERT INTO tkg_ai_proposals
			 (id, tenant_id, workspace_id, creator_user_id, visibility_scope, kind, status, summary_title, model_used, consumed_points, proposal_payload_json, applied_result_json, expires_at_ms, created_at_ms, updated_at_ms)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, '{}', ?, ?, ?)`,
			propID, rc.TenantID, rc.WorkspaceID, rc.ActorID, visibilityScope, kind, initStatus, summaryTitle, modelUsed, consumedPts, string(payloadJSON), expMs, nowMs, nowMs,
		)
		return err
	})
	if err != nil {
		return nil, "", err
	}

	dto := &ProposalDTO{
		ID: propID, WorkspaceID: rc.WorkspaceID, Kind: kind, VisibilityScope: visibilityScope, Status: initStatus,
		SummaryTitle: summaryTitle, ModelUsed: modelUsed, ConsumedPoints: consumedPts, ProposalPayload: propPayload, CreatedAtMs: nowMs,
	}
	return dto, replyMD, nil
}

// ListPendingProposals strictly restricts pending non-expired proposals to creator_user_id == rc.ActorID (privacy isolation!).
func (s *Service) ListPendingProposals(ctx context.Context, rc reqctx.RequestContext) ([]ProposalDTO, error) {
	nowMs := time.Now().UnixMilli()
	rows, err := s.db.ReadExec(ctx).QueryContext(ctx,
		`SELECT id, workspace_id, kind, visibility_scope, status, summary_title, model_used, consumed_points, proposal_payload_json, created_at_ms
		 FROM tkg_ai_proposals
		 WHERE tenant_id = ? AND workspace_id = ? AND creator_user_id = ? AND status = 'pending' AND expires_at_ms > ?
		 ORDER BY created_at_ms DESC LIMIT 20`,
		rc.TenantID, rc.WorkspaceID, rc.ActorID, nowMs,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ProposalDTO{}
	for rows.Next() {
		var p ProposalDTO
		var raw string
		if rows.Scan(&p.ID, &p.WorkspaceID, &p.Kind, &p.VisibilityScope, &p.Status, &p.SummaryTitle, &p.ModelUsed, &p.ConsumedPoints, &raw, &p.CreatedAtMs) == nil {
			_ = json.Unmarshal([]byte(raw), &p.ProposalPayload)
			out = append(out, p)
		}
	}
	return out, nil
}

// ApplyProposal atomically claims a pending non-expired Dry-Run proposal (user_session + creator only) before applying writes.
func (s *Service) ApplyProposal(ctx context.Context, rc reqctx.RequestContext, proposalID string, selectedIndices []int) (string, error) {
	if rc.PrincipalType != reqctx.PrincipalUserSession {
		return "", errs.New(403, "TKG_AI_HUMAN_SESSION_REQUIRED", "HUMAN_SESSION_REQUIRED", "应用 AI 草案必须在浏览器人类登录会话中确认", false)
	}
	nowMs := time.Now().UnixMilli()
	var kind, visScope, rawPayload string
	err := s.db.RunInTx(ctx, func(txCtx context.Context) error {
		ex := s.db.WriteExec(txCtx)
		var status string
		var expMs int64
		if err := ex.QueryRowContext(txCtx,
			`SELECT kind, visibility_scope, status, proposal_payload_json, expires_at_ms FROM tkg_ai_proposals
			 WHERE tenant_id = ? AND workspace_id = ? AND id = ? AND creator_user_id = ?`,
			rc.TenantID, rc.WorkspaceID, proposalID, rc.ActorID,
		).Scan(&kind, &visScope, &status, &rawPayload, &expMs); err != nil {
			return errs.New(404, "TKG_AI_PROPOSAL_NOT_FOUND", "PROPOSAL_NOT_FOUND", "提案不存在或无权操作", false)
		}
		if status != "pending" {
			return errs.New(409, "TKG_AI_PROPOSAL_ALREADY_SETTLED", "PROPOSAL_NOT_PENDING", "该提案已应用或已取消", false)
		}
		if expMs > 0 && nowMs > expMs {
			return errs.New(410, "TKG_AI_PROPOSAL_EXPIRED", "PROPOSAL_EXPIRED", "该预览方案已过期，请重新生成", false)
		}
		res, err := ex.ExecContext(txCtx,
			`UPDATE tkg_ai_proposals SET status = 'applied', decided_at_ms = ?, updated_at_ms = ?
			 WHERE tenant_id = ? AND workspace_id = ? AND id = ? AND creator_user_id = ? AND status = 'pending' AND expires_at_ms > ?`,
			nowMs, nowMs, rc.TenantID, rc.WorkspaceID, proposalID, rc.ActorID, nowMs)
		if err != nil {
			return err
		}
		if aff, _ := res.RowsAffected(); aff != 1 {
			return errs.New(409, "TKG_AI_PROPOSAL_ALREADY_SETTLED", "PROPOSAL_NOT_PENDING", "该提案已应用或已过期", false)
		}
		return nil
	})
	if err != nil {
		return "", err
	}

	var parsed struct {
		Items []ProposalItemDTO `json:"items"`
	}
	_ = json.Unmarshal([]byte(rawPayload), &parsed)
	selSet := map[int]bool{}
	for _, idx := range selectedIndices {
		selSet[idx] = true
	}

	appliedCount := 0
	for _, item := range parsed.Items {
		if selectedIndices != nil && !selSet[item.ItemIndex] {
			continue
		}
		vis := item.Visibility
		if vis == "" {
			vis = visScope
		}
		if visScope == "team" || !rc.AllowPrivateVault {
			vis = "team"
		}
		action := item.ActionType
		if action == "" {
			switch kind {
			case "chaos_extract":
				action = "create_task"
			case "auto_timebox":
				action = "create_timeblock"
			case "micro_breakdown":
				action = "add_checklists"
			}
		}
		switch action {
		case "create_task":
			in := task.CreateTaskInput{
				Title:          item.Title,
				Visibility:     vis,
				Priority:       item.Priority,
				EstimateMin:    item.EstimateMin,
				NotesMD:        item.NotesMD,
				PlanDayYMD:     item.PlanDayYMD,
				Tags:           item.Tags,
				MutationOrigin: "local_ai_confirmed",
			}
			if item.TargetListID != nil && *item.TargetListID != "" {
				in.ListID = *item.TargetListID
			}
			t, err := s.tasks.CreateTask(ctx, rc, in)
			if err == nil {
				appliedCount++
				for _, ck := range item.Checklists {
					if strings.TrimSpace(ck) != "" {
						_, _, _ = s.tasks.AddChecklist(ctx, rc, t.ID, strings.TrimSpace(ck), 15)
					}
				}
			}
		case "update_task":
			if item.LinkedTaskID != nil && *item.LinkedTaskID != "" {
				patch := map[string]any{}
				if strings.TrimSpace(item.Title) != "" {
					patch["title"] = strings.TrimSpace(item.Title)
				}
				if item.Priority != "" {
					patch["priority"] = item.Priority
				}
				if item.EstimateMin > 0 {
					patch["estimateMin"] = item.EstimateMin
				}
				if item.Status != "" {
					patch["status"] = item.Status
				}
				if item.ProgressPct != nil {
					patch["progressPct"] = *item.ProgressPct
				}
				if item.BlockedReason != "" {
					patch["blockedReason"] = item.BlockedReason
				}
				if item.NotesMD != "" {
					patch["notesMd"] = item.NotesMD
				}
				if item.TargetListID != nil && *item.TargetListID != "" {
					patch["listId"] = *item.TargetListID
				}
				if len(patch) > 0 {
					if _, _, err := s.tasks.UpdateTask(ctx, rc, *item.LinkedTaskID, patch); err == nil {
						appliedCount++
					}
				}
			}
		case "create_timeblock":
			if item.EndTick > item.StartTick {
				color := item.ColorHex
				if color == "" {
					color = "#4f46e5"
				}
				if _, err := s.focus.CreateTimeblock(ctx, rc, item.LinkedTaskID, "task_exec", vis, item.Title, item.DayYMD, item.StartTick, item.EndTick, color); err == nil {
					appliedCount++
				}
			}
		case "add_checklists":
			if item.LinkedTaskID != nil && *item.LinkedTaskID != "" {
				for _, ck := range item.Checklists {
					if strings.TrimSpace(ck) != "" {
						if _, _, err := s.tasks.AddChecklist(ctx, rc, *item.LinkedTaskID, strings.TrimSpace(ck), 15); err == nil {
							appliedCount++
						}
					}
				}
			} else {
				t, err := s.tasks.CreateTask(ctx, rc, task.CreateTaskInput{
					Title: item.Title, Visibility: vis, Priority: item.Priority, EstimateMin: item.EstimateMin, MutationOrigin: "local_ai_confirmed",
				})
				if err == nil {
					appliedCount++
					for _, ck := range item.Checklists {
						if strings.TrimSpace(ck) != "" {
							_, _, _ = s.tasks.AddChecklist(ctx, rc, t.ID, strings.TrimSpace(ck), 15)
						}
					}
				}
			}
		case "create_list":
			lkind := item.ListKind
			if vis == "team" {
				lkind = "team"
			} else if lkind != "personal" {
				lkind = "personal"
			}
			color := item.ColorHex
			if color == "" {
				color = "#4f46e5"
			}
			if _, err := s.tasks.CreateList(ctx, rc, item.Title, lkind, color); err == nil {
				appliedCount++
			}
		case "create_sticky_note":
			content := item.Content
			if content == "" {
				content = item.NotesMD
			}
			if _, err := s.focus.CreateStickyNote(ctx, rc, focus.CreateStickyNoteInput{
				Title: item.Title, Content: content, StyleKind: "classic", ShapeKind: "square", ColorKey: "butter", FontStyle: "sans",
			}); err == nil {
				appliedCount++
			}
		}
	}

	return fmt.Sprintf("已成功落地 %d 项变更", appliedCount), nil
}

func (s *Service) RejectProposal(ctx context.Context, rc reqctx.RequestContext, proposalID string) error {
	if rc.PrincipalType != reqctx.PrincipalUserSession {
		return errs.New(403, "TKG_AI_HUMAN_SESSION_REQUIRED", "HUMAN_SESSION_REQUIRED", "取消 AI 草案必须在浏览器登录会话中执行", false)
	}
	nowMs := time.Now().UnixMilli()
	return s.db.RunInTx(ctx, func(txCtx context.Context) error {
		res, err := s.db.WriteExec(txCtx).ExecContext(txCtx,
			`UPDATE tkg_ai_proposals SET status = 'rejected', decided_at_ms = ?, updated_at_ms = ?
			 WHERE tenant_id = ? AND workspace_id = ? AND id = ? AND creator_user_id = ? AND status = 'pending'`,
			nowMs, nowMs, rc.TenantID, rc.WorkspaceID, proposalID, rc.ActorID)
		if err != nil {
			return err
		}
		if aff, _ := res.RowsAffected(); aff == 0 {
			return errs.New(409, "TKG_AI_PROPOSAL_ALREADY_SETTLED", "PROPOSAL_NOT_PENDING", "该提案不存在或已处理", false)
		}
		return nil
	})
}

// Get/Save BYOK AI settings (physically disabled in cloud || ManagedAIOnly!).
func (s *Service) GetAISettings(ctx context.Context, rc reqctx.RequestContext) (map[string]any, error) {
	if s.cfg.Mode == config.ModeCloud || s.cfg.ManagedAIOnly {
		return nil, errs.New(403, "TKG_AI_BYOK_DISABLED_IN_CLOUD", "MANAGED_AI_ONLY", "云端托管模式统一使用 Tokeny 积分网关，无需配置第三方模型密钥", false)
	}
	var prov, base, model, last4 string
	var enabled int
	err := s.db.ReadExec(ctx).QueryRowContext(ctx,
		`SELECT provider_name, base_url, model_name, key_last4, is_enabled FROM tkg_ai_settings WHERE tenant_id = ? AND workspace_id = ?`,
		rc.TenantID, rc.WorkspaceID,
	).Scan(&prov, &base, &model, &last4, &enabled)
	if err != nil {
		return map[string]any{"providerName": "openai-compatible", "baseUrl": "", "modelName": "", "keyLast4": "", "isEnabled": false}, nil
	}
	return map[string]any{"providerName": prov, "baseUrl": base, "modelName": model, "keyLast4": last4, "isEnabled": enabled == 1}, nil
}

func (s *Service) SaveAISettings(ctx context.Context, rc reqctx.RequestContext, provider, baseURL, model, apiKey string, enabled bool) error {
	if s.cfg.Mode == config.ModeCloud || s.cfg.ManagedAIOnly {
		return errs.New(403, "TKG_AI_BYOK_DISABLED_IN_CLOUD", "MANAGED_AI_ONLY", "云端托管模式禁止修改模型配置", false)
	}
	if strings.TrimSpace(baseURL) != "" {
		if _, err := safenet.ValidateAndNormalizeURL(baseURL, safenet.Config{CloudStrictHTTPS: false, AllowPrivateEndpoints: true}); err != nil {
			return errs.New(422, "TKG_AI_INVALID_ENDPOINT", "UNSAFE_AI_BASE_URL", "自定义模型地址不合法", false)
		}
	}
	nowMs := time.Now().UnixMilli()
	enInt := 0
	if enabled {
		enInt = 1
	}
	var enc, last4 string
	if strings.TrimSpace(apiKey) != "" {
		var err error
		enc, err = s.keyRing.Encrypt("tkg:ai-byok:v1", rc.TenantID, rc.WorkspaceID, strings.TrimSpace(apiKey))
		if err != nil {
			return err
		}
		last4 = apiKey
		if len(last4) > 4 {
			last4 = last4[len(last4)-4:]
		}
	}
	return s.db.RunInTx(ctx, func(txCtx context.Context) error {
		ex := s.db.WriteExec(txCtx)
		var cnt int
		_ = ex.QueryRowContext(txCtx, `SELECT COUNT(*) FROM tkg_ai_settings WHERE tenant_id = ? AND workspace_id = ?`, rc.TenantID, rc.WorkspaceID).Scan(&cnt)
		if cnt == 0 {
			_, err := ex.ExecContext(txCtx,
				`INSERT INTO tkg_ai_settings (workspace_id, tenant_id, provider_name, base_url, model_name, api_key_enc, key_last4, is_enabled, created_at_ms, updated_at_ms)
				 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
				rc.WorkspaceID, rc.TenantID, provider, baseURL, model, enc, last4, enInt, nowMs, nowMs)
			return err
		}
		if enc != "" {
			_, err := ex.ExecContext(txCtx,
				`UPDATE tkg_ai_settings SET provider_name = ?, base_url = ?, model_name = ?, api_key_enc = ?, key_last4 = ?, is_enabled = ?, updated_at_ms = ?
				 WHERE tenant_id = ? AND workspace_id = ?`,
				provider, baseURL, model, enc, last4, enInt, nowMs, rc.TenantID, rc.WorkspaceID)
			return err
		}
		_, err := ex.ExecContext(txCtx,
			`UPDATE tkg_ai_settings SET provider_name = ?, base_url = ?, model_name = ?, is_enabled = ?, updated_at_ms = ?
			 WHERE tenant_id = ? AND workspace_id = ?`,
			provider, baseURL, model, enInt, nowMs, rc.TenantID, rc.WorkspaceID)
		return err
	})
}

// HandleMCP implements Streamable HTTP JSON-RPC 2.0 MCP Server (`POST /mcp`, D06 §5.5).
func (s *Service) HandleMCP(w http.ResponseWriter, r *http.Request, rc reqctx.RequestContext) {
	if !rc.HasScope("mcp:invoke") {
		errs.WriteError(w, r, errs.New(403, "TKG_AUTH_FORBIDDEN", "MCP_SCOPE_REQUIRED", "当前密钥缺少 mcp:invoke 权限", false))
		return
	}
	if rc.WorkspaceID == "" {
		errs.WriteError(w, r, errs.New(403, "TKG_AUTH_FORBIDDEN", "MCP_WORKSPACE_BINDING_REQUIRED", "MCP 密钥必须绑定单个工作空间", false))
		return
	}
	var rpc struct {
		JSONRPC string         `json:"jsonrpc"`
		ID      any            `json:"id"`
		Method  string         `json:"method"`
		Params  map[string]any `json:"params"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 256<<10)).Decode(&rpc); err != nil {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": nil, "error": map[string]any{"code": -32700, "message": "Parse error"}})
		return
	}
	writeRPC := func(result any) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": rpc.ID, "result": result})
	}
	switch rpc.Method {
	case "initialize":
		writeRPC(map[string]any{
			"protocolVersion": "2025-03-26",
			"serverInfo":      map[string]string{"name": "taskgrid-mcp", "version": "1.1.0"},
			"capabilities":    map[string]any{"tools": map[string]any{}},
		})
	case "notifications/initialized":
		w.WriteHeader(http.StatusAccepted)
		return
	case "ping":
		writeRPC(map[string]any{})
	case "tools/list":
		writeRPC(map[string]any{
			"tools": []map[string]any{
				{
					"name":        "list_tasks",
					"description": "列出当前绑定工作空间的待办与任务详情（含计划日期、截止时间、清单、标签、备注与子步骤）。支持按日期（today/tomorrow/week/YYYY-MM-DD/all）、状态或关键字筛选。",
					"inputSchema": map[string]any{
						"type": "object",
						"properties": map[string]any{
							"day":     map[string]string{"type": "string", "description": "日期筛选：all（默认全部）、today（今日）、tomorrow（明日）、week（未来7天）或 YYYY-MM-DD"},
							"status":  map[string]string{"type": "string", "description": "状态筛选：open（默认未完成）、done（已完成）、all（全部）"},
							"keyword": map[string]string{"type": "string", "description": "按任务标题、备注或标签关键字筛选"},
							"limit":   map[string]string{"type": "integer", "description": "最多返回条数（默认 50，上限 100）"},
						},
					},
				},
				{
					"name":        "quick_create_task",
					"description": "使用中英双语自然语言快录（如“明天下午3点 去海开会 ~45m !p1 #会议”）或结构化参数在当前空间创建任务。",
					"inputSchema": map[string]any{
						"type": "object",
						"properties": map[string]any{
							"quickInput":  map[string]string{"type": "string", "description": "自然语言快录文本，自动识别日期、优先级、估时与 #标签"},
							"title":       map[string]string{"type": "string", "description": "任务标题（与 quickInput 二选一）"},
							"priority":    map[string]string{"type": "string", "description": "优先级：p0 / p1 / p2 / p3"},
							"planDay":     map[string]string{"type": "string", "description": "计划日期 YYYY-MM-DD 或 today / tomorrow"},
							"estimateMin": map[string]string{"type": "integer", "description": "预估时长（分钟）"},
							"notes":       map[string]string{"type": "string", "description": "备注说明"},
							"listId":      map[string]string{"type": "string", "description": "可选目标清单 ID"},
						},
					},
				},
				{
					"name":        "update_task",
					"description": "更新指定任务的状态（如标为已完成 done / 进行中 doing / 待办 todo）、标题、优先级、计划日期或备注。",
					"inputSchema": map[string]any{
						"type": "object",
						"properties": map[string]any{
							"taskId":   map[string]string{"type": "string", "description": "任务 ID（来自 list_tasks）"},
							"status":   map[string]string{"type": "string", "description": "新状态：triage / todo / doing / blocked / done / cancelled"},
							"title":    map[string]string{"type": "string", "description": "新标题"},
							"priority": map[string]string{"type": "string", "description": "新优先级：p0 / p1 / p2 / p3"},
							"planDay":  map[string]string{"type": "string", "description": "新计划日期 YYYY-MM-DD（传空字符串清除）"},
							"notes":    map[string]string{"type": "string", "description": "新备注"},
						},
						"required": []string{"taskId"},
					},
				},
				{
					"name":        "list_timeblocks",
					"description": "列出当前绑定空间已排程的 15 分钟专注时间块（默认今天起 3 天）。",
					"inputSchema": map[string]any{
						"type": "object",
						"properties": map[string]any{
							"day":  map[string]string{"type": "string", "description": "起始日期：today（默认）、tomorrow 或 YYYY-MM-DD"},
							"days": map[string]string{"type": "integer", "description": "查询天数（1..7，默认 3）"},
						},
					},
				},
				{
					"name":        "auto_timebox_preview",
					"description": "基于 15 分钟时间块引擎预览今日及未来 3 天自动排程方案（Dry-Run，不修改数据）。",
					"inputSchema": map[string]any{"type": "object"},
				},
			},
		})
	case "tools/call":
		name, _ := rpc.Params["name"].(string)
		args, _ := rpc.Params["arguments"].(map[string]any)
		switch name {
		case "list_tasks":
			if !rc.HasScope("task:read") {
				writeRPC(map[string]any{"isError": true, "content": []map[string]string{{"type": "text", "text": "缺少 task:read 读取权限"}}})
				return
			}
			out, err := s.mcpListTasks(r.Context(), rc, args)
			if err != nil {
				writeRPC(map[string]any{"isError": true, "content": []map[string]string{{"type": "text", "text": errs.AsError(err).Message}}})
				return
			}
			b, _ := json.Marshal(out)
			writeRPC(map[string]any{"content": []map[string]string{{"type": "text", "text": string(b)}}})
		case "quick_create_task":
			if !rc.HasScope("task:write") {
				writeRPC(map[string]any{"isError": true, "content": []map[string]string{{"type": "text", "text": "缺少 task:write 写入权限"}}})
				return
			}
			tk, err := s.mcpCreateTask(r.Context(), rc, args)
			if err != nil {
				writeRPC(map[string]any{"isError": true, "content": []map[string]string{{"type": "text", "text": errs.AsError(err).Message}}})
				return
			}
			b, _ := json.Marshal(tk)
			writeRPC(map[string]any{"content": []map[string]string{{"type": "text", "text": string(b)}}})
		case "update_task":
			if !rc.HasScope("task:write") {
				writeRPC(map[string]any{"isError": true, "content": []map[string]string{{"type": "text", "text": "缺少 task:write 写入权限"}}})
				return
			}
			tk, err := s.mcpUpdateTask(r.Context(), rc, args)
			if err != nil {
				writeRPC(map[string]any{"isError": true, "content": []map[string]string{{"type": "text", "text": errs.AsError(err).Message}}})
				return
			}
			b, _ := json.Marshal(tk)
			writeRPC(map[string]any{"content": []map[string]string{{"type": "text", "text": string(b)}}})
		case "list_timeblocks":
			if !rc.HasScope("task:read") {
				writeRPC(map[string]any{"isError": true, "content": []map[string]string{{"type": "text", "text": "缺少 task:read 读取权限"}}})
				return
			}
			out, err := s.mcpListTimeblocks(r.Context(), rc, args)
			if err != nil {
				writeRPC(map[string]any{"isError": true, "content": []map[string]string{{"type": "text", "text": errs.AsError(err).Message}}})
				return
			}
			b, _ := json.Marshal(out)
			writeRPC(map[string]any{"content": []map[string]string{{"type": "text", "text": string(b)}}})
		case "auto_timebox_preview":
			if !rc.HasScope("task:read") {
				writeRPC(map[string]any{"isError": true, "content": []map[string]string{{"type": "text", "text": "缺少 task:read 读取权限"}}})
				return
			}
			placed, spills, err := s.focus.AutoSolveTimeboxes(r.Context(), rc, 0, 3, rc.AllowPrivateVault, false)
			if err != nil {
				writeRPC(map[string]any{"isError": true, "content": []map[string]string{{"type": "text", "text": errs.AsError(err).Message}}})
				return
			}
			nowCST := time.Now().In(time.FixedZone("CST", 8*3600))
			b, _ := json.Marshal(map[string]any{
				"today":  nowCST.Format("2006-01-02"),
				"placed": placed,
				"spills": spills,
			})
			writeRPC(map[string]any{"content": []map[string]string{{"type": "text", "text": string(b)}}})
		default:
			writeRPC(map[string]any{"isError": true, "content": []map[string]string{{"type": "text", "text": "unknown tool"}}})
		}
	default:
		if strings.HasPrefix(rpc.Method, "notifications/") {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": rpc.ID, "error": map[string]any{"code": -32601, "message": "Method not found"}})
	}
}

func extractActionItemsDeterministic(raw string, imgCount int, vis string, nowMs int64) []ProposalItemDTO {
	lines := strings.FieldsFunc(raw, func(r rune) bool { return r == '\n' || r == '；' || r == ';' })
	items := []ProposalItemDTO{}
	for _, ln := range lines {
		ln = strings.TrimSpace(strings.TrimLeft(ln, "-*•1234567890.、)） "))
		if len([]rune(ln)) < 2 {
			continue
		}
		qp, err := sched.QuickParse(ln, sched.QuickParseOptions{RefTimeMs: nowMs, TzOffsetMin: 480})
		title := ln
		prio := "p2"
		est := 30
		if err == nil {
			title = qp.CleanTitle
			if qp.Priority != "" {
				prio = qp.Priority
			}
			if qp.EstimateMin > 0 {
				est = qp.EstimateMin
			}
		}
		items = append(items, ProposalItemDTO{
			ItemIndex: len(items), ActionType: "create_task", Title: title, Priority: prio, EstimateMin: est, Visibility: vis, DefaultChecked: true,
		})
		if len(items) >= 8 {
			break
		}
	}
	if len(items) == 0 && imgCount > 0 {
		items = append(items, ProposalItemDTO{
			ItemIndex: 0, ActionType: "create_task", Title: "整理截图中的关键行动跟进项并确认负责人", Priority: "p1", EstimateMin: 30, Visibility: vis, DefaultChecked: true,
		})
	}
	if len(items) == 0 {
		items = append(items, ProposalItemDTO{
			ItemIndex: 0, ActionType: "create_task", Title: "跟进本轮讨论待办事项并落实时间块", Priority: "p2", EstimateMin: 30, Visibility: vis, DefaultChecked: true,
		})
	}
	return items
}

func (s *Service) buildEODStandupMarkdown(ctx context.Context, rc reqctx.RequestContext, teamOnly bool) string {
	visCond := "visibility = 'team'"
	args := []any{rc.TenantID, rc.WorkspaceID}
	if !teamOnly && rc.AllowPrivateVault {
		visCond = `(visibility = 'team' OR (visibility = 'private' AND owner_user_id = ?))`
		args = append(args, rc.ActorID)
	}
	rows, err := s.db.ReadExec(ctx).QueryContext(ctx,
		`SELECT title, status, progress_pct, actual_focus_min FROM tkg_tasks
		 WHERE tenant_id = ? AND workspace_id = ? AND `+visCond+`
		 ORDER BY updated_at_ms DESC LIMIT 30`, args...)
	var doneList, doingList, blockedList []string
	totalFocus := 0
	if err == nil {
		defer rows.Close()
		for rows.Next() {
			var title, st string
			var pct, fm int
			if rows.Scan(&title, &st, &pct, &fm) == nil {
				totalFocus += fm
				switch st {
				case "done":
					doneList = append(doneList, fmt.Sprintf("- [x] %s", title))
				case "doing":
					doingList = append(doingList, fmt.Sprintf("- [ ] %s（进度 %d%%）", title, pct))
				case "blocked":
					blockedList = append(blockedList, fmt.Sprintf("- [!] %s（需协助解除阻塞）", title))
				}
			}
		}
	}
	var sb strings.Builder
	scopeNote := "（已自动脱敏过滤全部个人私密任务）"
	if !teamOnly {
		scopeNote = "（含个人与团队执行摘要）"
	}
	fmt.Fprintf(&sb, "### 今日执行收官站会简报 %s\n\n", scopeNote)
	fmt.Fprintf(&sb, "**累计专注时长**：%d 分钟\n\n", totalFocus)
	sb.WriteString("**已完成事项**\n")
	if len(doneList) == 0 {
		sb.WriteString("- 暂无已完结条目\n")
	} else {
		sb.WriteString(strings.Join(doneList, "\n") + "\n")
	}
	sb.WriteString("\n**持续推进中**\n")
	if len(doingList) == 0 {
		sb.WriteString("- 暂无进行中条目\n")
	} else {
		sb.WriteString(strings.Join(doingList, "\n") + "\n")
	}
	if len(blockedList) > 0 {
		sb.WriteString("\n**阻塞与风险预警**\n" + strings.Join(blockedList, "\n") + "\n")
	}
	return sb.String()
}

func detectSafeImageMagic(b []byte) (string, bool) {
	if len(b) < 12 || len(b) > 4<<20 {
		return "", false
	}
	if bytes.HasPrefix(b, []byte{0x89, 'P', 'N', 'G', 0x0D, 0x0A, 0x1A, 0x0A}) {
		return "image/png", true
	}
	if bytes.HasPrefix(b, []byte{0xFF, 0xD8, 0xFF}) {
		return "image/jpeg", true
	}
	if bytes.HasPrefix(b, []byte("RIFF")) && bytes.Equal(b[8:12], []byte("WEBP")) {
		return "image/webp", true
	}
	return "", false
}

func sanitizeSafeMarkdown(md string) string {
	out := extMDImgRe.ReplaceAllString(md, "[已拦截外部图片：$1]")
	out = extMDRefImgRe.ReplaceAllString(out, "[$1]: #blocked-external-url")
	out = rawHTMLImgRe.ReplaceAllString(out, "[已拦截外部图片]")
	return out
}
