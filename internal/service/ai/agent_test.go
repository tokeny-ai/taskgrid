package ai

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"taskgrid/internal/platform/hlc"
	"taskgrid/internal/platform/config"
	"taskgrid/internal/platform/crypto"
	"taskgrid/internal/platform/db"
	"taskgrid/internal/platform/reqctx"
	"taskgrid/internal/reactagent"
	"taskgrid/internal/service/auth"
	"taskgrid/internal/service/collab"
	"taskgrid/internal/service/focus"
	"taskgrid/internal/service/governance"
	"taskgrid/internal/service/task"
)

type scriptedStreamer struct {
	turns []func(req reactagent.StreamRequest, onChunk func(reactagent.StreamChunk)) (*reactagent.StreamResponse, error)
	idx   int
}

func (s *scriptedStreamer) StreamTurn(_ context.Context, req reactagent.StreamRequest, onChunk func(reactagent.StreamChunk)) (*reactagent.StreamResponse, error) {
	if s.idx >= len(s.turns) {
		return &reactagent.StreamResponse{Message: reactagent.Message{Role: reactagent.RoleAssistant, Content: "完成"}}, nil
	}
	fn := s.turns[s.idx]
	s.idx++
	return fn(req, onChunk)
}

func setupAITestEnv(t *testing.T) (*Service, *task.Service, *focus.Service, reqctx.RequestContext) {
	t.Helper()
	dir := t.TempDir()
	cfg := config.Config{
		Mode:           config.ModeStandalone,
		DBDriver:       "sqlite",
		DBDSN:          filepath.Join(dir, "ai_agent.db"),
		PublicOrigin:   "http://127.0.0.1:8096",
		MasterKey:      []byte("0123456789abcdef0123456789abcdef"),
		DemoSeed:       true,
		DefaultAIModel: "deepseek-chat",
	}
	database, err := db.Open(cfg.DBDriver, cfg.DBDSN)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = database.Close() })
	if err := database.MigrateUp(context.Background()); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	kr, _ := crypto.NewKeyRing(cfg.MasterKey)
	clk := hlc.NewClock(nil)
	gov := governance.NewService(database, kr, nil)
	hub := collab.NewHub(nil)
	authSvc := auth.NewService(cfg, database, kr, gov, gov, hub)
	taskSvc := task.NewService(database, clk, gov, gov, hub)
	focusSvc := focus.NewService(database, clk, authSvc, gov, gov, hub, taskSvc, cfg.PublicOrigin)
	authSvc.SetWorkspaceInitializer(func(txCtx context.Context, tenantID, workspaceID, ownerUserID, kind string, nowMs int64) error {
		return taskSvc.InitializeWorkspaceAnchorsTx(txCtx, tenantID, workspaceID, ownerUserID, kind, nowMs, false)
	})
	if err := authSvc.EnsureStandaloneDemoGuest(context.Background()); err != nil {
		t.Fatalf("ensure demo guest: %v", err)
	}
	aiSvc := NewService(cfg, database, kr, authSvc, gov, taskSvc, focusSvc)
	rc := reqctx.RequestContext{
		TenantID:          db.SystemGuestTenantID,
		WorkspaceID:       db.SystemGuestTeamWorkspaceID,
		ActorID:           db.SystemGuestUserID,
		PrincipalType:     reqctx.PrincipalUserSession,
		Role:              "owner",
		AllowedScopes:     []string{"task:read", "task:write", "ai:invoke"},
		AllowPrivateVault: true,
	}
	return aiSvc, taskSvc, focusSvc, rc
}

