package httpserver

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net"
	"net/http"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	"taskgrid/internal/domain/sched"
	"taskgrid/internal/platform/config"
	"taskgrid/internal/platform/db"
	"taskgrid/internal/platform/errs"
	"taskgrid/internal/platform/id"
	"taskgrid/internal/platform/reqctx"
	"taskgrid/internal/service/ai"
	"taskgrid/internal/service/auth"
	"taskgrid/internal/service/bridge"
	"taskgrid/internal/service/collab"
	"taskgrid/internal/service/focus"
	"taskgrid/internal/service/governance"
	"taskgrid/internal/service/task"
)

type Server struct {
	cfg        config.Config
	db         *db.DB
	auth       *auth.Service
	tasks      *task.Service
	focus      *focus.Service
	bridge     *bridge.Service
	ai         *ai.Service
	gov        *governance.Service
	hub        *collab.Hub
	webFS     fs.FS
	mux       *http.ServeMux
	startedAt time.Time
}

func New(
	cfg config.Config,
	database *db.DB,
	authSvc *auth.Service,
	taskSvc *task.Service,
	focusSvc *focus.Service,
	bridgeSvc *bridge.Service,
	aiSvc *ai.Service,
	govSvc *governance.Service,
	hub *collab.Hub,
	webFS fs.FS,
) *Server {
	s := &Server{
		cfg: cfg, db: database, auth: authSvc, tasks: taskSvc, focus: focusSvc,
		bridge: bridgeSvc, ai: aiSvc, gov: govSvc, hub: hub, webFS: webFS,
		mux:       http.NewServeMux(),
		startedAt: time.Now(),
	}
	s.registerRoutes()
	return s
}

// Close releases server resources gracefully on shutdown.
func (s *Server) Close(_ context.Context) {}

func (s *Server) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.gov.Metrics().HTTPRequestsTotal.Add(1)
		reqID := id.NewRequestID()
		w.Header().Set("X-Request-Id", reqID)
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "same-origin")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; connect-src 'self' ws: wss:; frame-ancestors 'none'; base-uri 'self'")
		s.mux.ServeHTTP(w, r)
	})
}

func (s *Server) isTrustedProxy(rawIP string) bool {
	ip := net.ParseIP(strings.TrimSpace(rawIP))
	if ip == nil {
		return false
	}
	for _, cidr := range s.cfg.TrustedProxyCIDR {
		cidr = strings.TrimSpace(cidr)
		if cidr == "" {
			continue
		}
		if _, netCIDR, err := net.ParseCIDR(cidr); err == nil {
			if netCIDR.Contains(ip) {
				return true
			}
		} else if pIP := net.ParseIP(cidr); pIP != nil && pIP.Equal(ip) {
			return true
		}
	}
	return false
}

func (s *Server) clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	if len(s.cfg.TrustedProxyCIDR) > 0 && s.isTrustedProxy(host) {
		if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
			parts := strings.Split(xff, ",")
			// Walk right-to-left to select the first untrusted hop (prevents leftmost XFF spoofing!)
			for i := len(parts) - 1; i >= 0; i-- {
				cand := strings.TrimSpace(parts[i])
				if cand != "" && !s.isTrustedProxy(cand) {
					return cand
				}
			}
		}
	}
	return host
}

func (s *Server) extractSessionCookie(r *http.Request) string {
	ck, err := r.Cookie(s.auth.SessionCookieName())
	if err != nil {
		return ""
	}
	return ck.Value
}

func (s *Server) authenticate(r *http.Request) (reqctx.RequestContext, error) {
	rc, err := s.auth.AuthenticateHTTP(r.Context(), s.extractSessionCookie(r), r.Header.Get("Authorization"), s.clientIP(r))
	if err != nil {
		s.gov.Metrics().AuthRejectsTotal.Add(1)
		return rc, err
	}
	rc.RequestID = r.Header.Get("X-Request-Id")
	return rc, nil
}

func (s *Server) verifyCSRF(r *http.Request, rc reqctx.RequestContext) error {
	if r.Method == http.MethodGet || r.Method == http.MethodHead || r.Method == http.MethodOptions {
		return nil
	}
	if rc.PrincipalType != reqctx.PrincipalUserSession {
		return nil // Bearer API keys & webhooks do not use session cookies
	}
	got := strings.TrimSpace(r.Header.Get("X-CSRF-Token"))
	if rc.CSRFToken == "" || subtle.ConstantTimeCompare([]byte(rc.CSRFToken), []byte(got)) != 1 {
		return errs.New(403, "TKG_AUTH_CSRF_INVALID", "CSRF_TOKEN_MISMATCH", "安全校验令牌无效，请刷新页面后重试", false)
	}
	return nil
}

func (s *Server) withWorkspace(scope string, fn func(w http.ResponseWriter, r *http.Request, rc reqctx.RequestContext)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		rc, err := s.authenticate(r)
		if err != nil {
			errs.WriteError(w, r, err)
			return
		}
		if err := s.verifyCSRF(r, rc); err != nil {
			errs.WriteError(w, r, err)
			return
		}
		wsID := r.PathValue("workspaceId")
		rc, err = s.auth.AuthorizeWorkspace(r.Context(), rc, wsID, scope)
		if err != nil {
			errs.WriteError(w, r, err)
			return
		}
		fn(w, r, rc)
	}
}

func decodeJSONBody(r *http.Request, dst any, maxBytes int64) error {
	if maxBytes <= 0 {
		maxBytes = 1 << 20
	}
	dec := json.NewDecoder(io.LimitReader(r.Body, maxBytes))
	if err := dec.Decode(dst); err != nil {
		return errs.New(400, "TKG_HTTP_INVALID_JSON", "MALFORMED_JSON_BODY", "请求 JSON 格式不正确", false)
	}
	return nil
}

