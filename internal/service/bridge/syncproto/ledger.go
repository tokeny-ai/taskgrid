package syncproto

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strconv"
	"strings"
)

// Frozen mutation_origin enums (TKG-DOC-03 §4.1 & D05 §6.3).
const (
	OriginLocalUser        = "local_user"
	OriginLocalAIConfirmed = "local_ai_confirmed"
	OriginRemotePhaseGrid  = "remote_phasegrid"
	OriginSystemRecurrence = "system_recurrence"
)

// Frozen link.sync_state enums (TKG-DOC-03 §4.1 & D05 §3.3).
const (
	SyncStateActive                = "active"
	SyncStateRemoteSummaryReadonly = "remote_summary_readonly"
	SyncStateRemoteProjectReadonly = "remote_project_readonly"
	SyncStateRemoteDeleted         = "remote_deleted"
	SyncStateConflictPending       = "conflict_pending"
	SyncStateAuthError             = "auth_error"
)

// Frozen TaskGrid 6-state task.status enums (TKG-DOC-03 §4.1).
const (
	LocalStatusTriage    = "triage"
	LocalStatusTodo      = "todo"
	LocalStatusDoing     = "doing"
	LocalStatusBlocked   = "blocked"
	LocalStatusDone      = "done"
	LocalStatusCancelled = "cancelled"
)

// CanonicalSyncDigest computes the Origin Mutation Ledger SHA-256 digest of controlled sync fields.
//
// CRITICAL INVARIANT (D05 §6.3.1 & §11.1 G4):
// PhaseGrid `repo_internal.go` L1031 clears `blocked_reason = ""` whenever a task leaves `"blocked"`
// (for example, Hop 1 `blocked -> in_progress` of a 2-hop `blocked -> in_progress -> done` transition).
// Therefore the very first line MUST clear `blockedReason` when `phgStatus != "blocked"` so Hop 1's
// expected digest matches PhaseGrid's Hop 1 webhook echo 100%!
func CanonicalSyncDigest(phgStatus string, pct int, blockedReason string) string {
	if phgStatus != PhgStatusBlocked {
		blockedReason = ""
	} else {
		blockedReason = strings.TrimSpace(blockedReason)
	}
	var stackBuf [256]byte
	buf := stackBuf[:0]
	buf = append(buf, "v1|status="...)
	buf = append(buf, phgStatus...)
	buf = append(buf, "|pct="...)
	buf = strconv.AppendInt(buf, int64(pct), 10)
	buf = append(buf, "|blk="...)
	buf = append(buf, blockedReason...)
	sum := sha256.Sum256(buf)
	var hexOut [64]byte
	hex.Encode(hexOut[:], sum[:])
	return string(hexOut[:])
}

// NormalizeBlockedReason clears blockedReason whenever phgStatus is not "blocked".
func NormalizeBlockedReason(phgStatus, blockedReason string) string {
	if phgStatus != PhgStatusBlocked {
		return ""
	}
	return strings.TrimSpace(blockedReason)
}

// ShouldEnqueueOutbound enforces the Outbox hard guard (D05 §1.3 & §6.3.1):
// ONLY `local_user` and `local_ai_confirmed` mutations on an `active` link (and non-triage local status)
// may ever set `pending_push_dirty = 1` and trigger outbound PhaseGrid PATCH requests.
func ShouldEnqueueOutbound(mutationOrigin, syncState, localStatus string) bool {
	if syncState != SyncStateActive {
		return false
	}
	if mutationOrigin != OriginLocalUser && mutationOrigin != OriginLocalAIConfirmed {
		return false
	}
	if localStatus == LocalStatusTriage {
		return false
	}
	return true
}

// SyncBaseState is serialized into `tkg_phasegrid_task_links.base_state_json` as the common 3-Way Merge ancestor.
type SyncBaseState struct {
	LocalStatus   string `json:"localStatus"`
	RemoteStatus  string `json:"remoteStatus"`
	ProgressPct   int    `json:"progressPct"`
	BlockedReason string `json:"blockedReason"`
}

