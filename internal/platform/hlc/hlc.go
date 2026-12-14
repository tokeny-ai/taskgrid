// Package hlc implements a 64-bit Hybrid Logical Clock (48-bit UTC physical
// milliseconds + 16-bit logical counter) with positive signed int64 order
// isomorphism through year 6432 AD, 60s client forward-drift rejection, and
// decimal string codecs safe for JavaScript BigInt transport.
package hlc

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	// MaxClientDriftMs is the default maximum forward physical clock drift (60s)
	// tolerated when witnessing a client or peer HLC timestamp.
	MaxClientDriftMs int64 = 60_000

	// LogicalBits is the bit width of the sub-millisecond logical counter.
	LogicalBits = 16

	// MaxLogical is the maximum 16-bit logical counter value (65,535).
	MaxLogical uint16 = 0xFFFF

	// MaxPhysMs is the maximum 47-bit non-negative physical millisecond value
	// ((1 << 47) - 1 = 140,737,488,355,327 ms, ~6432-10-13T07:59:15.327Z),
	// guaranteeing bit63 == 0 so signed int64 / SQLite INTEGER / MySQL BIGINT
	// comparisons are 100% order-isomorphic with unsigned 64-bit tuples.
	MaxPhysMs int64 = (int64(1) << 47) - 1
)

var (
	// ErrClockDriftExceeded indicates a remote HLC physical component exceeds
	// the server's physical clock by more than the configured max drift window.
	ErrClockDriftExceeded = errors.New("TKG_COLLAB_HLC_DRIFT_EXCEEDED: client HLC exceeds allowed forward clock drift")

	// ErrInvalidTimestamp indicates a negative, overflowed, or malformed HLC value.
	ErrInvalidTimestamp = errors.New("TKG_COLLAB_HLC_INVALID_TIMESTAMP: invalid or negative 64-bit HLC timestamp")
)

// Timestamp encodes [bit63==0 | bit62..bit16: 47-bit UTC ms | bit15..bit0: uint16 logical].
type Timestamp int64

// Pack packs a UTC physical millisecond timestamp and 16-bit logical counter
// into a non-negative 64-bit Timestamp (bit63 == 0).
func Pack(physMs int64, logical uint16) Timestamp {
	if physMs <= 0 {
		return Timestamp(logical)
	}
	if physMs > MaxPhysMs {
		physMs = MaxPhysMs
	}
	return Timestamp((physMs << LogicalBits) | int64(logical))
}

// PhysMs extracts the upper 48-bit physical UTC millisecond component.
func (ts Timestamp) PhysMs() int64 {
	if ts < 0 {
		return 0
	}
	return int64(ts) >> LogicalBits
}

// Logical extracts the lower 16-bit monotonic logical counter.
func (ts Timestamp) Logical() uint16 {
	return uint16(uint64(ts) & 0xFFFF)
}

// Int64 returns the underlying signed 64-bit integer representation.
func (ts Timestamp) Int64() int64 {
	return int64(ts)
}

// Valid reports whether bit63 == 0 (non-negative signed int64).
func (ts Timestamp) Valid() bool {
	return ts >= 0
}

// IsZero reports whether the timestamp is zero.
func (ts Timestamp) IsZero() bool {
	return ts == 0
}

// FormatDecimal encodes the 64-bit HLC as a base-10 string to avoid
// IEEE-754 double precision truncation (> 2^53 - 1) in browser JSON payloads.
func (ts Timestamp) FormatDecimal() string {
	return strconv.FormatInt(int64(ts), 10)
}

// String implements fmt.Stringer using canonical base-10 decimal encoding.
func (ts Timestamp) String() string {
	return ts.FormatDecimal()
}

// ParseDecimal parses a base-10 decimal HLC string, rejecting empty, malformed,
// or negative (bit63 == 1) values.
func ParseDecimal(raw string) (Timestamp, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0, fmt.Errorf("%w: empty string", ErrInvalidTimestamp)
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, fmt.Errorf("%w: non-decimal character in %q", ErrInvalidTimestamp, raw)
		}
	}
	v, err := strconv.ParseInt(s, 10, 64)
	if err != nil || v < 0 {
		return 0, fmt.Errorf("%w: %q", ErrInvalidTimestamp, raw)
	}
	return Timestamp(v), nil
}

// MarshalText encodes Timestamp as a decimal UTF-8 byte slice.
func (ts Timestamp) MarshalText() ([]byte, error) {
	if ts < 0 {
		return nil, ErrInvalidTimestamp
	}
	var buf [24]byte
	out := strconv.AppendInt(buf[:0], int64(ts), 10)
	res := make([]byte, len(out))
	copy(res, out)
	return res, nil
}

// UnmarshalText decodes a decimal UTF-8 byte slice into Timestamp.
func (ts *Timestamp) UnmarshalText(b []byte) error {
	parsed, err := ParseDecimal(string(b))
	if err != nil {
		return err
	}
	*ts = parsed
	return nil
}

