package id

import (
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"
)

// Lowercase Crockford Base32 alphabet (excludes i, l, o, u), sorted in strict ASCII order
// so lexicographical string order under utf8mb4_bin / SQLite BINARY matches chronological order.
const crockfordLower = "0123456789abcdefghjkmnpqrstvwxyz"

// Fixed ID layout constants per TKG-DOC-03 §4.1:
// <3-letter-prefix>_<20-char-lowercase-crockford-base32> == 24 chars total.
const (
	PrefixLen = 3
	SuffixLen = 20
	TotalLen  = 24
)

// All 22 globally frozen business entity prefixes (TKG-DOC-03 §4.1).
const (
	PrefixTenant              = "tnt" // tkg_tenants
	PrefixUser                = "usr" // tkg_users
	PrefixSession             = "ses" // tkg_sessions
	PrefixWorkspace           = "wsp" // tkg_workspaces
	PrefixAPIKey              = "key" // tkg_api_keys
	PrefixList                = "lst" // tkg_lists
	PrefixTask                = "tki" // tkg_tasks (distinct from remote PhaseGrid tsk_)
	PrefixChecklist           = "chk" // tkg_checklists
	PrefixTemplate            = "tpl" // tkg_templates
	PrefixCalendar            = "cal" // tkg_calendars
	PrefixRecurrence          = "rec" // tkg_recurrences
	PrefixTimeblock           = "tbk" // tkg_timeblocks
	PrefixFocusLog            = "fcs" // tkg_focus_logs
	PrefixICalFeed            = "icf" // tkg_ical_feeds
	PrefixPhaseGridConnection = "pgc" // tkg_phasegrid_connections
	PrefixPhaseGridTaskLink   = "pgl" // tkg_phasegrid_task_links
	PrefixSyncConflict        = "scf" // tkg_sync_conflicts
	PrefixWebhook             = "wbh" // tkg_webhooks
	PrefixWebhookDelivery     = "whd" // tkg_webhook_deliveries
	PrefixAIProposal          = "prp" // tkg_ai_proposals
	PrefixOffboardingTransfer = "off" // tkg_offboarding_transfers
	PrefixAuditLog            = "aud" // tkg_audit_logs
	PrefixHabit               = "hbt" // tkg_habits
	PrefixHabitLog            = "hbl" // tkg_habit_logs
	PrefixInviteLink          = "inv" // tkg_workspace_invite_links
	PrefixStickyNote          = "stk" // tkg_sticky_notes
)

// System reserved ID constants (TKG-DOC-03 §4.1).
const (
	DefaultDemoTenantID      = "tnt_00000000000000000000"
	DefaultDemoUserID        = "usr_00000000000000000000"
	DefaultDemoWorkspaceID   = "wsp_00000000000000000000"
	SystemTemplateTenantID   = "tnt_00000000000000000001"
	BuiltinHolidayCalendarID = "cal_00000000000000000001"
)

// GlobalIDPattern is the authoritative regex frozen in TKG-DOC-03 §4.1.
const GlobalIDPattern = `^(tnt|usr|ses|wsp|key|lst|tki|chk|tpl|cal|rec|tbk|fcs|icf|pgc|pgl|scf|wbh|whd|prp|off|aud|hbt|hbl|inv|stk)_[0-9a-hjkmnp-tv-z]{20}$`

// RequestIDPattern is the authoritative trace header regex (`req_[0-9a-f]{16}`).
const RequestIDPattern = `^req_[0-9a-f]{16}$`

var (
	GlobalIDRegex  = regexp.MustCompile(GlobalIDPattern)
	RequestIDRegex = regexp.MustCompile(RequestIDPattern)

	ErrUnknownPrefix = errors.New("id: unknown 3-letter entity prefix")
	ErrInvalidFormat = errors.New("id: malformed 24-character TaskGrid ULID")
)