func TestReActAgentMultiTurnToolsProposalAndApply(t *testing.T) {
	aiSvc, taskSvc, _, rc := setupAITestEnv(t)
	ctx := context.Background()

	// Seed one private task and one team task to verify strict team privacy boundary as well.
	if _, err := taskSvc.CreateTask(ctx, rc, task.CreateTaskInput{Title: "私密体检报告复查", Visibility: "private", Priority: "p1", EstimateMin: 30}); err != nil {
		t.Fatalf("seed private: %v", err)
	}
	teamTask, err := taskSvc.CreateTask(ctx, rc, task.CreateTaskInput{Title: "上线灰度发布方案", Visibility: "team", Priority: "p0", EstimateMin: 60})
	if err != nil {
		t.Fatalf("seed team: %v", err)
	}

	if err := aiSvc.SaveAISettings(ctx, rc, "openai-compatible", "https://api.example.com/v1", "deepseek-chat", "sk-test-12345678", true); err != nil {
		t.Fatalf("save byok: %v", err)
	}

	run, err := aiSvc.PrepareAgent(ctx, rc, AgentRequest{
		Prompt:          "查看团队任务，把灰度发布方案拆成两个子步骤并新增一个团队任务，生成待确认方案",
		VisibilityScope: "team",
		SelectedTaskID:  teamTask.ID,
	})
	if err != nil {
		t.Fatalf("PrepareAgent: %v", err)
	}

	var sawListTasksOutput string
	run.streamer = &scriptedStreamer{
		turns: []func(reactagent.StreamRequest, func(reactagent.StreamChunk)) (*reactagent.StreamResponse, error){
			// Turn 1: reasoning + call list_tasks
			func(_ reactagent.StreamRequest, onChunk func(reactagent.StreamChunk)) (*reactagent.StreamResponse, error) {
				onChunk(reactagent.StreamChunk{Type: reactagent.ChunkReasoningDelta, Text: "先查看当前团队任务列表，确认隐私隔离与任务 ID。"})
				tc := reactagent.ToolCall{ID: "call_1", Name: "list_tasks", Arguments: json.RawMessage(`{"status":"open"}`)}
				return &reactagent.StreamResponse{
					Message: reactagent.Message{Role: reactagent.RoleAssistant, ReasoningContent: "先查看当前团队任务列表", ToolCalls: []reactagent.ToolCall{tc}},
					Usage:   reactagent.Usage{PromptTokens: 120, CompletionTokens: 30, TotalTokens: 150},
				}, nil
			},
			// Turn 2: verify private task was NOT leaked to model, then stage_actions + propose_actions
			func(req reactagent.StreamRequest, _ func(reactagent.StreamChunk)) (*reactagent.StreamResponse, error) {
				for _, m := range req.Messages {
					if m.Role == reactagent.RoleTool && m.ToolName == "list_tasks" {
						sawListTasksOutput = m.Content
					}
				}
				stageArgs, _ := json.Marshal(map[string]any{
					"summaryTitle": "团队发布拆分与待办补齐方案",
					"actions": []map[string]any{
						{"actionType": "add_checklists", "title": "上线灰度发布方案", "linkedTaskId": teamTask.ID, "checklists": []string{"核对灰度流量比例", "验证监控回滚脚本"}},
						{"actionType": "create_task", "title": "同步值班表与应急联系人", "priority": "p1", "estimateMin": 30},
					},
				})
				return &reactagent.StreamResponse{
					Message: reactagent.Message{
						Role: reactagent.RoleAssistant,
						ToolCalls: []reactagent.ToolCall{
							{ID: "call_2", Name: "stage_actions", Arguments: stageArgs},
							{ID: "call_3", Name: "propose_actions", Arguments: json.RawMessage(`{"summaryTitle":"团队发布拆分与待办补齐方案"}`)},
						},
					},
					Usage: reactagent.Usage{PromptTokens: 200, CompletionTokens: 60, TotalTokens: 260},
				}, nil
			},
			// Turn 3: final streamed reply
			func(_ reactagent.StreamRequest, onChunk func(reactagent.StreamChunk)) (*reactagent.StreamResponse, error) {
				onChunk(reactagent.StreamChunk{Type: reactagent.ChunkTextDelta, Text: "已为「上线灰度发布方案」整理 2 个微步骤，并补充 1 条团队待办，请确认卡片后应用。"})
				return &reactagent.StreamResponse{
					Message: reactagent.Message{Role: reactagent.RoleAssistant, Content: "已为「上线灰度发布方案」整理 2 个微步骤，并补充 1 条团队待办，请确认卡片后应用。"},
					Usage:   reactagent.Usage{PromptTokens: 260, CompletionTokens: 40, TotalTokens: 300},
				}, nil
			},
		},
	}

	var events []string
	var emittedProposal *ProposalDTO
	res, err := run.Run(ctx, func(ev string, payload any) {
		events = append(events, ev)
		if ev == "ai.proposal" {
			if p, ok := payload.(*ProposalDTO); ok {
				emittedProposal = p
			}
		}
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if strings.Contains(sawListTasksOutput, "私密体检报告复查") {
		t.Fatalf("privacy violation: team scope list_tasks leaked private task: %s", sawListTasksOutput)
	}
	if !strings.Contains(sawListTasksOutput, "上线灰度发布方案") {
		t.Fatalf("expected team task in list_tasks output, got: %s", sawListTasksOutput)
	}
	if emittedProposal == nil || res.ProposalID == "" || !res.Changed {
		t.Fatalf("expected emitted proposal, got res=%+v", res)
	}
	if res.Usage.TotalTokens != 710 {
		t.Fatalf("expected aggregated total tokens 710, got %d", res.Usage.TotalTokens)
	}

	// Verify human confirmation applies both add_checklists and create_task cleanly
	summary, err := aiSvc.ApplyProposal(ctx, rc, res.ProposalID, []int{0, 1})
	if err != nil {
		t.Fatalf("ApplyProposal: %v", err)
	}
	if !strings.Contains(summary, "3") {
		t.Fatalf("expected 3 applied mutations (2 checklists + 1 task), got %q", summary)
	}
	updated, err := taskSvc.GetTask(ctx, rc, teamTask.ID)
	if err != nil || len(updated.Checklists) != 2 {
		t.Fatalf("expected 2 checklists on team task, got %d (err=%v)", len(updated.Checklists), err)
	}
}

func TestReActAgent402AndValidation(t *testing.T) {
	aiSvc, _, _, rc := setupAITestEnv(t)
	ctx := context.Background()

	// Unconfigured standalone must fail fast with MODEL_NOT_CONFIGURED (no fake local reply)
	if _, err := aiSvc.PrepareAgent(ctx, rc, AgentRequest{Prompt: "帮我规划今天"}); err == nil {
		t.Fatal("expected error when no BYOK model is configured")
	}

	// Empty prompt without images fails validation
	if _, err := aiSvc.PrepareAgent(ctx, rc, AgentRequest{Prompt: "   "}); err == nil {
		t.Fatal("expected empty prompt validation error")
	}

	// Non-vision model with image rejected before stream
	noVis := false
	if _, err := aiSvc.PrepareAgent(ctx, rc, AgentRequest{
		Prompt:      "看图",
		Images:      []string{"data:image/png;base64,iVBORw0KGgo="},
		ModelVision: &noVis,
	}); err == nil {
		t.Fatal("expected MODEL_NO_VISION rejection")
	}

	// HTTP 402 upstream maps to InsufficientCreditsError and surfaces INSUFFICIENT_CREDITS
	err402 := parseUpstreamHTTPError(402, []byte(`{"error":{"code":"INSUFFICIENT_CREDITS","message":"余额不足"}}`))
	if !IsInsufficientCreditsError(err402) {
		t.Fatalf("expected InsufficientCreditsError, got %T: %v", err402, err402)
	}
}
