package governance

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"taskgrid/internal/platform/crypto"
	"taskgrid/internal/platform/db"
	"taskgrid/internal/platform/errs"
	"taskgrid/internal/platform/ext"
	"taskgrid/internal/platform/id"
	"taskgrid/internal/platform/ports"
	"taskgrid/internal/platform/reqctx"
)

const genesisAuditHash = "0000000000000000000000000000000000000000000000000000000000000000"

// Free-cloud default multi-tenant quotas (05-SaaS商业模式与多租户架构方案.md §5 & D08 §1.2).
var defaultQuotas = map[string]int{
	"workspaces":   10,
	"members":      20,
	"active_tasks": 5000,
	"pg_conns":     10,
	"webhooks":     5,
	"ical_feeds":   10,
}

// Credential redaction regexes (no start anchor so embedded secrets are always scrubbed, D08 §6.2).
var secretRedactionRe = regexp.MustCompile(`(?i)(tkg_key_[A-Za-z0-9]{8,}|tkg_ses_[A-Za-z0-9]{8,}|tkg_ics_[A-Za-z0-9]{8,}|tkg_cfm_[A-Za-z0-9]{8,}|tkg_inv_[A-Za-z0-9_-]{8,}|phg_key_[A-Za-z0-9]{8,}|tk_[A-Za-z0-9_-]{8,}|sk-[A-Za-z0-9_-]{8,}|whsec_[A-Za-z0-9_-]{8,}|Bearer\s+[A-Za-z0-9._-]{12,})`)

type tokenBucket struct {
	tokens     float64
	lastRefill time.Time
}

type rateShard struct {
	mu      sync.Mutex
	buckets map[string]*tokenBucket
}

// Metrics stores zero-dependency atomic operational counters for /metrics & /api/v1/internal/ops-summary (D08 §9.3).
type Metrics struct {
	HTTPRequestsTotal   atomic.Int64
	HTTP5xxTotal        atomic.Int64
	AuditAppendsTotal   atomic.Int64
	AuthRejectsTotal    atomic.Int64
	AIRequestsTotal     atomic.Int64
	AI402Total          atomic.Int64
	BridgePullsTotal    atomic.Int64
	BridgePushesTotal   atomic.Int64
	PDFExportsTotal     atomic.Int64
	WSActiveConnections atomic.Int64
}

// Service implements ports.QuotaGuard, ports.AuditLogger, ports.LeaseCoordinator, and Offboarding/Metrics.
type Service struct {
	db      *db.DB
	keyRing *crypto.KeyRing
	sink    ext.AuditSink
	shards  [64]rateShard
	metrics Metrics
	startAt time.Time
}

func NewService(database *db.DB, kr *crypto.KeyRing, sink ext.AuditSink) *Service {
	s := &Service{
		db:      database,
		keyRing: kr,
		sink:    sink,
		startAt: time.Now(),
	}
	for i := range s.shards {
		s.shards[i].buckets = make(map[string]*tokenBucket, 64)
	}
	return s
}

func (s *Service) Metrics() *Metrics {
	return &s.metrics
}