var (
	knownPrefixes = map[string]struct{}{
		PrefixTenant:              {},
		PrefixUser:                {},
		PrefixSession:             {},
		PrefixWorkspace:           {},
		PrefixAPIKey:              {},
		PrefixList:                {},
		PrefixTask:                {},
		PrefixChecklist:           {},
		PrefixTemplate:            {},
		PrefixCalendar:            {},
		PrefixRecurrence:          {},
		PrefixTimeblock:           {},
		PrefixFocusLog:            {},
		PrefixICalFeed:            {},
		PrefixPhaseGridConnection: {},
		PrefixPhaseGridTaskLink:   {},
		PrefixSyncConflict:        {},
		PrefixWebhook:             {},
		PrefixWebhookDelivery:     {},
		PrefixAIProposal:          {},
		PrefixOffboardingTransfer: {},
		PrefixAuditLog:            {},
		PrefixHabit:               {},
		PrefixHabitLog:            {},
		PrefixInviteLink:          {},
		PrefixStickyNote:          {},
	}

	allPrefixesOrdered = []string{
		PrefixTenant, PrefixUser, PrefixSession, PrefixWorkspace, PrefixAPIKey,
		PrefixList, PrefixTask, PrefixChecklist, PrefixTemplate,
		PrefixCalendar, PrefixRecurrence, PrefixTimeblock, PrefixFocusLog,
		PrefixICalFeed,
		PrefixPhaseGridConnection, PrefixPhaseGridTaskLink, PrefixSyncConflict, PrefixWebhook, PrefixWebhookDelivery,
		PrefixAIProposal, PrefixOffboardingTransfer, PrefixAuditLog,
		PrefixHabit, PrefixHabitLog, PrefixInviteLink, PrefixStickyNote,
	}

	crockfordDecode [256]int8
)

func init() {
	for i := range crockfordDecode {
		crockfordDecode[i] = -1
	}
	for idx := 0; idx < len(crockfordLower); idx++ {
		crockfordDecode[crockfordLower[idx]] = int8(idx)
	}
}

// AllPrefixes returns a copy of the 22 frozen 3-letter business entity prefixes.
func AllPrefixes() []string {
	out := make([]string, len(allPrefixesOrdered))
	copy(out, allPrefixesOrdered)
	return out
}

// IsKnownPrefix reports whether prefix is one of the 22 frozen 3-letter business prefixes.
func IsKnownPrefix(prefix string) bool {
	_, ok := knownPrefixes[prefix]
	return ok
}

// Generator produces monotonic 24-character `<prefix>_<20-char-crockford-base32>` IDs.
//
// Bit layout of the 100-bit (20 x 5-bit) suffix:
//   - High 48 bits (bits 99..52): UTC Unix milliseconds (valid until year ~10889)
//   - Low 52 bits  (bits 51..0) : 52-bit cryptographic random seed on each new millisecond,
//     monotonically incremented (+1) on same-millisecond calls (if the 52-bit counter ever
//     overflows 0xFFFFFFFFFFFFF, lastMs advances by 1 logical millisecond and re-seeds low bits).
//
// Note: D01 §6.5 describes the suffix conceptually as 10 chars timestamp + 10 chars 50-bit random entropy;
// placing the 48-bit millisecond timestamp in the most-significant 48 bits (bits 99..52) and seeding
// 50 bits of fresh crypto/rand entropy (keeping bits 51..50 as monotonic headroom = 0 on seed) satisfies
// both 48-bit ms + 50-bit random entropy AND 4x headroom before any logical ms carry!
type Generator struct {
	mu      sync.Mutex
	nowMs   func() int64
	lastMs  uint64
	lastEnt uint64 // 52-bit monotonic counter (seeded with 50-bit random entropy so 2 MSB bits are overflow headroom)
	rngBuf  [256]byte
	rngPos  int
}

const (
	max48BitMs  = (uint64(1) << 48) - 1
	max50BitEnt = (uint64(1) << 50) - 1
	max52BitEnt = (uint64(1) << 52) - 1
)

// NewGenerator creates a monotonic ID generator using nowMs (defaults to UTC time.Now().UnixMilli).
func NewGenerator(nowMs func() int64) *Generator {
	if nowMs == nil {
		nowMs = func() int64 { return time.Now().UTC().UnixMilli() }
	}
	return &Generator{
		nowMs:  nowMs,
		rngPos: 256, // trigger initial crypto/rand fill on first call
	}
}

// DefaultGenerator is the process-wide monotonic generator.
var DefaultGenerator = NewGenerator(nil)

func (g *Generator) readRand50Locked() uint64 {
	if g.rngPos+8 > len(g.rngBuf) {
		if _, err := rand.Read(g.rngBuf[:]); err != nil {
			panic(fmt.Sprintf("id: crypto/rand failed: %v", err))
		}
		g.rngPos = 0
	}
	v := binary.BigEndian.Uint64(g.rngBuf[g.rngPos : g.rngPos+8])
	g.rngPos += 8
	return v & max50BitEnt
}

