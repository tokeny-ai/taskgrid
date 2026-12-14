package reqctx

import (
	"context"
	"strings"
)

const (
	PrincipalUserSession      = "user_session"
	PrincipalAPIKey           = "api_key"
	PrincipalMCPAgent         = "mcp_agent"
	PrincipalPublicICal       = "public_ical"
	PrincipalWebhookPhaseGrid = "webhook_phasegrid"

	RoleOwner  = "owner"
	RoleAdmin  = "admin"
	RoleMember = "member"
	RoleViewer = "viewer"
)

// RequestContext holds the immutable authenticated caller context (03-技术方案.md §4.3).
type RequestContext struct {
	RequestID         string
	TenantID          string
	WorkspaceID       string
	ActorID           string
	PrincipalType     string
	Role              string
	KeyID             string
	AllowedScopes     []string
	AllowPrivateVault bool
	ClientIP          string
	CSRFToken         string
}

type ctxKey struct{}

func WithContext(ctx context.Context, rc RequestContext) context.Context {
	return context.WithValue(ctx, ctxKey{}, rc)
}

func FromContext(ctx context.Context) (RequestContext, bool) {
	if ctx == nil {
		return RequestContext{}, false
	}
	rc, ok := ctx.Value(ctxKey{}).(RequestContext)
	return rc, ok
}

func (rc RequestContext) IsKeyOrAgent() bool {
	return rc.PrincipalType == PrincipalAPIKey || rc.PrincipalType == PrincipalMCPAgent
}

func (rc RequestContext) AllowPrivateInt() int {
	if rc.AllowPrivateVault && rc.ActorID != "" {
		return 1
	}
	return 0
}

// RoleImpliesScope evaluates the workspace role's default scope set.
func RoleImpliesScope(role, scope string) bool {
	switch role {
	case RoleOwner, RoleAdmin:
		return true
	case RoleMember:
		switch scope {
		case "task:read", "task:write", "sched:write", "codec:export", "ai:invoke", "mcp:invoke":
			return true
		default:
			return false
		}
	case RoleViewer:
		switch scope {
		case "task:read", "codec:export":
			return true
		default:
			return false
		}
	default:
		return false
	}
}

// HasScope enforces EffectivePerm = WorkspaceRolePerm(Role) ∩ KeyScopes(KeyID).
func (rc RequestContext) HasScope(scope string) bool {
	scope = strings.TrimSpace(scope)
	if scope == "" {
		return true
	}
	if rc.Role != "" && !RoleImpliesScope(rc.Role, scope) {
		return false
	}
	if !rc.IsKeyOrAgent() {
		return rc.PrincipalType == PrincipalUserSession
	}
	for _, s := range rc.AllowedScopes {
		if s == scope || s == "*" {
			return true
		}
	}
	return false
}
