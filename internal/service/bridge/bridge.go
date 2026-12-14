package bridge

import (
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"taskgrid/internal/platform/config"
	"taskgrid/internal/platform/crypto"
	"taskgrid/internal/platform/db"
	"taskgrid/internal/platform/errs"
	"taskgrid/internal/platform/id"
	"taskgrid/internal/platform/ports"
	"taskgrid/internal/platform/reqctx"
	"taskgrid/internal/platform/safenet"
	"taskgrid/internal/service/bridge/syncproto"
	"taskgrid/internal/service/task"
)

type ConnectionDTO struct {
	ID                  string `json:"id"`
	Name                string `json:"name"`
	ScopeVisibility     string `json:"scopeVisibility"`
	BaseURL             string `json:"baseUrl"`
	RemoteWorkspaceID   string `json:"remoteWorkspaceId"`
	RemoteWorkspaceName string `json:"remoteWorkspaceName"`
	APIKeyPrefix        string `json:"apiKeyPrefix"`
	SyncMode            string `json:"syncMode"`
	ConnStatus          string `json:"connStatus"`
	LinkedTasksCount    int    `json:"linkedTasksCount"`
	LastSyncAtMs        *int64 `json:"lastSyncAtMs"`
	LastErrorMsg        string `json:"lastErrorMsg"`
}

type DiscoveredTaskDTO struct {
	RemoteProjectID   string `json:"remoteProjectId"`
	RemoteProjectCode string `json:"remoteProjectCode"`
	RemoteProjectName string `json:"remoteProjectName"`
	RemoteTaskID      string `json:"remoteTaskId"`
	Title             string `json:"title"`
	Breadcrumb        string `json:"breadcrumb"`
	Status            string `json:"status"`
	ProgressPct       int    `json:"progressPct"`
	IsCritical        bool   `json:"isCritical"`
	DueAtMs           int64  `json:"dueAtMs"`
	AlreadyLinked     bool   `json:"alreadyLinked"`
}

type Service struct {
	cfg        config.Config
	db         *db.DB
	keyRing    *crypto.KeyRing
	confirm    ports.ConfirmVerifier
	quota      ports.QuotaGuard
	audit      ports.AuditLogger
	room       ports.RoomBroadcaster
	tasks      *task.Service
	safeClient *http.Client
	phgClient  *syncproto.HTTPClient
	replay     *syncproto.WebhookReplayGuard
	flushMu    sync.Mutex
	inFlight   map[string]bool
	connLocks  map[string]*sync.Mutex
	flushSem   chan struct{}
}

func NewService(cfg config.Config, database *db.DB, kr *crypto.KeyRing, confirm ports.ConfirmVerifier, quota ports.QuotaGuard, audit ports.AuditLogger, room ports.RoomBroadcaster, taskSvc *task.Service) *Service {
	sc := safenet.NewSafeHTTPClient(safenet.Config{
		CloudStrictHTTPS: cfg.Mode == config.ModeCloud,
		AllowedHostPorts: cfg.PhaseGridAllowHosts,
		Timeout:          10 * time.Second,
	})
	return &Service{
		cfg: cfg, db: database, keyRing: kr, confirm: confirm, quota: quota, audit: audit, room: room, tasks: taskSvc,
		safeClient: sc,
		phgClient:  syncproto.NewHTTPClient(sc),
		replay:     syncproto.NewWebhookReplayGuard(4096, 600),
		inFlight:   make(map[string]bool),
		connLocks:  make(map[string]*sync.Mutex),
		flushSem:   make(chan struct{}, 16),
	}
}

func truncateBridgeRunes(s string, maxRunes int) string {
	r := []rune(s)
	if len(r) <= maxRunes {
		return s
	}
	return string(r[:maxRunes])
}

func isSafeRemoteID(raw string) bool {
	if raw == "" || len(raw) > 64 {
		return false
	}
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '-') {
			return false
		}
	}
	return true
}

func (s *Service) lockConnection(connID string) func() {
	s.flushMu.Lock()
	mu := s.connLocks[connID]
	if mu == nil {
		mu = &sync.Mutex{}
		s.connLocks[connID] = mu
	}
	s.flushMu.Unlock()
	mu.Lock()
	return mu.Unlock
}

func (s *Service) validateTargetURL(rawURL string) (string, error) {
	norm, err := safenet.ValidateAndNormalizeURL(rawURL, safenet.Config{
		CloudStrictHTTPS: s.cfg.Mode == config.ModeCloud,
		AllowedHostPorts: s.cfg.PhaseGridAllowHosts,
	})
	if err != nil {
		return "", errs.New(422, "TKG_BRIDGE_UNSAFE_TARGET_URL", "SSRF_POLICY_REJECTED", "序格服务地址不符合安全访问策略："+err.Error(), false)
	}
	return norm, nil
}

// ProbeWorkspaces queries PhaseGrid `GET /api/v1/auth/me` to discover remote workspaces safely.
func (s *Service) ProbeWorkspaces(ctx context.Context, rawBaseURL, apiKey string) ([]map[string]string, error) {
	baseURL, err := s.validateTargetURL(rawBaseURL)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(apiKey) == "" {
		return nil, errs.New(422, "TKG_BRIDGE_INVALID_INPUT", "EMPTY_API_KEY", "请输入序格 API 密钥 (phg_key_...)", false)
	}
	me, err := s.phgClient.GetMe(ctx, baseURL, strings.TrimSpace(apiKey))
	if err != nil {
		return nil, errs.New(403, "TKG_BRIDGE_REMOTE_AUTH_FAILED", "PROBE_FAILED", "无法连接序格或 API 密钥鉴权失败，请检查地址与权限", false)
	}
	out := make([]map[string]string, 0, len(me.Workspaces))
	for _, ws := range me.Workspaces {
		out = append(out, map[string]string{"id": ws.ID, "name": ws.Name, "role": ws.Role})
	}
	return out, nil
}