func ParseBaseState(rawJSON string) SyncBaseState {
	var b SyncBaseState
	if rawJSON != "" && rawJSON != "{}" {
		_ = json.Unmarshal([]byte(rawJSON), &b)
	}
	if b.RemoteStatus == "" {
		b.RemoteStatus = PhgStatusTodo
	}
	if b.LocalStatus == "" {
		b.LocalStatus = MapPhgToLocalStatus(b.RemoteStatus)
	}
	return b
}

func (b SyncBaseState) MustJSON() string {
	raw, _ := json.Marshal(b)
	return string(raw)
}

// LinkLedgerState represents the persisted `tkg_phasegrid_task_links` sync & anti-ping-pong ledger row.
type LinkLedgerState struct {
	LinkID                 string
	ConnectionID           string
	LocalTaskID            string
	RemoteProjectID        string
	RemoteTaskID           string
	RemoteWBSCode          string
	RemoteWBSBreadcrumb    string
	RemoteStatus           string
	RemoteProgressPct      int
	RemoteStartSlot        int
	RemoteEndSlot          int
	RemoteIsCritical       int
	RemoteIsSummary        int
	SyncState              string
	LastKnownRemoteRev      int64
	LastPushedRemoteRev     int64
	LastPushedDigestSHA256  string
	InFlightExpectedDigests []string // Pre-registered before Hop 1 PATCH so racing intermediate webhooks are absorbed!
	PendingPushDirty        bool
	BaseStateJSON           string
}

// LocalTaskView represents the TaskGrid local task state participating in bidirectional sync.
type LocalTaskView struct {
	TaskID         string
	Title          string
	Status         string // 6-state TaskGrid status
	ProgressPct    int    // 0..100
	BlockedReason  string
	DueAtMs        int64
	MutationOrigin string
}

// ConflictDraft captures `base / local / remote` snapshots when concurrent edits collide on the same controlled field.
type ConflictDraft struct {
	LinkID            string   `json:"linkId"`
	LocalTaskID       string   `json:"localTaskId"`
	RemoteRev         int64    `json:"remoteRev"`
	ConflictFields    []string `json:"conflictFields"`
	ConflictFieldsCSV string   `json:"conflictFieldsCsv"`
	BaseStateJSON     string   `json:"baseStateJson"`
	LocalPatchJSON    string   `json:"localPatchJson"`
	RemoteStateJSON   string   `json:"remoteStateJson"`
}

// InboundReconcileOutcome summarizes the deterministic result of reconciling one remote PhaseGrid task snapshot row.
type InboundReconcileOutcome struct {
	EchoAbsorbed     bool
	ReadonlyFrozen   bool
	NewSyncState     string
	LocalTaskUpdated bool
	UpdatedLocalTask LocalTaskView // Guaranteed MutationOrigin == "remote_phasegrid" when LocalTaskUpdated == true
	Conflict         *ConflictDraft
}

// IsEchoFromLedger checks whether an inbound snapshot state is an echo of TaskGrid's own previous outbound PATCH
// (even though PhaseGrid webhooks carry no `keyId` and share the human user's `actorId`).
func IsEchoFromLedger(remoteRev int64, remoteDigest string, link *LinkLedgerState) bool {
	if link == nil {
		return false
	}
	for _, d := range link.InFlightExpectedDigests {
		if d != "" && d == remoteDigest {
			return true
		}
	}
	if link.LastPushedRemoteRev > 0 && remoteRev <= link.LastPushedRemoteRev && !link.PendingPushDirty {
		return true
	}
	if !link.PendingPushDirty && link.LastPushedDigestSHA256 != "" && remoteDigest == link.LastPushedDigestSHA256 {
		return true
	}
	return false
}

