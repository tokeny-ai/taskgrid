package ports

import (
	"context"

	"taskgrid/internal/platform/reqctx"
)

// TokenyGatewayCred holds the ephemeral decrypted per-user Tokeny gateway credential (never serialized to frontend).
type TokenyGatewayCred struct {
	APIKey         string
	KeyLast4       string
	GatewayBaseURL string
	RechargeURL    string
}

type WorkspaceSummaryDTO struct {
	ID               string `json:"id"`
	Slug             string `json:"slug"`
	Name             string `json:"name"`
	Kind             string `json:"kind"`
	Role             string `json:"role"`
	MemberCount      int    `json:"memberCount"`
	Timezone         string `json:"timezone"`
	DailyCapacityMin int    `json:"dailyCapacityMin"`
	WorkdayStartTick int16  `json:"workdayStartTick"`
	WorkdayEndTick   int16  `json:"workdayEndTick"`
	BreakStartTick   int16  `json:"breakStartTick"`
	BreakEndTick     int16  `json:"breakEndTick"`
	IsDefault        bool   `json:"isDefault"`
	Rev              int64  `json:"rev"`
	ACLRev           int64  `json:"aclRev"`
}

type MemberDTO struct {
	UserID       string `json:"userId"`
	DisplayName  string `json:"displayName"`
	EmailDisplay string `json:"emailDisplay"`
	AvatarURL    string `json:"avatarUrl"`
	Role         string `json:"role"`
	Status       string `json:"status"`
	JoinedAtMs   int64  `json:"joinedAtMs"`
}

type UserSearchItemDTO struct {
	ID            string `json:"id"`
	DisplayName   string `json:"displayName"`
	EmailDisplay  string `json:"emailDisplay"`
	AvatarURL     string `json:"avatarUrl"`
	AvatarInitial string `json:"avatarInitial"`
	MemberRole    string `json:"memberRole,omitempty"`
}

type InviteLinkDTO struct {
	ID              string `json:"id"`
	WorkspaceID     string `json:"workspaceId"`
	Role            string `json:"role"`
	CreatedByUserID string `json:"createdByUserId"`
	MaxUses         int    `json:"maxUses"`
	UseCount        int    `json:"useCount"`
	ExpiresAtMs     *int64 `json:"expiresAtMs"`
	Revoked         bool   `json:"revoked"`
	CreatedAtMs     int64  `json:"createdAtMs"`
	Token           string `json:"token,omitempty"`
}

type InviteLinkPreviewDTO struct {
	WorkspaceID   string `json:"workspaceId"`
	WorkspaceName string `json:"workspaceName"`
	InviterName   string `json:"inviterName"`
	Role          string `json:"role"`
	ExpiresAtMs   *int64 `json:"expiresAtMs"`
	AlreadyMember bool   `json:"alreadyMember"`
}

type JoinInviteLinkResultDTO struct {
	WorkspaceID   string `json:"workspaceId"`
	WorkspaceName string `json:"workspaceName"`
	Role          string `json:"role"`
	AlreadyMember bool   `json:"alreadyMember"`
}

// Authenticator provides cross-service auth, Tokeny credential resolution, and offboarding hooks (D01).
type Authenticator interface {
	AuthenticateHTTP(ctx context.Context, sessionToken, bearerToken, clientIP string) (reqctx.RequestContext, error)
	AuthorizeWorkspace(ctx context.Context, rc reqctx.RequestContext, workspaceID, requiredScope string) (reqctx.RequestContext, error)
	ResolveTokenyGatewayCredential(ctx context.Context, tenantID, userID string) (*TokenyGatewayCred, error)
	ListWorkspaceMembers(ctx context.Context, tenantID, workspaceID string) ([]MemberDTO, error)
	GetWorkspaceMeta(ctx context.Context, tenantID, workspaceID string) (*WorkspaceSummaryDTO, error)
	OffboardMemberTx(txCtx context.Context, tenantID, workspaceID, departingUserID string, nowMs int64) error
}

// ConfirmVerifier verifies and atomically consumes L3 confirm tokens inside an active write transaction (D01).
type ConfirmVerifier interface {
	VerifyAndConsumeL3(txCtx context.Context, rc reqctx.RequestContext, rawToken, action, targetID, canonicalParamsHash string) (tokenHash string, err error)
}

