package auth

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
	"time"

	"taskgrid/internal/platform/config"
	"taskgrid/internal/platform/crypto"
	"taskgrid/internal/platform/db"
	"taskgrid/internal/platform/errs"
	"taskgrid/internal/platform/id"
	"taskgrid/internal/platform/ports"
	"taskgrid/internal/platform/reqctx"
)

const (
	sessionTTLMs = 7 * 24 * int64(time.Hour/time.Millisecond)
	confirmTTLMs = 180 * 1000
)

type Service struct {
	cfg     config.Config
	db      *db.DB
	keyRing *crypto.KeyRing
	quota   ports.QuotaGuard
	audit   ports.AuditLogger
	room    ports.RoomBroadcaster
	onNewWS func(txCtx context.Context, tenantID, workspaceID, ownerUserID string, kind string, nowMs int64) error
}

func NewService(cfg config.Config, database *db.DB, kr *crypto.KeyRing, quota ports.QuotaGuard, audit ports.AuditLogger, room ports.RoomBroadcaster) *Service {
	return &Service{
		cfg:     cfg,
		db:      database,
		keyRing: kr,
		quota:   quota,
		audit:   audit,
		room:    room,
	}
}

func (s *Service) SetWorkspaceInitializer(fn func(txCtx context.Context, tenantID, workspaceID, ownerUserID string, kind string, nowMs int64) error) {
	s.onNewWS = fn
}

func (s *Service) SessionCookieName() string {
	if s.cfg.UseHostCookiePrefix() {
		return "__Host-tkg_session"
	}
	return "tkg_session"
}

func (s *Service) SSOStateCookieName() string {
	if s.cfg.UseHostCookiePrefix() {
		return "__Host-tkg_sso_state"
	}
	return "tkg_sso_state"
}

// MaskEmailDisplay enforces zero synthetic @sso.tokeny.local leakage across all DTOs (D01 §7 & D07).
func MaskEmailDisplay(raw string) string {
	e := strings.TrimSpace(raw)
	if e == "" || strings.HasSuffix(strings.ToLower(e), "@sso.tokeny.local") {
		return "Tokeny 统一账号"
	}
	return e
}

func (s *Service) ResolveTrustedRechargeURL(_ string) string {
	return ""
}

// EnsureStandaloneDemoGuest bootstraps the default standalone demo tenant, user, and workspace idempotently.
func (s *Service) EnsureStandaloneDemoGuest(ctx context.Context) error {
	nowMs := time.Now().UnixMilli()
	return s.db.RunInTx(ctx, func(txCtx context.Context) error {
		ex := s.db.WriteExec(txCtx)
		// 1. System catalog tenant (for 16 built-in SOP templates) + demo tenant
		var cnt int
		if err := ex.QueryRowContext(txCtx, `SELECT COUNT(*) FROM tkg_tenants WHERE id = ?`, db.SystemCatalogTenantID).Scan(&cnt); err == nil && cnt == 0 {
			if _, err := ex.ExecContext(txCtx,
				`INSERT INTO tkg_tenants (id, slug, name, plan_tier, status, created_at_ms, updated_at_ms) VALUES (?, 'system-catalog', 'TaskGrid 内置模板库', 'enterprise', 'active', ?, ?)`,
				db.SystemCatalogTenantID, nowMs, nowMs); err != nil {
				return err
			}
		}
		if s.cfg.Mode == config.ModeCloud || s.cfg.SSOEnabled {
			return nil
		}
		if err := ex.QueryRowContext(txCtx, `SELECT COUNT(*) FROM tkg_tenants WHERE id = ?`, db.SystemGuestTenantID).Scan(&cnt); err == nil && cnt == 0 {
			if _, err := ex.ExecContext(txCtx,
				`INSERT INTO tkg_tenants (id, slug, name, plan_tier, status, created_at_ms, updated_at_ms) VALUES (?, 'local-workspace', '事格本地工作区', 'free', 'active', ?, ?)`,
				db.SystemGuestTenantID, nowMs, nowMs); err != nil {
				return err
			}
		}
		if err := ex.QueryRowContext(txCtx, `SELECT COUNT(*) FROM tkg_users WHERE id = ?`, db.SystemGuestUserID).Scan(&cnt); err == nil && cnt == 0 {
			if _, err := ex.ExecContext(txCtx,
				`INSERT INTO tkg_users (id, tenant_id, email, email_is_synthetic, display_name, avatar_url, password_hash, status, created_at_ms, updated_at_ms)
				 VALUES (?, ?, 'local@taskgrid.local', 0, '林致远', '', '', 'active', ?, ?)`,
				db.SystemGuestUserID, db.SystemGuestTenantID, nowMs, nowMs); err != nil {
				return err
			}
		}
		// Default personal space (focus on personal affairs)
		if err := ex.QueryRowContext(txCtx, `SELECT COUNT(*) FROM tkg_workspaces WHERE id = ?`, db.SystemGuestWorkspaceID).Scan(&cnt); err == nil && cnt == 0 {
			if _, err := ex.ExecContext(txCtx,
				`INSERT INTO tkg_workspaces (id, tenant_id, slug, name, kind, timezone, daily_capacity_min, workday_start_tick, workday_end_tick, break_start_tick, break_end_tick, is_default, rev, acl_rev, status, created_at_ms, updated_at_ms)
				 VALUES (?, ?, 'personal', '我的个人空间', 'personal', 'Asia/Shanghai', 360, 36, 74, 48, 54, 1, 1, 1, 'active', ?, ?)`,
				db.SystemGuestWorkspaceID, db.SystemGuestTenantID, nowMs, nowMs); err != nil {
				return err
			}
			if _, err := ex.ExecContext(txCtx,
				`INSERT INTO tkg_workspace_members (workspace_id, tenant_id, user_id, role, status, joined_at_ms, created_at_ms, updated_at_ms)
				 VALUES (?, ?, ?, 'owner', 'active', ?, ?, ?)`,
				db.SystemGuestWorkspaceID, db.SystemGuestTenantID, db.SystemGuestUserID, nowMs, nowMs, nowMs); err != nil {
				return err
			}
			if s.onNewWS != nil {
				if err := s.onNewWS(txCtx, db.SystemGuestTenantID, db.SystemGuestWorkspaceID, db.SystemGuestUserID, "personal", nowMs); err != nil {
					return err
				}
			}
		}
		// Demo team space (switch to it from the bottom-left space switcher)
		if err := ex.QueryRowContext(txCtx, `SELECT COUNT(*) FROM tkg_workspaces WHERE id = ?`, db.SystemGuestTeamWorkspaceID).Scan(&cnt); err == nil && cnt == 0 {
			if _, err := ex.ExecContext(txCtx,
				`INSERT INTO tkg_workspaces (id, tenant_id, slug, name, kind, timezone, daily_capacity_min, workday_start_tick, workday_end_tick, break_start_tick, break_end_tick, is_default, rev, acl_rev, status, created_at_ms, updated_at_ms)
				 VALUES (?, ?, 'team-demo', '产品研发团队', 'team', 'Asia/Shanghai', 360, 36, 74, 48, 54, 0, 1, 1, 'active', ?, ?)`,
				db.SystemGuestTeamWorkspaceID, db.SystemGuestTenantID, nowMs, nowMs); err != nil {
				return err
			}
			if _, err := ex.ExecContext(txCtx,
				`INSERT INTO tkg_workspace_members (workspace_id, tenant_id, user_id, role, status, joined_at_ms, created_at_ms, updated_at_ms)
				 VALUES (?, ?, ?, 'owner', 'active', ?, ?, ?)`,
				db.SystemGuestTeamWorkspaceID, db.SystemGuestTenantID, db.SystemGuestUserID, nowMs, nowMs, nowMs); err != nil {
				return err
			}
			// Add a demo collaborator so team triage/assignee views work immediately out of the box!
			collabID := "usr_00000000000000000002"
			_, _ = ex.ExecContext(txCtx,
				`INSERT INTO tkg_users (id, tenant_id, email, email_is_synthetic, display_name, avatar_url, password_hash, status, created_at_ms, updated_at_ms)
				 VALUES (?, ?, 'lina@taskgrid.local', 0, '李娜', '', '', 'active', ?, ?)`,
				collabID, db.SystemGuestTenantID, nowMs, nowMs)
			_, _ = ex.ExecContext(txCtx,
				`INSERT INTO tkg_workspace_members (workspace_id, tenant_id, user_id, role, status, joined_at_ms, created_at_ms, updated_at_ms)
				 VALUES (?, ?, ?, 'member', 'active', ?, ?, ?)`,
				db.SystemGuestTeamWorkspaceID, db.SystemGuestTenantID, collabID, nowMs, nowMs, nowMs)

			if s.onNewWS != nil {
				if err := s.onNewWS(txCtx, db.SystemGuestTenantID, db.SystemGuestTeamWorkspaceID, db.SystemGuestUserID, "team", nowMs); err != nil {
					return err
				}
			}
		}
		// Seed extra standalone demo colleagues (in the same organization, not yet in 产品研发团队)
		// so team member search & direct addition work immediately out of the box!
		extraCols := []struct {
			id    string
			email string
			name  string
		}{
			{"usr_00000000000000000003", "wangsiyuan@taskgrid.local", "王思源"},
			{"usr_00000000000000000004", "chenmingyuan@taskgrid.local", "陈明远"},
		}
		for _, c := range extraCols {
			var uCnt int
			if err := ex.QueryRowContext(txCtx, `SELECT COUNT(*) FROM tkg_users WHERE id = ?`, c.id).Scan(&uCnt); err == nil && uCnt == 0 {
				_, _ = ex.ExecContext(txCtx,
					`INSERT INTO tkg_users (id, tenant_id, email, email_is_synthetic, display_name, avatar_url, password_hash, status, created_at_ms, updated_at_ms)
					 VALUES (?, ?, ?, 0, ?, '', '', 'active', ?, ?)`,
					c.id, db.SystemGuestTenantID, c.email, c.name, nowMs, nowMs)
			}
		}
		return nil
	})
}

