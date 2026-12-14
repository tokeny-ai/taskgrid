package httpserver

import (
	"context"
	"net/http"
	"strings"

	"taskgrid/internal/platform/errs"
	"taskgrid/internal/platform/oauth21"
	"taskgrid/internal/platform/reqctx"
)

func (s *Server) initOAuth21() *oauth21.Server {
	return oauth21.NewServer(oauth21.Config{
		Prefix:      "tkg",
		AppName:     "事格 TaskGrid",
		AccentColor: "#6366f1",
		SupportedScopes: []oauth21.ScopeInfo{
			{Name: "mcp:invoke", Description: "通过 MCP 协议调用事格任务与时间块工具"},
			{Name: "task:read", Description: "读取工作空间中的任务、清单与专注统计"},
			{Name: "task:write", Description: "创建与更新任务、子步骤与标签"},
			{Name: "sched:write", Description: "排程与调整 15 分钟专注时间块"},
			{Name: "ai:invoke", Description: "调用智能时间块排程与行动提案能力"},
			{Name: "codec:export", Description: "导出每日行动计划与日历视图"},
		},
		DefaultScopes: []string{"mcp:invoke", "task:read", "task:write", "sched:write", "ai:invoke"},
		DB: oauth21.DBAdapter{
			Read: func(ctx context.Context) oauth21.Executor {
				return s.db.ReadExec(ctx)
			},
			Write: func(ctx context.Context) oauth21.Executor {
				return s.db.WriteExec(ctx)
			},
			Tx: func(ctx context.Context, fn func(ctx context.Context, exec oauth21.Executor) error) error {
				return s.db.RunInTx(ctx, func(txCtx context.Context) error {
					return fn(txCtx, s.db.WriteExec(txCtx))
				})
			},
		},
		OriginFunc: func(r *http.Request) string {
			if orig := strings.TrimRight(strings.TrimSpace(s.cfg.PublicOrigin), "/"); orig != "" {
				// Avoid sticking to default localhost when a real test/proxy host is present in standalone tests.
				if !strings.HasPrefix(orig, "http://127.0.0.1:8096") || r == nil || r.Host == "" {
					return orig
				}
			}
			return ""
		},
		UseHostCookies: func(r *http.Request) bool {
			return s.cfg.UseHostCookiePrefix()
		},
		SSOEnabled: func() bool {
			return false
		},
				LocalLoginPath: "/app",
		ResolveUser: func(r *http.Request) (*oauth21.UserSession, error) {
			rc, err := s.authenticate(r)
			if err != nil || rc.PrincipalType != reqctx.PrincipalUserSession {
				return nil, err
			}
			wsList, err := s.auth.ListUserWorkspaces(r.Context(), rc.TenantID, rc.ActorID)
			if err != nil {
				return nil, err
			}
			var displayName, email string
			_ = s.db.ReadExec(r.Context()).QueryRowContext(r.Context(),
				`SELECT COALESCE(display_name,''), COALESCE(email,'') FROM tkg_users WHERE tenant_id = ? AND id = ?`,
				rc.TenantID, rc.ActorID,
			).Scan(&displayName, &email)
			opts := make([]oauth21.WorkspaceOption, 0, len(wsList))
			for _, ws := range wsList {
				opts = append(opts, oauth21.WorkspaceOption{
					ID:   ws.ID,
					Name: ws.Name,
					Kind: ws.Kind,
					Role: ws.Role,
				})
			}
			return &oauth21.UserSession{
				TenantID:    rc.TenantID,
				UserID:      rc.ActorID,
				DisplayName: displayName,
				Email:       email,
				Workspaces:  opts,
			}, nil
		},
		VerifyWorkspace: func(ctx context.Context, user *oauth21.UserSession, workspaceID string) (bool, error) {
			rc := reqctx.RequestContext{
				TenantID:      user.TenantID,
				ActorID:       user.UserID,
				PrincipalType: reqctx.PrincipalUserSession,
			}
			if _, err := s.auth.AuthorizeWorkspace(ctx, rc, workspaceID, "task:read"); err != nil {
				return false, nil
			}
			return true, nil
		},
	})
}

func (s *Server) registerOAuth21Routes() {
	s.mux.HandleFunc("/.well-known/oauth-protected-resource", s.oauth.HandleProtectedResourceMetadata)
	s.mux.HandleFunc("/.well-known/oauth-protected-resource/mcp", s.oauth.HandleProtectedResourceMetadata)
	s.mux.HandleFunc("/.well-known/oauth-authorization-server", s.oauth.HandleAuthorizationServerMetadata)
	s.mux.HandleFunc("/.well-known/openid-configuration", s.oauth.HandleAuthorizationServerMetadata)
	s.mux.HandleFunc("/oauth/register", s.oauth.HandleRegister)
	s.mux.HandleFunc("/oauth/authorize", s.oauth.HandleAuthorize)
	s.mux.HandleFunc("/oauth/token", s.oauth.HandleToken)
	s.mux.HandleFunc("/oauth/revoke", s.oauth.HandleRevoke)
}

func (s *Server) handleMCP(w http.ResponseWriter, r *http.Request) {
	oauth21.SetMCPCORSHeaders(w, r)
	if r.Method == http.MethodOptions {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	// Reject URL query credentials & Cookie authentication strictly on /mcp
	if r.URL.Query().Get("api_key") != "" || r.URL.Query().Get("token") != "" || r.URL.Query().Get("key") != "" {
		s.oauth.WriteMCPChallengeHeader(w, r)
		errs.WriteError(w, r, errs.New(401, "TKG_AUTH_UNAUTHORIZED", "QUERY_TOKEN_FORBIDDEN", "禁止在 URL 参数中传递凭证", false))
		return
	}
	authz := strings.TrimSpace(r.Header.Get("Authorization"))
	if authz == "" {
		s.oauth.WriteMCPChallengeHeader(w, r)
		if r.Header.Get("Cookie") != "" {
			errs.WriteError(w, r, errs.New(401, "TKG_AUTH_UNAUTHORIZED", "COOKIE_AUTH_FORBIDDEN", "MCP 端点禁止 Cookie 认证，请使用 OAuth 2.1 Bearer 令牌或 API 密钥", false))
			return
		}
		errs.WriteError(w, r, errs.New(401, "TKG_AUTH_UNAUTHORIZED", "BEARER_REQUIRED", "请使用 OAuth 2.1 授权或 Bearer API 密钥访问 /mcp", false))
		return
	}
	rc, err := s.auth.AuthenticateBearerOnly(r.Context(), authz, s.clientIP(r))

	if err != nil {
		s.oauth.WriteMCPChallengeHeader(w, r)
		errs.WriteError(w, r, err)
		return
	}
	if r.Method == http.MethodGet {
		w.Header().Set("Allow", "POST, DELETE, OPTIONS")
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		return
	}
	if r.Method == http.MethodDelete {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST, DELETE, OPTIONS")
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		return
	}
	if rc.WorkspaceID != "" {
		rc, err = s.auth.AuthorizeWorkspace(r.Context(), rc, rc.WorkspaceID, "mcp:invoke")
		if err != nil {
			errs.WriteError(w, r, err)
			return
		}
	}
	s.ai.HandleMCP(w, r, rc)
}