type UndoCommand struct {
	OpID          string         `json:"opId"`
	Kind          string         `json:"kind"` // task.patch | checklist.toggle | timeblock.move | ai.compound
	TargetID      string         `json:"targetId"`
	FieldKey      string         `json:"fieldKey,omitempty"`
	ForwardHLCStr string         `json:"forwardHlcStr"`
	PrevValue     any            `json:"prevValue,omitempty"`
	NextValue     any            `json:"nextValue,omitempty"`
	SubSteps      []UndoCommand  `json:"subSteps,omitempty"`
}

type RoomEvent struct {
	TenantID      string       `json:"tenantId"`
	WorkspaceID   string       `json:"workspaceId"`
	Visibility    string       `json:"visibility"` // "team" | "private"
	OwnerUserID   string       `json:"ownerUserId,omitempty"`
	ActorUserID   string       `json:"actorUserId,omitempty"`
	TeamRev       int64        `json:"teamRev"`
	HLCStr        string       `json:"hlcStr"`
	EventType     string       `json:"eventType"`
	Payload       any          `json:"payload"`
	UndoCmd       *UndoCommand `json:"-"`
}

// RoomBroadcaster manages realtime WebSocket fanout with strict private-unicast vs team-broadcast isolation (D04).
type RoomBroadcaster interface {
	Publish(ev RoomEvent)
	RevokePrincipal(tenantID, workspaceID, userID, keyID string, closeCode int, reason string)
}

// QuotaGuard enforces multi-tenant resource quotas & rate limits (D08).
type QuotaGuard interface {
	CheckQuotaTx(txCtx context.Context, tenantID, workspaceID, resource string, delta int) error
	AllowRate(bucketKey string, capacity, refillPerSec float64) (allowed bool, retryAfterSec int)
}

type AuditAppendCmd struct {
	TenantID    string
	WorkspaceID string
	Action      string
	ActorUserID string
	ActorKeyID  string
	TargetType  string
	TargetID    string
	ClientIP    string
	Detail      map[string]any
	NowMs       int64
}

// AuditLogger appends HMAC-SHA256 chained immutable audit records as the final step of a write transaction (D08).
type AuditLogger interface {
	AppendInTx(txCtx context.Context, cmd AuditAppendCmd) error
}

// LeaseCoordinator serializes background periodic workers across stateless replicas via tkg_job_leases (D08).
type LeaseCoordinator interface {
	AcquireOrRenew(ctx context.Context, jobName, holderID string, ttlMs, nowMs int64) (acquired bool, epoch int64, err error)
}

type ControlledTaskMutation struct {
	TenantID       string
	WorkspaceID    string
	LocalTaskID    string
	MutationOrigin string
	NowMs          int64
}

type PhaseGridBadgeInfo struct {
	LinkID             string `json:"linkId"`
	ConnectionID       string `json:"connectionId"`
	RemoteProjectID    string `json:"remoteProjectId"`
	RemoteProjectCode  string `json:"remoteProjectCode"`
	RemoteProjectName  string `json:"remoteProjectName"`
	RemoteTaskID       string `json:"remoteTaskId"`
	RemoteBreadcrumb   string `json:"remoteBreadcrumb"`
	RemoteStatus       string `json:"remoteStatus"`
	RemoteProgressPct  int    `json:"remoteProgressPct"`
	RemoteIsCritical   bool   `json:"remoteIsCritical"`
	SyncState          string `json:"syncState"`
}

// PhaseGridBridge connects TaskGrid tasks with PhaseGrid WBS leaf tasks (D05).
type PhaseGridBridge interface {
	MarkOutboundDirtyInTx(txCtx context.Context, mut ControlledTaskMutation) error
	NotifyOutboundFlush(tenantID, localTaskID string)
	HasActiveLinkTx(txCtx context.Context, tenantID, workspaceID, localTaskID string) (bool, error)
	GetActiveTaskLinksByIDs(ctx context.Context, rc reqctx.RequestContext, taskIDs []string) (map[string]PhaseGridBadgeInfo, error)
	ListActiveLeafCandidates(ctx context.Context, rc reqctx.RequestContext, limit int) ([]PhaseGridBadgeInfo, error)
	TransferOrDisableMemberConnectionsTx(txCtx context.Context, tenantID, workspaceID, departingUserID, targetUserID string, nowMs int64) (int64, error)
}

type WebhookEvent struct {
	TenantID    string
	WorkspaceID string
	EventType   string
	Visibility  string
	Payload     map[string]any
	NowMs       int64
}

type WebhookDispatcher interface {
	EnqueueTeamEvent(ctx context.Context, ev WebhookEvent)
}