// MarshalJSON encodes Timestamp as a JSON decimal string (e.g. "11796950819204").
func (ts Timestamp) MarshalJSON() ([]byte, error) {
	if ts < 0 {
		return nil, ErrInvalidTimestamp
	}
	var buf [26]byte
	buf[0] = '"'
	out := strconv.AppendInt(buf[:1], int64(ts), 10)
	out = append(out, '"')
	res := make([]byte, len(out))
	copy(res, out)
	return res, nil
}

// UnmarshalJSON decodes a JSON decimal string (or non-negative JSON integer) into Timestamp.
func (ts *Timestamp) UnmarshalJSON(b []byte) error {
	s := strings.TrimSpace(string(b))
	if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' {
		s = s[1 : len(s)-1]
	}
	parsed, err := ParseDecimal(s)
	if err != nil {
		return err
	}
	*ts = parsed
	return nil
}

// Clock is a concurrency-safe 64-bit Hybrid Logical Clock generator.
type Clock struct {
	mu      sync.Mutex
	last    Timestamp
	physNow func() int64
}

// NewClock constructs a Clock backed by physNow (UTC milliseconds).
// If physNow is nil, time.Now().UnixMilli is used.
func NewClock(physNow func() int64) *Clock {
	if physNow == nil {
		physNow = func() int64 { return time.Now().UnixMilli() }
	}
	return &Clock{physNow: physNow}
}

// Last returns the most recently emitted HLC watermark without advancing it.
func (c *Clock) Last() Timestamp {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.last
}

// Now generates a strictly monotonic 64-bit HLC timestamp.
// If more than 65,535 events occur within the same physical millisecond,
// the logical counter safely borrows +1ms into the physical field.
func (c *Clock) Now() Timestamp {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.advanceLocked(c.last)
}

// AdvanceAfter generates a strictly monotonic 64-bit HLC timestamp guaranteed
// to be strictly greater than both the clock's internal watermark and existingMax.
func (c *Clock) AdvanceAfter(existingMax Timestamp) Timestamp {
	c.mu.Lock()
	defer c.mu.Unlock()
	floor := c.last
	if existingMax > floor {
		floor = existingMax
	}
	return c.advanceLocked(floor)
}

// AdvanceAfterInt64 is a convenience wrapper over AdvanceAfter for raw int64 DB columns.
func (c *Clock) AdvanceAfterInt64(existingMax int64) int64 {
	return c.AdvanceAfter(Timestamp(existingMax)).Int64()
}

func (c *Clock) advanceLocked(floor Timestamp) Timestamp {
	phys := c.physNow()
	if phys < 0 {
		phys = 0
	}
	floorPhys := floor.PhysMs()
	if phys > floorPhys {
		c.last = Pack(phys, 0)
		return c.last
	}
	nextLog := floor.Logical() + 1
	if nextLog == 0 {
		// 16-bit logical counter wrapped past 65,535: safely carry +1ms.
		c.last = Pack(floorPhys+1, 0)
		return c.last
	}
	c.last = Pack(floorPhys, nextLog)
	return c.last
}

// Witness observes and merges a client or remote HLC timestamp into the local clock,
// returning a new HLC strictly greater than both local last and remote.
// Optional maxDriftMs overrides MaxClientDriftMs (60,000 ms). If remote.PhysMs()
// exceeds server physical time by more than maxDriftMs, ErrClockDriftExceeded is
// returned and the local clock watermark remains unmodified.
func (c *Clock) Witness(remote Timestamp, maxDriftMs ...int64) (Timestamp, error) {
	if remote < 0 {
		return 0, ErrInvalidTimestamp
	}
	driftLimit := MaxClientDriftMs
	if len(maxDriftMs) > 0 {
		driftLimit = maxDriftMs[0]
		if driftLimit < 0 {
			driftLimit = 0
		}
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	serverPhys := c.physNow()
	if serverPhys < 0 {
		serverPhys = 0
	}
	remPhys := remote.PhysMs()
	if remPhys-serverPhys > driftLimit {
		return 0, ErrClockDriftExceeded
	}

	lastPhys := c.last.PhysMs()
	maxPhys := serverPhys
	if lastPhys > maxPhys {
		maxPhys = lastPhys
	}
	if remPhys > maxPhys {
		maxPhys = remPhys
	}

	var nextLog uint16
	switch {
	case maxPhys == lastPhys && maxPhys == remPhys:
		mLog := c.last.Logical()
		if remote.Logical() > mLog {
			mLog = remote.Logical()
		}
		nextLog = mLog + 1
		if nextLog == 0 {
			maxPhys++
		}
	case maxPhys == lastPhys:
		nextLog = c.last.Logical() + 1
		if nextLog == 0 {
			maxPhys++
		}
	case maxPhys == remPhys:
		nextLog = remote.Logical() + 1
		if nextLog == 0 {
			maxPhys++
		}
	default:
		nextLog = 0
	}

	c.last = Pack(maxPhys, nextLog)
	return c.last, nil
}