func (s *Service) RenderPrometheusMetrics() string {
	var sb strings.Builder
	uptime := int64(time.Since(s.startAt).Seconds())
	fmt.Fprintf(&sb, "# HELP taskgrid_uptime_seconds Process uptime in seconds\n# TYPE taskgrid_uptime_seconds gauge\ntaskgrid_uptime_seconds %d\n", uptime)
	fmt.Fprintf(&sb, "# TYPE tkg_http_requests_total counter\ntkg_http_requests_total %d\n", s.metrics.HTTPRequestsTotal.Load())
	fmt.Fprintf(&sb, "# TYPE tkg_http_5xx_total counter\ntkg_http_5xx_total %d\n", s.metrics.HTTP5xxTotal.Load())
	fmt.Fprintf(&sb, "# TYPE tkg_audit_appends_total counter\ntkg_audit_appends_total %d\n", s.metrics.AuditAppendsTotal.Load())
	fmt.Fprintf(&sb, "# TYPE tkg_auth_rejects_total counter\ntkg_auth_rejects_total %d\n", s.metrics.AuthRejectsTotal.Load())
	fmt.Fprintf(&sb, "# TYPE tkg_ai_requests_total counter\ntkg_ai_requests_total %d\n", s.metrics.AIRequestsTotal.Load())
	fmt.Fprintf(&sb, "# TYPE tkg_ai_402_total counter\ntkg_ai_402_total %d\n", s.metrics.AI402Total.Load())
	fmt.Fprintf(&sb, "# TYPE tkg_bridge_pulls_total counter\ntkg_bridge_pulls_total %d\n", s.metrics.BridgePullsTotal.Load())
	fmt.Fprintf(&sb, "# TYPE tkg_bridge_pushes_total counter\ntkg_bridge_pushes_total %d\n", s.metrics.BridgePushesTotal.Load())
	fmt.Fprintf(&sb, "# TYPE tkg_pdf_exports_total counter\ntkg_pdf_exports_total %d\n", s.metrics.PDFExportsTotal.Load())
	fmt.Fprintf(&sb, "# TYPE tkg_ws_active_connections gauge\ntkg_ws_active_connections %d\n", s.metrics.WSActiveConnections.Load())
	fmt.Fprintf(&sb, "# TYPE tkg_sqlite_busy_total counter\ntkg_sqlite_busy_total %d\n", s.db.SQLiteBusyCount())
	return sb.String()
}

// AllowRate enforces a 64-sharded in-memory token-bucket rate limiter (zero Redis dependency).
func (s *Service) AllowRate(bucketKey string, capacity, refillPerSec float64) (bool, int) {
	if capacity <= 0 || refillPerSec <= 0 {
		return true, 0
	}
	h := fnv.New32a()
	_, _ = h.Write([]byte(bucketKey))
	sh := &s.shards[h.Sum32()&63]

	now := time.Now()
	sh.mu.Lock()
	defer sh.mu.Unlock()

	if len(sh.buckets) >= 4096 {
		// Evict stale entries first, and hard-cap shard size to prevent O(N) lock convoy under burst attacks.
		evicted := 0
		for k, b := range sh.buckets {
			if now.Sub(b.lastRefill) > 5*time.Minute {
				delete(sh.buckets, k)
				evicted++
				if evicted >= 256 {
					break
				}
			}
		}
		if len(sh.buckets) >= 4096 {
			for k := range sh.buckets {
				delete(sh.buckets, k)
				evicted++
				if evicted >= 256 || len(sh.buckets) < 3840 {
					break
				}
			}
		}
	}
	b, ok := sh.buckets[bucketKey]
	if !ok {
		b = &tokenBucket{tokens: capacity, lastRefill: now}
		sh.buckets[bucketKey] = b
	}
	elapsed := now.Sub(b.lastRefill).Seconds()
	if elapsed > 0 {
		b.tokens += elapsed * refillPerSec
		if b.tokens > capacity {
			b.tokens = capacity
		}
		b.lastRefill = now
	}
	if b.tokens >= 1.0 {
		b.tokens -= 1.0
		return true, 0
	}
	waitSec := int((1.0-b.tokens)/refillPerSec) + 1
	if waitSec < 1 {
		waitSec = 1
	}
	return false, waitSec
}