// TryNew generates a 24-character ID for one of the 22 frozen prefixes.
func (g *Generator) TryNew(prefix string) (string, error) {
	if !IsKnownPrefix(prefix) {
		return "", fmt.Errorf("%w: %q", ErrUnknownPrefix, prefix)
	}

	g.mu.Lock()
	rawNow := g.nowMs()
	var ms uint64
	if rawNow > 0 {
		ms = uint64(rawNow)
	}
	if ms > max48BitMs {
		ms = max48BitMs
	}

	var ent uint64
	if ms > g.lastMs {
		g.lastMs = ms
		ent = g.readRand50Locked()
		g.lastEnt = ent
	} else {
		// Same millisecond or wall-clock rollback: maintain strict monotonicity.
		ms = g.lastMs
		g.lastEnt++
		if g.lastEnt > max52BitEnt {
			if g.lastMs < max48BitMs {
				g.lastMs++
			}
			ms = g.lastMs
			g.lastEnt = g.readRand50Locked()
		}
		ent = g.lastEnt
	}
	g.mu.Unlock()

	var buf [TotalLen]byte
	buf[0] = prefix[0]
	buf[1] = prefix[1]
	buf[2] = prefix[2]
	buf[3] = '_'

	// Encode 100-bit value: high 48 bits = ms (bits 99..52), low 52 bits = ent (bits 51..0).
	// Split into high 50 bits (chars 4..13) and low 50 bits (chars 14..23) for branchless integer encoding:
	//   hi50 = (ms << 2) | (ent >> 50)
	//   lo50 = ent & ((1 << 50) - 1)
	hi50 := (ms << 2) | ((ent >> 50) & 0x3)
	lo50 := ent & max50BitEnt

	for i := 13; i >= 4; i-- {
		buf[i] = crockfordLower[hi50&0x1F]
		hi50 >>= 5
	}
	for i := 23; i >= 14; i-- {
		buf[i] = crockfordLower[lo50&0x1F]
		lo50 >>= 5
	}

	return string(buf[:]), nil
}

// New generates a 24-character ID using g and panics if prefix is not among the 22 frozen prefixes.
func (g *Generator) New(prefix string) string {
	out, err := g.TryNew(prefix)
	if err != nil {
		panic(err)
	}
	return out
}

// New generates a 24-character ID from DefaultGenerator for one of the 22 frozen prefixes.
func New(prefix string) string {
	return DefaultGenerator.New(prefix)
}

// MustNew is an alias for New that panics on an unknown prefix.
func MustNew(prefix string) string {
	return DefaultGenerator.New(prefix)
}

// TryNew generates a 24-character ID from DefaultGenerator, returning an error on unknown prefix.
func TryNew(prefix string) (string, error) {
	return DefaultGenerator.TryNew(prefix)
}

// NewRequestID generates a 20-character trace identifier matching `^req_[0-9a-f]{16}$` (TKG-DOC-03 §4.1).
func NewRequestID() string {
	var raw [8]byte
	if _, err := rand.Read(raw[:]); err != nil {
		panic(fmt.Sprintf("id: crypto/rand failed: %v", err))
	}
	var out [20]byte
	copy(out[:4], "req_")
	hex.Encode(out[4:], raw[:])
	return string(out[:])
}

// IsValidRequestID validates `^req_[0-9a-f]{16}$` without regex backtracking.
func IsValidRequestID(raw string) bool {
	if len(raw) != 20 || !strings.HasPrefix(raw, "req_") {
		return false
	}
	for i := 4; i < 20; i++ {
		c := raw[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

// ParsePrefix validates the 24-character TaskGrid ID in O(1) without regex allocation
// and returns its 3-letter prefix if valid.
func ParsePrefix(raw string) (string, bool) {
	if len(raw) != TotalLen || raw[3] != '_' {
		return "", false
	}
	prefix := raw[:3]
	if !IsKnownPrefix(prefix) {
		return "", false
	}
	for i := 4; i < TotalLen; i++ {
		if crockfordDecode[raw[i]] < 0 {
			return "", false
		}
	}
	return prefix, true
}

// IsValid reports whether raw strictly matches GlobalIDPattern (`^(tnt|...|aud)_[0-9a-hjkmnp-tv-z]{20}$`).
func IsValid(raw string) bool {
	_, ok := ParsePrefix(raw)
	return ok
}

// IsValidForPrefix reports whether raw is a valid 24-character TaskGrid ID with the exact expectedPrefix.
func IsValidForPrefix(raw, expectedPrefix string) bool {
	p, ok := ParsePrefix(raw)
	return ok && p == expectedPrefix
}

// ExtractTimestampMs decodes the 48-bit UTC Unix millisecond timestamp embedded in a valid 24-character ID.
func ExtractTimestampMs(raw string) (int64, error) {
	if !IsValid(raw) {
		return 0, ErrInvalidFormat
	}
	var hi50 uint64
	for i := 4; i < 14; i++ {
		hi50 = (hi50 << 5) | uint64(crockfordDecode[raw[i]])
	}
	ms := hi50 >> 2
	return int64(ms), nil
}