type BootstrapUserDTO struct {
	ID           string `json:"id"`
	TenantID     string `json:"tenantId"`
	DisplayName  string `json:"displayName"`
	EmailDisplay string `json:"emailDisplay"`
	AvatarURL    string `json:"avatarUrl"`
	RechargeURL  string `json:"rechargeUrl"`
}

type BootstrapResponseDTO struct {
	Mode          string                      `json:"mode"`
	SSOEnabled    bool                        `json:"ssoEnabled"`
	ManagedAIOnly bool                        `json:"managedAiOnly"`
	Authenticated bool                        `json:"authenticated"`
	CSRFToken     string                      `json:"csrfToken"`
	SSOLoginURL   string                      `json:"ssoLoginUrl"`
	RechargeURL   string                      `json:"rechargeUrl"`
	User          *BootstrapUserDTO           `json:"user"`
	Workspaces    []ports.WorkspaceSummaryDTO `json:"workspaces"`
}

// Bootstrap executes zero-DB-write startup discovery for the Tokeny 3-page frontend shell (D01 §5.1).
func (s *Service) Bootstrap(ctx context.Context, sessionToken, clientIP string) (*BootstrapResponseDTO, error) {
	resp := &BootstrapResponseDTO{
		Mode:          s.cfg.Mode,
		SSOEnabled:    s.cfg.SSOEnabled,
		ManagedAIOnly: s.cfg.ManagedAIOnly,
		Authenticated: false,
		SSOLoginURL:   "/api/v1/auth/sso/login",
		RechargeURL:   s.ResolveTrustedRechargeURL(""),
		Workspaces:    []ports.WorkspaceSummaryDTO{},
	}

	rc, err := s.AuthenticateHTTP(ctx, sessionToken, "", clientIP)
	if err != nil {
		// In standalone non-SSO mode, auto-fallback to local guest demo context for 30-second zero-friction experience!
		if s.cfg.Mode == config.ModeStandalone && !s.cfg.SSOEnabled {
			rc = reqctx.RequestContext{
				TenantID:          db.SystemGuestTenantID,
				ActorID:           db.SystemGuestUserID,
				PrincipalType:     reqctx.PrincipalUserSession,
				AllowPrivateVault: true,
				CSRFToken:         s.keyRing.DeriveSessionCSRFToken("ses_standalone_guest", "guest"),
			}
		} else {
			return resp, nil
		}
	}

	var u BootstrapUserDTO
	var rawEmail, recharge string
	err = s.db.ReadExec(ctx).QueryRowContext(ctx,
		`SELECT id, tenant_id, display_name, email, avatar_url, tokeny_recharge_url FROM tkg_users WHERE id = ? AND tenant_id = ? AND status = 'active'`,
		rc.ActorID, rc.TenantID,
	).Scan(&u.ID, &u.TenantID, &u.DisplayName, &rawEmail, &u.AvatarURL, &recharge)
	if err != nil {
		return resp, nil
	}
	u.EmailDisplay = MaskEmailDisplay(rawEmail)
	u.RechargeURL = s.ResolveTrustedRechargeURL(recharge)

	wsList, err := s.ListUserWorkspaces(ctx, rc.TenantID, rc.ActorID)
	if err != nil {
		return nil, err
	}
	resp.Authenticated = true
	resp.CSRFToken = rc.CSRFToken
	resp.User = &u
	resp.Workspaces = wsList
	return resp, nil
}

