package syncproto

import (
	"context"
	"errors"
	"fmt"
)

// Frozen PhaseGrid 7-state task workflow enums (matching phasegrid/internal/domain/project/models.go).
const (
	PhgStatusBacklog    = "backlog"
	PhgStatusTodo       = "todo"
	PhgStatusInProgress = "in_progress"
	PhgStatusBlocked    = "blocked"
	PhgStatusInReview   = "in_review"
	PhgStatusDone       = "done"
	PhgStatusCancelled  = "cancelled"
)

var (
	AllPhaseGridStatuses = []string{
		PhgStatusBacklog,
		PhgStatusTodo,
		PhgStatusInProgress,
		PhgStatusBlocked,
		PhgStatusInReview,
		PhgStatusDone,
		PhgStatusCancelled,
	}

	ErrUnknownPhaseGridStatus = errors.New("syncproto: unknown PhaseGrid 7-state status")
)

var phgStatusIndex = map[string]int{
	PhgStatusBacklog:    0,
	PhgStatusTodo:       1,
	PhgStatusInProgress: 2,
	PhgStatusBlocked:    3,
	PhgStatusInReview:   4,
	PhgStatusDone:       5,
	PhgStatusCancelled:  6,
}

// Static compile-time verified 7x7 shortest legal transition table (D05 §3.5.2),
// 100% matching `phasegrid/internal/domain/project/repo_internal.go` L1005-1028:
//   - Direct 1-hop when PhaseGrid allows `curr -> target`
//   - Shortest 2-hop via legal intermediate state when PhaseGrid forbids direct jump:
//     * backlog   -> blocked   : [todo, blocked]
//     * backlog   -> in_review : [in_progress, in_review]
//     * todo      -> in_review : [in_progress, in_review]
//     * blocked   -> backlog   : [todo, backlog]
//     * blocked   -> done      : [in_progress, done]
//     * in_review -> backlog   : [todo, backlog]
//     * done      -> blocked   : [in_progress, blocked]
//     * done      -> cancelled : [in_progress, cancelled]
//     * cancelled -> done      : [in_progress, done]
var shortest7x7Paths = [7][7][]string{
	// From 0: backlog
	{
		nil,                                        // -> backlog
		{PhgStatusTodo},                            // -> todo
		{PhgStatusInProgress},                      // -> in_progress
		{PhgStatusTodo, PhgStatusBlocked},          // -> blocked (2-hop)
		{PhgStatusInProgress, PhgStatusInReview},   // -> in_review (2-hop)
		{PhgStatusDone},                            // -> done
		{PhgStatusCancelled},                       // -> cancelled
	},
	// From 1: todo
	{
		{PhgStatusBacklog},                         // -> backlog
		nil,                                        // -> todo
		{PhgStatusInProgress},                      // -> in_progress
		{PhgStatusBlocked},                         // -> blocked
		{PhgStatusInProgress, PhgStatusInReview},   // -> in_review (2-hop)
		{PhgStatusDone},                            // -> done
		{PhgStatusCancelled},                       // -> cancelled
	},
	// From 2: in_progress
	{
		{PhgStatusBacklog},    // -> backlog
		{PhgStatusTodo},       // -> todo
		nil,                   // -> in_progress
		{PhgStatusBlocked},    // -> blocked
		{PhgStatusInReview},   // -> in_review
		{PhgStatusDone},       // -> done
		{PhgStatusCancelled},  // -> cancelled
	},
	// From 3: blocked
	{
		{PhgStatusTodo, PhgStatusBacklog},          // -> backlog (2-hop)
		{PhgStatusTodo},                            // -> todo
		{PhgStatusInProgress},                      // -> in_progress
		nil,                                        // -> blocked
		{PhgStatusInReview},                        // -> in_review
		{PhgStatusInProgress, PhgStatusDone},       // -> done (2-hop)
		{PhgStatusCancelled},                       // -> cancelled
	},
	// From 4: in_review
	{
		{PhgStatusTodo, PhgStatusBacklog},          // -> backlog (2-hop)
		{PhgStatusTodo},                            // -> todo
		{PhgStatusInProgress},                      // -> in_progress
		{PhgStatusBlocked},                         // -> blocked
		nil,                                        // -> in_review
		{PhgStatusDone},                            // -> done
		{PhgStatusCancelled},                       // -> cancelled
	},
	// From 5: done
	{
		{PhgStatusBacklog},                         // -> backlog
		{PhgStatusTodo},                            // -> todo
		{PhgStatusInProgress},                      // -> in_progress
		{PhgStatusInProgress, PhgStatusBlocked},    // -> blocked (2-hop)
		{PhgStatusInReview},                        // -> in_review
		nil,                                        // -> done
		{PhgStatusInProgress, PhgStatusCancelled},  // -> cancelled (2-hop)
	},
	// From 6: cancelled
	{
		{PhgStatusBacklog},                         // -> backlog
		{PhgStatusTodo},                            // -> todo (1-hop)
		{PhgStatusInProgress},                      // -> in_progress
		{PhgStatusBlocked},                         // -> blocked
		{PhgStatusInReview},                        // -> in_review
		{PhgStatusInProgress, PhgStatusDone},       // -> done (2-hop)
		nil,                                        // -> cancelled
	},
}