// CheckQuotaTx checks multi-tenant limits for net-new creations (never blocks reads, completions, exports, or deletes).
func (s *Service) CheckQuotaTx(txCtx context.Context, tenantID, workspaceID, resource string, delta int) error {
	if delta <= 0 {
		return nil
	}
	limit, ok := defaultQuotas[resource]
	if !ok {
		return nil
	}
	ex := s.db.WriteExec(txCtx)
	var current int
	var err error
	switch resource {
	case "workspaces":
		if err = s.db.LockParentRow(txCtx, "tkg_tenants", tenantID, tenantID); err != nil {
			return err
		}
		err = ex.QueryRowContext(txCtx, `SELECT COUNT(*) FROM tkg_workspaces WHERE tenant_id = ? AND status = 'active'`, tenantID).Scan(&current)
	case "members":
		if err = s.db.LockParentRow(txCtx, "tkg_workspaces", tenantID, workspaceID); err != nil {
			return err
		}
		err = ex.QueryRowContext(txCtx, `SELECT COUNT(*) FROM tkg_workspace_members WHERE tenant_id = ? AND workspace_id = ? AND status = 'active'`, tenantID, workspaceID).Scan(&current)
	case "active_tasks":
		if err = s.db.LockParentRow(txCtx, "tkg_workspaces", tenantID, workspaceID); err != nil {
			return err
		}
		err = ex.QueryRowContext(txCtx, `SELECT COUNT(*) FROM tkg_tasks WHERE tenant_id = ? AND workspace_id = ? AND status != 'cancelled'`, tenantID, workspaceID).Scan(&current)
	case "pg_conns":
		if err = s.db.LockParentRow(txCtx, "tkg_tenants", tenantID, tenantID); err != nil {
			return err
		}
		err = ex.QueryRowContext(txCtx, `SELECT COUNT(*) FROM tkg_phasegrid_connections WHERE tenant_id = ?`, tenantID).Scan(&current)
	case "webhooks":
		if err = s.db.LockParentRow(txCtx, "tkg_workspaces", tenantID, workspaceID); err != nil {
			return err
		}
		err = ex.QueryRowContext(txCtx, `SELECT COUNT(*) FROM tkg_webhooks WHERE tenant_id = ? AND workspace_id = ? AND is_enabled = 1`, tenantID, workspaceID).Scan(&current)
	case "ical_feeds":
		if err = s.db.LockParentRow(txCtx, "tkg_workspaces", tenantID, workspaceID); err != nil {
			return err
		}
		err = ex.QueryRowContext(txCtx, `SELECT COUNT(*) FROM tkg_ical_feeds WHERE tenant_id = ? AND workspace_id = ? AND feed_status = 'active'`, tenantID, workspaceID).Scan(&current)
	}
	if err != nil {
		return err
	}
	if current+delta > limit {
		return errs.New(403, "TKG_GOV_QUOTA_EXCEEDED", "TENANT_QUOTA_LIMIT",
			fmt.Sprintf("当前空间 %s 数量已达配额上限 (%d)", resource, limit), false).
			WithDetail("resource", resource).
			WithDetail("current", current).
			WithDetail("limit", limit)
	}
	return nil
}

// RedactAuditDetail scrubs sensitive tokens anywhere inside audit JSON payloads (D08 §6.2).
func RedactAuditDetail(raw map[string]any) string {
	if len(raw) == 0 {
		return "{}"
	}
	b, err := json.Marshal(raw)
	if err != nil {
		return "{}"
	}
	return secretRedactionRe.ReplaceAllString(string(b), "[REDACTED]")
}

func (s *Service) computeAuditMAC(tenantID, workspaceID string, seqNo int64, prevHash, auditID, action, actorUserID, actorKeyID, targetType, targetID, clientIP, detailJSON string, nowMs int64) string {
	canonical := fmt.Sprintf("v1|%s|%s|%d|%s|%s|%s|%s|%s|%s|%s|%s|%s|%d",
		tenantID, workspaceID, seqNo, prevHash, auditID, action, actorUserID, actorKeyID, targetType, targetID, clientIP, detailJSON, nowMs)
	mac := hmac.New(sha256.New, s.keyRing.AuditMACKey())
	mac.Write([]byte(canonical))
	return hex.EncodeToString(mac.Sum(nil))
}