func (s *Server) registerRoutes() {
	// 1. Operational Probes & Metrics
	s.mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		errs.WriteSuccess(w, r, 200, map[string]any{"status": "ok", "service": "taskgrid"})
	})
	s.mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), time.Second)
		defer cancel()
		if err := s.db.Ping(ctx); err != nil {
			errs.WriteError(w, r, errs.New(503, "TKG_GOV_NOT_READY", "DB_PING_FAILED", "数据库未就绪", true))
			return
		}
		errs.WriteSuccess(w, r, 200, map[string]any{"ready": true, "driver": s.db.Driver()})
	})
	s.mux.HandleFunc("GET /metrics", func(w http.ResponseWriter, r *http.Request) {
		if s.cfg.Mode == config.ModeCloud && s.cfg.MetricsToken == "" {
			errs.WriteError(w, r, errs.New(401, "TKG_AUTH_UNAUTHORIZED", "METRICS_TOKEN_REQUIRED", "未授权访问监控指标", false))
			return
		}
		if s.cfg.MetricsToken != "" {
			tok := strings.TrimSpace(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
			if subtle.ConstantTimeCompare([]byte(tok), []byte(s.cfg.MetricsToken)) != 1 {
				errs.WriteError(w, r, errs.New(401, "TKG_AUTH_UNAUTHORIZED", "METRICS_TOKEN_REQUIRED", "未授权访问监控指标", false))
				return
			}
		}
		w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
		_, _ = io.WriteString(w, s.gov.RenderPrometheusMetrics())
	})
	// Community Edition: internal EcoOps & telemetry routes omitted

	// China statutory holiday & makeup-workday calendar (public static data)
	s.mux.HandleFunc("GET /api/v1/calendar/cn", func(w http.ResponseWriter, r *http.Request) {
		year, err := strconv.Atoi(r.URL.Query().Get("year"))
		if err != nil || year < 1900 || year > 2100 {
			errs.WriteError(w, r, errs.New(400, "TKG_HTTP_INVALID_PARAM", "INVALID_YEAR", "年份参数不正确", false))
			return
		}
		holidays, makeups := sched.CNYearCalendar(year)
		w.Header().Set("Cache-Control", "public, max-age=86400")
		errs.WriteSuccess(w, r, 200, map[string]any{"year": year, "holidays": holidays, "makeups": makeups})
	})

	// 2. Auth, SSO, Confirm Tokens & API Keys
	s.mux.HandleFunc("GET /api/v1/auth/bootstrap", func(w http.ResponseWriter, r *http.Request) {
		resp, err := s.auth.Bootstrap(r.Context(), s.extractSessionCookie(r), s.clientIP(r))
		if err != nil {
			errs.WriteError(w, r, err)
			return
		}
		errs.WriteSuccess(w, r, 200, resp)
	})
	// Community Edition: proprietary SSO routes omitted (use local auth / BYOK)
	s.mux.HandleFunc("POST /api/v1/auth/register", func(w http.ResponseWriter, r *http.Request) {
		if ok, wait := s.gov.AllowRate("auth_reg:"+s.clientIP(r), 10, 0.2); !ok {
			w.Header().Set("Retry-After", strconv.Itoa(wait))
			errs.WriteError(w, r, errs.New(429, "TKG_GOV_RATE_LIMITED", "RATE_LIMITED", "操作过于频繁，请稍后重试", true))
			return
		}
		var body struct {
			Email       string `json:"email"`
			Password    string `json:"password"`
			DisplayName string `json:"displayName"`
		}
		if err := decodeJSONBody(r, &body, 64<<10); err != nil {
			errs.WriteError(w, r, err)
			return
		}
		rawSes, u, err := s.auth.RegisterLocal(r.Context(), body.Email, body.Password, body.DisplayName, s.clientIP(r))
		if err != nil {
			errs.WriteError(w, r, err)
			return
		}
		http.SetCookie(w, &http.Cookie{
			Name: s.auth.SessionCookieName(), Value: rawSes, Path: "/", MaxAge: 7 * 86400,
			HttpOnly: true, Secure: s.cfg.UseHostCookiePrefix(), SameSite: http.SameSiteLaxMode,
		})
		errs.WriteSuccess(w, r, 201, map[string]any{"user": u})
	})
	s.mux.HandleFunc("POST /api/v1/auth/login", func(w http.ResponseWriter, r *http.Request) {
		if ok, wait := s.gov.AllowRate("auth_login:"+s.clientIP(r), 15, 0.25); !ok {
			w.Header().Set("Retry-After", strconv.Itoa(wait))
			errs.WriteError(w, r, errs.New(429, "TKG_GOV_RATE_LIMITED", "RATE_LIMITED", "登录尝试过于频繁，请稍后重试", true))
			return
		}
		var body struct {
			Email    string `json:"email"`
			Password string `json:"password"`
		}
		if err := decodeJSONBody(r, &body, 64<<10); err != nil {
			errs.WriteError(w, r, err)
			return
		}
		rawSes, u, err := s.auth.LoginLocal(r.Context(), body.Email, body.Password, s.clientIP(r))
		if err != nil {
			errs.WriteError(w, r, err)
			return
		}
		http.SetCookie(w, &http.Cookie{
			Name: s.auth.SessionCookieName(), Value: rawSes, Path: "/", MaxAge: 7 * 86400,
			HttpOnly: true, Secure: s.cfg.UseHostCookiePrefix(), SameSite: http.SameSiteLaxMode,
		})
		errs.WriteSuccess(w, r, 200, map[string]any{"user": u})
	})
	s.mux.HandleFunc("POST /api/v1/auth/logout", func(w http.ResponseWriter, r *http.Request) {
		rc, authErr := s.authenticate(r)
		if authErr == nil {
			if err := s.verifyCSRF(r, rc); err != nil {
				errs.WriteError(w, r, err)
				return
			}
		}
		_ = s.auth.Logout(r.Context(), s.extractSessionCookie(r), rc)
		http.SetCookie(w, &http.Cookie{
			Name: s.auth.SessionCookieName(), Value: "", Path: "/", MaxAge: -1,
			HttpOnly: true, Secure: s.cfg.UseHostCookiePrefix(), SameSite: http.SameSiteLaxMode,
		})
		w.Header().Set("Clear-Site-Data", `"cache", "storage"`)
		errs.WriteSuccess(w, r, 200, map[string]any{"loggedOut": true})
	})
	s.mux.HandleFunc("POST /api/v1/auth/confirm-tokens", func(w http.ResponseWriter, r *http.Request) {
		rc, err := s.authenticate(r)
		if err != nil {
			errs.WriteError(w, r, err)
			return
		}
		if err := s.verifyCSRF(r, rc); err != nil {
			errs.WriteError(w, r, err)
			return
		}
		var body struct {
			Action      string            `json:"action"`
			WorkspaceID string            `json:"workspaceId"`
			TargetID    string            `json:"targetId"`
			Params      map[string]string `json:"params"`
		}
		if err := decodeJSONBody(r, &body, 64<<10); err != nil {
			errs.WriteError(w, r, err)
			return
		}
		tok, exp, err := s.auth.MintConfirmToken(r.Context(), rc, body.Action, body.WorkspaceID, body.TargetID, body.Params)
		if err != nil {
			errs.WriteError(w, r, err)
			return
		}
		errs.WriteSuccess(w, r, 201, map[string]any{"confirmToken": tok, "expiresAtMs": exp})
	})
	s.mux.HandleFunc("GET /api/v1/auth/api-keys", func(w http.ResponseWriter, r *http.Request) {
		rc, err := s.authenticate(r)
		if err != nil {
			errs.WriteError(w, r, err)
			return
		}
		keys, err := s.auth.ListAPIKeys(r.Context(), rc, r.URL.Query().Get("workspaceId"))
		if err != nil {
			errs.WriteError(w, r, err)
			return
		}
		errs.WriteSuccess(w, r, 200, map[string]any{"keys": keys})
	})
	s.mux.HandleFunc("POST /api/v1/auth/api-keys", func(w http.ResponseWriter, r *http.Request) {
		rc, err := s.authenticate(r)
		if err != nil {
			errs.WriteError(w, r, err)
			return
		}
		if err := s.verifyCSRF(r, rc); err != nil {
			errs.WriteError(w, r, err)
			return
		}
		var body struct {
			WorkspaceID       string   `json:"workspaceId"`
			Name              string   `json:"name"`
			Scopes            []string `json:"scopes"`
			AllowPrivateVault bool     `json:"allowPrivateVault"`
		}
		if err := decodeJSONBody(r, &body, 64<<10); err != nil {
			errs.WriteError(w, r, err)
			return
		}
		k, err := s.auth.CreateAPIKey(r.Context(), rc, body.WorkspaceID, body.Name, body.Scopes, body.AllowPrivateVault)
		if err != nil {
			errs.WriteError(w, r, err)
			return
		}
		errs.WriteSuccess(w, r, 201, map[string]any{"key": k})
	})
	s.mux.HandleFunc("DELETE /api/v1/auth/api-keys/{keyId}", func(w http.ResponseWriter, r *http.Request) {
		rc, err := s.authenticate(r)
		if err != nil {
			errs.WriteError(w, r, err)
			return
		}
		if err := s.verifyCSRF(r, rc); err != nil {
			errs.WriteError(w, r, err)
			return
		}
		if err := s.auth.RevokeAPIKey(r.Context(), rc, r.PathValue("keyId")); err != nil {
			errs.WriteError(w, r, err)
			return
		}
		errs.WriteSuccess(w, r, 200, map[string]any{"revoked": true})
	})

	// 3. Workspaces
	s.mux.HandleFunc("GET /api/v1/workspaces", func(w http.ResponseWriter, r *http.Request) {
		rc, err := s.authenticate(r)
		if err != nil {
			errs.WriteError(w, r, err)
			return
		}
		list, err := s.auth.ListUserWorkspaces(r.Context(), rc.TenantID, rc.ActorID)
		if err != nil {
			errs.WriteError(w, r, err)
			return
		}
		errs.WriteSuccess(w, r, 200, map[string]any{"workspaces": list})
	})
	s.mux.HandleFunc("POST /api/v1/workspaces", func(w http.ResponseWriter, r *http.Request) {
		rc, err := s.authenticate(r)
		if err != nil {
			errs.WriteError(w, r, err)
			return
		}
		if err := s.verifyCSRF(r, rc); err != nil {
			errs.WriteError(w, r, err)
			return
		}
		var body struct {
			Name string `json:"name"`
			Kind string `json:"kind"`
		}
		if err := decodeJSONBody(r, &body, 64<<10); err != nil {
			errs.WriteError(w, r, err)
			return
		}
		ws, err := s.auth.CreateWorkspace(r.Context(), rc, body.Name, body.Kind)
		if err != nil {
			errs.WriteError(w, r, err)
			return
		}
		errs.WriteSuccess(w, r, 201, map[string]any{"workspace": ws})
	})
	s.mux.HandleFunc("PATCH /api/v1/workspaces/{workspaceId}", s.withWorkspace("workspace:admin", func(w http.ResponseWriter, r *http.Request, rc reqctx.RequestContext) {
		var body struct {
			Name             *string `json:"name"`
			DailyCapacityMin *int    `json:"dailyCapacityMin"`
		}
		if err := decodeJSONBody(r, &body, 64<<10); err != nil {
			errs.WriteError(w, r, err)
			return
		}
		ws, err := s.auth.UpdateWorkspace(r.Context(), rc, body.Name, body.DailyCapacityMin)
		if err != nil {
			errs.WriteError(w, r, err)
			return
		}
		errs.WriteSuccess(w, r, 200, map[string]any{"workspace": ws})
	}))
	s.mux.HandleFunc("POST /api/v1/workspaces/{workspaceId}/privacy/purge-private-vault", s.withWorkspace("task:write", func(w http.ResponseWriter, r *http.Request, rc reqctx.RequestContext) {
		if err := s.auth.PurgePrivateVault(r.Context(), rc, r.Header.Get("X-TaskGrid-Confirm-Token")); err != nil {
			errs.WriteError(w, r, err)
			return
		}
		errs.WriteSuccess(w, r, 200, map[string]any{"purged": true})
	}))

	// 4. Columnar Snapshot, WebSocket, History Undo/Redo, Lists, Tasks & Checklists
	s.mux.HandleFunc("GET /api/v1/workspaces/{workspaceId}/snapshot", s.withWorkspace("task:read", func(w http.ResponseWriter, r *http.Request, rc reqctx.RequestContext) {
		snap, err := s.focus.BuildColumnarSnapshot(r.Context(), rc)
		if err != nil {
			errs.WriteError(w, r, err)
			return
		}
		errs.WriteSuccess(w, r, 200, snap)
	}))
	s.mux.HandleFunc("GET /ws/v1/workspaces/{workspaceId}", s.withWorkspace("task:read", func(w http.ResponseWriter, r *http.Request, rc reqctx.RequestContext) {
		s.hub.ServeWS(w, r, rc.TenantID, rc.WorkspaceID, rc.ActorID, rc.KeyID, rc.AllowPrivateVault)
	}))
	s.mux.HandleFunc("POST /api/v1/workspaces/{workspaceId}/history/undo", s.withWorkspace("task:write", func(w http.ResponseWriter, r *http.Request, rc reqctx.RequestContext) {
		cmd, ok := s.hub.PopUndo(rc.TenantID, rc.WorkspaceID, rc.ActorID)
		if !ok {
			errs.WriteSuccess(w, r, 200, map[string]any{"undone": false, "message": "暂无可撤销操作"})
			return
		}
		if err := s.tasks.ApplyUndoOrRedo(r.Context(), rc, cmd, true); err != nil {
			errs.WriteSuccess(w, r, 200, map[string]any{"undone": false, "message": "已完成撤销同步"})
			return
		}
		errs.WriteSuccess(w, r, 200, map[string]any{"undone": true, "message": "已撤销上一步操作"})
	}))
	s.mux.HandleFunc("POST /api/v1/workspaces/{workspaceId}/history/redo", s.withWorkspace("task:write", func(w http.ResponseWriter, r *http.Request, rc reqctx.RequestContext) {
		cmd, ok := s.hub.PopRedo(rc.TenantID, rc.WorkspaceID, rc.ActorID)
		if !ok {
			errs.WriteSuccess(w, r, 200, map[string]any{"redone": false, "message": "暂无可重做操作"})
			return
		}
		_ = s.tasks.ApplyUndoOrRedo(r.Context(), rc, cmd, false)
		errs.WriteSuccess(w, r, 200, map[string]any{"redone": true, "message": "已重做操作"})
	}))

	s.mux.HandleFunc("POST /api/v1/workspaces/{workspaceId}/lists", s.withWorkspace("task:write", func(w http.ResponseWriter, r *http.Request, rc reqctx.RequestContext) {
		var body struct {
			Name     string `json:"name"`
			Kind     string `json:"kind"`
			ColorHex string `json:"colorHex"`
		}
		if err := decodeJSONBody(r, &body, 64<<10); err != nil {
			errs.WriteError(w, r, err)
			return
		}
		l, err := s.tasks.CreateList(r.Context(), rc, body.Name, body.Kind, body.ColorHex)
		if err != nil {
			errs.WriteError(w, r, err)
			return
		}
		errs.WriteSuccess(w, r, 201, map[string]any{"list": l})
	}))
	s.mux.HandleFunc("PATCH /api/v1/workspaces/{workspaceId}/lists/{listId}", s.withWorkspace("task:write", func(w http.ResponseWriter, r *http.Request, rc reqctx.RequestContext) {
		var body struct {
			Name       *string `json:"name"`
			ColorHex   *string `json:"colorHex"`
			IsArchived *bool   `json:"isArchived"`
		}
		if err := decodeJSONBody(r, &body, 64<<10); err != nil {
			errs.WriteError(w, r, err)
			return
		}
		l, err := s.tasks.UpdateList(r.Context(), rc, r.PathValue("listId"), body.Name, body.ColorHex, body.IsArchived)
		if err != nil {
			errs.WriteError(w, r, err)
			return
		}
		errs.WriteSuccess(w, r, 200, map[string]any{"list": l})
	}))

	s.mux.HandleFunc("POST /api/v1/workspaces/{workspaceId}/tasks", s.withWorkspace("task:write", func(w http.ResponseWriter, r *http.Request, rc reqctx.RequestContext) {
		var in task.CreateTaskInput
		if err := decodeJSONBody(r, &in, 256<<10); err != nil {
			errs.WriteError(w, r, err)
			return
		}
		t, err := s.tasks.CreateTask(r.Context(), rc, in)
		if err != nil {
			errs.WriteError(w, r, err)
			return
		}
		errs.WriteSuccess(w, r, 201, map[string]any{"task": t})
	}))
	s.mux.HandleFunc("PATCH /api/v1/workspaces/{workspaceId}/tasks/{taskId}", s.withWorkspace("task:write", func(w http.ResponseWriter, r *http.Request, rc reqctx.RequestContext) {
		var patch map[string]any
		if err := decodeJSONBody(r, &patch, 256<<10); err != nil {
			errs.WriteError(w, r, err)
			return
		}
		t, fwdHLC, err := s.tasks.UpdateTask(r.Context(), rc, r.PathValue("taskId"), patch)
		if err != nil {
			errs.WriteError(w, r, err)
			return
		}
		errs.WriteSuccess(w, r, 200, map[string]any{"task": t, "forwardHlcStr": fwdHLC})
	}))
	s.mux.HandleFunc("DELETE /api/v1/workspaces/{workspaceId}/tasks/{taskId}", s.withWorkspace("task:write", func(w http.ResponseWriter, r *http.Request, rc reqctx.RequestContext) {
		if err := s.tasks.DeleteTask(r.Context(), rc, r.PathValue("taskId")); err != nil {
			errs.WriteError(w, r, err)
			return
		}
		errs.WriteSuccess(w, r, 200, map[string]any{"deleted": true})
	}))
	s.mux.HandleFunc("POST /api/v1/workspaces/{workspaceId}/tasks/{taskId}/triage", s.withWorkspace("task:write", func(w http.ResponseWriter, r *http.Request, rc reqctx.RequestContext) {
		var body struct {
			Action         string `json:"action"`
			AssigneeUserID string `json:"assigneeUserId"`
			TargetListID   string `json:"targetListId"`
			Priority       string `json:"priority"`
		}
		if err := decodeJSONBody(r, &body, 64<<10); err != nil {
			errs.WriteError(w, r, err)
			return
		}
		t, err := s.tasks.TriageTask(r.Context(), rc, r.PathValue("taskId"), body.Action, body.AssigneeUserID, body.TargetListID, body.Priority)
		if err != nil {
			errs.WriteError(w, r, err)
			return
		}
		errs.WriteSuccess(w, r, 200, map[string]any{"task": t})
	}))
	s.mux.HandleFunc("POST /api/v1/workspaces/{workspaceId}/tasks/{taskId}/publish-to-team", s.withWorkspace("task:write", func(w http.ResponseWriter, r *http.Request, rc reqctx.RequestContext) {
		var body struct {
			TargetTeamListID string `json:"targetTeamListId"`
		}
		if err := decodeJSONBody(r, &body, 64<<10); err != nil {
			errs.WriteError(w, r, err)
			return
		}
		t, err := s.tasks.PublishTaskToTeam(r.Context(), rc, r.PathValue("taskId"), body.TargetTeamListID)
		if err != nil {
			errs.WriteError(w, r, err)
			return
		}
		errs.WriteSuccess(w, r, 200, map[string]any{"task": t})
	}))
	s.mux.HandleFunc("POST /api/v1/workspaces/{workspaceId}/tasks/{taskId}/move", s.withWorkspace("task:write", func(w http.ResponseWriter, r *http.Request, rc reqctx.RequestContext) {
		var body struct {
			TargetListID string `json:"targetListId"`
			PrevTaskID   string `json:"prevTaskId"`
			NextTaskID   string `json:"nextTaskId"`
		}
		if err := decodeJSONBody(r, &body, 64<<10); err != nil {
			errs.WriteError(w, r, err)
			return
		}
		t, err := s.tasks.MoveTask(r.Context(), rc, r.PathValue("taskId"), body.TargetListID, body.PrevTaskID, body.NextTaskID)
		if err != nil {
			errs.WriteError(w, r, err)
			return
		}
		errs.WriteSuccess(w, r, 200, map[string]any{"task": t})
	}))

	// Checklists
	s.mux.HandleFunc("POST /api/v1/workspaces/{workspaceId}/tasks/{taskId}/checklists", s.withWorkspace("task:write", func(w http.ResponseWriter, r *http.Request, rc reqctx.RequestContext) {
		var body struct {
			Title       string `json:"title"`
			EstimateMin int    `json:"estimateMin"`
		}
		if err := decodeJSONBody(r, &body, 64<<10); err != nil {
			errs.WriteError(w, r, err)
			return
		}
		item, pct, err := s.tasks.AddChecklist(r.Context(), rc, r.PathValue("taskId"), body.Title, body.EstimateMin)
		if err != nil {
			errs.WriteError(w, r, err)
			return
		}
		errs.WriteSuccess(w, r, 201, map[string]any{"item": item, "taskProgressPct": pct})
	}))
	s.mux.HandleFunc("PATCH /api/v1/workspaces/{workspaceId}/tasks/{taskId}/checklists/{itemId}", s.withWorkspace("task:write", func(w http.ResponseWriter, r *http.Request, rc reqctx.RequestContext) {
		var body struct {
			IsChecked bool `json:"isChecked"`
		}
		if err := decodeJSONBody(r, &body, 64<<10); err != nil {
			errs.WriteError(w, r, err)
			return
		}
		item, pct, hlcStr, err := s.tasks.ToggleChecklist(r.Context(), rc, r.PathValue("taskId"), r.PathValue("itemId"), body.IsChecked)
		if err != nil {
			errs.WriteError(w, r, err)
			return
		}
		errs.WriteSuccess(w, r, 200, map[string]any{"item": item, "taskProgressPct": pct, "forwardHlcStr": hlcStr})
	}))
	s.mux.HandleFunc("DELETE /api/v1/workspaces/{workspaceId}/tasks/{taskId}/checklists/{itemId}", s.withWorkspace("task:write", func(w http.ResponseWriter, r *http.Request, rc reqctx.RequestContext) {
		pct, err := s.tasks.DeleteChecklist(r.Context(), rc, r.PathValue("taskId"), r.PathValue("itemId"))
		if err != nil {
			errs.WriteError(w, r, err)
			return
		}
		errs.WriteSuccess(w, r, 200, map[string]any{"deleted": true, "taskProgressPct": pct})
	}))

	// 5. Timeblocks, Auto-Solve, Focus Logs & SOP Templates
	s.mux.HandleFunc("POST /api/v1/workspaces/{workspaceId}/timeblocks", s.withWorkspace("sched:write", func(w http.ResponseWriter, r *http.Request, rc reqctx.RequestContext) {
		var body struct {
			TaskID     *string `json:"taskId"`
			BlockKind  string  `json:"blockKind"`
			Visibility string  `json:"visibility"`
			Title      string  `json:"title"`
			DayYMD     int     `json:"dayYmd"`
			StartTick  int16   `json:"startTick"`
			EndTick    int16   `json:"endTick"`
			ColorHex   string  `json:"colorHex"`
		}
		if err := decodeJSONBody(r, &body, 64<<10); err != nil {
			errs.WriteError(w, r, err)
			return
		}
		tb, err := s.focus.CreateTimeblock(r.Context(), rc, body.TaskID, body.BlockKind, body.Visibility, body.Title, body.DayYMD, body.StartTick, body.EndTick, body.ColorHex)
		if err != nil {
			errs.WriteError(w, r, err)
			return
		}
		errs.WriteSuccess(w, r, 201, map[string]any{"timeblock": tb})
	}))
	s.mux.HandleFunc("PATCH /api/v1/workspaces/{workspaceId}/timeblocks/{blockId}", s.withWorkspace("sched:write", func(w http.ResponseWriter, r *http.Request, rc reqctx.RequestContext) {
		var body struct {
			DayYMD    *int    `json:"dayYmd"`
			StartTick *int16  `json:"startTick"`
			EndTick   *int16  `json:"endTick"`
			IsLocked  *bool   `json:"isLocked"`
			Title     *string `json:"title"`
		}
		if err := decodeJSONBody(r, &body, 64<<10); err != nil {
			errs.WriteError(w, r, err)
			return
		}
		tb, hlcStr, err := s.focus.PatchTimeblock(r.Context(), rc, r.PathValue("blockId"), body.DayYMD, body.StartTick, body.EndTick, body.IsLocked, body.Title)
		if err != nil {
			errs.WriteError(w, r, err)
			return
		}
		errs.WriteSuccess(w, r, 200, map[string]any{"timeblock": tb, "forwardHlcStr": hlcStr})
	}))
	s.mux.HandleFunc("DELETE /api/v1/workspaces/{workspaceId}/timeblocks/{blockId}", s.withWorkspace("sched:write", func(w http.ResponseWriter, r *http.Request, rc reqctx.RequestContext) {
		if err := s.focus.DeleteTimeblock(r.Context(), rc, r.PathValue("blockId")); err != nil {
			errs.WriteError(w, r, err)
			return
		}
		errs.WriteSuccess(w, r, 200, map[string]any{"deleted": true})
	}))
	s.mux.HandleFunc("POST /api/v1/workspaces/{workspaceId}/timeblocks/auto-solve", s.withWorkspace("sched:write", func(w http.ResponseWriter, r *http.Request, rc reqctx.RequestContext) {
		var body struct {
			DayYMD         int  `json:"dayYmd"`
			HorizonDays    int  `json:"horizonDays"`
			IncludePrivate bool `json:"includePrivate"`
			Apply          bool `json:"apply"`
		}
		if err := decodeJSONBody(r, &body, 64<<10); err != nil {
			errs.WriteError(w, r, err)
			return
		}
		placed, spill, err := s.focus.AutoSolveTimeboxes(r.Context(), rc, body.DayYMD, body.HorizonDays, body.IncludePrivate, body.Apply)
		if err != nil {
			errs.WriteError(w, r, err)
			return
		}
		errs.WriteSuccess(w, r, 200, map[string]any{"placedBlocks": placed, "spillover": spill})
	}))
	s.mux.HandleFunc("POST /api/v1/workspaces/{workspaceId}/focus/complete", s.withWorkspace("sched:write", func(w http.ResponseWriter, r *http.Request, rc reqctx.RequestContext) {
		var body struct {
			TaskID    *string `json:"taskId"`
			ActualMin int     `json:"actualMin"`
			Mode      string  `json:"mode"`
			NoteText  string  `json:"noteText"`
		}
		if err := decodeJSONBody(r, &body, 64<<10); err != nil {
			errs.WriteError(w, r, err)
			return
		}
		tot, err := s.focus.LogFocusSession(r.Context(), rc, body.TaskID, body.ActualMin, body.Mode, body.NoteText)
		if err != nil {
			errs.WriteError(w, r, err)
			return
		}
		errs.WriteSuccess(w, r, 200, map[string]any{"logged": true, "taskActualFocusMin": tot})
	}))
	s.mux.HandleFunc("GET /api/v1/workspaces/{workspaceId}/focus/logs", s.withWorkspace("task:read", func(w http.ResponseWriter, r *http.Request, rc reqctx.RequestContext) {
		ov, err := s.focus.ListFocusLogs(r.Context(), rc)
		if err != nil {
			errs.WriteError(w, r, err)
			return
		}
		errs.WriteSuccess(w, r, 200, ov)
	}))
	s.mux.HandleFunc("GET /api/v1/workspaces/{workspaceId}/habits", s.withWorkspace("task:read", func(w http.ResponseWriter, r *http.Request, rc reqctx.RequestContext) {
		habits, today, err := s.focus.ListHabits(r.Context(), rc)
		if err != nil {
			errs.WriteError(w, r, err)
			return
		}
		errs.WriteSuccess(w, r, 200, map[string]any{"habits": habits, "todayYmd": today})
	}))
	s.mux.HandleFunc("POST /api/v1/workspaces/{workspaceId}/habits", s.withWorkspace("sched:write", func(w http.ResponseWriter, r *http.Request, rc reqctx.RequestContext) {
		var body focus.CreateHabitInput
		if err := decodeJSONBody(r, &body, 32<<10); err != nil {
			errs.WriteError(w, r, err)
			return
		}
		h, err := s.focus.CreateHabit(r.Context(), rc, body)
		if err != nil {
			errs.WriteError(w, r, err)
			return
		}
		errs.WriteSuccess(w, r, 201, map[string]any{"habit": h})
	}))
	s.mux.HandleFunc("POST /api/v1/workspaces/{workspaceId}/habits/{habitId}/checkin", s.withWorkspace("sched:write", func(w http.ResponseWriter, r *http.Request, rc reqctx.RequestContext) {
		var body struct {
			DayYMD int  `json:"dayYmd"`
			Count  *int `json:"count"`
		}
		_ = decodeJSONBody(r, &body, 16<<10)
		cnt, err := s.focus.CheckinHabit(r.Context(), rc, r.PathValue("habitId"), body.DayYMD, body.Count)
		if err != nil {
			errs.WriteError(w, r, err)
			return
		}
		errs.WriteSuccess(w, r, 200, map[string]any{"doneCount": cnt})
	}))
	s.mux.HandleFunc("DELETE /api/v1/workspaces/{workspaceId}/habits/{habitId}", s.withWorkspace("sched:write", func(w http.ResponseWriter, r *http.Request, rc reqctx.RequestContext) {
		if err := s.focus.DeleteHabit(r.Context(), rc, r.PathValue("habitId")); err != nil {
			errs.WriteError(w, r, err)
			return
		}
		errs.WriteSuccess(w, r, 200, map[string]any{"deleted": true})
	}))

	// Sticky Notes Board (随手贴)
	s.mux.HandleFunc("GET /api/v1/workspaces/{workspaceId}/notes", s.withWorkspace("task:read", func(w http.ResponseWriter, r *http.Request, rc reqctx.RequestContext) {
		active, torn, err := s.focus.ListStickyNotes(r.Context(), rc)
		if err != nil {
			errs.WriteError(w, r, err)
			return
		}
		errs.WriteSuccess(w, r, 200, map[string]any{"notes": active, "tornNotes": torn})
	}))
	s.mux.HandleFunc("POST /api/v1/workspaces/{workspaceId}/notes", s.withWorkspace("task:write", func(w http.ResponseWriter, r *http.Request, rc reqctx.RequestContext) {
		var body focus.CreateStickyNoteInput
		if err := decodeJSONBody(r, &body, 300<<10); err != nil {
			errs.WriteError(w, r, err)
			return
		}
		n, err := s.focus.CreateStickyNote(r.Context(), rc, body)
		if err != nil {
			errs.WriteError(w, r, err)
			return
		}
		errs.WriteSuccess(w, r, 201, map[string]any{"note": n})
	}))
	s.mux.HandleFunc("PATCH /api/v1/workspaces/{workspaceId}/notes/{noteId}", s.withWorkspace("task:write", func(w http.ResponseWriter, r *http.Request, rc reqctx.RequestContext) {
		var body focus.PatchStickyNoteInput
		if err := decodeJSONBody(r, &body, 300<<10); err != nil {
			errs.WriteError(w, r, err)
			return
		}
		n, err := s.focus.PatchStickyNote(r.Context(), rc, r.PathValue("noteId"), body)
		if err != nil {
			errs.WriteError(w, r, err)
			return
		}
		errs.WriteSuccess(w, r, 200, map[string]any{"note": n})
	}))
	s.mux.HandleFunc("POST /api/v1/workspaces/{workspaceId}/notes/{noteId}/tear", s.withWorkspace("task:write", func(w http.ResponseWriter, r *http.Request, rc reqctx.RequestContext) {
		if err := s.focus.TearStickyNote(r.Context(), rc, r.PathValue("noteId")); err != nil {
			errs.WriteError(w, r, err)
			return
		}
		errs.WriteSuccess(w, r, 200, map[string]any{"torn": true})
	}))
	s.mux.HandleFunc("POST /api/v1/workspaces/{workspaceId}/notes/{noteId}/restore", s.withWorkspace("task:write", func(w http.ResponseWriter, r *http.Request, rc reqctx.RequestContext) {
		n, err := s.focus.RestoreStickyNote(r.Context(), rc, r.PathValue("noteId"))
		if err != nil {
			errs.WriteError(w, r, err)
			return
		}
		errs.WriteSuccess(w, r, 200, map[string]any{"note": n})
	}))
	s.mux.HandleFunc("DELETE /api/v1/workspaces/{workspaceId}/notes/{noteId}", s.withWorkspace("task:write", func(w http.ResponseWriter, r *http.Request, rc reqctx.RequestContext) {
		if err := s.focus.DeleteStickyNotePermanent(r.Context(), rc, r.PathValue("noteId")); err != nil {
			errs.WriteError(w, r, err)
			return
		}
		errs.WriteSuccess(w, r, 200, map[string]any{"deleted": true})
	}))

	s.mux.HandleFunc("GET /api/v1/workspaces/{workspaceId}/templates", s.withWorkspace("task:read", func(w http.ResponseWriter, r *http.Request, rc reqctx.RequestContext) {
		tpls, err := s.tasks.ListTemplates(r.Context())
		if err != nil {
			errs.WriteError(w, r, err)
			return
		}
		errs.WriteSuccess(w, r, 200, map[string]any{"templates": tpls})
	}))
	s.mux.HandleFunc("POST /api/v1/workspaces/{workspaceId}/templates/{templateId}/instantiate", s.withWorkspace("task:write", func(w http.ResponseWriter, r *http.Request, rc reqctx.RequestContext) {
		var body struct {
			Visibility string `json:"visibility"`
			ListName   string `json:"listName"`
			PlanDayYMD int    `json:"planDayYmd"`
		}
		if err := decodeJSONBody(r, &body, 64<<10); err != nil {
			errs.WriteError(w, r, err)
			return
		}
		l, cnt, err := s.tasks.InstantiateTemplate(r.Context(), rc, r.PathValue("templateId"), body.Visibility, body.ListName, body.PlanDayYMD)
		if err != nil {
			errs.WriteError(w, r, err)
			return
		}
		errs.WriteSuccess(w, r, 201, map[string]any{"list": l, "createdCount": cnt})
	}))

	// 6. Exports (Zero-Chrome Vector PDF, OWASP CSV) & Read-only .ics Feeds
	s.mux.HandleFunc("GET /api/v1/workspaces/{workspaceId}/export/pdf/daily-planner", s.withWorkspace("codec:export", func(w http.ResponseWriter, r *http.Request, rc reqctx.RequestContext) {
		if ok, wait := s.gov.AllowRate("pdf:"+rc.TenantID, 30, 0.5); !ok {
			w.Header().Set("Retry-After", strconv.Itoa(wait))
			errs.WriteError(w, r, errs.New(429, "TKG_GOV_RATE_LIMITED", "PDF_RATE_LIMITED", "PDF 导出过于频繁，请稍后再试", true))
			return
		}
		dayYMD, _ := strconv.Atoi(r.URL.Query().Get("dayYmd"))
		pdfBytes, err := s.focus.ExportDailyPlannerPDF(r.Context(), rc, dayYMD)
		if err != nil {
			errs.WriteError(w, r, err)
			return
		}
		s.gov.Metrics().PDFExportsTotal.Add(1)
		w.Header().Set("Content-Type", "application/pdf")
		w.Header().Set("Content-Disposition", `attachment; filename="taskgrid-daily-planner.pdf"`)
		w.WriteHeader(200)
		_, _ = w.Write(pdfBytes)
	}))
	s.mux.HandleFunc("GET /api/v1/workspaces/{workspaceId}/export/pdf/weekly-report", s.withWorkspace("codec:export", func(w http.ResponseWriter, r *http.Request, rc reqctx.RequestContext) {
		pdfBytes, err := s.focus.ExportWeeklyReportPDF(r.Context(), rc)
		if err != nil {
			errs.WriteError(w, r, err)
			return
		}
		s.gov.Metrics().PDFExportsTotal.Add(1)
		w.Header().Set("Content-Type", "application/pdf")
		w.Header().Set("Content-Disposition", `attachment; filename="taskgrid-weekly-report.pdf"`)
		w.WriteHeader(200)
		_, _ = w.Write(pdfBytes)
	}))
	s.mux.HandleFunc("GET /api/v1/workspaces/{workspaceId}/export/csv", s.withWorkspace("codec:export", func(w http.ResponseWriter, r *http.Request, rc reqctx.RequestContext) {
		csvBytes, err := s.focus.ExportTasksCSV(r.Context(), rc)
		if err != nil {
			errs.WriteError(w, r, err)
			return
		}
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="taskgrid-tasks.csv"`)
		w.WriteHeader(200)
		_, _ = w.Write(csvBytes)
	}))
	s.mux.HandleFunc("POST /api/v1/workspaces/{workspaceId}/csv/import", s.withWorkspace("task:write", func(w http.ResponseWriter, r *http.Request, rc reqctx.RequestContext) {
		var body struct {
			CSVText string `json:"csvText"`
			ListID  string `json:"listId"`
		}
		if err := decodeJSONBody(r, &body, 2<<20); err != nil {
			errs.WriteError(w, r, err)
			return
		}
		cnt, err := s.focus.ImportTasksCSV(r.Context(), rc, body.CSVText, body.ListID)
		if err != nil {
			errs.WriteError(w, r, err)
			return
		}
		errs.WriteSuccess(w, r, 200, map[string]any{"importedCount": cnt})
	}))

	s.mux.HandleFunc("GET /api/v1/workspaces/{workspaceId}/ical-feeds", s.withWorkspace("task:read", func(w http.ResponseWriter, r *http.Request, rc reqctx.RequestContext) {
		feeds, err := s.focus.ListICalFeeds(r.Context(), rc)
		if err != nil {
			errs.WriteError(w, r, err)
			return
		}
		errs.WriteSuccess(w, r, 200, map[string]any{"feeds": feeds})
	}))
	s.mux.HandleFunc("POST /api/v1/workspaces/{workspaceId}/ical-feeds", s.withWorkspace("sched:write", func(w http.ResponseWriter, r *http.Request, rc reqctx.RequestContext) {
		var body struct {
			Name            string `json:"name"`
			IncludePrivate  bool   `json:"includePrivate"`
			PrivateMaskMode string `json:"privateMaskMode"`
		}
		if err := decodeJSONBody(r, &body, 64<<10); err != nil {
			errs.WriteError(w, r, err)
			return
		}
		f, err := s.focus.CreateICalFeed(r.Context(), rc, body.Name, body.IncludePrivate, body.PrivateMaskMode)
		if err != nil {
			errs.WriteError(w, r, err)
			return
		}
		errs.WriteSuccess(w, r, 201, map[string]any{"feed": f})
	}))
	s.mux.HandleFunc("DELETE /api/v1/workspaces/{workspaceId}/ical-feeds/{feedId}", s.withWorkspace("sched:write", func(w http.ResponseWriter, r *http.Request, rc reqctx.RequestContext) {
		if err := s.focus.RevokeICalFeed(r.Context(), rc, r.PathValue("feedId")); err != nil {
			errs.WriteError(w, r, err)
			return
		}
		errs.WriteSuccess(w, r, 200, map[string]any{"revoked": true})
	}))
	s.mux.HandleFunc("GET /api/v1/public/ical/{feedToken}", func(w http.ResponseWriter, r *http.Request) {
		tok := strings.TrimSuffix(r.PathValue("feedToken"), ".ics")
		icsBytes, err := s.focus.RenderPublicICalFeed(r.Context(), tok)
		if err != nil {
			errs.WriteError(w, r, err)
			return
		}
		w.Header().Set("Content-Type", "text/calendar; charset=utf-8")
		w.WriteHeader(200)
		_, _ = w.Write(icsBytes)
	})

	// 7. PhaseGrid Bidirectional Execution Bridge (D05)
	s.mux.HandleFunc("POST /api/v1/workspaces/{workspaceId}/bridge/phasegrid/probe", s.withWorkspace("task:write", func(w http.ResponseWriter, r *http.Request, rc reqctx.RequestContext) {
		var body struct {
			BaseURL string `json:"baseUrl"`
			APIKey  string `json:"apiKey"`
		}
		if err := decodeJSONBody(r, &body, 64<<10); err != nil {
			errs.WriteError(w, r, err)
			return
		}
		ws, err := s.bridge.ProbeWorkspaces(r.Context(), body.BaseURL, body.APIKey)
		if err != nil {
			errs.WriteError(w, r, err)
			return
		}
		errs.WriteSuccess(w, r, 200, map[string]any{"remoteWorkspaces": ws})
	}))
	s.mux.HandleFunc("GET /api/v1/workspaces/{workspaceId}/bridge/phasegrid/connections", s.withWorkspace("task:read", func(w http.ResponseWriter, r *http.Request, rc reqctx.RequestContext) {
		conns, err := s.bridge.ListConnections(r.Context(), rc)
		if err != nil {
			errs.WriteError(w, r, err)
			return
		}
		errs.WriteSuccess(w, r, 200, map[string]any{"connections": conns})
	}))
	s.mux.HandleFunc("POST /api/v1/workspaces/{workspaceId}/bridge/phasegrid/connections", s.withWorkspace("task:write", func(w http.ResponseWriter, r *http.Request, rc reqctx.RequestContext) {
		var body struct {
			Name                string `json:"name"`
			BaseURL             string `json:"baseUrl"`
			RemoteWorkspaceID   string `json:"remoteWorkspaceId"`
			RemoteWorkspaceName string `json:"remoteWorkspaceName"`
			APIKey              string `json:"apiKey"`
			ScopeVisibility     string `json:"scopeVisibility"`
		}
		if err := decodeJSONBody(r, &body, 64<<10); err != nil {
			errs.WriteError(w, r, err)
			return
		}
		c, err := s.bridge.CreateConnection(r.Context(), rc, body.Name, body.BaseURL, body.RemoteWorkspaceID, body.RemoteWorkspaceName, body.APIKey, body.ScopeVisibility)
		if err != nil {
			errs.WriteError(w, r, err)
			return
		}
		errs.WriteSuccess(w, r, 201, map[string]any{"connection": c})
	}))
	s.mux.HandleFunc("DELETE /api/v1/workspaces/{workspaceId}/bridge/phasegrid/connections/{connId}", s.withWorkspace("task:write", func(w http.ResponseWriter, r *http.Request, rc reqctx.RequestContext) {
		if err := s.bridge.DeleteConnection(r.Context(), rc, r.PathValue("connId"), r.Header.Get("X-TaskGrid-Confirm-Token")); err != nil {
			errs.WriteError(w, r, err)
			return
		}
		errs.WriteSuccess(w, r, 200, map[string]any{"deleted": true})
	}))
	s.mux.HandleFunc("GET /api/v1/workspaces/{workspaceId}/bridge/phasegrid/connections/{connId}/discover", s.withWorkspace("task:read", func(w http.ResponseWriter, r *http.Request, rc reqctx.RequestContext) {
		items, err := s.bridge.DiscoverTasks(r.Context(), rc, r.PathValue("connId"))
		if err != nil {
			errs.WriteError(w, r, err)
			return
		}
		errs.WriteSuccess(w, r, 200, map[string]any{"tasks": items})
	}))
	s.mux.HandleFunc("POST /api/v1/workspaces/{workspaceId}/bridge/phasegrid/connections/{connId}/import", s.withWorkspace("task:write", func(w http.ResponseWriter, r *http.Request, rc reqctx.RequestContext) {
		var body struct {
			Items []struct {
				RemoteProjectID string `json:"remoteProjectId"`
				RemoteTaskID    string `json:"remoteTaskId"`
			} `json:"items"`
			TargetListID string `json:"targetListId"`
		}
		if err := decodeJSONBody(r, &body, 512<<10); err != nil {
			errs.WriteError(w, r, err)
			return
		}
		cnt, mode, err := s.bridge.ImportTasks(r.Context(), rc, r.PathValue("connId"), body.Items, body.TargetListID)
		if err != nil {
			errs.WriteError(w, r, err)
			return
		}
		errs.WriteSuccess(w, r, 200, map[string]any{"importedCount": cnt, "syncMode": mode})
	}))
	s.mux.HandleFunc("POST /api/v1/workspaces/{workspaceId}/bridge/phasegrid/connections/{connId}/sync", s.withWorkspace("task:write", func(w http.ResponseWriter, r *http.Request, rc reqctx.RequestContext) {
		pulled, pushed, err := s.bridge.SyncNow(r.Context(), rc, r.PathValue("connId"))
		if err != nil {
			errs.WriteError(w, r, err)
			return
		}
		s.gov.Metrics().BridgePullsTotal.Add(int64(pulled))
		s.gov.Metrics().BridgePushesTotal.Add(int64(pushed))
		errs.WriteSuccess(w, r, 200, map[string]any{"pulledUpdated": pulled, "pushedUpdated": pushed})
	}))
	s.mux.HandleFunc("POST /api/v1/workspaces/{workspaceId}/bridge/phasegrid/timesheets/push", s.withWorkspace("sched:write", func(w http.ResponseWriter, r *http.Request, rc reqctx.RequestContext) {
		var body struct {
			LocalTaskID string `json:"localTaskId"`
			WorkDate    string `json:"workDate"`
			Minutes     int    `json:"minutes"`
			Description string `json:"description"`
		}
		if err := decodeJSONBody(r, &body, 64<<10); err != nil {
			errs.WriteError(w, r, err)
			return
		}
		eid, tot, err := s.bridge.PushTimesheetDraft(r.Context(), rc, body.LocalTaskID, body.WorkDate, body.Minutes, body.Description)
		if err != nil {
			errs.WriteError(w, r, err)
			return
		}
		errs.WriteSuccess(w, r, 200, map[string]any{"entryId": eid, "totalDayTaskMinutes": tot})
	}))
	s.mux.HandleFunc("POST /api/v1/webhooks/phasegrid/{connId}", func(w http.ResponseWriter, r *http.Request) {
		s.bridge.HandleInboundWebhook(w, r, r.PathValue("connId"))
	})

	// 8. Tokeny AI Assistant (Quota dual alias, 4 Workflows, Proposals, BYOK Settings) & MCP Server
	handleQuota := func(w http.ResponseWriter, r *http.Request) {
		rc, err := s.authenticate(r)
		if err != nil {
			errs.WriteSuccess(w, r, 200, ai.QuotaSnapshotDTO{
				EngineMode: "deterministic_local", Authenticated: false, PointsPerCredit: 100,
				Models: []string{"事格本地智能助手"}, DefaultModel: "事格本地智能助手",
			})
			return
		}
		q, err := s.ai.QueryQuota(r.Context(), rc, r.URL.Query().Get("workspaceId"))
		if err != nil {
			errs.WriteError(w, r, err)
			return
		}
		errs.WriteSuccess(w, r, 200, q)
	}
	s.mux.HandleFunc("GET /api/v1/ai/quota", handleQuota)
	s.mux.HandleFunc("GET /api/v1/ai/credits-and-models", handleQuota)

	// ReAct Agent SSE streaming endpoint (aligned 1:1 with DiagramForge & PhaseGrid)
	s.mux.HandleFunc("POST /api/v1/workspaces/{workspaceId}/ai/agent", s.withWorkspace("ai:invoke", func(w http.ResponseWriter, r *http.Request, rc reqctx.RequestContext) {
		s.gov.Metrics().AIRequestsTotal.Add(1)
		var body ai.AgentRequest
		if err := decodeJSONBody(r, &body, 14<<20); err != nil {
			errs.WriteError(w, r, err)
			return
		}
		run, err := s.ai.PrepareAgent(r.Context(), rc, body)
		if err != nil {
			errs.WriteError(w, r, err)
			return
		}

		_ = http.NewResponseController(w).SetWriteDeadline(time.Time{})
		w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache, no-store, must-revalidate")
		w.Header().Set("Connection", "keep-alive")
		w.Header().Set("X-Accel-Buffering", "no")
		w.WriteHeader(http.StatusOK)

		flusher, _ := w.(http.Flusher)
		var writeMu sync.Mutex
		writeSSE := func(event string, payload any) {
			b, mErr := json.Marshal(payload)
			if mErr != nil {
				return
			}
			writeMu.Lock()
			defer writeMu.Unlock()
			_, _ = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, b)
			if flusher != nil {
				flusher.Flush()
			}
		}

		pingDone := make(chan struct{})
		go func() {
			ticker := time.NewTicker(15 * time.Second)
			defer ticker.Stop()
			for {
				select {
				case <-pingDone:
					return
				case <-r.Context().Done():
					return
				case <-ticker.C:
					writeMu.Lock()
					_, _ = fmt.Fprint(w, ": ping\n\n")
					if flusher != nil {
						flusher.Flush()
					}
					writeMu.Unlock()
				}
			}
		}()

		_, runErr := run.Run(r.Context(), writeSSE)
		close(pingDone)
		if runErr != nil {
			if ai.IsInsufficientCreditsError(runErr) {
				s.gov.Metrics().AI402Total.Add(1)
			}
			writeSSE("ai.error", run.ErrorEvent(runErr))
		}
	}))

	registerAIWorkflow := func(endpoint, kind string) {
		s.mux.HandleFunc("POST /api/v1/workspaces/{workspaceId}/ai/"+endpoint, s.withWorkspace("ai:invoke", func(w http.ResponseWriter, r *http.Request, rc reqctx.RequestContext) {
			s.gov.Metrics().AIRequestsTotal.Add(1)
			payload := map[string]any{}
			var images [][]byte

			ct := r.Header.Get("Content-Type")
			if strings.HasPrefix(ct, "multipart/form-data") {
				mr, err := r.MultipartReader()
				if err != nil {
					errs.WriteError(w, r, errs.New(400, "TKG_AI_BAD_MULTIPART", "INVALID_MULTIPART", "上传格式不正确", false))
					return
				}
				for {
					part, err := mr.NextPart()
					if err == io.EOF {
						break
					}
					if err != nil {
						errs.WriteError(w, r, errs.New(400, "TKG_AI_BAD_MULTIPART", "READ_PART_FAILED", "读取上传文件失败", false))
						return
					}
					if part.FormName() == "payload" {
						b, _ := io.ReadAll(io.LimitReader(part, 256<<10))
						_ = json.Unmarshal(b, &payload)
					} else if part.FormName() == "screenshots" && len(images) < 3 {
						b, _ := io.ReadAll(io.LimitReader(part, 4<<20+1))
						if len(b) <= 4<<20 && len(b) > 0 {
							images = append(images, b)
						}
					}
					_ = part.Close()
				}
			} else {
				_ = decodeJSONBody(r, &payload, 256<<10)
			}

			prop, replyMD, err := s.ai.RunWorkflow(r.Context(), rc, kind, payload, images)
			if err != nil {
				if te := errs.AsError(err); te.HTTPStatus == 402 {
					s.gov.Metrics().AI402Total.Add(1)
				}
				errs.WriteError(w, r, err)
				return
			}
			errs.WriteSuccess(w, r, 200, map[string]any{"proposal": prop, "replyMarkdown": replyMD})
		}))
	}
	registerAIWorkflow("chaos-extract", "chaos_extract")
	registerAIWorkflow("auto-timebox", "auto_timebox")
	registerAIWorkflow("micro-breakdown", "micro_breakdown")
	registerAIWorkflow("eod-reconcile", "eod_reconcile")

	s.mux.HandleFunc("GET /api/v1/workspaces/{workspaceId}/ai/proposals", s.withWorkspace("ai:invoke", func(w http.ResponseWriter, r *http.Request, rc reqctx.RequestContext) {
		list, err := s.ai.ListPendingProposals(r.Context(), rc)
		if err != nil {
			errs.WriteError(w, r, err)
			return
		}
		errs.WriteSuccess(w, r, 200, map[string]any{"proposals": list})
	}))
	s.mux.HandleFunc("POST /api/v1/workspaces/{workspaceId}/ai/proposals/{proposalId}/apply", s.withWorkspace("task:write", func(w http.ResponseWriter, r *http.Request, rc reqctx.RequestContext) {
		var body struct {
			SelectedIndices []int `json:"selectedIndices"`
		}
		_ = decodeJSONBody(r, &body, 64<<10)
		summary, err := s.ai.ApplyProposal(r.Context(), rc, r.PathValue("proposalId"), body.SelectedIndices)
		if err != nil {
			errs.WriteError(w, r, err)
			return
		}
		errs.WriteSuccess(w, r, 200, map[string]any{"applied": true, "summary": summary})
	}))
	s.mux.HandleFunc("POST /api/v1/workspaces/{workspaceId}/ai/proposals/{proposalId}/reject", s.withWorkspace("task:write", func(w http.ResponseWriter, r *http.Request, rc reqctx.RequestContext) {
		if err := s.ai.RejectProposal(r.Context(), rc, r.PathValue("proposalId")); err != nil {
			errs.WriteError(w, r, err)
			return
		}
		errs.WriteSuccess(w, r, 200, map[string]any{"rejected": true})
	}))
	s.mux.HandleFunc("GET /api/v1/workspaces/{workspaceId}/ai/settings", s.withWorkspace("workspace:admin", func(w http.ResponseWriter, r *http.Request, rc reqctx.RequestContext) {
		st, err := s.ai.GetAISettings(r.Context(), rc)
		if err != nil {
			errs.WriteError(w, r, err)
			return
		}
		errs.WriteSuccess(w, r, 200, st)
	}))
	s.mux.HandleFunc("PUT /api/v1/workspaces/{workspaceId}/ai/settings", s.withWorkspace("workspace:admin", func(w http.ResponseWriter, r *http.Request, rc reqctx.RequestContext) {
		var body struct {
			ProviderName string `json:"providerName"`
			BaseURL      string `json:"baseUrl"`
			ModelName    string `json:"modelName"`
			APIKey       string `json:"apiKey"`
			IsEnabled    bool   `json:"isEnabled"`
		}
		if err := decodeJSONBody(r, &body, 64<<10); err != nil {
			errs.WriteError(w, r, err)
			return
		}
		if err := s.ai.SaveAISettings(r.Context(), rc, body.ProviderName, body.BaseURL, body.ModelName, body.APIKey, body.IsEnabled); err != nil {
			errs.WriteError(w, r, err)
			return
		}
		errs.WriteSuccess(w, r, 200, map[string]any{"saved": true})
	}))

	s.mux.HandleFunc("POST /mcp", func(w http.ResponseWriter, r *http.Request) {
		rc, err := s.authenticate(r)
		if err != nil {
			errs.WriteError(w, r, err)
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
	})

	// 9. Governance: Audit Chain, Team Members, Invite Links & Atomic Team-Only Offboarding
	s.mux.HandleFunc("GET /api/v1/users/search", func(w http.ResponseWriter, r *http.Request) {
		rc, err := s.authenticate(r)
		if err != nil {
			errs.WriteError(w, r, err)
			return
		}
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		users, err := s.auth.SearchUsers(r.Context(), rc, r.URL.Query().Get("q"), r.URL.Query().Get("workspaceId"), limit)
		if err != nil {
			errs.WriteError(w, r, err)
			return
		}
		errs.WriteSuccess(w, r, 200, map[string]any{"users": users})
	})
	s.mux.HandleFunc("GET /api/v1/workspaces/{workspaceId}/members", s.withWorkspace("task:read", func(w http.ResponseWriter, r *http.Request, rc reqctx.RequestContext) {
		list, err := s.auth.ListWorkspaceMembers(r.Context(), rc.TenantID, rc.WorkspaceID)
		if err != nil {
			errs.WriteError(w, r, err)
			return
		}
		errs.WriteSuccess(w, r, 200, map[string]any{"members": list})
	}))
	s.mux.HandleFunc("POST /api/v1/workspaces/{workspaceId}/members", s.withWorkspace("workspace:admin", func(w http.ResponseWriter, r *http.Request, rc reqctx.RequestContext) {
		var body struct {
			UserID string `json:"userId"`
			Email  string `json:"email"`
			Role   string `json:"role"`
		}
		if err := decodeJSONBody(r, &body, 16<<10); err != nil {
			errs.WriteError(w, r, err)
			return
		}
		res, err := s.auth.AddWorkspaceMember(r.Context(), rc, body.UserID, body.Email, body.Role)
		if err != nil {
			errs.WriteError(w, r, err)
			return
		}
		errs.WriteSuccess(w, r, 201, map[string]any{"member": res})
	}))
	s.mux.HandleFunc("PATCH /api/v1/workspaces/{workspaceId}/members/{userId}", s.withWorkspace("workspace:admin", func(w http.ResponseWriter, r *http.Request, rc reqctx.RequestContext) {
		var body struct {
			Role string `json:"role"`
		}
		if err := decodeJSONBody(r, &body, 16<<10); err != nil {
			errs.WriteError(w, r, err)
			return
		}
		res, err := s.auth.UpdateWorkspaceMemberRole(r.Context(), rc, r.PathValue("userId"), body.Role)
		if err != nil {
			errs.WriteError(w, r, err)
			return
		}
		errs.WriteSuccess(w, r, 200, map[string]any{"member": res})
	}))
	s.mux.HandleFunc("DELETE /api/v1/workspaces/{workspaceId}/members/{userId}", s.withWorkspace("workspace:admin", func(w http.ResponseWriter, r *http.Request, rc reqctx.RequestContext) {
		if err := s.auth.RemoveWorkspaceMember(r.Context(), rc, r.PathValue("userId")); err != nil {
			errs.WriteError(w, r, err)
			return
		}
		errs.WriteSuccess(w, r, 200, map[string]any{"removed": true})
	}))
	s.mux.HandleFunc("POST /api/v1/workspaces/{workspaceId}/leave", s.withWorkspace("task:read", func(w http.ResponseWriter, r *http.Request, rc reqctx.RequestContext) {
		if err := s.auth.LeaveWorkspace(r.Context(), rc); err != nil {
			errs.WriteError(w, r, err)
			return
		}
		errs.WriteSuccess(w, r, 200, map[string]any{"left": true})
	}))
	s.mux.HandleFunc("GET /api/v1/workspaces/{workspaceId}/invite-links", s.withWorkspace("workspace:admin", func(w http.ResponseWriter, r *http.Request, rc reqctx.RequestContext) {
		links, err := s.auth.ListInviteLinks(r.Context(), rc)
		if err != nil {
			errs.WriteError(w, r, err)
			return
		}
		errs.WriteSuccess(w, r, 200, map[string]any{"links": links})
	}))
	s.mux.HandleFunc("POST /api/v1/workspaces/{workspaceId}/invite-links", s.withWorkspace("workspace:admin", func(w http.ResponseWriter, r *http.Request, rc reqctx.RequestContext) {
		var body struct {
			Role           string `json:"role"`
			ExpiresInHours int    `json:"expiresInHours"`
			MaxUses        int    `json:"maxUses"`
		}
		if err := decodeJSONBody(r, &body, 16<<10); err != nil {
			errs.WriteError(w, r, err)
			return
		}
		link, err := s.auth.CreateInviteLink(r.Context(), rc, body.Role, body.ExpiresInHours, body.MaxUses)
		if err != nil {
			errs.WriteError(w, r, err)
			return
		}
		errs.WriteSuccess(w, r, 201, map[string]any{"link": link})
	}))
	s.mux.HandleFunc("DELETE /api/v1/workspaces/{workspaceId}/invite-links/{linkId}", s.withWorkspace("workspace:admin", func(w http.ResponseWriter, r *http.Request, rc reqctx.RequestContext) {
		if err := s.auth.RevokeInviteLink(r.Context(), rc, r.PathValue("linkId")); err != nil {
			errs.WriteError(w, r, err)
			return
		}
		errs.WriteSuccess(w, r, 200, map[string]any{"revoked": true})
	}))
	// Allow unauthenticated read-only invite preview (aligned with DiagramForge / InkGrid / PhaseGrid / LumaGrid).
	// When authenticated, also checks tenant boundary and membership status.
	s.mux.HandleFunc("GET /api/v1/invite-links/{token}", func(w http.ResponseWriter, r *http.Request) {
		rc, authErr := s.authenticate(r)
		if authErr != nil {
			rc = reqctx.RequestContext{}
		}
		preview, err := s.auth.GetInviteLinkPreview(r.Context(), rc, r.PathValue("token"))
		if err != nil {
			errs.WriteError(w, r, err)
			return
		}
		errs.WriteSuccess(w, r, 200, preview)
	})
	s.mux.HandleFunc("POST /api/v1/invite-links/{token}/join", func(w http.ResponseWriter, r *http.Request) {
		rc, err := s.authenticate(r)
		if err != nil {
			errs.WriteError(w, r, err)
			return
		}
		if err := s.verifyCSRF(r, rc); err != nil {
			errs.WriteError(w, r, err)
			return
		}
		res, err := s.auth.JoinInviteLink(r.Context(), rc, r.PathValue("token"))
		if err != nil {
			errs.WriteError(w, r, err)
			return
		}
		errs.WriteSuccess(w, r, 200, res)
	})
	s.mux.HandleFunc("GET /api/v1/workspaces/{workspaceId}/governance/audit-logs", s.withWorkspace("workspace:admin", func(w http.ResponseWriter, r *http.Request, rc reqctx.RequestContext) {
		logs, intact, err := s.gov.VerifyAndListAuditLogs(r.Context(), rc.TenantID, rc.WorkspaceID, 100)
		if err != nil {
			errs.WriteError(w, r, err)
			return
		}
		errs.WriteSuccess(w, r, 200, map[string]any{"logs": logs, "chainIntact": intact})
	}))
	s.mux.HandleFunc("POST /api/v1/workspaces/{workspaceId}/governance/offboarding/execute", s.withWorkspace("workspace:admin", func(w http.ResponseWriter, r *http.Request, rc reqctx.RequestContext) {
		var body struct {
			DepartingUserID string `json:"departingUserId"`
			TargetUserID    string `json:"targetUserId"`
		}
		if err := decodeJSONBody(r, &body, 64<<10); err != nil {
			errs.WriteError(w, r, err)
			return
		}
		res, err := s.gov.ExecuteOffboarding(r.Context(), rc, governance.OffboardingHooks{
			Auth:           s.auth,
			Confirm:        s.auth,
			Bridge:         s.bridge,
			Room:           s.hub,
			ReassignTeamTx: s.tasks.ReassignTeamAssetsTx,
			RevokeICalTx:   s.focus.RevokeMemberICalFeedsTx,
		}, body.DepartingUserID, body.TargetUserID, r.Header.Get("X-TaskGrid-Confirm-Token"))
		if err != nil {
			errs.WriteError(w, r, err)
			return
		}
		errs.WriteSuccess(w, r, 200, res)
	}))

	// 10. Static SPA Frontend Fallback (go:embed dist)
	s.mux.HandleFunc("/", s.serveSPA)
}

func (s *Server) serveSPA(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, "/api/") || strings.HasPrefix(r.URL.Path, "/ws/") {
		errs.WriteError(w, r, errs.New(404, "TKG_HTTP_NOT_FOUND", "ROUTE_NOT_FOUND", "请求的接口不存在", false))
		return
	}
	if s.webFS == nil {
		w.WriteHeader(200)
		_, _ = io.WriteString(w, "TaskGrid API Server Ready")
		return
	}
	clean := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
	if clean == "" {
		clean = "index.html"
	}
	if f, err := s.webFS.Open(clean); err == nil {
		st, _ := f.Stat()
		_ = f.Close()
		if st != nil && !st.IsDir() {
			data, err := fs.ReadFile(s.webFS, clean)
			if err == nil {
				if ct := mime.TypeByExtension(path.Ext(clean)); ct != "" {
					w.Header().Set("Content-Type", ct)
				}
				if strings.HasPrefix(clean, "assets/") {
					w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
				}
				w.WriteHeader(200)
				_, _ = w.Write(data)
				return
			}
		}
	}
	// SPA History API fallback to index.html
	idx, err := fs.ReadFile(s.webFS, "index.html")
	if err != nil {
		w.WriteHeader(404)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(200)
	_, _ = w.Write(idx)
}