// IsDirectPhaseGridTransitionAllowed mirrors PhaseGrid `repo_internal.go` L1005-1028 single-step transition guard.
func IsDirectPhaseGridTransitionAllowed(curr, target string) bool {
	if curr == target {
		return true
	}
	switch curr {
	case PhgStatusBacklog:
		return target == PhgStatusTodo || target == PhgStatusInProgress || target == PhgStatusDone || target == PhgStatusCancelled
	case PhgStatusTodo:
		return target == PhgStatusBacklog || target == PhgStatusInProgress || target == PhgStatusBlocked || target == PhgStatusDone || target == PhgStatusCancelled
	case PhgStatusInProgress:
		return target == PhgStatusBacklog || target == PhgStatusTodo || target == PhgStatusInReview || target == PhgStatusBlocked || target == PhgStatusDone || target == PhgStatusCancelled
	case PhgStatusInReview:
		return target == PhgStatusTodo || target == PhgStatusInProgress || target == PhgStatusBlocked || target == PhgStatusDone || target == PhgStatusCancelled
	case PhgStatusBlocked:
		return target == PhgStatusTodo || target == PhgStatusInProgress || target == PhgStatusInReview || target == PhgStatusCancelled
	case PhgStatusDone:
		return target == PhgStatusBacklog || target == PhgStatusTodo || target == PhgStatusInProgress || target == PhgStatusInReview
	case PhgStatusCancelled:
		return target == PhgStatusBacklog || target == PhgStatusTodo || target == PhgStatusInProgress || target == PhgStatusInReview || target == PhgStatusBlocked
	default:
		return false
	}
}

// PlanPhaseGridStatusHops returns a read-only shortest legal 0-, 1-, or 2-hop transition sequence
// from currPhgStatus to targetPhgStatus with 0 heap allocations. Callers must NOT mutate the returned slice.
func PlanPhaseGridStatusHops(currPhgStatus, targetPhgStatus string) ([]string, error) {
	fromIdx, ok1 := phgStatusIndex[currPhgStatus]
	toIdx, ok2 := phgStatusIndex[targetPhgStatus]
	if !ok1 || !ok2 {
		return nil, fmt.Errorf("%w: %q -> %q", ErrUnknownPhaseGridStatus, currPhgStatus, targetPhgStatus)
	}
	return shortest7x7Paths[fromIdx][toIdx], nil
}

// ShortestLegalTransitionPath is the non-error convenience wrapper matching D05 §6.4.
func ShortestLegalTransitionPath(currPhgStatus, targetPhgStatus string) []string {
	hops, _ := PlanPhaseGridStatusHops(currPhgStatus, targetPhgStatus)
	return hops
}

// MapPhgToLocalStatus maps PhaseGrid 7-state status to TaskGrid 6-state status (D05 §3.5.1).
func MapPhgToLocalStatus(phgStatus string) string {
	switch phgStatus {
	case PhgStatusBacklog, PhgStatusTodo:
		return LocalStatusTodo
	case PhgStatusInProgress, PhgStatusInReview:
		return LocalStatusDoing
	case PhgStatusBlocked:
		return LocalStatusBlocked
	case PhgStatusDone:
		return LocalStatusDone
	case PhgStatusCancelled:
		return LocalStatusCancelled
	default:
		return LocalStatusTodo
	}
}

