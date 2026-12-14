package sched

import (
	"strings"
	"taskgrid/internal/platform/hlc"
)

// TaskFieldKey enumerates the 11 frozen 2-letter HLC register keys in tkg_tasks.hlc_map_json.
type TaskFieldKey string

const (
	FieldTitle         TaskFieldKey = "ti"
	FieldStatus        TaskFieldKey = "st"
	FieldPriority      TaskFieldKey = "pr"
	FieldListID        TaskFieldKey = "ls"
	FieldAssigneeID    TaskFieldKey = "as"
	FieldEstimateMin   TaskFieldKey = "es"
	FieldPlanDayYMD    TaskFieldKey = "pd"
	FieldDueAtMs       TaskFieldKey = "du"
	FieldProgressPct   TaskFieldKey = "pg"
	FieldBlockedReason TaskFieldKey = "br"
	FieldNotesMD       TaskFieldKey = "nt"
)

var allTaskFieldKeys = [11]TaskFieldKey{
	FieldTitle,
	FieldStatus,
	FieldPriority,
	FieldListID,
	FieldAssigneeID,
	FieldEstimateMin,
	FieldPlanDayYMD,
	FieldDueAtMs,
	FieldProgressPct,
	FieldBlockedReason,
	FieldNotesMD,
}

// TaskMergeSnapshot represents one task version participating in 3-way HLC causal merge (D04 §5.2).
// RawProgressPct holds the independent semilattice progress value so transient status="done"
// transitions never overwrite underlying progress and break associativity (A ⊔ B) ⊔ C == A ⊔ (B ⊔ C).
type TaskMergeSnapshot struct {
	TaskID         string
	Visibility     string // "private" | "team" (immutable across HLC sync; cross-visibility ls blocked!)
	OwnerUserID    string
	Title          string
	Status         string
	Priority       string
	ListID         string
	AssigneeUserID string // "" represents NULL / unassigned
	EstimateMin    int
	PlanDayYMD     int   // 0 represents NULL
	DueAtMs        int64 // 0 represents NULL
	RawProgressPct int   // raw progress (0..100) participating in join-semilattice
	BlockedReason  string
	NotesMD        string
	FieldHLC       map[TaskFieldKey]int64
	FieldActor     map[TaskFieldKey]string // optional per-field winning actor tie-breaker
	ActorID        string
}

// FieldConflictNote preserves the overridden text when concurrent edits collide on notes_md.
type FieldConflictNote struct {
	Field        TaskFieldKey `json:"field"`
	WinningActor string       `json:"winningActor"`
	LosingActor  string       `json:"losingActor"`
	LosingValue  string       `json:"losingValue"`
	WinningHLC   int64        `json:"winningHlc"`
	LosingHLC    int64        `json:"losingHlc"`
}

// TaskMergeResult holds the converged snapshot, mutated field list, and overridden conflict notes.
type TaskMergeResult struct {
	Merged            TaskMergeSnapshot
	ChangedFields     []TaskFieldKey
	OverriddenHistory []FieldConflictNote
}

func incomingWins(local, incoming TaskMergeSnapshot, fk TaskFieldKey, localHLC int64, localActor string, incHLC int64, incActor string) bool {
	if incHLC != localHLC {
		return incHLC > localHLC
	}
	if incActor != localActor {
		return incActor > localActor
	}
	return fieldGreater(incoming, local, fk)
}

func fieldGreater(a, b TaskMergeSnapshot, fk TaskFieldKey) bool {
	switch fk {
	case FieldTitle:
		return a.Title > b.Title
	case FieldStatus:
		return a.Status > b.Status
	case FieldPriority:
		return a.Priority > b.Priority
	case FieldListID:
		return a.ListID > b.ListID
	case FieldAssigneeID:
		return a.AssigneeUserID > b.AssigneeUserID
	case FieldEstimateMin:
		return a.EstimateMin > b.EstimateMin
	case FieldPlanDayYMD:
		return a.PlanDayYMD > b.PlanDayYMD
	case FieldDueAtMs:
		return a.DueAtMs > b.DueAtMs
	case FieldProgressPct:
		return a.RawProgressPct > b.RawProgressPct
	case FieldBlockedReason:
		return a.BlockedReason > b.BlockedReason
	case FieldNotesMD:
		return a.NotesMD > b.NotesMD
	default:
		return false
	}
}

func actorForField(snap TaskMergeSnapshot, fk TaskFieldKey) string {
	if snap.FieldActor != nil {
		if a, ok := snap.FieldActor[fk]; ok && a != "" {
			return a
		}
	}
	return snap.ActorID
}

func fieldEqual(a, b TaskMergeSnapshot, fk TaskFieldKey) bool {
	switch fk {
	case FieldTitle:
		return a.Title == b.Title
	case FieldStatus:
		return a.Status == b.Status
	case FieldPriority:
		return a.Priority == b.Priority
	case FieldListID:
		return a.ListID == b.ListID
	case FieldAssigneeID:
		return a.AssigneeUserID == b.AssigneeUserID
	case FieldEstimateMin:
		return a.EstimateMin == b.EstimateMin
	case FieldPlanDayYMD:
		return a.PlanDayYMD == b.PlanDayYMD
	case FieldDueAtMs:
		return a.DueAtMs == b.DueAtMs
	case FieldProgressPct:
		return a.RawProgressPct == b.RawProgressPct
	case FieldBlockedReason:
		return a.BlockedReason == b.BlockedReason
	case FieldNotesMD:
		return a.NotesMD == b.NotesMD
	default:
		return true
	}
}