func (s *Service) ListConnections(ctx context.Context, rc reqctx.RequestContext) ([]ConnectionDTO, error) {
	rows, err := s.db.ReadExec(ctx).QueryContext(ctx,
		`SELECT c.id, c.name, c.scope_visibility, c.base_url, c.remote_workspace_id, c.remote_workspace_name,
		        c.api_key_prefix, c.sync_mode, c.conn_status, c.last_sync_at_ms, c.last_error_msg,
		        (SELECT COUNT(*) FROM tkg_phasegrid_task_links l WHERE l.connection_id = c.id AND l.tenant_id = c.tenant_id)
		 FROM tkg_phasegrid_connections c
		 WHERE c.tenant_id = ? AND c.workspace_id = ?
		   AND (c.scope_visibility = 'team' OR (c.scope_visibility = 'private' AND c.owner_user_id = ? AND ? = 1))
		 ORDER BY c.created_at_ms DESC`,
		rc.TenantID, rc.WorkspaceID, rc.ActorID, rc.AllowPrivateInt(),
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ConnectionDTO{}
	for rows.Next() {
		var c ConnectionDTO
		var ls sql.NullInt64
		if err := rows.Scan(&c.ID, &c.Name, &c.ScopeVisibility, &c.BaseURL, &c.RemoteWorkspaceID, &c.RemoteWorkspaceName,
			&c.APIKeyPrefix, &c.SyncMode, &c.ConnStatus, &ls, &c.LastErrorMsg, &c.LinkedTasksCount); err == nil {
			if ls.Valid {
				v := ls.Int64
				c.LastSyncAtMs = &v
			}
			out = append(out, c)
		}
	}
	return out, nil
}

func (s *Service) CreateConnection(ctx context.Context, rc reqctx.RequestContext, name, rawBaseURL, remoteWSID, remoteWSName, apiKey, scopeVis string) (*ConnectionDTO, error) {
	baseURL, err := s.validateTargetURL(rawBaseURL)
	if err != nil {
		return nil, err
	}
	apiKey = strings.TrimSpace(apiKey)
	if apiKey == "" {
		return nil, errs.New(422, "TKG_BRIDGE_INVALID_INPUT", "EMPTY_API_KEY", "缺少序格 API 密钥", false)
	}
	if scopeVis != "team" {
		scopeVis = "private"
		if !rc.AllowPrivateVault {
			return nil, errs.New(403, "TKG_AUTH_FORBIDDEN", "PRIVATE_VAULT_DENIED", "当前凭证无权建立个人私密序格连接", false)
		}
	}
	if remoteWSID != "" && !isSafeRemoteID(remoteWSID) {
		return nil, errs.New(422, "TKG_BRIDGE_INVALID_INPUT", "INVALID_REMOTE_WS_ID", "序格空间标识格式无效", false)
	}
	if remoteWSID == "" {
		// Auto-discover via /api/v1/auth/me!
		me, err := s.phgClient.GetMe(ctx, baseURL, apiKey)
		if err != nil || len(me.Workspaces) == 0 {
			return nil, errs.New(403, "TKG_BRIDGE_REMOTE_AUTH_FAILED", "DISCOVERY_FAILED", "无法从序格读取工作空间，请检查 API 密钥", false)
		}
		remoteWSID = me.Workspaces[0].ID
		remoteWSName = me.Workspaces[0].Name
	}
	if strings.TrimSpace(name) == "" {
		name = "序格 · " + remoteWSName
	}

	connID := id.MustNew(id.PrefixPhaseGridConnection)
	encKey, err := s.keyRing.Encrypt(crypto.InfoBridgePhgAPIKey, rc.TenantID, connID, apiKey)
	if err != nil {
		return nil, err
	}
	whSecret, _, err := crypto.GeneratePrefixedCredential("whsec_", 32)
	if err != nil {
		return nil, err
	}
	encWH, err := s.keyRing.Encrypt(crypto.InfoBridgeWebhookSec, rc.TenantID, connID, whSecret)
	if err != nil {
		return nil, err
	}
	prefix := apiKey
	if len(prefix) > 12 {
		prefix = prefix[:12] + "..."
	} else if len(prefix) > 4 {
		prefix = prefix[:4] + "****"
	} else {
		prefix = "****"
	}
	nowMs := time.Now().UnixMilli()

	err = s.db.RunInTx(ctx, func(txCtx context.Context) error {
		if s.quota != nil {
			if err := s.quota.CheckQuotaTx(txCtx, rc.TenantID, rc.WorkspaceID, "pg_conns", 1); err != nil {
				return err
			}
		}
		_, err := s.db.WriteExec(txCtx).ExecContext(txCtx,
			`INSERT INTO tkg_phasegrid_connections
			 (id, tenant_id, workspace_id, owner_user_id, scope_visibility, name, base_url, remote_workspace_id, remote_workspace_name,
			  api_key_prefix, api_key_enc, webhook_secret_enc, sync_mode, conn_status, project_cursors_json, last_error_msg, created_at_ms, updated_at_ms)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 'polling_active', 'active', '{}', '', ?, ?)`,
			connID, rc.TenantID, rc.WorkspaceID, rc.ActorID, scopeVis, name, baseURL, remoteWSID, remoteWSName,
			prefix, encKey, encWH, nowMs, nowMs,
		)
		if err != nil {
			return err
		}
		if s.audit != nil {
			return s.audit.AppendInTx(txCtx, ports.AuditAppendCmd{
				TenantID: rc.TenantID, WorkspaceID: rc.WorkspaceID, Action: "bridge.create_connection",
				ActorUserID: rc.ActorID, TargetType: "phasegrid_connection", TargetID: connID, ClientIP: rc.ClientIP,
				Detail: map[string]any{"baseUrl": baseURL, "remoteWorkspaceId": remoteWSID}, NowMs: nowMs,
			})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &ConnectionDTO{
		ID: connID, Name: name, ScopeVisibility: scopeVis, BaseURL: baseURL, RemoteWorkspaceID: remoteWSID,
		RemoteWorkspaceName: remoteWSName, APIKeyPrefix: prefix, SyncMode: "polling_active", ConnStatus: "active",
	}, nil
}

func (s *Service) DeleteConnection(ctx context.Context, rc reqctx.RequestContext, connID, confirmToken string) error {
	if confirmToken == "" {
		return errs.New(428, "TKG_AUTH_CONFIRM_REQUIRED", "L3_CONFIRM_REQUIRED", "解除序格连接需要一次性确认令牌", false)
	}
	paramsHash := crypto.ComputeConfirmParamsHash("bridge.delete_connection", rc.WorkspaceID, connID, map[string]string{"connectionId": connID})
	nowMs := time.Now().UnixMilli()
	err := s.db.RunInTx(ctx, func(txCtx context.Context) error {
		if _, err := s.confirm.VerifyAndConsumeL3(txCtx, rc, confirmToken, "bridge.delete_connection", connID, paramsHash); err != nil {
			return err
		}
		ex := s.db.WriteExec(txCtx)
		var existingID string
		if err := ex.QueryRowContext(txCtx,
			`SELECT id FROM tkg_phasegrid_connections
			 WHERE tenant_id = ? AND workspace_id = ? AND id = ?
			   AND (scope_visibility = 'team' OR (scope_visibility = 'private' AND owner_user_id = ? AND ? = 1))`,
			rc.TenantID, rc.WorkspaceID, connID, rc.ActorID, rc.AllowPrivateInt(),
		).Scan(&existingID); err != nil {
			return errs.New(404, "TKG_BRIDGE_CONNECTION_NOT_FOUND", "CONNECTION_NOT_FOUND", "序格连接不存在或无权限解除", false)
		}
		if _, err := ex.ExecContext(txCtx, `DELETE FROM tkg_phasegrid_task_links WHERE tenant_id = ? AND workspace_id = ? AND connection_id = ?`, rc.TenantID, rc.WorkspaceID, connID); err != nil {
			return err
		}
		if _, err := ex.ExecContext(txCtx, `DELETE FROM tkg_phasegrid_connections WHERE tenant_id = ? AND workspace_id = ? AND id = ?`, rc.TenantID, rc.WorkspaceID, connID); err != nil {
			return err
		}
		if s.audit != nil {
			return s.audit.AppendInTx(txCtx, ports.AuditAppendCmd{
				TenantID: rc.TenantID, WorkspaceID: rc.WorkspaceID, Action: "bridge.delete_connection",
				ActorUserID: rc.ActorID, TargetType: "phasegrid_connection", TargetID: connID, ClientIP: rc.ClientIP,
				Detail: map[string]any{"connectionId": connID}, NowMs: nowMs,
			})
		}
		return nil
	})
	if err == nil {
		s.flushMu.Lock()
		delete(s.connLocks, connID)
		delete(s.inFlight, connID)
		s.flushMu.Unlock()
	}
	return err
}

func (s *Service) loadConnCreds(ctx context.Context, rc reqctx.RequestContext, connID string) (baseURL, remoteWSID, apiKey, whSecret, scopeVis string, err error) {
	var encKey, encWH string
	qErr := s.db.ReadExec(ctx).QueryRowContext(ctx,
		`SELECT base_url, remote_workspace_id, api_key_enc, webhook_secret_enc, scope_visibility
		 FROM tkg_phasegrid_connections
		 WHERE tenant_id = ? AND workspace_id = ? AND id = ?
		   AND (scope_visibility = 'team' OR (scope_visibility = 'private' AND owner_user_id = ? AND ? = 1))`,
		rc.TenantID, rc.WorkspaceID, connID, rc.ActorID, rc.AllowPrivateInt(),
	).Scan(&baseURL, &remoteWSID, &encKey, &encWH, &scopeVis)
	if qErr != nil {
		return "", "", "", "", "", errs.New(404, "TKG_BRIDGE_CONNECTION_NOT_FOUND", "CONNECTION_NOT_FOUND", "序格连接不存在或无权限访问", false)
	}
	apiKey, err = s.keyRing.Decrypt(crypto.InfoBridgePhgAPIKey, rc.TenantID, connID, encKey)
	if err != nil {
		return "", "", "", "", "", errs.New(500, "TKG_BRIDGE_DECRYPT_ERROR", "KEY_DECRYPT_FAILED", "连接凭据解密失败", false)
	}
	whSecret, _ = s.keyRing.Decrypt(crypto.InfoBridgeWebhookSec, rc.TenantID, connID, encWH)
	return baseURL, remoteWSID, apiKey, whSecret, scopeVis, nil
}

// DiscoverTasks calls PhaseGrid `GET /api/v1/workspaces/{ws}/my-tasks` strictly for initial leaf-task discovery (D05 §3.2).
func (s *Service) DiscoverTasks(ctx context.Context, rc reqctx.RequestContext, connID string) ([]DiscoveredTaskDTO, error) {
	baseURL, remoteWSID, apiKey, _, _, err := s.loadConnCreds(ctx, rc, connID)
	if err != nil {
		return nil, err
	}
	if !isSafeRemoteID(remoteWSID) {
		return nil, errs.New(422, "TKG_BRIDGE_INVALID_INPUT", "INVALID_REMOTE_WS_ID", "序格空间标识无效", false)
	}
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(baseURL, "/")+"/api/v1/workspaces/"+url.PathEscape(remoteWSID)+"/my-tasks", nil)
	req.Header.Set("Authorization", "Bearer "+apiKey)
	resp, err := s.safeClient.Do(req)
	if err != nil {
		return nil, errs.New(502, "TKG_BRIDGE_REMOTE_UNAVAILABLE", "UPSTREAM_UNREACHABLE", "序格服务暂时不可达，请稍后重试", true)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode == 401 || resp.StatusCode == 403 {
		return nil, errs.New(403, "TKG_BRIDGE_REMOTE_AUTH_FAILED", "REMOTE_KEY_FORBIDDEN", "序格密钥已失效或缺少读取权限", false)
	}

	var env struct {
		Data struct {
			Tasks []struct {
				ID          string `json:"id"`
				ProjectID   string `json:"projectId"`
				ProjectCode string `json:"projectCode"`
				ProjectName string `json:"projectName"`
				Title       string `json:"title"`
				Status      string `json:"status"`
				ProgressPct int    `json:"progressPct"`
				IsCritical  bool   `json:"isCritical"`
				IsSummary   int    `json:"isSummary"`
				StartSlot   int    `json:"startSlot"`
				EndSlot     int    `json:"endSlot"`
			} `json:"tasks"`
		} `json:"data"`
	}
	_ = json.Unmarshal(raw, &env)

	// Mark already linked remote task IDs
	linked := map[string]bool{}
	lRows, _ := s.db.ReadExec(ctx).QueryContext(ctx,
		`SELECT remote_task_id FROM tkg_phasegrid_task_links WHERE tenant_id = ? AND connection_id = ?`, rc.TenantID, connID)
	if lRows != nil {
		defer lRows.Close()
		for lRows.Next() {
			var rtid string
			if lRows.Scan(&rtid) == nil {
				linked[rtid] = true
			}
		}
	}

	out := make([]DiscoveredTaskDTO, 0, len(env.Data.Tasks))
	for _, tk := range env.Data.Tasks {
		if tk.IsSummary == 1 {
			continue // Never offer Summary parent nodes for import!
		}
		out = append(out, DiscoveredTaskDTO{
			RemoteProjectID:   tk.ProjectID,
			RemoteProjectCode: tk.ProjectCode,
			RemoteProjectName: tk.ProjectName,
			RemoteTaskID:      tk.ID,
			Title:             tk.Title,
			Breadcrumb:        tk.ProjectName,
			Status:            tk.Status,
			ProgressPct:       tk.ProgressPct,
			IsCritical:        tk.IsCritical,
			DueAtMs:           syncproto.PhaseGridEndSlotToDueAtMs(tk.StartSlot, tk.EndSlot),
			AlreadyLinked:     linked[tk.ID],
		})
	}
	return out, nil
}

// ImportTasks pulls authoritative CompactSnapshots for selected projects, creates local TaskGrid tasks + links,
// and registers non-empty project-level webhooks (gracefully falling back to polling_active on 403).
func (s *Service) ImportTasks(ctx context.Context, rc reqctx.RequestContext, connID string, items []struct {
	RemoteProjectID string `json:"remoteProjectId"`
	RemoteTaskID    string `json:"remoteTaskId"`
}, targetListID string) (int, string, error) {
	baseURL, remoteWSID, apiKey, whSecret, scopeVis, err := s.loadConnCreds(ctx, rc, connID)
	if err != nil {
		return 0, "", err
	}
	if targetListID != "" {
		var listVis string
		if err := s.db.ReadExec(ctx).QueryRowContext(ctx,
			`SELECT visibility FROM tkg_lists WHERE tenant_id = ? AND workspace_id = ? AND id = ? AND is_archived = 0
			   AND (visibility = 'team' OR (visibility = 'private' AND owner_user_id = ? AND ? = 1))`,
			rc.TenantID, rc.WorkspaceID, targetListID, rc.ActorID, rc.AllowPrivateInt(),
		).Scan(&listVis); err != nil {
			return 0, "", errs.New(404, "TKG_TASK_LIST_NOT_FOUND", "TARGET_LIST_NOT_FOUND", "目标导入清单不存在", false)
		}
		if listVis != scopeVis {
			return 0, "", errs.New(409, "TKG_TASK_VISIBILITY_MISMATCH", "BRIDGE_SCOPE_LIST_MISMATCH", "导入目标清单的可见域必须与序格连接一致", false)
		}
	}
	byProject := map[string]map[string]bool{}
	for _, it := range items {
		if !isSafeRemoteID(it.RemoteProjectID) || !isSafeRemoteID(it.RemoteTaskID) {
			continue
		}
		if byProject[it.RemoteProjectID] == nil {
			byProject[it.RemoteProjectID] = map[string]bool{}
		}
		byProject[it.RemoteProjectID][it.RemoteTaskID] = true
	}

	imported := 0
	syncMode := "polling_active"
	nowMs := time.Now().UnixMilli()

	for pid, wantIDs := range byProject {
		snap, decoded, _, _, err := s.phgClient.GetProjectSnapshot(ctx, baseURL, apiKey, pid, "")
		if err != nil {
			continue
		}
		// Best-effort project-level webhook registration (with NON-EMPTY ProjectID; 403 gracefully stays polling_active!)
		if s.cfg.PublicOrigin != "" && strings.HasPrefix(s.cfg.PublicOrigin, "https://") {
			shortID := connID
			if len(shortID) > 10 {
				shortID = shortID[4:10]
			}
			_, whErr := s.phgClient.CreateProjectIntegration(ctx, baseURL, apiKey, remoteWSID, syncproto.PhgCreateIntegReq{
				ProjectID: pid, Kind: "webhook", Name: "TaskGrid Bridge " + shortID,
				TargetURL: strings.TrimRight(s.cfg.PublicOrigin, "/") + "/api/v1/webhooks/phasegrid/" + url.PathEscape(connID),
				Secret:    whSecret, Events: []string{"task.status_changed", "task.updated", "task.deleted"},
			})
			if whErr == nil {
				syncMode = "webhook_active"
			}
		}

		for rtid := range wantIDs {
			rt, ok := decoded[rtid]
			if !ok || rt.IsSummary == 1 {
				continue
			}
			localStatus := syncproto.MapPhgToLocalStatus(rt.Status)
			due := rt.DueAtMs
			created, err := s.tasks.CreateTask(ctx, rc, task.CreateTaskInput{
				ListID:         targetListID,
				Title:          rt.Title,
				Visibility:     scopeVis,
				Status:         localStatus,
				Priority:       mapPhgPriority(rt.Priority),
				EstimateMin:    maxInt(rt.DurationHalfDays*240, 60),
				DueAtMs:        &due,
				Tags:           []string{"序格联动", snap.Project.Code},
				MutationOrigin: syncproto.OriginRemotePhaseGrid,
			})
			if err != nil {
				continue
			}
			linkID := id.MustNew(id.PrefixPhaseGridTaskLink)
			baseJSON := syncproto.SyncBaseState{
				LocalStatus: localStatus, RemoteStatus: rt.Status, ProgressPct: rt.ProgressPct, BlockedReason: rt.BlockedReason,
			}.MustJSON()
			linkErr := s.db.RunInTx(ctx, func(txCtx context.Context) error {
				ex := s.db.WriteExec(txCtx)
				_, err := ex.ExecContext(txCtx,
					`INSERT INTO tkg_phasegrid_task_links
					 (id, tenant_id, workspace_id, connection_id, local_task_id, remote_project_id, remote_project_code, remote_project_name,
					  remote_task_id, remote_wbs_breadcrumb, remote_status, remote_progress_pct, remote_start_slot, remote_end_slot,
					  remote_is_critical, remote_is_summary, sync_state, last_remote_rev, base_state_json, created_at_ms, updated_at_ms)
					 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0, 'active', ?, ?, ?, ?)`,
					linkID, rc.TenantID, rc.WorkspaceID, connID, created.ID, pid, truncateBridgeRunes(snap.Project.Code, 64), truncateBridgeRunes(snap.Project.Name, 128),
					rtid, truncateBridgeRunes(rt.WBSBreadcrumb, 255), rt.Status, rt.ProgressPct, rt.StartSlot, rt.EndSlot,
					rt.IsCritical, snap.Project.Rev, baseJSON, nowMs, nowMs,
				)
				if err == nil {
					_, _ = ex.ExecContext(txCtx, `UPDATE tkg_tasks SET progress_pct = ? WHERE tenant_id = ? AND id = ?`,
						rt.ProgressPct, rc.TenantID, created.ID)
				}
				return err
			})
			if linkErr != nil {
				_ = s.tasks.DeleteTask(ctx, rc, created.ID)
				continue
			}
			imported++
		}
	}

	_ = s.db.RunInTx(ctx, func(txCtx context.Context) error {
		_, err := s.db.WriteExec(txCtx).ExecContext(txCtx,
			`UPDATE tkg_phasegrid_connections SET sync_mode = ?, last_sync_at_ms = ?, updated_at_ms = ? WHERE tenant_id = ? AND id = ?`,
			syncMode, nowMs, nowMs, rc.TenantID, connID)
		return err
	})
	return imported, syncMode, nil
}

// SyncNow pulls latest ETag-guarded snapshots and flushes dirty outbound links using 7-state shortest paths.
func (s *Service) SyncNow(ctx context.Context, rc reqctx.RequestContext, connID string) (pulled int, pushed int, err error) {
	unlock := s.lockConnection(connID)
	defer unlock()

	baseURL, _, apiKey, _, _, err := s.loadConnCreds(ctx, rc, connID)
	if err != nil {
		return 0, 0, err
	}
	nowMs := time.Now().UnixMilli()

	// Load all visible links for this connection grouped by project
	rows, err := s.db.ReadExec(ctx).QueryContext(ctx,
		`SELECT l.id, l.local_task_id, l.remote_project_id, l.remote_task_id, l.remote_status, l.remote_progress_pct,
		        l.sync_state, l.last_remote_rev, l.last_pushed_remote_rev, l.last_synced_digest,
		        l.outbound_dirty, l.base_state_json, t.title, t.status, t.progress_pct, t.blocked_reason, COALESCE(t.due_at_ms, 0)
		 FROM tkg_phasegrid_task_links l
		 JOIN tkg_tasks t ON t.id = l.local_task_id AND t.tenant_id = l.tenant_id
		 WHERE l.tenant_id = ? AND l.workspace_id = ? AND l.connection_id = ?
		   AND (t.visibility = 'team' OR (t.visibility = 'private' AND t.owner_user_id = ? AND ? = 1))`,
		rc.TenantID, rc.WorkspaceID, connID, rc.ActorID, rc.AllowPrivateInt(),
	)
	if err != nil {
		return 0, 0, err
	}
	type linkPair struct {
		link  syncproto.LinkLedgerState
		local syncproto.LocalTaskView
	}
	byProj := map[string][]*linkPair{}
	for rows.Next() {
		lp := &linkPair{}
		var dirty int
		if err := rows.Scan(&lp.link.LinkID, &lp.link.LocalTaskID, &lp.link.RemoteProjectID, &lp.link.RemoteTaskID,
			&lp.link.RemoteStatus, &lp.link.RemoteProgressPct, &lp.link.SyncState, &lp.link.LastKnownRemoteRev,
			&lp.link.LastPushedRemoteRev, &lp.link.LastPushedDigestSHA256, &dirty, &lp.link.BaseStateJSON,
			&lp.local.Title, &lp.local.Status, &lp.local.ProgressPct, &lp.local.BlockedReason, &lp.local.DueAtMs); err == nil {
			lp.link.ConnectionID = connID
			lp.link.PendingPushDirty = dirty == 1
			lp.local.TaskID = lp.link.LocalTaskID
			byProj[lp.link.RemoteProjectID] = append(byProj[lp.link.RemoteProjectID], lp)
		}
	}
	rows.Close()

	for pid, pairs := range byProj {
		if !isSafeRemoteID(pid) {
			continue
		}
		for _, lp := range pairs {
			if !isSafeRemoteID(lp.link.RemoteTaskID) {
				continue
			}
			if lp.link.PendingPushDirty && lp.link.SyncState == syncproto.SyncStateActive {
				fRes, fErr := syncproto.ExecuteOutboundFlush(ctx, s.phgClient, baseURL, apiKey, &lp.link, &lp.local, func(rev int64, phgStatus string, pct int, digest string) {
					lp.link.LastPushedRemoteRev = rev
					lp.link.RemoteStatus = phgStatus
					lp.link.RemoteProgressPct = pct
					lp.link.LastPushedDigestSHA256 = digest
					s.persistLinkState(ctx, rc.TenantID, rc.WorkspaceID, &lp.link, nil, nil, nowMs)
				})
				if fErr == nil && fRes.PatchesSent > 0 {
					pushed++
				}
				s.persistLinkState(ctx, rc.TenantID, rc.WorkspaceID, &lp.link, nil, nil, nowMs)
			}
		}
		snap, decoded, notMod, _, snapErr := s.phgClient.GetProjectSnapshot(ctx, baseURL, apiKey, pid, "")
		if snapErr != nil || notMod {
			continue
		}
		for _, lp := range pairs {
			rt, exists := decoded[lp.link.RemoteTaskID]
			outcome := syncproto.ReconcileInboundTask(&lp.link, &lp.local, rt, exists, snap.Project.Status, snap.Project.Rev)
			if outcome.LocalTaskUpdated {
				pulled++
				s.persistLinkState(ctx, rc.TenantID, rc.WorkspaceID, &lp.link, &outcome.UpdatedLocalTask, outcome.Conflict, nowMs)
			} else if outcome.ReadonlyFrozen || outcome.EchoAbsorbed || outcome.Conflict != nil {
				s.persistLinkState(ctx, rc.TenantID, rc.WorkspaceID, &lp.link, nil, outcome.Conflict, nowMs)
			}
		}
	}

	_ = s.db.RunInTx(ctx, func(txCtx context.Context) error {
		_, err := s.db.WriteExec(txCtx).ExecContext(txCtx,
			`UPDATE tkg_phasegrid_connections SET last_sync_at_ms = ?, last_error_msg = '', updated_at_ms = ? WHERE tenant_id = ? AND id = ?`,
			nowMs, nowMs, rc.TenantID, connID)
		return err
	})
	return pulled, pushed, nil
}

func (s *Service) persistLinkState(ctx context.Context, tenantID, workspaceID string, link *syncproto.LinkLedgerState, upd *syncproto.LocalTaskView, conflict *syncproto.ConflictDraft, nowMs int64) {
	dirtyInt := 0
	if link.PendingPushDirty {
		dirtyInt = 1
	}
	readonlyState := "none"
	switch link.SyncState {
	case syncproto.SyncStateRemoteSummaryReadonly, syncproto.SyncStateRemoteProjectReadonly, syncproto.SyncStateRemoteDeleted:
		readonlyState = link.SyncState
	}
	_ = s.db.RunInTx(ctx, func(txCtx context.Context) error {
		ex := s.db.WriteExec(txCtx)
		if _, err := ex.ExecContext(txCtx,
			`UPDATE tkg_phasegrid_task_links
			 SET remote_status = ?, remote_progress_pct = ?, remote_is_critical = ?, remote_is_summary = ?,
			     sync_state = ?, last_remote_rev = ?, last_pushed_remote_rev = ?, last_synced_digest = ?,
			     outbound_dirty = ?, base_state_json = ?, updated_at_ms = ?
			 WHERE tenant_id = ? AND id = ?`,
			link.RemoteStatus, link.RemoteProgressPct, link.RemoteIsCritical, link.RemoteIsSummary,
			link.SyncState, link.LastKnownRemoteRev, link.LastPushedRemoteRev, link.LastPushedDigestSHA256,
			dirtyInt, link.BaseStateJSON, nowMs, tenantID, link.LinkID,
		); err != nil {
			return err
		}
		if upd != nil {
			if _, err := ex.ExecContext(txCtx,
				`UPDATE tkg_tasks SET title = ?, status = ?, progress_pct = ?, blocked_reason = ?, due_at_ms = ?,
				        remote_readonly_state = ?, mutation_origin = 'remote_phasegrid', updated_at_ms = ?
				 WHERE tenant_id = ? AND id = ?`,
				upd.Title, upd.Status, upd.ProgressPct, upd.BlockedReason, upd.DueAtMs, readonlyState, nowMs, tenantID, upd.TaskID,
			); err != nil {
				return err
			}
		} else {
			_, _ = ex.ExecContext(txCtx,
				`UPDATE tkg_tasks SET remote_readonly_state = ?, updated_at_ms = ? WHERE tenant_id = ? AND id = ?`,
				readonlyState, nowMs, tenantID, link.LocalTaskID,
			)
		}
		if conflict != nil {
			fJSON, _ := json.Marshal(conflict.ConflictFields)
			_, _ = ex.ExecContext(txCtx,
				`INSERT INTO tkg_sync_conflicts (id, tenant_id, workspace_id, link_id, local_task_id, conflict_fields_json, local_patch_json, remote_state_json, resolution_status, created_at_ms, updated_at_ms)
				 VALUES (?, ?, ?, ?, ?, ?, ?, ?, 'pending', ?, ?)`,
				id.MustNew(id.PrefixSyncConflict), tenantID, workspaceID, link.LinkID, link.LocalTaskID,
				string(fJSON), conflict.LocalPatchJSON, conflict.RemoteStateJSON, nowMs, nowMs,
			)
		}
		return nil
	})
}

// PushTimesheetDraft pushes a focus log to PhaseGrid D09 timesheet (human session only, pre-read + upsert:false).
func (s *Service) PushTimesheetDraft(ctx context.Context, rc reqctx.RequestContext, localTaskID, workDate string, minutes int, desc string) (string, int, error) {
	if rc.PrincipalType != reqctx.PrincipalUserSession {
		return "", 0, errs.New(403, "TKG_BRIDGE_HUMAN_SESSION_REQUIRED", "L2_REQUIRES_USER_SESSION", "推送序格工时草稿必须在浏览器登录会话中确认执行", false)
	}
	if minutes < 1 || minutes > 1440 {
		return "", 0, errs.New(422, "TKG_BRIDGE_INVALID_INPUT", "INVALID_MINUTES", "工时分钟数必须在 1 到 1440 之间", false)
	}
	var connID, remotePID, remoteTID string
	err := s.db.ReadExec(ctx).QueryRowContext(ctx,
		`SELECT l.connection_id, l.remote_project_id, l.remote_task_id
		 FROM tkg_phasegrid_task_links l
		 JOIN tkg_tasks t ON t.id = l.local_task_id AND t.tenant_id = l.tenant_id
		 WHERE l.tenant_id = ? AND l.workspace_id = ? AND l.local_task_id = ?
		   AND (t.visibility = 'team' OR (t.visibility = 'private' AND t.owner_user_id = ? AND ? = 1))`,
		rc.TenantID, rc.WorkspaceID, localTaskID, rc.ActorID, rc.AllowPrivateInt(),
	).Scan(&connID, &remotePID, &remoteTID)
	if err != nil {
		return "", 0, errs.New(404, "TKG_BRIDGE_LINK_NOT_FOUND", "TASK_LINK_NOT_FOUND", "该任务未关联序格项目任务", false)
	}
	baseURL, remoteWSID, apiKey, _, _, err := s.loadConnCreds(ctx, rc, connID)
	if err != nil {
		return "", 0, err
	}
	if !isSafeRemoteID(remoteWSID) || !isSafeRemoteID(remotePID) || !isSafeRemoteID(remoteTID) {
		return "", 0, errs.New(422, "TKG_BRIDGE_INVALID_INPUT", "INVALID_REMOTE_ID", "关联的序格标识无效", false)
	}
	entryID, _, totalMin, err := s.phgClient.PushTimesheetDraftSafe(ctx, baseURL, apiKey, remoteWSID, remotePID, remoteTID, "", workDate, minutes, desc, false)
	if err != nil {
		return "", 0, errs.New(502, "TKG_BRIDGE_REMOTE_UNAVAILABLE", "TIMESHEET_PUSH_FAILED", "序格工时推送失败："+err.Error(), true)
	}
	return entryID, totalMin, nil
}

// HandleInboundWebhook verifies HMAC-SHA256 + replay guard for PhaseGrid outbound webhooks and triggers async pull.
func (s *Service) HandleInboundWebhook(w http.ResponseWriter, r *http.Request, connID string) {
	var tenantID, wsID, ownerID, encWH string
	if err := s.db.ReadExec(r.Context()).QueryRowContext(r.Context(),
		`SELECT tenant_id, workspace_id, owner_user_id, webhook_secret_enc FROM tkg_phasegrid_connections WHERE id = ?`, connID,
	).Scan(&tenantID, &wsID, &ownerID, &encWH); err != nil {
		errs.WriteError(w, r, errs.New(401, "TKG_BRIDGE_WEBHOOK_INVALID_SIGNATURE", "SIGNATURE_REJECTED", "签名校验失败", false))
		return
	}
	sec, err := s.keyRing.Decrypt(crypto.InfoBridgeWebhookSec, tenantID, connID, encWH)
	if err != nil {
		errs.WriteError(w, r, errs.New(401, "TKG_BRIDGE_WEBHOOK_INVALID_SIGNATURE", "SECRET_ERROR", "签名校验失败", false))
		return
	}
	act, err := s.replay.VerifyAndDeduplicate(connID, []byte(sec), r.Header, r.Body, time.Now().Unix())
	if err != nil {
		errs.WriteError(w, r, errs.New(401, "TKG_BRIDGE_WEBHOOK_INVALID_SIGNATURE", "WEBHOOK_REJECTED", "Webhook 签名或防重放校验失败", false))
		return
	}
	if !act.Deduplicated && !act.IsPing {
		s.triggerAsyncSync(tenantID, wsID, ownerID, connID)
	}
	errs.WriteSuccess(w, r, 200, map[string]any{"accepted": true, "deduplicated": act.Deduplicated, "isPing": act.IsPing})
}

func (s *Service) triggerAsyncSync(tenantID, wsID, ownerID, connID string) {
	s.flushMu.Lock()
	if s.inFlight[connID] {
		s.flushMu.Unlock()
		return
	}
	s.inFlight[connID] = true
	s.flushMu.Unlock()

	go func() {
		defer func() {
			s.flushMu.Lock()
			delete(s.inFlight, connID)
			s.flushMu.Unlock()
		}()
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		_, _, _ = s.SyncNow(ctx, reqctx.RequestContext{
			TenantID: tenantID, WorkspaceID: wsID, ActorID: ownerID, AllowPrivateVault: true,
		}, connID)
	}()
}

// --- ports.PhaseGridBridge implementation ---

func (s *Service) MarkOutboundDirtyInTx(txCtx context.Context, mut ports.ControlledTaskMutation) error {
	if mut.MutationOrigin != syncproto.OriginLocalUser && mut.MutationOrigin != syncproto.OriginLocalAIConfirmed {
		return nil
	}
	_, err := s.db.WriteExec(txCtx).ExecContext(txCtx,
		`UPDATE tkg_phasegrid_task_links SET outbound_dirty = 1, updated_at_ms = ?
		 WHERE tenant_id = ? AND workspace_id = ? AND local_task_id = ? AND sync_state = 'active'`,
		mut.NowMs, mut.TenantID, mut.WorkspaceID, mut.LocalTaskID,
	)
	return err
}

func (s *Service) NotifyOutboundFlush(tenantID, localTaskID string) {
	select {
	case s.flushSem <- struct{}{}:
	default:
		return
	}
	go func() {
		defer func() { <-s.flushSem }()
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		var wsID, connID, ownerID string
		if err := s.db.ReadExec(ctx).QueryRowContext(ctx,
			`SELECT l.workspace_id, l.connection_id, c.owner_user_id
			 FROM tkg_phasegrid_task_links l
			 JOIN tkg_phasegrid_connections c ON c.id = l.connection_id AND c.tenant_id = l.tenant_id
			 WHERE l.tenant_id = ? AND l.local_task_id = ? AND l.outbound_dirty = 1 AND l.sync_state = 'active'`,
			tenantID, localTaskID,
		).Scan(&wsID, &connID, &ownerID); err != nil {
			return
		}
		s.triggerAsyncSync(tenantID, wsID, ownerID, connID)
	}()
}

func (s *Service) HasActiveLinkTx(txCtx context.Context, tenantID, workspaceID, localTaskID string) (bool, error) {
	var cnt int
	err := s.db.WriteExec(txCtx).QueryRowContext(txCtx,
		`SELECT COUNT(*) FROM tkg_phasegrid_task_links WHERE tenant_id = ? AND workspace_id = ? AND local_task_id = ? AND sync_state = 'active'`,
		tenantID, workspaceID, localTaskID,
	).Scan(&cnt)
	return cnt > 0, err
}

func (s *Service) GetActiveTaskLinksByIDs(ctx context.Context, rc reqctx.RequestContext, taskIDs []string) (map[string]ports.PhaseGridBadgeInfo, error) {
	out := map[string]ports.PhaseGridBadgeInfo{}
	if len(taskIDs) == 0 {
		return out, nil
	}
	rows, err := s.db.ReadExec(ctx).QueryContext(ctx,
		`SELECT id, connection_id, local_task_id, remote_project_id, remote_project_code, remote_project_name,
		        remote_task_id, remote_wbs_breadcrumb, remote_status, remote_progress_pct, remote_is_critical, sync_state
		 FROM tkg_phasegrid_task_links WHERE tenant_id = ? AND workspace_id = ?`,
		rc.TenantID, rc.WorkspaceID,
	)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	want := map[string]bool{}
	for _, tid := range taskIDs {
		want[tid] = true
	}
	for rows.Next() {
		var b ports.PhaseGridBadgeInfo
		var tid string
		var crit int
		if err := rows.Scan(&b.LinkID, &b.ConnectionID, &tid, &b.RemoteProjectID, &b.RemoteProjectCode, &b.RemoteProjectName,
			&b.RemoteTaskID, &b.RemoteBreadcrumb, &b.RemoteStatus, &b.RemoteProgressPct, &crit, &b.SyncState); err == nil {
			if want[tid] {
				b.RemoteIsCritical = crit == 1
				out[tid] = b
			}
		}
	}
	return out, nil
}

func (s *Service) ListActiveLeafCandidates(ctx context.Context, rc reqctx.RequestContext, limit int) ([]ports.PhaseGridBadgeInfo, error) {
	if limit <= 0 {
		limit = 20
	}
	rows, err := s.db.ReadExec(ctx).QueryContext(ctx,
		`SELECT l.id, l.connection_id, l.remote_project_id, l.remote_project_code, l.remote_project_name,
		        l.remote_task_id, l.remote_wbs_breadcrumb, l.remote_status, l.remote_progress_pct, l.remote_is_critical, l.sync_state
		 FROM tkg_phasegrid_task_links l
		 JOIN tkg_tasks t ON t.id = l.local_task_id AND t.tenant_id = l.tenant_id
		 WHERE l.tenant_id = ? AND l.workspace_id = ? AND l.sync_state = 'active' AND l.remote_is_summary = 0
		   AND (t.visibility = 'team' OR (t.visibility = 'private' AND t.owner_user_id = ? AND ? = 1))
		 LIMIT ?`,
		rc.TenantID, rc.WorkspaceID, rc.ActorID, rc.AllowPrivateInt(), limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ports.PhaseGridBadgeInfo
	for rows.Next() {
		var b ports.PhaseGridBadgeInfo
		var crit int
		if rows.Scan(&b.LinkID, &b.ConnectionID, &b.RemoteProjectID, &b.RemoteProjectCode, &b.RemoteProjectName,
			&b.RemoteTaskID, &b.RemoteBreadcrumb, &b.RemoteStatus, &b.RemoteProgressPct, &crit, &b.SyncState) == nil {
			b.RemoteIsCritical = crit == 1
			out = append(out, b)
		}
	}
	return out, nil
}

func (s *Service) TransferOrDisableMemberConnectionsTx(txCtx context.Context, tenantID, workspaceID, departingUserID, targetUserID string, nowMs int64) (int64, error) {
	res, err := s.db.WriteExec(txCtx).ExecContext(txCtx,
		`UPDATE tkg_phasegrid_connections SET owner_user_id = ?, updated_at_ms = ?
		 WHERE tenant_id = ? AND workspace_id = ? AND scope_visibility = 'team' AND owner_user_id = ?`,
		targetUserID, nowMs, tenantID, workspaceID, departingUserID,
	)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

func mapPhgPriority(p string) string {
	switch strings.ToLower(p) {
	case "urgent":
		return "p0"
	case "high":
		return "p1"
	case "low":
		return "p3"
	default:
		return "p2"
	}
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