// MapPhgToLocalStatusPreserving preserves local `triage` if remote remained `backlog` since initial import (D05 §3.5.1).
func MapPhgToLocalStatusPreserving(phgStatus, baseLocalStatus, baseRemoteStatus string) string {
	if phgStatus == baseRemoteStatus && baseLocalStatus == LocalStatusTriage {
		return LocalStatusTriage
	}
	return MapPhgToLocalStatus(phgStatus)
}

// MapLocalToPhgTargetStatus maps TaskGrid 6-state status to PhaseGrid 7-state status while preserving
// `backlog` (under `todo`) and `in_review` (under `doing`) when the user did NOT change local status (D05 §3.5.1 & T-07).
func MapLocalToPhgTargetStatus(localStatus, baseLocalStatus, currRemoteStatus string) string {
	switch localStatus {
	case LocalStatusTodo:
		if currRemoteStatus == PhgStatusBacklog && baseLocalStatus == LocalStatusTodo {
			return PhgStatusBacklog
		}
		return PhgStatusTodo
	case LocalStatusDoing:
		if currRemoteStatus == PhgStatusInReview && baseLocalStatus == LocalStatusDoing {
			return PhgStatusInReview
		}
		return PhgStatusInProgress
	case LocalStatusBlocked:
		return PhgStatusBlocked
	case LocalStatusDone:
		return PhgStatusDone
	case LocalStatusCancelled:
		return PhgStatusCancelled
	default:
		return currRemoteStatus
	}
}

// PatchStepKind distinguishes pure status transition PATCH (Tx1) from pure progress PATCH (Tx2).
type PatchStepKind string

const (
	PatchKindStatusTransition PatchStepKind = "status_transition"
	PatchKindProgressOnly     PatchStepKind = "progress_only"
)

// PlannedPatchStep represents a single physically-split outbound PATCH request (D05 §6.4 & T-06).
type PlannedPatchStep struct {
	Kind            PatchStepKind
	TargetPhgStatus string
	TargetPct       int
	BlockedReason   string
}

// BuildPayload constructs the exact minimal JSON map for PhaseGrid `PATCH /api/v1/projects/{pid}/tasks/{tid}`
// at `baseRev` — guaranteed ZERO extra fields (`title`, `description`, `deliverableUrls`, `priority`, `collaborators`)!
func (st PlannedPatchStep) BuildPayload(baseRev int64, isFinalStatusHop bool) map[string]any {
	if st.Kind == PatchKindProgressOnly {
		return map[string]any{
			"baseRev":     baseRev,
			"progressPct": st.TargetPct,
		}
	}
	payload := map[string]any{
		"baseRev": baseRev,
		"status":  st.TargetPhgStatus,
	}
	if isFinalStatusHop {
		if st.TargetPhgStatus != PhgStatusDone {
			// PhaseGrid repo_internal.go accepts explicitPct in [0, 99] on non-done status transitions.
			pct := clampPct(st.TargetPct, 0, 99)
			payload["progressPct"] = pct
		}
		if st.TargetPhgStatus == PhgStatusBlocked {
			reason := st.BlockedReason
			if reason == "" {
				reason = "执行者在事格标记阻塞"
			}
			payload["blockedReason"] = reason
		}
	}
	return payload
}