func applyFieldFrom(dst *TaskMergeSnapshot, src TaskMergeSnapshot, fk TaskFieldKey) {
	switch fk {
	case FieldTitle:
		dst.Title = src.Title
	case FieldStatus:
		dst.Status = src.Status
	case FieldPriority:
		dst.Priority = src.Priority
	case FieldListID:
		dst.ListID = src.ListID
	case FieldAssigneeID:
		dst.AssigneeUserID = src.AssigneeUserID
	case FieldEstimateMin:
		dst.EstimateMin = src.EstimateMin
	case FieldPlanDayYMD:
		dst.PlanDayYMD = src.PlanDayYMD
	case FieldDueAtMs:
		dst.DueAtMs = src.DueAtMs
	case FieldProgressPct:
		dst.RawProgressPct = src.RawProgressPct
	case FieldBlockedReason:
		dst.BlockedReason = src.BlockedReason
	case FieldNotesMD:
		dst.NotesMD = src.NotesMD
	}
}

func validateListVisibility(taskVis, targetListID string, lookup func(listID string) (string, bool)) error {
	if targetListID == "" {
		return nil
	}
	if lookup == nil {
		return ErrTargetListNotFound
	}
	targetVis, ok := lookup(targetListID)
	if !ok {
		return ErrTargetListNotFound
	}
	if taskVis != targetVis {
		if taskVis == "team" && targetVis == "private" {
			return ErrVisibilityDowngradeForbidden
		}
		return ErrVisibilityMismatch
	}
	return nil
}

