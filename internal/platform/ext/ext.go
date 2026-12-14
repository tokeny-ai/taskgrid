package ext

import (
	"context"
)

// IdentityProvider is the Open-Core extension seam for Enterprise LDAP/AD/Intranet OIDC (02-系统设计.md §5).
type ExternalIdentity struct {
	Subject     string
	Email       string
	DisplayName string
	AvatarURL   string
}

type IdentityProvider interface {
	Name() string
	AuthenticateToken(ctx context.Context, rawToken string) (*ExternalIdentity, error)
}

// AIModelGateway abstracts Tokeny Managed Credits Gateway, standalone BYOK, and enterprise private LLM (D06 §5.6).
type ChatMessage struct {
	Role       string      `json:"role"`
	Content    any         `json:"content"` // string or multimodal []ContentPart
}

type ContentPart struct {
	Type     string    `json:"type"` // "text" | "image_url"
	Text     string    `json:"text,omitempty"`
	ImageURL *ImageURL `json:"image_url,omitempty"`
}

type ImageURL struct {
	URL string `json:"url"`
}

type ChatCompletionRequest struct {
	Model          string        `json:"model"`
	Messages       []ChatMessage `json:"messages"`
	Temperature    float64       `json:"temperature"`
	MaxTokens      int           `json:"max_tokens,omitempty"`
	ResponseFormat string        `json:"response_format,omitempty"` // "json_object" | "text"
}

type ChatCompletionResponse struct {
	Model            string `json:"model"`
	Content          string `json:"content"`
	PromptTokens     int    `json:"promptTokens"`
	CompletionTokens int    `json:"completionTokens"`
	ConsumedPoints   int64  `json:"consumedPoints"`
}

type QuotaAndModels struct {
	EngineMode          string   `json:"engineMode"` // "managed" | "byok_llm" | "deterministic_local"
	Authenticated       bool     `json:"authenticated"`
	AvailablePoints     *int64   `json:"availablePoints"`
	PointsPerCredit     int64    `json:"pointsPerCredit"`
	Models              []string `json:"models"`
	DefaultModel        string   `json:"defaultModel"`
	RechargeURL         string   `json:"rechargeUrl"`
}

type AIModelGateway interface {
	QueryQuotaAndModels(ctx context.Context, tenantID, userID, workspaceID string) (*QuotaAndModels, error)
	CompleteJSON(ctx context.Context, tenantID, userID, workspaceID string, req ChatCompletionRequest) (*ChatCompletionResponse, error)
}

// AuditSink allows streaming immutable audit entries to enterprise SIEM/Syslog asynchronously after commit.
type AuditRecord struct {
	ID            string `json:"id"`
	TenantID      string `json:"tenantId"`
	WorkspaceID   string `json:"workspaceId,omitempty"`
	SeqNo         int64  `json:"seqNo"`
	Action        string `json:"action"`
	ActorUserID   string `json:"actorUserId,omitempty"`
	ActorKeyID    string `json:"actorKeyId,omitempty"`
	TargetType    string `json:"targetType"`
	TargetID      string `json:"targetId"`
	ClientIP      string `json:"clientIp"`
	DetailJSON    string `json:"detailJson"`
	PrevHash      string `json:"prevHash"`
	EntryHash     string `json:"entryHash"`
	CreatedAtMs   int64  `json:"createdAtMs"`
}

type AuditSink interface {
	Emit(ctx context.Context, rec AuditRecord)
}