// ReconcileInboundTask executes the Origin Mutation Ledger echo filter, Leaf-to-Summary / Archived Project
// terminal readonly guards, and `base_state_json` field-level 3-Way Merge (D05 §6.2 & §6.3).
func ReconcileInboundTask(
	link *LinkLedgerState,
	local *LocalTaskView,
	remote *DecodedPhgTask,
	remoteExists bool,
	remoteProjectStatus string,
	remoteRev int64,
) InboundReconcileOutcome {
	// Case 1: Remote leaf task deleted in PhaseGrid -> freeze readonly & preserve user's local task/checklists/notes!
	if !remoteExists || remote == nil {
		changed := link.SyncState != SyncStateRemoteDeleted
		link.SyncState = SyncStateRemoteDeleted
		link.PendingPushDirty = false
		link.LastKnownRemoteRev = remoteRev
		return InboundReconcileOutcome{
			ReadonlyFrozen: changed,
			NewSyncState:   SyncStateRemoteDeleted,
		}
	}

	// Always refresh read-only macroscopic projection fields from PhaseGrid.
	link.RemoteWBSCode = remote.WBSCode
	link.RemoteWBSBreadcrumb = remote.WBSBreadcrumb
	link.RemoteStartSlot = remote.StartSlot
	link.RemoteEndSlot = remote.EndSlot
	link.RemoteIsCritical = remote.IsCritical
	link.RemoteIsSummary = remote.IsSummary

	// Case 2: Dynamic Leaf-to-Summary promotion ("叶升父": isSummary 0 -> 1) -> terminal readonly freeze, 0 dead-letter retries!
	if remote.IsSummary == 1 {
		link.SyncState = SyncStateRemoteSummaryReadonly
		link.PendingPushDirty = false
		link.RemoteStatus = remote.Status
		link.RemoteProgressPct = remote.ProgressPct
		link.LastKnownRemoteRev = remoteRev
		return InboundReconcileOutcome{
			ReadonlyFrozen: true,
			NewSyncState:   SyncStateRemoteSummaryReadonly,
		}
	}

	// Case 3: Remote project completed or archived -> terminal readonly freeze, 0 dead-letter retries!
	if remoteProjectStatus == "completed" || remoteProjectStatus == "archived" {
		link.SyncState = SyncStateRemoteProjectReadonly
		link.PendingPushDirty = false
		link.RemoteStatus = remote.Status
		link.RemoteProgressPct = remote.ProgressPct
		link.LastKnownRemoteRev = remoteRev
		return InboundReconcileOutcome{
			ReadonlyFrozen: true,
			NewSyncState:   SyncStateRemoteProjectReadonly,
		}
	}

	// Auto-unfreeze if remote summary children were removed (back to isSummary==0) or archived project reopened.
	if link.SyncState == SyncStateRemoteSummaryReadonly || link.SyncState == SyncStateRemoteProjectReadonly {
		link.SyncState = SyncStateActive
	}

	// If link is already awaiting human conflict resolution, only refresh remote projection without overwriting conflict.
	if link.SyncState == SyncStateConflictPending {
		link.RemoteStatus = remote.Status
		link.RemoteProgressPct = remote.ProgressPct
		link.LastKnownRemoteRev = remoteRev
		return InboundReconcileOutcome{NewSyncState: SyncStateConflictPending}
	}

	remoteDigest := CanonicalSyncDigest(remote.Status, remote.ProgressPct, remote.BlockedReason)

	dueMs := PhaseGridEndSlotToDueAtMs(remote.StartSlot, remote.EndSlot)

	// Case 4: Origin Mutation Ledger absorbs our own echo (including racing intermediate Hop 1 webhooks!).
	// Even when controlled fields echo, if remoteRev advanced and Title/DueAtMs changed remotely, still refresh projections!
	if link.LastPushedRemoteRev > 0 && remoteRev <= link.LastPushedRemoteRev {
		if remoteRev > link.LastKnownRemoteRev {
			link.LastKnownRemoteRev = remoteRev
		}
		return InboundReconcileOutcome{
			EchoAbsorbed: true,
			NewSyncState: link.SyncState,
		}
	}
	if IsEchoFromLedger(remoteRev, remoteDigest, link) {
		advanced := remoteRev > link.LastPushedRemoteRev
		link.LastKnownRemoteRev = remoteRev
		link.RemoteStatus = remote.Status
		link.RemoteProgressPct = remote.ProgressPct
		if advanced && !link.PendingPushDirty {
			link.LastPushedDigestSHA256 = ""
		}
		if advanced && (local.Title != remote.Title || local.DueAtMs != dueMs) {
			updated := *local
			updated.Title = remote.Title
			updated.DueAtMs = dueMs
			updated.MutationOrigin = OriginRemotePhaseGrid
			*local = updated
			return InboundReconcileOutcome{
				EchoAbsorbed:     true,
				NewSyncState:     link.SyncState,
				LocalTaskUpdated: true,
				UpdatedLocalTask: updated,
			}
		}
		return InboundReconcileOutcome{
			EchoAbsorbed: true,
			NewSyncState: link.SyncState,
		}
	}

	base := ParseBaseState(link.BaseStateJSON)
	mappedRemoteToLocal := MapPhgToLocalStatusPreserving(remote.Status, base.LocalStatus, base.RemoteStatus)

	localStatusChanged := link.PendingPushDirty && local.Status != base.LocalStatus
	remoteStatusChanged := remote.Status != base.RemoteStatus
	localPctChanged := link.PendingPushDirty && local.ProgressPct != base.ProgressPct
	remotePctChanged := remote.ProgressPct != base.ProgressPct
	localReasonNorm := ""
	if local.Status == LocalStatusBlocked {
		localReasonNorm = strings.TrimSpace(local.BlockedReason)
	}
	baseReasonNorm := NormalizeBlockedReason(base.RemoteStatus, base.BlockedReason)
	remoteReasonNorm := NormalizeBlockedReason(remote.Status, remote.BlockedReason)
	localReasonChanged := link.PendingPushDirty && localReasonNorm != baseReasonNorm
	remoteReasonChanged := remoteReasonNorm != baseReasonNorm

	// Case 5: Neither controlled status nor progress changed remotely (only title/schedule/WBS projection may have changed).
	if !remoteStatusChanged && !remotePctChanged && !remoteReasonChanged {
		link.LastKnownRemoteRev = remoteRev
		if local.Title != remote.Title || local.DueAtMs != dueMs {
			updated := *local
			updated.Title = remote.Title
			updated.DueAtMs = dueMs
			updated.MutationOrigin = OriginRemotePhaseGrid
			*local = updated
			return InboundReconcileOutcome{
				NewSyncState:     link.SyncState,
				LocalTaskUpdated: true,
				UpdatedLocalTask: updated,
			}
		}
		return InboundReconcileOutcome{NewSyncState: link.SyncState}
	}

	// Case 6: Fast-forward when local has no unpushed controlled edits (`PendingPushDirty == false`).
	if !link.PendingPushDirty {
		newBase := SyncBaseState{
			LocalStatus:   mappedRemoteToLocal,
			RemoteStatus:  remote.Status,
			ProgressPct:   remote.ProgressPct,
			BlockedReason: remoteReasonNorm,
		}
		updated := *local
		updated.Title = remote.Title
		updated.Status = mappedRemoteToLocal
		updated.ProgressPct = remote.ProgressPct
		updated.BlockedReason = remoteReasonNorm
		updated.DueAtMs = dueMs
		updated.MutationOrigin = OriginRemotePhaseGrid
		*local = updated

		link.RemoteStatus = remote.Status
		link.RemoteProgressPct = remote.ProgressPct
		link.LastKnownRemoteRev = remoteRev
		link.BaseStateJSON = newBase.MustJSON()

		return InboundReconcileOutcome{
			NewSyncState:     link.SyncState,
			LocalTaskUpdated: true,
			UpdatedLocalTask: updated,
		}
	}

	// Case 7: Field-level 3-Way Merge when both TaskGrid and PhaseGrid edited concurrently / offline!
	var conflictFields []string
	mergedStatus := local.Status
	if remoteStatusChanged {
		if !localStatusChanged {
			mergedStatus = mappedRemoteToLocal
		} else if mappedRemoteToLocal != local.Status {
			conflictFields = append(conflictFields, "status")
		}
	}

	mergedPct := local.ProgressPct
	if remotePctChanged {
		if !localPctChanged {
			mergedPct = remote.ProgressPct
		} else if remote.ProgressPct != local.ProgressPct {
			// Note: If one side moved status to "done" (auto-deriving pct=100) while only status or pct changed,
			// only flag progress_pct conflict when both sides explicitly diverged on progress!
			conflictFields = append(conflictFields, "progress_pct")
		}
	}

	if remoteReasonChanged && localReasonChanged && remoteReasonNorm != localReasonNorm {
		conflictFields = append(conflictFields, "blocked_reason")
	}

	if len(conflictFields) == 0 {
		mergedReason := localReasonNorm
		if mergedStatus == LocalStatusBlocked && remoteReasonChanged && !localReasonChanged {
			mergedReason = remoteReasonNorm
		} else if mergedStatus != LocalStatusBlocked {
			mergedReason = ""
		}

		updated := *local
		updated.Title = remote.Title
		updated.Status = mergedStatus
		updated.ProgressPct = mergedPct
		updated.BlockedReason = mergedReason
		updated.DueAtMs = dueMs
		updated.MutationOrigin = OriginRemotePhaseGrid
		*local = updated

		remoteAsBase := SyncBaseState{
			LocalStatus:   mappedRemoteToLocal,
			RemoteStatus:  remote.Status,
			ProgressPct:   remote.ProgressPct,
			BlockedReason: remoteReasonNorm,
		}
		link.RemoteStatus = remote.Status
		link.RemoteProgressPct = remote.ProgressPct
		link.LastKnownRemoteRev = remoteRev
		link.BaseStateJSON = remoteAsBase.MustJSON()
		link.PendingPushDirty = (mergedStatus != mappedRemoteToLocal) || (mergedPct != remote.ProgressPct)

		return InboundReconcileOutcome{
			NewSyncState:     link.SyncState,
			LocalTaskUpdated: true,
			UpdatedLocalTask: updated,
		}
	}

	// Concurrent same-field conflict -> freeze link as `conflict_pending` and emit ConflictDraft (`scf_`).
	localPatchBytes, _ := json.Marshal(map[string]any{
		"status":        local.Status,
		"progressPct":   local.ProgressPct,
		"blockedReason": local.BlockedReason,
	})
	remoteStateBytes, _ := json.Marshal(map[string]any{
		"remoteStatus":      remote.Status,
		"mappedLocalStatus": mappedRemoteToLocal,
		"progressPct":       remote.ProgressPct,
		"blockedReason":     remoteReasonNorm,
		"remoteRev":         remoteRev,
	})
	draft := &ConflictDraft{
		LinkID:            link.LinkID,
		LocalTaskID:       link.LocalTaskID,
		RemoteRev:         remoteRev,
		ConflictFields:    conflictFields,
		ConflictFieldsCSV: strings.Join(conflictFields, ","),
		BaseStateJSON:     base.MustJSON(),
		LocalPatchJSON:    string(localPatchBytes),
		RemoteStateJSON:   string(remoteStateBytes),
	}
	link.SyncState = SyncStateConflictPending
	link.RemoteStatus = remote.Status
	link.RemoteProgressPct = remote.ProgressPct
	link.LastKnownRemoteRev = remoteRev

	return InboundReconcileOutcome{
		NewSyncState: SyncStateConflictPending,
		Conflict:     draft,
	}
}