// AuthenticateHTTP resolves either session cookie or Bearer tkg_key_... into an immutable RequestContext.
func (s *Service) AuthenticateHTTP(ctx context.Context, sessionToken, bearerToken, clientIP string) (reqctx.RequestContext, error) {
	nowMs := time.Now().UnixMilli()
	if bearerToken != "" {
		trimmedAuth := strings.TrimSpace(bearerToken)
		rawKey := trimmedAuth
		if len(trimmedAuth) >= 7 && strings.EqualFold(trimmedAuth[:7], "Bearer ") {
			rawKey = strings.TrimSpace(trimmedAuth[7:])
		}
		if strings.HasPrefix(rawKey, "tkg_oa_") {
			return s.authenticateOAuthAccessToken(ctx, rawKey, clientIP, nowMs)
		}
		if !strings.HasPrefix(rawKey, "tkg_key_") {
			return reqctx.RequestContext{}, errs.New(401, "TKG_AUTH_UNAUTHORIZED", "INVALID_API_KEY", "API 密钥格式无效", false)
		}
		keyHash := crypto.SHA256HexString(rawKey)
		var keyID, tenantID, userID, scopesJSON string
		var wsID sql.NullString
		var allowPriv int
		var expMs sql.NullInt64
		err := s.db.ReadExec(ctx).QueryRowContext(ctx,
			`SELECT id, tenant_id, COALESCE(workspace_id,''), creator_user_id, scopes_json, allow_private_vault, expires_at_ms
			 FROM tkg_api_keys WHERE secret_hash = ? AND revoked_at_ms IS NULL`,
			keyHash,
		).Scan(&keyID, &tenantID, &wsID, &userID, &scopesJSON, &allowPriv, &expMs)
		if err != nil {
			return reqctx.RequestContext{}, errs.New(401, "TKG_AUTH_UNAUTHORIZED", "API_KEY_NOT_FOUND", "API 密钥无效或已吊销", false)
		}
		if expMs.Valid && expMs.Int64 > 0 && expMs.Int64 < nowMs {
			return reqctx.RequestContext{}, errs.New(401, "TKG_AUTH_UNAUTHORIZED", "API_KEY_EXPIRED", "API 密钥已过期", false)
		}
		var scopes []string
		_ = json.Unmarshal([]byte(scopesJSON), &scopes)
		pType := reqctx.PrincipalAPIKey
		for _, sc := range scopes {
			if sc == "mcp:invoke" {
				pType = reqctx.PrincipalMCPAgent
				break
			}
		}
		return reqctx.RequestContext{
			TenantID:          tenantID,
			WorkspaceID:       wsID.String,
			ActorID:           userID,
			PrincipalType:     pType,
			KeyID:             keyID,
			AllowedScopes:     scopes,
			AllowPrivateVault: allowPriv == 1,
			ClientIP:          clientIP,
		}, nil
	}

	if sessionToken != "" {
		tokHash := crypto.SHA256HexString(sessionToken)
		var sesID, tenantID, userID string
		var expMs int64
		err := s.db.ReadExec(ctx).QueryRowContext(ctx,
			`SELECT id, tenant_id, user_id, expires_at_ms FROM tkg_sessions WHERE token_hash = ? AND revoked_at_ms IS NULL`,
			tokHash,
		).Scan(&sesID, &tenantID, &userID, &expMs)
		if err == nil && expMs > nowMs {
			return reqctx.RequestContext{
				TenantID:          tenantID,
				ActorID:           userID,
				PrincipalType:     reqctx.PrincipalUserSession,
				AllowPrivateVault: true,
				ClientIP:          clientIP,
				CSRFToken:         s.keyRing.DeriveSessionCSRFToken(sesID, tokHash),
			}, nil
		}
	}

	if s.cfg.Mode == config.ModeStandalone && !s.cfg.SSOEnabled {
		return reqctx.RequestContext{
			TenantID:          db.SystemGuestTenantID,
			ActorID:           db.SystemGuestUserID,
			PrincipalType:     reqctx.PrincipalUserSession,
			AllowPrivateVault: true,
			ClientIP:          clientIP,
			CSRFToken:         s.keyRing.DeriveSessionCSRFToken("ses_standalone_guest", "guest"),
		}, nil
	}
	return reqctx.RequestContext{}, errs.New(401, "TKG_AUTH_UNAUTHORIZED", "SESSION_REQUIRED", "请先登录事格账号", false)
}

func (s *Service) authenticateOAuthAccessToken(ctx context.Context, rawToken, clientIP string, nowMs int64) (reqctx.RequestContext, error) {
	tokHash := crypto.SHA256HexString(rawToken)
	var tokID, tenantID, userID, wsID, scopesRaw string
	var expMs int64
	err := s.db.ReadExec(ctx).QueryRowContext(ctx,
		`SELECT id, tenant_id, user_id, workspace_id, scopes, access_expires_at_ms
		 FROM tkg_oauth_tokens WHERE access_token_hash = ? AND revoked_at_ms IS NULL`,
		tokHash,
	).Scan(&tokID, &tenantID, &userID, &wsID, &scopesRaw, &expMs)
	if err != nil {
		return reqctx.RequestContext{}, errs.New(401, "TKG_AUTH_UNAUTHORIZED", "OAUTH_TOKEN_INVALID", "OAuth 访问令牌无效或已撤销", false)
	}
	if expMs <= nowMs {
		return reqctx.RequestContext{}, errs.New(401, "TKG_AUTH_UNAUTHORIZED", "OAUTH_TOKEN_EXPIRED", "OAuth 访问令牌已过期", false)
	}
	scopes := strings.Fields(scopesRaw)
	pType := reqctx.PrincipalAPIKey
	for _, sc := range scopes {
		if sc == "mcp:invoke" {
			pType = reqctx.PrincipalMCPAgent
			break
		}
	}
	// OAuth 2.1 tokens are explicitly authorized by the signed-in user for a single chosen workspace
	// (including their personal workspace where all tasks have visibility='private'). SQL visibility
	// guards always enforce owner_user_id = rc.ActorID so another user's private items are never exposed.
	return reqctx.RequestContext{
		TenantID:          tenantID,
		WorkspaceID:       wsID,
		ActorID:           userID,
		PrincipalType:     pType,
		KeyID:             tokID,
		AllowedScopes:     scopes,
		AllowPrivateVault: true,
		ClientIP:          clientIP,
	}, nil
}

func (s *Service) AuthenticateBearerOnly(ctx context.Context, authHeader, clientIP string) (reqctx.RequestContext, error) {
	trimmed := strings.TrimSpace(authHeader)
	if len(trimmed) < 8 || !strings.EqualFold(trimmed[:7], "Bearer ") {
		return reqctx.RequestContext{}, errs.New(401, "TKG_AUTH_UNAUTHORIZED", "BEARER_REQUIRED", "请提供有效的 Bearer 访问令牌", false)
	}
	return s.AuthenticateHTTP(ctx, "", trimmed, clientIP)
}

