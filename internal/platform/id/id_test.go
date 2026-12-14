package id

import (
	"strings"
	"sync"
	"testing"
)

func TestAll22PrefixesAndGlobalRegexParity(t *testing.T) {
	prefixes := AllPrefixes()
	if len(prefixes) != 26 {
		t.Fatalf("expected 26 frozen prefixes, got %d", len(prefixes))
	}

	fixedClockMs := int64(1796950800125) // 2026-12-11 UTC
	gen := NewGenerator(func() int64 { return fixedClockMs })

	for _, p := range prefixes {
		got, err := gen.TryNew(p)
		if err != nil {
			t.Fatalf("TryNew(%q) unexpected error: %v", p, err)
		}
		if len(got) != TotalLen {
			t.Fatalf("expected length %d, got %d (%q)", TotalLen, len(got), got)
		}
		if !GlobalIDRegex.MatchString(got) {
			t.Fatalf("generated ID %q did not match GlobalIDRegex", got)
		}
		if !IsValid(got) || !IsValidForPrefix(got, p) {
			t.Fatalf("IsValid/IsValidForPrefix rejected valid ID %q", got)
		}
		ts, err := ExtractTimestampMs(got)
		if err != nil || ts != fixedClockMs {
			t.Fatalf("ExtractTimestampMs(%q) = (%d, %v), want %d", got, ts, err, fixedClockMs)
		}
	}

	// Verify system reserved constants also pass validation.
	reserved := []struct {
		id     string
		prefix string
	}{
		{DefaultDemoTenantID, PrefixTenant},
		{DefaultDemoUserID, PrefixUser},
		{DefaultDemoWorkspaceID, PrefixWorkspace},
		{SystemTemplateTenantID, PrefixTenant},
		{BuiltinHolidayCalendarID, PrefixCalendar},
	}
	for _, r := range reserved {
		if !IsValidForPrefix(r.id, r.prefix) || !GlobalIDRegex.MatchString(r.id) {
			t.Fatalf("reserved constant %q failed prefix %q validation", r.id, r.prefix)
		}
	}
}

func TestInvalidIDRejections(t *testing.T) {
	if _, err := TryNew("tsk"); err == nil {
		t.Fatal("expected PhaseGrid prefix 'tsk' to be rejected in TaskGrid (must use 'tki')")
	}

	invalidSamples := []string{
		"",
		"tki_01je9v9900aabbccdde",                      // 23 chars (too short)
		"tki_01je9v9900aabbccdde12",                    // 25 chars (too long)
		"tsk_01je9v9900aabbccdde1",                     // forbidden prefix
		"TKI_01je9v9900aabbccdde1",                     // uppercase prefix
		"tki_01JE9V9900AABBCCDDE1",                     // uppercase suffix
		"tki_01je9v9900aabbccddi1",                     // forbidden Crockford char 'i'
		"tki_01je9v9900aabbccddl1",                     // forbidden Crockford char 'l'
		"tki_01je9v9900aabbccddo1",                     // forbidden Crockford char 'o'
		"tki_01je9v9900aabbccddu1",                     // forbidden Crockford char 'u'
		"tki-01je9v9900aabbccdde1",                     // wrong separator
		"tki_01je9v9900aabbccdd_1",                     // non-base32 char
	}
	for _, s := range invalidSamples {
		if IsValid(s) {
			t.Fatalf("IsValid(%q) = true, want false", s)
		}
		if GlobalIDRegex.MatchString(s) {
			t.Fatalf("GlobalIDRegex.MatchString(%q) = true, want false", s)
		}
	}
}

func TestSameMillisecondAndRollbackStrictMonotonicity(t *testing.T) {
	now := int64(1796950800500)
	gen := NewGenerator(func() int64 { return now })

	prev := ""
	for i := 0; i < 10_000; i++ {
		if i == 5000 {
			// Simulate NTP wall-clock backward jump by 150ms.
			now -= 150
		}
		if i == 7500 {
			// Advance clock forward beyond high-water mark.
			now += 300
		}
		curr := gen.New(PrefixTask)
		if prev != "" && strings.Compare(curr, prev) <= 0 {
			t.Fatalf("monotonic order violated at iter %d: prev=%q >= curr=%q", i, prev, curr)
		}
		prev = curr
	}
}

func TestConcurrentUniqueness(t *testing.T) {
	const workers = 50
	const perWorker = 1000
	results := make([][]string, workers)

	var wg sync.WaitGroup
	wg.Add(workers)
	for w := 0; w < workers; w++ {
		w := w
		go func() {
			defer wg.Done()
			local := make([]string, perWorker)
			for i := 0; i < perWorker; i++ {
				local[i] = New(PrefixAuditLog)
			}
			results[w] = local
		}()
	}
	wg.Wait()

	seen := make(map[string]struct{}, workers*perWorker)
	for w := 0; w < workers; w++ {
		prev := ""
		for i, v := range results[w] {
			if !IsValidForPrefix(v, PrefixAuditLog) {
				t.Fatalf("worker %d iter %d invalid ID %q", w, i, v)
			}
			// Each worker's observed sequence from the shared generator must also be strictly increasing!
			if prev != "" && v <= prev {
				t.Fatalf("worker %d monotonic violation: %q <= %q", w, v, prev)
			}
			prev = v
			if _, dup := seen[v]; dup {
				t.Fatalf("duplicate ID generated: %q", v)
			}
			seen[v] = struct{}{}
		}
	}
}

func TestRequestIDFormat(t *testing.T) {
	for i := 0; i < 100; i++ {
		reqID := NewRequestID()
		if !IsValidRequestID(reqID) || !RequestIDRegex.MatchString(reqID) {
			t.Fatalf("invalid request ID: %q", reqID)
		}
	}
	if IsValidRequestID("req_1234") || IsValidRequestID("req_0123456789ABCDEF") {
		t.Fatal("expected invalid request IDs to be rejected")
	}
}

func BenchmarkNewID(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = New(PrefixTask)
	}
}