// PlanSplitOutboundPatches plans 0, 1, or 2 physically-split PATCH steps from link's current remote state
// to local's target controlled state (D05 §6.4 & §11.1 G5).
func PlanSplitOutboundPatches(link *LinkLedgerState, local *LocalTaskView) ([]PlannedPatchStep, error) {
	if link == nil || local == nil || link.SyncState != SyncStateActive || !link.PendingPushDirty {
		return nil, nil
	}
	if local.Status == LocalStatusTriage {
		return nil, nil
	}

	base := ParseBaseState(link.BaseStateJSON)
	targetPhgStatus := MapLocalToPhgTargetStatus(local.Status, base.LocalStatus, link.RemoteStatus)
	targetPct := clampPct(local.ProgressPct, 0, 100)
	if targetPhgStatus == PhgStatusDone {
		targetPct = 100
	} else if targetPct >= 100 {
		// Checklist-derived 100% progress caps at 99% unless the user explicitly marked the parent task done (G5).
		targetPct = 99
	}

	hops, err := PlanPhaseGridStatusHops(link.RemoteStatus, targetPhgStatus)
	if err != nil {
		return nil, err
	}

	// Step Group A: Pure status transition PATCHes (1 or 2 hops).
	if len(hops) > 0 {
		steps := make([]PlannedPatchStep, 0, len(hops))
		for _, hopStatus := range hops {
			steps = append(steps, PlannedPatchStep{
				Kind:            PatchKindStatusTransition,
				TargetPhgStatus: hopStatus,
				TargetPct:       targetPct,
				BlockedReason:   local.BlockedReason,
			})
		}
		return steps, nil
	}

	// Step Group B: Pure progressPct PATCH when status did NOT change (Tx2 only).
	if targetPct != link.RemoteProgressPct {
		return []PlannedPatchStep{
			{
				Kind:            PatchKindProgressOnly,
				TargetPhgStatus: link.RemoteStatus,
				TargetPct:       targetPct,
			},
		}, nil
	}

	// Only blockedReason text updated while remaining in "blocked" state.
	if link.RemoteStatus == PhgStatusBlocked && NormalizeBlockedReason(PhgStatusBlocked, local.BlockedReason) != NormalizeBlockedReason(base.RemoteStatus, base.BlockedReason) {
		return []PlannedPatchStep{
			{
				Kind:            PatchKindStatusTransition,
				TargetPhgStatus: PhgStatusBlocked,
				TargetPct:       targetPct,
				BlockedReason:   local.BlockedReason,
			},
		}, nil
	}

	return nil, nil
}

// OutboundFlushResult summarizes the outcome of flushing a dirty link to PhaseGrid.
type OutboundFlushResult struct {
	PatchesSent      int
	HopsExecuted     int
	RevConflicts     int
	TerminalFrozen   bool
	NewSyncState     string
	RetryableFailure bool
}