// AuthorizeWorkspace verifies active workspace membership, single-workspace API key binding, and role ∩ key scope.
func (s *Service) AuthorizeWorkspace(ctx context.Context, rc reqctx.RequestContext, workspaceID, requiredScope string) (reqctx.RequestContext, error) {
	if workspaceID == "" {
		return reqctx.RequestContext{}, errs.New(400, "TKG_AUTH_FORBIDDEN", "MISSING_WORKSPACE_ID", "缺少工作空间标识", false)
	}
	// If key/MCP agent is pinned to a specific workspace, enforce strict single-workspace isolation!
	if rc.IsKeyOrAgent() && rc.WorkspaceID != "" && rc.WorkspaceID != workspaceID {
		return reqctx.RequestContext{}, errs.New(403, "TKG_AUTH_FORBIDDEN", "KEY_WORKSPACE_MISMATCH", "该密钥无权访问此工作空间", false)
	}
	var role string
	err := s.db.ReadExec(ctx).QueryRowContext(ctx,
		`SELECT m.role FROM tkg_workspace_members m
		 JOIN tkg_workspaces w ON w.id = m.workspace_id AND w.tenant_id = m.tenant_id
		 WHERE m.tenant_id = ? AND m.workspace_id = ? AND m.user_id = ? AND m.status = 'active' AND w.status = 'active'`,
		rc.TenantID, workspaceID, rc.ActorID,
	).Scan(&role)
	if err != nil {
		return reqctx.RequestContext{}, errs.New(403, "TKG_AUTH_FORBIDDEN", "WORKSPACE_ACCESS_DENIED", "您无权访问该工作空间", false)
	}
	rc.WorkspaceID = workspaceID
	rc.Role = role
	if !rc.HasScope(requiredScope) {
		return reqctx.RequestContext{}, errs.New(403, "TKG_AUTH_FORBIDDEN", "INSUFFICIENT_SCOPE", "当前权限不足，无法执行此操作", false)
	}
	return rc, nil
}

// ResolveTokenyGatewayCredential is disabled in Community Edition (use BYOK AI settings).
func (s *Service) ResolveTokenyGatewayCredential(_ context.Context, _, _ string) (*ports.TokenyGatewayCred, error) {
	return nil, errs.New(404, "TKG_AUTH_MANAGED_AI_UNAVAILABLE", "COMMUNITY_EDITION", "社区版请使用工作空间自定义模型接口（BYOK）", false)
}

