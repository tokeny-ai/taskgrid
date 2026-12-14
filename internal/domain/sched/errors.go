// Package sched provides TaskGrid's 100% pure-compute, zero-I/O scheduling and
// causal merge kernel:
//   - QuickParse: zero-backtracking single-pass bilingual DFA quick-entry lexer
//   - ExpandRRule: 64-bit State Council statutory holiday/makeup bitmap RRULE engine
//   - SolveTimeboxes / VerifyTimeboxSchedule / FindTeamFreeSlots: [2]uint64 15m solver
//   - MergeTaskHLC / DeriveEffectiveCompletion: 11-field HLC join-semilattice merger
//
// Strict isolation invariant: this package MUST NEVER import database/sql,
// net/http, os, regexp, or internal/platform/db, and MUST NEVER call time.Now().
package sched

const (
	MaxQuickParseInputBytes = 2048
	MaxRRuleCount           = 500
	MaxRRuleExpandSteps     = 2000
	MaxRRuleHorizonYMD      = 20491231
	MaxSolveHorizonDays     = 14
	MaxTeamFreeSlotMembers  = 50
	TicksPerDay             = 96
	MinutesPerTick          = 15
)

// SchedError is an allocation-free domain error carrying frozen TKG_<MOD>_<REASON> codes.
type SchedError struct {
	Code    string
	Reason  string
	Message string
}

func (e *SchedError) Error() string {
	return e.Code + " (" + e.Reason + "): " + e.Message
}

var (
	ErrInputTooLong = &SchedError{
		Code:    "TKG_SCHED_INPUT_TOO_LONG",
		Reason:  "QUICK_PARSE_BYTES_GT_2048",
		Message: "quick parse input exceeds 2048 UTF-8 bytes",
	}
	ErrEmptyTitle = &SchedError{
		Code:    "TKG_SCHED_EMPTY_TITLE",
		Reason:  "CLEAN_TITLE_EMPTY_AFTER_LEX",
		Message: "clean task title is empty after token extraction",
	}
	ErrRRuleInvalidSyntax = &SchedError{
		Code:    "TKG_SCHED_RRULE_INVALID_SYNTAX",
		Reason:  "MALFORMED_RFC5545_RRULE",
		Message: "malformed RFC 5545 RRULE expression",
	}
	ErrRRuleUnsupportedFreq = &SchedError{
		Code:    "TKG_SCHED_RRULE_UNSUPPORTED_FREQ",
		Reason:  "SUB_DAILY_FREQ_FORBIDDEN",
		Message: "sub-daily RRULE frequency (SECONDLY/MINUTELY/HOURLY) is forbidden",
	}
	// ErrUnsupportedFreq aliases ErrRRuleUnsupportedFreq for D03 §6.2 compatibility.
	ErrUnsupportedFreq = ErrRRuleUnsupportedFreq

	ErrRRuleLimitExceeded = &SchedError{
		Code:    "TKG_SCHED_RRULE_LIMIT_EXCEEDED",
		Reason:  "COUNT_GT_500_OR_STEPS_GT_2000_OR_HORIZON_2049",
		Message: "RRULE count (>500), step budget (>2000), or horizon (>2049-12-31) exceeded",
	}
	ErrSolverHorizonExceeded = &SchedError{
		Code:    "TKG_SCHED_SOLVER_HORIZON_EXCEEDED",
		Reason:  "HORIZON_DAYS_GT_14_OR_MEMBERS_GT_50",
		Message: "solver horizon must be 1..14 days and team members <= 50",
	}
	ErrInvariantViolation = &SchedError{
		Code:    "TKG_SCHED_INVARIANT_VIOLATION",
		Reason:  "MATH_VERIFIER_REJECTED_SCHEDULE",
		Message: "independent math verifier detected schedule invariant violation",
	}
	ErrTargetListNotFound = &SchedError{
		Code:    "TKG_TASK_LIST_NOT_FOUND",
		Reason:  "TARGET_LIST_MISSING",
		Message: "target list does not exist",
	}
	ErrVisibilityDowngradeForbidden = &SchedError{
		Code:    "TKG_TASK_VISIBILITY_DOWNGRADE_FORBIDDEN",
		Reason:  "TEAM_TO_PRIVATE_LIST_FORBIDDEN",
		Message: "moving a team task into a private list is forbidden",
	}
	ErrVisibilityMismatch = &SchedError{
		Code:    "TKG_TASK_VISIBILITY_MISMATCH",
		Reason:  "CROSS_VISIBILITY_LIST_MOVE_BLOCKED",
		Message: "moving a private task into a team list requires explicit publish-to-team",
	}
)
