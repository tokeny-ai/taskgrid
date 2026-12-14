package hlc

import (
	"encoding/json"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestPackUnpackAndYear6429OrderIsomorphism(t *testing.T) {
	// Verify bit63 == 0 and signed int64 order isomorphism from 1970 to 6429 AD (2^47-1 ms = 6429-10-18 UTC).
	year2026Ms := time.Date(2026, 12, 11, 9, 0, 0, 0, time.UTC).UnixMilli()
	year6429Ms := time.Date(6429, 1, 1, 0, 0, 0, 0, time.UTC).UnixMilli()

	samples := []struct {
		phys    int64
		logical uint16
	}{
		{0, 0},
		{0, 1},
		{0, 65535},
		{1, 0},
		{year2026Ms, 0},
		{year2026Ms, 42},
		{year2026Ms, 65535},
		{year2026Ms + 1, 0},
		{year6429Ms, 0},
		{year6429Ms, 65535},
		{MaxPhysMs, 65535},
	}

	var prev int64 = -1
	for i, s := range samples {
		ts := Pack(s.phys, s.logical)
		if !ts.Valid() || ts.Int64() < 0 {
			t.Fatalf("sample[%d] (%d,%d) produced negative signed int64: %d", i, s.phys, s.logical, ts.Int64())
		}
		if uint64(ts)&(uint64(1)<<63) != 0 {
			t.Fatalf("sample[%d] flipped bit63 to 1", i)
		}
		if ts.PhysMs() != s.phys || ts.Logical() != s.logical {
			t.Fatalf("sample[%d] unpack mismatch: got (%d,%d), want (%d,%d)", i, ts.PhysMs(), ts.Logical(), s.phys, s.logical)
		}
		if ts.Int64() <= prev {
			t.Fatalf("sample[%d] signed int64 order broken: %d <= %d", i, ts.Int64(), prev)
		}
		prev = ts.Int64()
	}
}

func TestClockNowOverflowBorrowAndNTPBackward(t *testing.T) {
	// C-05: > 65,535 calls within the exact same physical millisecond + NTP backward step.
	var phys atomic.Int64
	phys.Store(1796950800000)
	clk := NewClock(func() int64 { return phys.Load() })

	const total = 100_000
	var prev Timestamp
	for i := 0; i < total; i++ {
		cur := clk.Now()
		if cur <= prev {
			t.Fatalf("iter %d non-monotonic HLC: cur=%d <= prev=%d", i, cur, prev)
		}
		prev = cur
	}
	// 100,000 events at frozen ms must have carried +1ms once past 65,535.
	if prev.PhysMs() != 1796950800001 {
		t.Fatalf("expected +1ms borrow to 1796950800001, got %d", prev.PhysMs())
	}

	// Simulate NTP backward step by 500ms: clock must remain strictly monotonic.
	phys.Store(1796950799500)
	afterStepBack := clk.Now()
	if afterStepBack <= prev {
		t.Fatalf("NTP step-back broke monotonicity: %d <= %d", afterStepBack, prev)
	}
}

func TestAdvanceAfterAndWitnessDriftGuard(t *testing.T) {
	nowMs := int64(1796950800000)
	clk := NewClock(func() int64 { return nowMs })

	t1 := clk.Now()
	persistedHigher := Pack(nowMs+500, 12)
	t2 := clk.AdvanceAfter(persistedHigher)
	if t2 <= persistedHigher || t2 <= t1 {
		t.Fatalf("AdvanceAfter failed to surpass existingMax: got %d, want > %d", t2, persistedHigher)
	}
	if t2.PhysMs() != nowMs+500 || t2.Logical() != 13 {
		t.Fatalf("unexpected AdvanceAfter tuple: (%d,%d)", t2.PhysMs(), t2.Logical())
	}

	// Valid remote within 60s drift window (e.g. +30s, logical 65535 wraparound test).
	remoteOK := Pack(nowMs+30_000, MaxLogical)
	t3, err := clk.Witness(remoteOK)
	if err != nil {
		t.Fatalf("Witness valid remote failed: %v", err)
	}
	if t3 <= remoteOK || t3.PhysMs() != nowMs+30_001 || t3.Logical() != 0 {
		t.Fatalf("Witness wraparound mismatch: got (%d,%d)", t3.PhysMs(), t3.Logical())
	}

	// X-04: Year 2099 poisoning attack (> 60s ahead) must be rejected and NOT pollute watermark!
	beforePoison := clk.Last()
	poison2099 := Pack(4102444800000, 0)
	if _, err := clk.Witness(poison2099); !errors.Is(err, ErrClockDriftExceeded) {
		t.Fatalf("expected ErrClockDriftExceeded on 2099 poison, got %v", err)
	}
	if clk.Last() != beforePoison {
		t.Fatalf("poisoned Witness mutated clock watermark from %d to %d", beforePoison, clk.Last())
	}

	// Explicit custom maxDriftMs parameter check.
	remote15s := Pack(nowMs+45_000, 5)
	if _, err := clk.Witness(remote15s, 10_000); !errors.Is(err, ErrClockDriftExceeded) {
		t.Fatalf("expected custom 10s maxDriftMs to reject +45s remote, got %v", err)
	}
	if _, err := clk.Witness(-1); !errors.Is(err, ErrInvalidTimestamp) {
		t.Fatalf("expected negative timestamp rejection, got %v", err)
	}
}

func TestDecimalStringAndJSONCodecs(t *testing.T) {
	orig := Pack(1796950800125, 4096)
	dec := orig.FormatDecimal()
	parsed, err := ParseDecimal(dec)
	if err != nil || parsed != orig {
		t.Fatalf("decimal roundtrip failed: orig=%d dec=%q parsed=%d err=%v", orig, dec, parsed, err)
	}

	type payload struct {
		HLC Timestamp `json:"hlcStr"`
	}
	rawJSON, err := json.Marshal(payload{HLC: orig})
	if err != nil {
		t.Fatalf("json.Marshal failed: %v", err)
	}
	expectedJSON := `{"hlcStr":"` + dec + `"}`
	if string(rawJSON) != expectedJSON {
		t.Fatalf("expected JSON decimal string %s, got %s", expectedJSON, string(rawJSON))
	}

	var out payload
	if err := json.Unmarshal(rawJSON, &out); err != nil || out.HLC != orig {
		t.Fatalf("json.Unmarshal failed: got=%d err=%v", out.HLC, err)
	}

	for _, bad := range []string{"", "   ", "-100", "0x1234", "123abc"} {
		if _, err := ParseDecimal(bad); err == nil {
			t.Fatalf("expected ParseDecimal(%q) to fail", bad)
		}
	}
}

func TestClockConcurrentMonotonicity(t *testing.T) {
	clk := NewClock(nil)
	const workers = 16
	const perWorker = 1000
	results := make([][]Timestamp, workers)
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		w := w
		results[w] = make([]Timestamp, perWorker)
		wg.Add(1)
		go func() {
			defer wg.Done()
			var prev Timestamp
			for i := 0; i < perWorker; i++ {
				ts := clk.Now()
				if ts <= prev {
					t.Errorf("worker %d non-monotonic: %d <= %d", w, ts, prev)
				}
				results[w][i] = ts
				prev = ts
			}
		}()
	}
	wg.Wait()

	seen := make(map[Timestamp]struct{}, workers*perWorker)
	for w := 0; w < workers; w++ {
		for _, ts := range results[w] {
			if _, dup := seen[ts]; dup {
				t.Fatalf("duplicate HLC generated under concurrency: %d", ts)
			}
			seen[ts] = struct{}{}
		}
	}
}