// ExecuteOutboundFlush flushes a dirty link using physically-split PATCH steps, checkpointing each hop's
// `last_pushed_remote_rev` + `CanonicalSyncDigest` BEFORE any webhook echo can trigger reverse Ping-Pong,
// and enforcing terminal zero-retry freeze on `422` (leaf-to-summary) and `409` (project archived/completed) (D05 §6.4 & §8.2).
func ExecuteOutboundFlush(
	ctx context.Context,
	client *HTTPClient,
	baseURL, apiKey string,
	link *LinkLedgerState,
	local *LocalTaskView,
	onHopCheckpoint func(rev int64, phgStatus string, pct int, digest string),
) (OutboundFlushResult, error) {
	var res OutboundFlushResult
	if link == nil || local == nil || link.SyncState != SyncStateActive || !link.PendingPushDirty {
		if link != nil {
			res.NewSyncState = link.SyncState
		}
		return res, nil
	}
	if local.Status == LocalStatusTriage {
		link.PendingPushDirty = false
		res.NewSyncState = link.SyncState
		return res, nil
	}

	retriedRevOrTransition := false

retryLoop:
	steps, err := PlanSplitOutboundPatches(link, local)
	if err != nil {
		return res, err
	}
	if len(steps) == 0 {
		link.PendingPushDirty = false
		res.NewSyncState = link.SyncState
		return res, nil
	}

	currRev := link.LastKnownRemoteRev
	currPhgStatus := link.RemoteStatus
	currPct := link.RemoteProgressPct

	for idx, step := range steps {
		isFinal := idx == len(steps)-1
		payload := step.BuildPayload(currRev, isFinal)

		delta, patchErr := client.PatchTask(ctx, baseURL, apiKey, link.RemoteProjectID, link.RemoteTaskID, payload)
		res.PatchesSent++
		if patchErr != nil {
			var apiErr *RemoteAPIError
			if errors.As(patchErr, &apiErr) {
				switch {
				case apiErr.HTTPStatus == 422 && apiErr.Code == "PHG_PRJ_SUMMARY_IMMUTABLE_FIELD":
					// Dynamic leaf-to-summary promotion ("叶升父"): non-retryable terminal readonly freeze!
					link.SyncState = SyncStateRemoteSummaryReadonly
					link.PendingPushDirty = false
					res.TerminalFrozen = true
					res.NewSyncState = SyncStateRemoteSummaryReadonly
					return res, nil

				case apiErr.HTTPStatus == 409 && (apiErr.Code == "PHG_PRJ_COMPLETED_READONLY" || apiErr.Code == "PHG_PRJ_ARCHIVED_READONLY"):
					// Remote project completed/archived: non-retryable terminal readonly freeze!
					link.SyncState = SyncStateRemoteProjectReadonly
					link.PendingPushDirty = false
					res.TerminalFrozen = true
					res.NewSyncState = SyncStateRemoteProjectReadonly
					return res, nil

				case apiErr.HTTPStatus == 404:
					link.SyncState = SyncStateRemoteDeleted
					link.PendingPushDirty = false
					res.TerminalFrozen = true
					res.NewSyncState = SyncStateRemoteDeleted
					return res, nil

				case apiErr.HTTPStatus == 401 || apiErr.HTTPStatus == 403:
					link.SyncState = SyncStateAuthError
					res.TerminalFrozen = true
					res.NewSyncState = SyncStateAuthError
					return res, nil

				case apiErr.HTTPStatus == 409 && (apiErr.Code == "PHG_PRJ_REV_CONFLICT" || apiErr.Code == "PHG_PRJ_INVALID_TASK_TRANSITION") && !retriedRevOrTransition:
					// Single snapshot refresh & 3-Way Merge rebase retry (D05 §8.2 & C-03).
					retriedRevOrTransition = true
					res.RevConflicts++
					snap, tasks, _, _, snapErr := client.GetProjectSnapshot(ctx, baseURL, apiKey, link.RemoteProjectID, "")
					if snapErr != nil {
						res.RetryableFailure = true
						return res, snapErr
					}
					rTask, exists := tasks[link.RemoteTaskID]
					outcome := ReconcileInboundTask(link, local, rTask, exists, snap.Project.Status, snap.Project.Rev)
					if link.SyncState != SyncStateActive || !link.PendingPushDirty || outcome.Conflict != nil {
						res.TerminalFrozen = outcome.ReadonlyFrozen
						res.NewSyncState = link.SyncState
						return res, nil
					}
					goto retryLoop
				}
			}
			res.RetryableFailure = true
			res.NewSyncState = link.SyncState
			return res, patchErr
		}

		currRev = delta.NewRev
		if step.Kind == PatchKindStatusTransition {
			currPhgStatus = step.TargetPhgStatus
			res.HopsExecuted++
		}
		currPct = extractTaskPctFromDelta(delta, link.RemoteTaskID, step.TargetPct)
		if currPhgStatus == PhgStatusDone {
			currPct = 100
		}
		hopDigest := CanonicalSyncDigest(currPhgStatus, currPct, local.BlockedReason)

		// Checkpoint immediately after each hop so Hop 1 webhook echoes are 100% absorbed!
		link.LastKnownRemoteRev = currRev
		link.LastPushedRemoteRev = currRev
		link.RemoteStatus = currPhgStatus
		link.RemoteProgressPct = currPct
		link.LastPushedDigestSHA256 = hopDigest
		if onHopCheckpoint != nil {
			onHopCheckpoint(currRev, currPhgStatus, currPct, hopDigest)
		}
	}

	finalBase := SyncBaseState{
		LocalStatus:   local.Status,
		RemoteStatus:  currPhgStatus,
		ProgressPct:   currPct,
		BlockedReason: NormalizeBlockedReason(currPhgStatus, local.BlockedReason),
	}
	link.BaseStateJSON = finalBase.MustJSON()
	link.PendingPushDirty = false
	res.NewSyncState = link.SyncState
	return res, nil
}

func extractTaskPctFromDelta(delta *MutationDelta, remoteTaskID string, fallback int) int {
	if delta != nil {
		for _, ct := range delta.ChangedTasks {
			if ct.ID == remoteTaskID {
				return ct.ProgressPct
			}
		}
	}
	return fallback
}

func clampPct(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