// MergeTaskHLC performs a zero-I/O 11-field HLC 3-way causal join-semilattice merge.
// It strictly blocks cross-visibility tampering of FieldListID ("ls"), preserves
// RawProgressPct for strict associativity (A ⊔ B) ⊔ C == A ⊔ (B ⊔ C), and retains
// losing concurrent notes_md text in OverriddenHistory.
func MergeTaskHLC(
	base *TaskMergeSnapshot,
	local, incoming TaskMergeSnapshot,
	listVisLookup func(listID string) (visibility string, exists bool),
) (TaskMergeResult, error) {
	// Security redline: enforce valid immutable visibility ("private" | "team") and same-owner for private vault.
	authVis := local.Visibility
	if base != nil && base.Visibility != "" {
		authVis = base.Visibility
	}
	if authVis != "private" && authVis != "team" {
		return TaskMergeResult{}, ErrVisibilityMismatch
	}
	if incoming.Visibility != "" && incoming.Visibility != authVis {
		if authVis == "team" && incoming.Visibility == "private" {
			return TaskMergeResult{}, ErrVisibilityDowngradeForbidden
		}
		return TaskMergeResult{}, ErrVisibilityMismatch
	}
	if authVis == "private" && local.OwnerUserID != "" && incoming.OwnerUserID != "" && local.OwnerUserID != incoming.OwnerUserID {
		return TaskMergeResult{}, ErrVisibilityMismatch
	}
	// Reject explicit cross-visibility list tampering before merge (if target list exists in lookup with opposite visibility).
	if incoming.ListID != "" && incoming.ListID != local.ListID && listVisLookup != nil {
		if targetVis, ok := listVisLookup(incoming.ListID); ok && targetVis != authVis {
			if authVis == "team" && targetVis == "private" {
				return TaskMergeResult{}, ErrVisibilityDowngradeForbidden
			}
			return TaskMergeResult{}, ErrVisibilityMismatch
		}
	}

	merged := local
	merged.Visibility = authVis
	merged.FieldHLC = make(map[TaskFieldKey]int64, len(allTaskFieldKeys))
	merged.FieldActor = make(map[TaskFieldKey]string, len(allTaskFieldKeys))
	for _, fk := range allTaskFieldKeys {
		if local.FieldHLC != nil {
			if v, ok := local.FieldHLC[fk]; ok {
				merged.FieldHLC[fk] = v
			}
		}
		if a := actorForField(local, fk); a != "" {
			merged.FieldActor[fk] = a
		}
	}

	var changed []TaskFieldKey
	var conflicts []FieldConflictNote

	var maxSeenHLC int64 = -1
	var maxSeenActor string

	for _, fk := range allTaskFieldKeys {
		var locHLC, incHLC int64
		if local.FieldHLC != nil {
			locHLC = local.FieldHLC[fk]
		}
		if incoming.FieldHLC != nil {
			incHLC = incoming.FieldHLC[fk]
		}
		locActor := actorForField(local, fk)
		incActor := actorForField(incoming, fk)
		lubHLC := locHLC
		if incHLC > lubHLC {
			lubHLC = incHLC
		}

		// Protect non-empty ListID from being wiped to "" by a malformed incoming snapshot.
		if fk == FieldListID && incoming.ListID == "" && local.ListID != "" {
			merged.FieldHLC[fk] = lubHLC
			merged.FieldActor[fk] = locActor
		} else if fieldEqual(local, incoming, fk) {
			// Case 1: Both snapshots already hold the exact same value -> take LUB of (HLC, Actor).
			if incomingWins(local, incoming, fk, locHLC, locActor, incHLC, incActor) {
				merged.FieldHLC[fk] = incHLC
				merged.FieldActor[fk] = incActor
			} else {
				merged.FieldHLC[fk] = locHLC
				merged.FieldActor[fk] = locActor
			}
		} else {
			handledByBase := false
			// Case 2: 3-way common ancestor fast-forward ONLY when the mutating side strictly advanced HLC > baseHLC
			// (prevents HLC regression and preserves strict semilattice associativity!).
			if base != nil {
				var baseHLC int64
				if base.FieldHLC != nil {
					baseHLC = base.FieldHLC[fk]
				}
				incUnchanged := fieldEqual(incoming, *base, fk) && incHLC <= baseHLC
				locUnchanged := fieldEqual(local, *base, fk) && locHLC <= baseHLC

				if incUnchanged && !locUnchanged && locHLC > baseHLC {
					merged.FieldHLC[fk] = lubHLC
					merged.FieldActor[fk] = locActor
					handledByBase = true
				} else if locUnchanged && !incUnchanged && incHLC > baseHLC {
					applyFieldFrom(&merged, incoming, fk)
					merged.FieldHLC[fk] = lubHLC
					merged.FieldActor[fk] = incActor
					changed = append(changed, fk)
					handledByBase = true
				}
			}

			// Case 3: Concurrent mutation on the same field -> strict total order (HLC, ActorID, Value).
			if !handledByBase {
				if incomingWins(local, incoming, fk, locHLC, locActor, incHLC, incActor) {
					if fk == FieldNotesMD && len(strings.TrimSpace(local.NotesMD)) > 0 {
						conflicts = append(conflicts, FieldConflictNote{
							Field:        FieldNotesMD,
							WinningActor: incActor,
							LosingActor:  locActor,
							LosingValue:  local.NotesMD,
							WinningHLC:   incHLC,
							LosingHLC:    locHLC,
						})
					}
					applyFieldFrom(&merged, incoming, fk)
					merged.FieldHLC[fk] = lubHLC
					merged.FieldActor[fk] = incActor
					changed = append(changed, fk)
				} else {
					merged.FieldHLC[fk] = lubHLC
					merged.FieldActor[fk] = locActor
					if fk == FieldNotesMD && len(strings.TrimSpace(incoming.NotesMD)) > 0 {
						conflicts = append(conflicts, FieldConflictNote{
							Field:        FieldNotesMD,
							WinningActor: locActor,
							LosingActor:  incActor,
							LosingValue:  incoming.NotesMD,
							WinningHLC:   locHLC,
							LosingHLC:    incHLC,
						})
					}
				}
			}
		}

		winHLC := merged.FieldHLC[fk]
		winActor := merged.FieldActor[fk]
		if winHLC > maxSeenHLC || (winHLC == maxSeenHLC && winActor > maxSeenActor) {
			maxSeenHLC = winHLC
			maxSeenActor = winActor
		}
	}

	// Post-merge validation: ensure the winning ListID exists and matches immutable authVis (commutativity-safe!).
	if merged.ListID != "" && listVisLookup != nil {
		if err := validateListVisibility(authVis, merged.ListID, listVisLookup); err != nil {
			return TaskMergeResult{}, err
		}
	}

	if maxSeenActor != "" {
		merged.ActorID = maxSeenActor
	}

	// Private task assignee invariant: may only be unassigned ("") or OwnerUserID.
	if merged.Visibility == "private" && merged.AssigneeUserID != "" && merged.AssigneeUserID != merged.OwnerUserID {
		merged.AssigneeUserID = merged.OwnerUserID
	}

	return TaskMergeResult{
		Merged:            merged,
		ChangedFields:     changed,
		OverriddenHistory: conflicts,
	}, nil
}

// DeriveEffectiveCompletion projects display progress and completion timestamp from
// a merged snapshot without mutating RawProgressPct (preserving semilattice associativity).
// When Status == "done", effective progress is 100% and completed_at_ms equals
// Timestamp(FieldHLC["st"]).PhysMs(); otherwise RawProgressPct is clamped to [0, 99] and completed_at_ms is nil.
func DeriveEffectiveCompletion(snap TaskMergeSnapshot) (effectiveProgressPct int, completedAtMs *int64) {
	if snap.Status == "done" {
		var stHLC int64
		if snap.FieldHLC != nil {
			stHLC = snap.FieldHLC[FieldStatus]
		}
		doneMs := hlc.Timestamp(stHLC).PhysMs()
		return 100, &doneMs
	}
	return clampInt(snap.RawProgressPct, 0, 99), nil
}