func (s *Service) ListUserWorkspaces(ctx context.Context, tenantID, userID string) ([]ports.WorkspaceSummaryDTO, error) {
	rows, err := s.db.ReadExec(ctx).QueryContext(ctx,
		`SELECT w.id, w.slug, w.name, w.kind, m.role,
		        (SELECT COUNT(*) FROM tkg_workspace_members mc WHERE mc.tenant_id = w.tenant_id AND mc.workspace_id = w.id AND mc.status = 'active') AS member_count,
		        w.timezone, w.daily_capacity_min,
		        w.workday_start_tick, w.workday_end_tick, w.break_start_tick, w.break_end_tick,
		        w.is_default, w.rev, w.acl_rev
		 FROM tkg_workspaces w
		 JOIN tkg_workspace_members m ON m.workspace_id = w.id AND m.tenant_id = w.tenant_id
		 WHERE w.tenant_id = ? AND m.user_id = ? AND m.status = 'active' AND w.status = 'active'
		 ORDER BY w.is_default DESC, w.created_at_ms ASC`,
		tenantID, userID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ports.WorkspaceSummaryDTO{}
	for rows.Next() {
		var w ports.WorkspaceSummaryDTO
		var isDef int
		if err := rows.Scan(&w.ID, &w.Slug, &w.Name, &w.Kind, &w.Role, &w.MemberCount, &w.Timezone, &w.DailyCapacityMin,
			&w.WorkdayStartTick, &w.WorkdayEndTick, &w.BreakStartTick, &w.BreakEndTick, &isDef, &w.Rev, &w.ACLRev); err != nil {
			return nil, err
		}
		w.IsDefault = isDef == 1
		out = append(out, w)
	}
	return out, nil
}

func (s *Service) GetWorkspaceMeta(ctx context.Context, tenantID, workspaceID string) (*ports.WorkspaceSummaryDTO, error) {
	var w ports.WorkspaceSummaryDTO
	var isDef int
	err := s.db.ReadExec(ctx).QueryRowContext(ctx,
		`SELECT id, slug, name, kind,
		        (SELECT COUNT(*) FROM tkg_workspace_members mc WHERE mc.tenant_id = tkg_workspaces.tenant_id AND mc.workspace_id = tkg_workspaces.id AND mc.status = 'active') AS member_count,
		        timezone, daily_capacity_min,
		        workday_start_tick, workday_end_tick, break_start_tick, break_end_tick,
		        is_default, rev, acl_rev
		 FROM tkg_workspaces WHERE tenant_id = ? AND id = ? AND status = 'active'`,
		tenantID, workspaceID,
	).Scan(&w.ID, &w.Slug, &w.Name, &w.Kind, &w.MemberCount, &w.Timezone, &w.DailyCapacityMin,
		&w.WorkdayStartTick, &w.WorkdayEndTick, &w.BreakStartTick, &w.BreakEndTick, &isDef, &w.Rev, &w.ACLRev)
	if err != nil {
		return nil, errs.New(404, "TKG_AUTH_WORKSPACE_NOT_FOUND", "WORKSPACE_NOT_FOUND", "工作空间不存在", false)
	}
	w.IsDefault = isDef == 1
	return &w, nil
}

func (s *Service) ListWorkspaceMembers(ctx context.Context, tenantID, workspaceID string) ([]ports.MemberDTO, error) {
	rows, err := s.db.ReadExec(ctx).QueryContext(ctx,
		`SELECT u.id, u.display_name, u.email, u.avatar_url, m.role, m.status, m.joined_at_ms
		 FROM tkg_workspace_members m
		 JOIN tkg_users u ON u.id = m.user_id AND u.tenant_id = m.tenant_id
		 WHERE m.tenant_id = ? AND m.workspace_id = ? AND m.status = 'active'
		 ORDER BY m.joined_at_ms ASC`,
		tenantID, workspaceID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ports.MemberDTO{}
	for rows.Next() {
		var m ports.MemberDTO
		var rawEmail string
		if err := rows.Scan(&m.UserID, &m.DisplayName, &rawEmail, &m.AvatarURL, &m.Role, &m.Status, &m.JoinedAtMs); err != nil {
			return nil, err
		}
		m.EmailDisplay = MaskEmailDisplay(rawEmail)
		out = append(out, m)
	}
	return out, nil
}

// OffboardMemberTx removes a departing member's active membership, revokes their workspace API keys, and bumps acl_rev.
func (s *Service) OffboardMemberTx(txCtx context.Context, tenantID, workspaceID, departingUserID string, nowMs int64) error {
	if err := s.db.LockParentRow(txCtx, "tkg_workspaces", tenantID, workspaceID); err != nil {
		return err
	}
	ex := s.db.WriteExec(txCtx)
	var role string
	if err := ex.QueryRowContext(txCtx,
		`SELECT role FROM tkg_workspace_members WHERE tenant_id = ? AND workspace_id = ? AND user_id = ? AND status = 'active'`,
		tenantID, workspaceID, departingUserID,
	).Scan(&role); err != nil {
		return errs.New(404, "TKG_AUTH_MEMBER_NOT_FOUND", "DEPARTING_MEMBER_NOT_FOUND", "离职成员不在当前空间活跃成员名单中", false)
	}
	if role == reqctx.RoleOwner {
		var ownerCnt int
		_ = ex.QueryRowContext(txCtx,
			`SELECT COUNT(*) FROM tkg_workspace_members WHERE tenant_id = ? AND workspace_id = ? AND role = 'owner' AND status = 'active'`,
			tenantID, workspaceID,
		).Scan(&ownerCnt)
		if ownerCnt <= 1 {
			return errs.New(409, "TKG_AUTH_LAST_OWNER", "CANNOT_OFFBOARD_LAST_OWNER", "无法离职交接空间唯一所有者，请先指定新的空间所有者", false)
		}
	}
	if _, err := ex.ExecContext(txCtx,
		`UPDATE tkg_workspace_members SET status = 'removed', updated_at_ms = ? WHERE tenant_id = ? AND workspace_id = ? AND user_id = ?`,
		nowMs, tenantID, workspaceID, departingUserID,
	); err != nil {
		return err
	}
	if _, err := ex.ExecContext(txCtx,
		`UPDATE tkg_api_keys SET revoked_at_ms = ?, updated_at_ms = ? WHERE tenant_id = ? AND creator_user_id = ? AND (workspace_id = ? OR workspace_id IS NULL) AND revoked_at_ms IS NULL`,
		nowMs, nowMs, tenantID, departingUserID, workspaceID,
	); err != nil {
		return err
	}
	_, err := ex.ExecContext(txCtx,
		`UPDATE tkg_workspaces SET acl_rev = acl_rev + 1, updated_at_ms = ? WHERE tenant_id = ? AND id = ?`,
		nowMs, tenantID, workspaceID,
	)
	return err
}

// MintConfirmToken issues a 180s one-time L3 confirm token (`tkg_cfm_...`) bound to actor, action, target, and canonical params hash.
func (s *Service) MintConfirmToken(ctx context.Context, rc reqctx.RequestContext, action, workspaceID, targetID string, params map[string]string) (string, int64, error) {
	if rc.PrincipalType != reqctx.PrincipalUserSession {
		return "", 0, errs.New(403, "TKG_AUTH_FORBIDDEN", "HUMAN_SESSION_REQUIRED", "仅浏览器人类登录会话可签发高危确认令牌", false)
	}
	raw, _, err := crypto.GeneratePrefixedCredential("tkg_cfm_", 32)
	if err != nil {
		return "", 0, err
	}
	wsID := workspaceID
	if wsID == "" {
		wsID = rc.WorkspaceID
	}
	tokHash := crypto.SHA256HexString(raw)
	paramsHash := crypto.ComputeConfirmParamsHash(action, wsID, targetID, params)
	nowMs := time.Now().UnixMilli()
	expMs := nowMs + confirmTTLMs
	err = s.db.RunInTx(ctx, func(txCtx context.Context) error {
		_, err := s.db.WriteExec(txCtx).ExecContext(txCtx,
			`INSERT INTO tkg_confirm_tokens (token_hash, tenant_id, actor_user_id, workspace_id, action, target_id, params_hash, expires_at_ms, created_at_ms)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			tokHash, rc.TenantID, rc.ActorID, wsID, action, targetID, paramsHash, expMs, nowMs,
		)
		return err
	})
	if err != nil {
		return "", 0, err
	}
	return raw, expMs, nil
}

// VerifyAndConsumeL3 atomically validates and burns an L3 confirmation token inside the caller's active write transaction.
func (s *Service) VerifyAndConsumeL3(txCtx context.Context, rc reqctx.RequestContext, rawToken, action, targetID, canonicalParamsHash string) (string, error) {
	if rc.PrincipalType != reqctx.PrincipalUserSession {
		return "", errs.New(403, "TKG_AUTH_FORBIDDEN", "HUMAN_SESSION_REQUIRED", "高危确认仅允许在浏览器登录会话中执行", false)
	}
	if !strings.HasPrefix(rawToken, "tkg_cfm_") {
		return "", errs.New(403, "TKG_AUTH_CONFIRM_INVALID", "MALFORMED_CONFIRM_TOKEN", "高危确认令牌无效或已过期", false)
	}
	tokHash := crypto.SHA256HexString(rawToken)
	nowMs := time.Now().UnixMilli()
	res, err := s.db.WriteExec(txCtx).ExecContext(txCtx,
		`UPDATE tkg_confirm_tokens SET consumed_at_ms = ?
		 WHERE token_hash = ? AND tenant_id = ? AND actor_user_id = ? AND action = ? AND target_id = ? AND params_hash = ?
		   AND consumed_at_ms IS NULL AND expires_at_ms > ?`,
		nowMs, tokHash, rc.TenantID, rc.ActorID, action, targetID, canonicalParamsHash, nowMs,
	)
	if err != nil {
		return "", err
	}
	aff, _ := res.RowsAffected()
	if aff != 1 {
		return "", errs.New(403, "TKG_AUTH_CONFIRM_INVALID", "CONFIRM_TOKEN_REJECTED", "确认令牌无效、参数不匹配或已被使用", false)
	}
	return tokHash, nil
}

// LocalRegister / LocalLogin (strictly disabled in cloud or SSO mode per D01 §5.1).
func (s *Service) RegisterLocal(ctx context.Context, email, password, displayName, clientIP string) (string, *BootstrapUserDTO, error) {
	if s.cfg.Mode == config.ModeCloud || s.cfg.SSOEnabled {
		return "", nil, errs.New(403, "TKG_AUTH_LOCAL_DISABLED", "LOCAL_AUTH_DISABLED_IN_CLOUD", "当前环境已启用统一单点登录，禁止本地注册", false)
	}
	email = strings.ToLower(strings.TrimSpace(email))
	displayName = strings.TrimSpace(displayName)
	if email == "" || !strings.Contains(email, "@") || len(password) < 8 {
		return "", nil, errs.New(422, "TKG_AUTH_INVALID_INPUT", "INVALID_CREDENTIALS", "请输入有效邮箱且密码不少于 8 位", false)
	}
	if displayName == "" {
		displayName = strings.Split(email, "@")[0]
	}
	pwHash, err := crypto.HashPassword(password)
	if err != nil {
		return "", nil, err
	}
	nowMs := time.Now().UnixMilli()
	userID := id.MustNew(id.PrefixUser)
	wsID := id.MustNew(id.PrefixWorkspace)
	rawSession, _, err := crypto.GeneratePrefixedCredential("tkg_ses_", 32)
	if err != nil {
		return "", nil, err
	}
	err = s.db.RunInTx(ctx, func(txCtx context.Context) error {
		ex := s.db.WriteExec(txCtx)
		if _, err := ex.ExecContext(txCtx,
			`INSERT INTO tkg_users (id, tenant_id, email, email_is_synthetic, display_name, password_hash, status, created_at_ms, updated_at_ms)
			 VALUES (?, ?, ?, 0, ?, ?, 'active', ?, ?)`,
			userID, db.SystemGuestTenantID, email, displayName, pwHash, nowMs, nowMs,
		); err != nil {
			if db.IsUniqueViolation(err) {
				return errs.New(409, "TKG_AUTH_EMAIL_EXISTS", "EMAIL_ALREADY_REGISTERED", "该邮箱已注册", false)
			}
			return err
		}
		if _, err := ex.ExecContext(txCtx,
			`INSERT INTO tkg_workspaces (id, tenant_id, slug, name, kind, timezone, daily_capacity_min, workday_start_tick, workday_end_tick, break_start_tick, break_end_tick, is_default, rev, acl_rev, status, created_at_ms, updated_at_ms)
			 VALUES (?, ?, ?, ?, 'personal', 'Asia/Shanghai', 360, 36, 74, 48, 54, 1, 1, 1, 'active', ?, ?)`,
			wsID, db.SystemGuestTenantID, "ws-"+wsID[4:], displayName+" 的个人空间", nowMs, nowMs,
		); err != nil {
			return err
		}
		if _, err := ex.ExecContext(txCtx,
			`INSERT INTO tkg_workspace_members (workspace_id, tenant_id, user_id, role, status, joined_at_ms, created_at_ms, updated_at_ms)
			 VALUES (?, ?, ?, 'owner', 'active', ?, ?, ?)`,
			wsID, db.SystemGuestTenantID, userID, nowMs, nowMs, nowMs,
		); err != nil {
			return err
		}
		if s.onNewWS != nil {
			if err := s.onNewWS(txCtx, db.SystemGuestTenantID, wsID, userID, "personal", nowMs); err != nil {
				return err
			}
		}
		sesID := id.MustNew(id.PrefixSession)
		_, err = ex.ExecContext(txCtx,
			`INSERT INTO tkg_sessions (id, tenant_id, user_id, token_hash, client_ip, expires_at_ms, created_at_ms, updated_at_ms)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
			sesID, db.SystemGuestTenantID, userID, crypto.SHA256HexString(rawSession), clientIP, nowMs+sessionTTLMs, nowMs, nowMs,
		)
		return err
	})
	if err != nil {
		return "", nil, err
	}
	return rawSession, &BootstrapUserDTO{
		ID: userID, TenantID: db.SystemGuestTenantID, DisplayName: displayName, EmailDisplay: email, RechargeURL: s.ResolveTrustedRechargeURL(""),
	}, nil
}

func (s *Service) LoginLocal(ctx context.Context, email, password, clientIP string) (string, *BootstrapUserDTO, error) {
	if s.cfg.Mode == config.ModeCloud || s.cfg.SSOEnabled {
		return "", nil, errs.New(403, "TKG_AUTH_LOCAL_DISABLED", "LOCAL_AUTH_DISABLED_IN_CLOUD", "当前环境已启用统一单点登录，禁止本地密码登录", false)
	}
	email = strings.ToLower(strings.TrimSpace(email))
	var userID, tenantID, displayName, pwHash string
	err := s.db.ReadExec(ctx).QueryRowContext(ctx,
		`SELECT id, tenant_id, display_name, password_hash FROM tkg_users WHERE tenant_id = ? AND email = ? AND status = 'active'`,
		db.SystemGuestTenantID, email,
	).Scan(&userID, &tenantID, &displayName, &pwHash)
	if err != nil || pwHash == "" {
		crypto.DummyVerifyPassword(password)
		return "", nil, errs.New(401, "TKG_AUTH_INVALID_CREDENTIALS", "INVALID_EMAIL_OR_PASSWORD", "邮箱或密码错误", false)
	}
	ok, err := crypto.VerifyPassword(password, pwHash)
	if err != nil || !ok {
		return "", nil, errs.New(401, "TKG_AUTH_INVALID_CREDENTIALS", "INVALID_EMAIL_OR_PASSWORD", "邮箱或密码错误", false)
	}
	rawSession, _, err := crypto.GeneratePrefixedCredential("tkg_ses_", 32)
	if err != nil {
		return "", nil, err
	}
	nowMs := time.Now().UnixMilli()
	err = s.db.RunInTx(ctx, func(txCtx context.Context) error {
		_, err := s.db.WriteExec(txCtx).ExecContext(txCtx,
			`INSERT INTO tkg_sessions (id, tenant_id, user_id, token_hash, client_ip, expires_at_ms, created_at_ms, updated_at_ms)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
			id.MustNew(id.PrefixSession), tenantID, userID, crypto.SHA256HexString(rawSession), clientIP, nowMs+sessionTTLMs, nowMs, nowMs,
		)
		return err
	})
	if err != nil {
		return "", nil, err
	}
	return rawSession, &BootstrapUserDTO{
		ID: userID, TenantID: tenantID, DisplayName: displayName, EmailDisplay: email, RechargeURL: s.ResolveTrustedRechargeURL(""),
	}, nil
}

func (s *Service) Logout(ctx context.Context, sessionToken string, rc reqctx.RequestContext) error {
	nowMs := time.Now().UnixMilli()
	if sessionToken != "" {
		_ = s.db.RunInTx(ctx, func(txCtx context.Context) error {
			_, err := s.db.WriteExec(txCtx).ExecContext(txCtx,
				`UPDATE tkg_sessions SET revoked_at_ms = ? WHERE token_hash = ? AND revoked_at_ms IS NULL`,
				nowMs, crypto.SHA256HexString(sessionToken),
			)
			return err
		})
	}
	if s.room != nil && rc.ActorID != "" {
		s.room.RevokePrincipal(rc.TenantID, "", rc.ActorID, "", 4401, "logged_out")
	}
	return nil
}

// Community Edition uses local authentication; proprietary SSO handlers are omitted.

// CreateWorkspace creates a new personal or team workspace for the authenticated human user.
func (s *Service) CreateWorkspace(ctx context.Context, rc reqctx.RequestContext, name, kind string) (*ports.WorkspaceSummaryDTO, error) {
	if rc.PrincipalType != reqctx.PrincipalUserSession {
		return nil, errs.New(403, "TKG_AUTH_FORBIDDEN", "HUMAN_SESSION_REQUIRED", "仅浏览器登录会话可创建工作空间", false)
	}
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 120 {
		return nil, errs.New(422, "TKG_AUTH_INVALID_INPUT", "INVALID_WORKSPACE_NAME", "工作空间名称不能为空且不超过 120 字符", false)
	}
	if kind != "personal" && kind != "team" {
		kind = "team"
	}
	wsID := id.MustNew(id.PrefixWorkspace)
	slug := "ws-" + wsID[4:]
	nowMs := time.Now().UnixMilli()
	err := s.db.RunInTx(ctx, func(txCtx context.Context) error {
		if s.quota != nil {
			if err := s.quota.CheckQuotaTx(txCtx, rc.TenantID, "", "workspaces", 1); err != nil {
				return err
			}
		}
		ex := s.db.WriteExec(txCtx)
		if _, err := ex.ExecContext(txCtx,
			`INSERT INTO tkg_workspaces (id, tenant_id, slug, name, kind, timezone, daily_capacity_min, workday_start_tick, workday_end_tick, break_start_tick, break_end_tick, is_default, rev, acl_rev, status, created_at_ms, updated_at_ms)
			 VALUES (?, ?, ?, ?, ?, 'Asia/Shanghai', 360, 36, 74, 48, 54, 0, 1, 1, 'active', ?, ?)`,
			wsID, rc.TenantID, slug, name, kind, nowMs, nowMs,
		); err != nil {
			return err
		}
		if _, err := ex.ExecContext(txCtx,
			`INSERT INTO tkg_workspace_members (workspace_id, tenant_id, user_id, role, status, joined_at_ms, created_at_ms, updated_at_ms)
			 VALUES (?, ?, ?, 'owner', 'active', ?, ?, ?)`,
			wsID, rc.TenantID, rc.ActorID, nowMs, nowMs, nowMs,
		); err != nil {
			return err
		}
		if s.onNewWS != nil {
			if err := s.onNewWS(txCtx, rc.TenantID, wsID, rc.ActorID, kind, nowMs); err != nil {
				return err
			}
		}
		if s.audit != nil {
			return s.audit.AppendInTx(txCtx, ports.AuditAppendCmd{
				TenantID: rc.TenantID, WorkspaceID: wsID, Action: "workspace.create",
				ActorUserID: rc.ActorID, TargetType: "workspace", TargetID: wsID, ClientIP: rc.ClientIP,
				Detail: map[string]any{"name": name, "kind": kind}, NowMs: nowMs,
			})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &ports.WorkspaceSummaryDTO{
		ID: wsID, Slug: slug, Name: name, Kind: kind, Role: reqctx.RoleOwner, MemberCount: 1,
		Timezone: "Asia/Shanghai", DailyCapacityMin: 360, WorkdayStartTick: 36, WorkdayEndTick: 74,
		BreakStartTick: 48, BreakEndTick: 54, Rev: 1, ACLRev: 1,
	}, nil
}

func (s *Service) UpdateWorkspace(ctx context.Context, rc reqctx.RequestContext, name *string, dailyCap *int) (*ports.WorkspaceSummaryDTO, error) {
	nowMs := time.Now().UnixMilli()
	err := s.db.RunInTx(ctx, func(txCtx context.Context) error {
		ex := s.db.WriteExec(txCtx)
		if name != nil && strings.TrimSpace(*name) != "" {
			if _, err := ex.ExecContext(txCtx, `UPDATE tkg_workspaces SET name = ?, updated_at_ms = ? WHERE tenant_id = ? AND id = ?`,
				strings.TrimSpace(*name), nowMs, rc.TenantID, rc.WorkspaceID); err != nil {
				return err
			}
		}
		if dailyCap != nil && *dailyCap >= 60 && *dailyCap <= 960 {
			if _, err := ex.ExecContext(txCtx, `UPDATE tkg_workspaces SET daily_capacity_min = ?, updated_at_ms = ? WHERE tenant_id = ? AND id = ?`,
				*dailyCap, nowMs, rc.TenantID, rc.WorkspaceID); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	meta, err := s.GetWorkspaceMeta(ctx, rc.TenantID, rc.WorkspaceID)
	if err != nil {
		return nil, err
	}
	meta.Role = rc.Role
	return meta, nil
}

// API Key management (tkg_key_..., single-workspace required for mcp:invoke, AllowPrivateVault=false by default).
type APIKeyDTO struct {
	ID                string   `json:"id"`
	WorkspaceID       *string  `json:"workspaceId"`
	Name              string   `json:"name"`
	KeyPrefix         string   `json:"keyPrefix"`
	Scopes            []string `json:"scopes"`
	AllowPrivateVault bool     `json:"allowPrivateVault"`
	LastUsedAtMs      *int64   `json:"lastUsedAtMs"`
	CreatedAtMs       int64    `json:"createdAtMs"`
	PlainTextKey      string   `json:"plainTextKey,omitempty"`
}

func (s *Service) ListAPIKeys(ctx context.Context, rc reqctx.RequestContext, workspaceID string) ([]APIKeyDTO, error) {
	rows, err := s.db.ReadExec(ctx).QueryContext(ctx,
		`SELECT id, workspace_id, name, key_prefix, scopes_json, allow_private_vault, last_used_at_ms, created_at_ms
		 FROM tkg_api_keys WHERE tenant_id = ? AND creator_user_id = ? AND revoked_at_ms IS NULL AND (? = '' OR workspace_id = ?)
		 ORDER BY created_at_ms DESC`,
		rc.TenantID, rc.ActorID, workspaceID, workspaceID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []APIKeyDTO{}
	for rows.Next() {
		var k APIKeyDTO
		var ws sql.NullString
		var scJSON string
		var ap int
		var lu sql.NullInt64
		if err := rows.Scan(&k.ID, &ws, &k.Name, &k.KeyPrefix, &scJSON, &ap, &lu, &k.CreatedAtMs); err != nil {
			return nil, err
		}
		if ws.Valid && ws.String != "" {
			v := ws.String
			k.WorkspaceID = &v
		}
		_ = json.Unmarshal([]byte(scJSON), &k.Scopes)
		k.AllowPrivateVault = ap == 1
		if lu.Valid {
			v := lu.Int64
			k.LastUsedAtMs = &v
		}
		out = append(out, k)
	}
	return out, nil
}

func (s *Service) CreateAPIKey(ctx context.Context, rc reqctx.RequestContext, workspaceID, name string, scopes []string, allowPrivate bool) (*APIKeyDTO, error) {
	if rc.PrincipalType != reqctx.PrincipalUserSession {
		return nil, errs.New(403, "TKG_AUTH_FORBIDDEN", "HUMAN_SESSION_REQUIRED", "仅浏览器会话可签发 API 密钥", false)
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, errs.New(422, "TKG_AUTH_INVALID_INPUT", "EMPTY_KEY_NAME", "密钥名称不能为空", false)
	}
	if len(scopes) == 0 {
		scopes = []string{"task:read", "task:write", "sched:write"}
	}
	allowedScopes := map[string]bool{
		"task:read": true, "task:write": true, "sched:read": true, "sched:write": true,
		"ai:invoke": true, "mcp:invoke": true, "bridge:read": true, "bridge:write": true,
	}
	hasMCP := false
	cleanScopes := make([]string, 0, len(scopes))
	for _, sc := range scopes {
		sc = strings.TrimSpace(sc)
		if !allowedScopes[sc] {
			return nil, errs.New(422, "TKG_AUTH_INVALID_INPUT", "INVALID_API_KEY_SCOPE", "包含不受支持或越权的密钥权限范围："+sc, false)
		}
		if sc == "mcp:invoke" {
			hasMCP = true
		}
		cleanScopes = append(cleanScopes, sc)
	}
	scopes = cleanScopes
	// Security redline (D01 §5.1): mcp:invoke MUST bind a single non-empty workspaceId!
	if hasMCP && strings.TrimSpace(workspaceID) == "" {
		return nil, errs.New(422, "TKG_AUTH_INVALID_INPUT", "MCP_REQUIRES_WORKSPACE_BINDING", "包含 MCP 权限的密钥必须显式绑定单个工作空间", false)
	}
	if strings.TrimSpace(workspaceID) != "" {
		if _, err := s.AuthorizeWorkspace(ctx, rc, strings.TrimSpace(workspaceID), "task:read"); err != nil {
			return nil, err
		}
	}
	raw, prefix, err := crypto.GeneratePrefixedCredential("tkg_key_", 32)
	if err != nil {
		return nil, err
	}
	keyID := id.MustNew(id.PrefixAPIKey)
	nowMs := time.Now().UnixMilli()
	scJSON, _ := json.Marshal(scopes)
	apInt := 0
	if allowPrivate {
		apInt = 1
	}
	var wsArg any
	var wsPtr *string
	if workspaceID != "" {
		wsArg = workspaceID
		wsPtr = &workspaceID
	}
	err = s.db.RunInTx(ctx, func(txCtx context.Context) error {
		if _, err := s.db.WriteExec(txCtx).ExecContext(txCtx,
			`INSERT INTO tkg_api_keys (id, tenant_id, workspace_id, creator_user_id, name, key_prefix, secret_hash, scopes_json, allow_private_vault, created_at_ms, updated_at_ms)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			keyID, rc.TenantID, wsArg, rc.ActorID, name, prefix, crypto.SHA256HexString(raw), string(scJSON), apInt, nowMs, nowMs,
		); err != nil {
			return err
		}
		if s.audit != nil {
			return s.audit.AppendInTx(txCtx, ports.AuditAppendCmd{
				TenantID: rc.TenantID, WorkspaceID: workspaceID, Action: "auth.api_key.create",
				ActorUserID: rc.ActorID, TargetType: "api_key", TargetID: keyID, ClientIP: rc.ClientIP,
				Detail: map[string]any{"name": name, "prefix": prefix, "allowPrivateVault": allowPrivate}, NowMs: nowMs,
			})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &APIKeyDTO{
		ID: keyID, WorkspaceID: wsPtr, Name: name, KeyPrefix: prefix, Scopes: scopes,
		AllowPrivateVault: allowPrivate, CreatedAtMs: nowMs, PlainTextKey: raw,
	}, nil
}

func (s *Service) RevokeAPIKey(ctx context.Context, rc reqctx.RequestContext, keyID string) error {
	nowMs := time.Now().UnixMilli()
	var wsID sql.NullString
	err := s.db.RunInTx(ctx, func(txCtx context.Context) error {
		ex := s.db.WriteExec(txCtx)
		_ = ex.QueryRowContext(txCtx, `SELECT workspace_id FROM tkg_api_keys WHERE tenant_id = ? AND creator_user_id = ? AND id = ?`, rc.TenantID, rc.ActorID, keyID).Scan(&wsID)
		res, err := ex.ExecContext(txCtx, `UPDATE tkg_api_keys SET revoked_at_ms = ?, updated_at_ms = ? WHERE tenant_id = ? AND creator_user_id = ? AND id = ? AND revoked_at_ms IS NULL`,
			nowMs, nowMs, rc.TenantID, rc.ActorID, keyID)
		if err != nil {
			return err
		}
		aff, _ := res.RowsAffected()
		if aff == 0 {
			return errs.New(404, "TKG_AUTH_KEY_NOT_FOUND", "API_KEY_NOT_FOUND", "密钥不存在或已吊销", false)
		}
		if wsID.Valid && wsID.String != "" {
			_, _ = ex.ExecContext(txCtx, `UPDATE tkg_workspaces SET acl_rev = acl_rev + 1, updated_at_ms = ? WHERE tenant_id = ? AND id = ?`,
				nowMs, rc.TenantID, wsID.String)
		}
		return nil
	})
	if err != nil {
		return err
	}
	if s.room != nil {
		s.room.RevokePrincipal(rc.TenantID, wsID.String, rc.ActorID, keyID, 4403, "api_key_revoked")
	}
	return nil
}

// PurgePrivateVault physically destroys ONLY the caller's own visibility='private' assets in this workspace (L3 confirm).
func (s *Service) PurgePrivateVault(ctx context.Context, rc reqctx.RequestContext, confirmToken string) error {
	if confirmToken == "" {
		return errs.New(428, "TKG_AUTH_CONFIRM_REQUIRED", "L3_CONFIRM_REQUIRED", "清空私密保险箱需要高危确认令牌", false)
	}
	paramsHash := crypto.ComputeConfirmParamsHash("auth.purge_private_vault", rc.WorkspaceID, rc.WorkspaceID, map[string]string{"workspaceId": rc.WorkspaceID})
	nowMs := time.Now().UnixMilli()
	return s.db.RunInTx(ctx, func(txCtx context.Context) error {
		if _, err := s.VerifyAndConsumeL3(txCtx, rc, confirmToken, "auth.purge_private_vault", rc.WorkspaceID, paramsHash); err != nil {
			return err
		}
		ex := s.db.WriteExec(txCtx)
		// Delete private focus logs, timeblocks, checklists, tasks, non-anchor private lists (NEVER touches team!)
		if _, err := ex.ExecContext(txCtx, `DELETE FROM tkg_focus_logs WHERE tenant_id = ? AND workspace_id = ? AND owner_user_id = ? AND visibility = 'private'`, rc.TenantID, rc.WorkspaceID, rc.ActorID); err != nil {
			return err
		}
		if _, err := ex.ExecContext(txCtx, `DELETE FROM tkg_timeblocks WHERE tenant_id = ? AND workspace_id = ? AND owner_user_id = ? AND visibility = 'private'`, rc.TenantID, rc.WorkspaceID, rc.ActorID); err != nil {
			return err
		}
		if _, err := ex.ExecContext(txCtx, `DELETE FROM tkg_checklists WHERE tenant_id = ? AND workspace_id = ? AND visibility = 'private' AND task_id IN (SELECT id FROM tkg_tasks WHERE tenant_id = ? AND workspace_id = ? AND owner_user_id = ? AND visibility = 'private')`, rc.TenantID, rc.WorkspaceID, rc.TenantID, rc.WorkspaceID, rc.ActorID); err != nil {
			return err
		}
		if _, err := ex.ExecContext(txCtx, `DELETE FROM tkg_tasks WHERE tenant_id = ? AND workspace_id = ? AND owner_user_id = ? AND visibility = 'private'`, rc.TenantID, rc.WorkspaceID, rc.ActorID); err != nil {
			return err
		}
		if _, err := ex.ExecContext(txCtx, `DELETE FROM tkg_lists WHERE tenant_id = ? AND workspace_id = ? AND owner_user_id = ? AND visibility = 'private' AND is_system_anchor = 0`, rc.TenantID, rc.WorkspaceID, rc.ActorID); err != nil {
			return err
		}
		if s.audit != nil {
			return s.audit.AppendInTx(txCtx, ports.AuditAppendCmd{
				TenantID: rc.TenantID, WorkspaceID: rc.WorkspaceID, Action: "auth.purge_private_vault",
				ActorUserID: rc.ActorID, TargetType: "workspace", TargetID: rc.WorkspaceID, ClientIP: rc.ClientIP,
				Detail: map[string]any{"scope": "private_only"}, NowMs: nowMs,
			})
		}
		return nil
	})
}