// AppendInTx appends a keyed HMAC-SHA256 chained audit record as the FINAL step of an active write transaction.
func (s *Service) AppendInTx(txCtx context.Context, cmd ports.AuditAppendCmd) error {
	nowMs := cmd.NowMs
	if nowMs <= 0 {
		nowMs = time.Now().UnixMilli()
	}
	seq, prevHash, err := s.db.LockAndReadAuditHead(txCtx, cmd.TenantID, genesisAuditHash, nowMs)
	if err != nil {
		return err
	}
	nextSeq := seq + 1
	auditID := id.MustNew(id.PrefixAuditLog)
	detailJSON := RedactAuditDetail(cmd.Detail)
	entryHash := s.computeAuditMAC(cmd.TenantID, cmd.WorkspaceID, nextSeq, prevHash, auditID,
		cmd.Action, cmd.ActorUserID, cmd.ActorKeyID, cmd.TargetType, cmd.TargetID, cmd.ClientIP, detailJSON, nowMs)

	var wsArg, actorArg, keyArg any
	if cmd.WorkspaceID != "" {
		wsArg = cmd.WorkspaceID
	}
	if cmd.ActorUserID != "" {
		actorArg = cmd.ActorUserID
	}
	if cmd.ActorKeyID != "" {
		keyArg = cmd.ActorKeyID
	}

	ex := s.db.WriteExec(txCtx)
	_, err = ex.ExecContext(txCtx,
		`INSERT INTO tkg_audit_logs
		 (id, tenant_id, workspace_id, seq_no, action, actor_user_id, actor_key_id, target_type, target_id, client_ip, detail_json, prev_hash, entry_hash, created_at_ms)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		auditID, cmd.TenantID, wsArg, nextSeq, cmd.Action, actorArg, keyArg, cmd.TargetType, cmd.TargetID, cmd.ClientIP, detailJSON, prevHash, entryHash, nowMs,
	)
	if err != nil {
		return err
	}
	_, err = ex.ExecContext(txCtx,
		`UPDATE tkg_audit_heads SET last_seq_no = ?, last_entry_hash = ?, updated_at_ms = ? WHERE tenant_id = ?`,
		nextSeq, entryHash, nowMs, cmd.TenantID,
	)
	if err != nil {
		return err
	}
	s.metrics.AuditAppendsTotal.Add(1)
	if s.sink != nil {
		s.sink.Emit(txCtx, ext.AuditRecord{
			ID: auditID, TenantID: cmd.TenantID, WorkspaceID: cmd.WorkspaceID, SeqNo: nextSeq,
			Action: cmd.Action, ActorUserID: cmd.ActorUserID, ActorKeyID: cmd.ActorKeyID,
			TargetType: cmd.TargetType, TargetID: cmd.TargetID, ClientIP: cmd.ClientIP,
			DetailJSON: detailJSON, PrevHash: prevHash, EntryHash: entryHash, CreatedAtMs: nowMs,
		})
	}
	return nil
}

type AuditLogDTO struct {
	ID          string `json:"id"`
	SeqNo       int64  `json:"seqNo"`
	Action      string `json:"action"`
	ActorUserID string `json:"actorUserId"`
	TargetType  string `json:"targetType"`
	TargetID    string `json:"targetId"`
	ClientIP    string `json:"clientIp"`
	DetailJSON  string `json:"detailJson"`
	EntryHash   string `json:"entryHash"`
	CreatedAtMs int64  `json:"createdAtMs"`
}

// VerifyAndListAuditLogs verifies the tenant's full HMAC audit chain and returns workspace-scoped audit entries.
func (s *Service) VerifyAndListAuditLogs(ctx context.Context, tenantID, workspaceID string, limit int) ([]AuditLogDTO, bool, error) {
	if limit <= 0 || limit > 200 {
		limit = 100
	}
	// Verify unbroken cryptographic chain across tenant
	rows, err := s.db.ReadExec(ctx).QueryContext(ctx,
		`SELECT id, COALESCE(workspace_id,''), seq_no, action, COALESCE(actor_user_id,''), COALESCE(actor_key_id,''),
		        target_type, target_id, client_ip, detail_json, prev_hash, entry_hash, created_at_ms
		 FROM tkg_audit_logs WHERE tenant_id = ? ORDER BY seq_no ASC`,
		tenantID,
	)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()

	chainIntact := true
	expectedPrev := genesisAuditHash
	var expectedSeq int64
	// Bounded ring buffer keeps memory O(limit) even when verifying 100k+ tenant audit rows.
	ring := make([]AuditLogDTO, limit)
	ringPos := 0
	ringCount := 0

	for rows.Next() {
		var r AuditLogDTO
		var wsID, keyID, prevH string
		if err := rows.Scan(&r.ID, &wsID, &r.SeqNo, &r.Action, &r.ActorUserID, &keyID,
			&r.TargetType, &r.TargetID, &r.ClientIP, &r.DetailJSON, &prevH, &r.EntryHash, &r.CreatedAtMs); err != nil {
			return nil, false, err
		}
		expectedSeq++
		wantHash := s.computeAuditMAC(tenantID, wsID, r.SeqNo, prevH, r.ID, r.Action, r.ActorUserID, keyID, r.TargetType, r.TargetID, r.ClientIP, r.DetailJSON, r.CreatedAtMs)
		if r.SeqNo != expectedSeq || prevH != expectedPrev || !hmac.Equal([]byte(r.EntryHash), []byte(wantHash)) {
			chainIntact = false
		}
		expectedPrev = r.EntryHash
		if workspaceID == "" || wsID == workspaceID {
			ring[ringPos] = r
			ringPos = (ringPos + 1) % limit
			if ringCount < limit {
				ringCount++
			}
		}
	}
	if err := rows.Err(); err != nil {
		return nil, false, err
	}
	wsLogs := make([]AuditLogDTO, 0, ringCount)
	for i := range ringCount {
		idx := (ringPos - 1 - i + limit) % limit
		wsLogs = append(wsLogs, ring[idx])
	}
	return wsLogs, chainIntact, nil
}

// AcquireOrRenew implements ports.LeaseCoordinator via tkg_job_leases.
func (s *Service) AcquireOrRenew(ctx context.Context, jobName, holderID string, ttlMs, nowMs int64) (bool, int64, error) {
	if nowMs <= 0 {
		nowMs = time.Now().UnixMilli()
	}
	expiresAt := nowMs + ttlMs
	var acquired bool
	var epoch int64
	err := s.db.RunInTx(ctx, func(txCtx context.Context) error {
		ex := s.db.WriteExec(txCtx)
		var curHolder string
		var curExp, curEpoch int64
		selectQ := `SELECT holder_id, leased_until_ms, fencing_epoch FROM tkg_job_leases WHERE job_name = ?`
		if s.db.Driver() == db.DriverMySQL {
			selectQ += ` FOR UPDATE`
		}
		err := ex.QueryRowContext(txCtx, selectQ, jobName).
			Scan(&curHolder, &curExp, &curEpoch)
		if errors.Is(err, sql.ErrNoRows) {
			// Insert new lease row
			_, insErr := ex.ExecContext(txCtx,
				`INSERT INTO tkg_job_leases (job_name, holder_id, leased_until_ms, fencing_epoch, updated_at_ms) VALUES (?, ?, ?, 1, ?)`,
				jobName, holderID, expiresAt, nowMs,
			)
			if insErr != nil {
				if db.IsUniqueViolation(insErr) {
					acquired = false
					return nil
				}
				return insErr
			}
			acquired = true
			epoch = 1
			return nil
		}
		if err != nil {
			return err
		}
		if curHolder == holderID || curExp <= nowMs {
			nextEpoch := curEpoch + 1
			_, upErr := ex.ExecContext(txCtx,
				`UPDATE tkg_job_leases SET holder_id = ?, leased_until_ms = ?, fencing_epoch = ?, updated_at_ms = ? WHERE job_name = ?`,
				holderID, expiresAt, nextEpoch, nowMs, jobName,
			)
			if upErr != nil {
				return upErr
			}
			acquired = true
			epoch = nextEpoch
		}
		return nil
	})
	return acquired, epoch, err
}

// OffboardingHooks allows governance to execute atomic team-only handover strictly via ports without importing sibling service packages.
type OffboardingHooks struct {
	Auth           ports.Authenticator
	Confirm        ports.ConfirmVerifier
	Bridge         ports.PhaseGridBridge
	Room           ports.RoomBroadcaster
	ReassignTeamTx func(txCtx context.Context, tenantID, workspaceID, departingUserID, targetUserID string, nowMs int64) (tasksMoved int64, listsMoved int64, err error)
	RevokeICalTx   func(txCtx context.Context, tenantID, workspaceID, departingUserID string, nowMs int64) error
}

type OffboardingResult struct {
	TransferID            string `json:"transferId"`
	TransferredTasksCount int64  `json:"transferredTasksCount"`
	TransferredListsCount int64  `json:"transferredListsCount"`
	TransferredConnsCount int64  `json:"transferredConnsCount"`
	PrivateVaultUntouched bool   `json:"privateVaultUntouched"`
}

// ExecuteOffboarding performs L3 atomic team-only asset handover, revoking departing member credentials and WS sessions
// while NEVER reading, counting, or touching any visibility='private' rows (D08 §6.1).
func (s *Service) ExecuteOffboarding(ctx context.Context, rc reqctx.RequestContext, hooks OffboardingHooks, departingUserID, targetUserID, confirmToken string) (*OffboardingResult, error) {
	if rc.PrincipalType != reqctx.PrincipalUserSession {
		return nil, errs.New(403, "TKG_AUTH_FORBIDDEN", "HUMAN_SESSION_REQUIRED", "离职交接必须在浏览器登录会话中确认执行", false)
	}
	if rc.Role != reqctx.RoleOwner && rc.Role != reqctx.RoleAdmin {
		return nil, errs.New(403, "TKG_AUTH_FORBIDDEN", "WORKSPACE_ADMIN_REQUIRED", "仅空间管理员可执行成员离职交接", false)
	}
	if departingUserID == "" || targetUserID == "" || departingUserID == targetUserID {
		return nil, errs.New(422, "TKG_GOV_INVALID_INPUT", "INVALID_HANDOVER_USERS", "离职成员与接替成员必须有效且不可相同", false)
	}
	if confirmToken == "" {
		return nil, errs.New(428, "TKG_AUTH_CONFIRM_REQUIRED", "L3_CONFIRM_REQUIRED", "高危离职交接操作需要一次性确认令牌", false)
	}

	paramsHash := crypto.ComputeConfirmParamsHash("governance.offboarding.execute", rc.WorkspaceID, departingUserID, map[string]string{
		"departingUserId": departingUserID,
		"targetUserId":    targetUserID,
	})
	nowMs := time.Now().UnixMilli()
	out := &OffboardingResult{
		TransferID:            id.MustNew(id.PrefixOffboardingTransfer),
		PrivateVaultUntouched: true,
	}

	err := s.db.RunInTx(ctx, func(txCtx context.Context) error {
		if err := s.db.LockParentRow(txCtx, "tkg_workspaces", rc.TenantID, rc.WorkspaceID); err != nil {
			return err
		}
		ex := s.db.WriteExec(txCtx)
		var depRole string
		if err := ex.QueryRowContext(txCtx,
			`SELECT role FROM tkg_workspace_members WHERE tenant_id = ? AND workspace_id = ? AND user_id = ? AND status = 'active'`,
			rc.TenantID, rc.WorkspaceID, departingUserID,
		).Scan(&depRole); err != nil {
			return errs.New(404, "TKG_AUTH_MEMBER_NOT_FOUND", "DEPARTING_MEMBER_NOT_FOUND", "离职成员不在当前空间活跃成员名单中", false)
		}
		if depRole == reqctx.RoleOwner && rc.Role != reqctx.RoleOwner {
			return errs.New(403, "TKG_AUTH_FORBIDDEN", "OWNER_PROTECTED", "仅团队所有者可操作其他所有者的离职交接", false)
		}
		var targetActive int
		if err := ex.QueryRowContext(txCtx,
			`SELECT COUNT(*) FROM tkg_workspace_members WHERE tenant_id = ? AND workspace_id = ? AND user_id = ? AND status = 'active'`,
			rc.TenantID, rc.WorkspaceID, targetUserID,
		).Scan(&targetActive); err != nil || targetActive == 0 {
			return errs.New(422, "TKG_GOV_INVALID_INPUT", "TARGET_MEMBER_NOT_ACTIVE", "接替负责人必须是当前工作空间的活跃成员", false)
		}
		tokenHash, err := hooks.Confirm.VerifyAndConsumeL3(txCtx, rc, confirmToken, "governance.offboarding.execute", departingUserID, paramsHash)
		if err != nil {
			return err
		}
		if err := hooks.Auth.OffboardMemberTx(txCtx, rc.TenantID, rc.WorkspaceID, departingUserID, nowMs); err != nil {
			return err
		}
		if hooks.ReassignTeamTx != nil {
			tMoved, lMoved, err := hooks.ReassignTeamTx(txCtx, rc.TenantID, rc.WorkspaceID, departingUserID, targetUserID, nowMs)
			if err != nil {
				return err
			}
			out.TransferredTasksCount = tMoved
			out.TransferredListsCount = lMoved
		}
		if hooks.RevokeICalTx != nil {
			if err := hooks.RevokeICalTx(txCtx, rc.TenantID, rc.WorkspaceID, departingUserID, nowMs); err != nil {
				return err
			}
		}
		if hooks.Bridge != nil {
			cMoved, err := hooks.Bridge.TransferOrDisableMemberConnectionsTx(txCtx, rc.TenantID, rc.WorkspaceID, departingUserID, targetUserID, nowMs)
			if err != nil {
				return err
			}
			out.TransferredConnsCount = cMoved
		}

		summaryJSON, _ := json.Marshal(map[string]any{
			"transferredTasksCount": out.TransferredTasksCount,
			"transferredListsCount": out.TransferredListsCount,
			"transferredConnsCount": out.TransferredConnsCount,
			"privateVaultUntouched": true,
		})
		_, err = ex.ExecContext(txCtx,
			`INSERT INTO tkg_offboarding_transfers
			 (id, tenant_id, workspace_id, departing_user_id, target_user_id, actor_user_id, confirm_token_hash,
			  transferred_tasks_count, transferred_lists_count, transferred_pg_links_count, private_vault_untouched, summary_json, created_at_ms)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 1, ?, ?)`,
			out.TransferID, rc.TenantID, rc.WorkspaceID, departingUserID, targetUserID, rc.ActorID, tokenHash,
			out.TransferredTasksCount, out.TransferredListsCount, out.TransferredConnsCount, string(summaryJSON), nowMs,
		)
		if err != nil {
			return err
		}

		// Final step in write tx: append keyed HMAC audit log
		return s.AppendInTx(txCtx, ports.AuditAppendCmd{
			TenantID: rc.TenantID, WorkspaceID: rc.WorkspaceID, Action: "governance.offboarding.execute",
			ActorUserID: rc.ActorID, TargetType: "user", TargetID: departingUserID, ClientIP: rc.ClientIP,
			Detail: map[string]any{
				"transferId":            out.TransferID,
				"targetUserId":          targetUserID,
				"transferredTasksCount": out.TransferredTasksCount,
				"transferredListsCount": out.TransferredListsCount,
				"privateVaultUntouched": true,
			},
			NowMs: nowMs,
		})
	})
	if err != nil {
		return nil, err
	}

	// Post-commit < 5ms local WS eviction
	if hooks.Room != nil {
		hooks.Room.RevokePrincipal(rc.TenantID, rc.WorkspaceID, departingUserID, "", 4403, "member_offboarded")
	}
	return out, nil
}
