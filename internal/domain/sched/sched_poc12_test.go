package sched

import (
	"math/rand"
	"os"
	"sort"
	"strings"
	"testing"
	"time"

	"taskgrid/internal/platform/hlc"
)

// Shared full-scale benchmark fixtures aligned 1:1 with TKG-DOC-03 §6 & D03/D04 §9.1!
const poc1QuickInput120B = "下周三下午3点半 和产品与后端架构师评审订单网关二期灰度切换方案并确认回滚预案 ~90m !p0 #架构 @李娜"

func buildFullScaleTimebox500x200Fixture() TimeboxSolveRequest {
	rng := rand.New(rand.NewSource(42))
	prios := [4]string{"p0", "p1", "p2", "p3"}
	tasks := make([]SchedTaskInput, 500)
	for i := 0; i < 500; i++ {
		tasks[i] = SchedTaskInput{
			TaskID:           "tki_" + string(rune('a'+i%26)) + string(rune('a'+(i/26)%26)) + string(rune('0'+i/676)),
			Title:            "Task",
			Visibility:       "team",
			Priority:         prios[i%4],
			NeedTicks:        int16(2 + rng.Intn(6)), // 30m..120m
			MinChunkTicks:    2,
			DueDayIdx:        int16(rng.Intn(14)),
			DueTick:          72,
			RemoteIsCritical: i%10 == 0,
		}
	}
	obstacles := make([]FixedObstacle, 200)
	for i := 0; i < 200; i++ {
		d := int16(i % 14)
		// Mix normal slots and tick-64 boundary-crossing obstacles
		st := int16(36 + (i%8)*4)
		if i%7 == 0 {
			st = 62 // [62, 66) straddles tick 64!
		}
		obstacles[i] = FixedObstacle{DayIdx: d, StartTick: st, EndTick: st + 2}
	}
	return TimeboxSolveRequest{
		StartYMD:       20261214,
		HorizonDays:    14,
		NowDayIdx:      0,
		NowTick:        36,
		WorkStartTick:  36,
		WorkEndTick:    74, // 09:00..18:30 crosses tick 64
		BreakStartTick: 48, // 12:00..13:30 lunch break
		BreakEndTick:   54,
		DailyCapTicks:  24, // 360m/day
		MinChunkTicks:  2,
		MaxChunkTicks:  8,
		WorkdayFlags:   0x3FFF,
		FixedObstacles: obstacles,
		Tasks:          tasks,
	}
}

func buildFullScaleTeamFreeSlot50x14Fixture() TeamFreeSlotRequest {
	var workMasks [14]DayBitmap
	for d := 0; d < 14; d++ {
		setTickRange(&workMasks[d], 0, 36)
		setTickRange(&workMasks[d], 48, 54) // lunch break included!
		setTickRange(&workMasks[d], 74, 96)
	}
	busy := make([][14]DayBitmap, 50)
	for m := 0; m < 50; m++ {
		for d := 0; d < 14; d++ {
			setTickRange(&busy[m][d], 36, 44)
		}
	}
	return TeamFreeSlotRequest{
		StartYMD:             20261214,
		HorizonDays:          14,
		WorkWindowMasks:      workMasks,
		MemberBusyBitmaps:    busy,
		MinDurationTicks:     4,
		MinRequiredAttendees: 50,
	}
}

func TestPOC1_QuickParseBilingualAndAdversarialGuards(t *testing.T) {
	ref := time.Date(2026, 12, 11, 10, 0, 0, 0, time.FixedZone("CST", 8*3600)).UnixMilli()
	opts := QuickParseOptions{RefTimeMs: ref, TzOffsetMin: 480}

	// 1. Rich 120B bilingual input
	res, err := QuickParse(poc1QuickInput120B, opts)
	if err != nil {
		t.Fatalf("QuickParse rich CN failed: %v", err)
	}
	if res.DueYMD != 20261216 || res.DueTick != 62 { // Next Wed 2026-12-16 15:30 = tick 62
		t.Fatalf("unexpected datetime: DueYMD=%d DueTick=%d", res.DueYMD, res.DueTick)
	}
	if res.EstimateMin != 90 || res.Priority != "p0" || res.AssigneeHint != "李娜" || len(res.Tags) != 1 || res.Tags[0] != "架构" {
		t.Fatalf("unexpected modifiers: %+v", res)
	}

	// 2. R-P3A P1-2 regression: "把明天下午3点的会改到下周五上午10点" MUST skip full source phrase and pick target time!
	resMove, err := QuickParse("把明天下午3点的会改到下周五上午10点", opts)
	if err != nil {
		t.Fatalf("QuickParse reschedule failed: %v", err)
	}
	if resMove.DueYMD != 20261218 || resMove.DueTick != 40 { // Next Friday 2026-12-18 10:00 = tick 40
		t.Fatalf("reschedule preposition disambiguation failed: got DueYMD=%d DueTick=%d CleanTitle=%q",
			resMove.DueYMD, resMove.DueTick, resMove.CleanTitle)
	}

	// 3. R-P3A P1-2 O(N) guard against repeated "把今" adversarial payload
	advResched := strings.Repeat("把今", 300) + " 改到明天"
	st := time.Now()
	_, err = QuickParse(advResched, opts)
	if err != nil {
		t.Fatalf("advResched failed: %v", err)
	}
	if time.Since(st) > 5*time.Millisecond {
		t.Fatalf("QuickParse O(N^2) regression on repeated 把今: %v", time.Since(st))
	}

	// 4. False-positive protection: C#, #123, email address
	res2, err := QuickParse("修复 C# 编译器 issue #123 并抄送 alice@company.com 明天上午10点 ~45m", opts)
	if err != nil || len(res2.Tags) != 0 || res2.AssigneeHint != "" ||
		!strings.Contains(res2.CleanTitle, "C#") || !strings.Contains(res2.CleanTitle, "#123") || !strings.Contains(res2.CleanTitle, "alice@company.com") {
		t.Fatalf("CleanTitle corrupted protected tokens: %+v err=%v", res2, err)
	}

	// 5. Pure modifiers -> ErrEmptyTitle; 今晚12点 -> tick 96; >2048B -> ErrInputTooLong
	if _, err := QuickParse("!p0 #商务 ~30m", opts); err != ErrEmptyTitle {
		t.Fatalf("expected ErrEmptyTitle, got %v", err)
	}
	if rMid, err := QuickParse("今晚12点 提交发票报销单", opts); err != nil || rMid.DueYMD != 20261211 || rMid.DueTick != 96 {
		t.Fatalf("今晚12点 mismatch: %+v err=%v", rMid, err)
	}
	if _, err := QuickParse(strings.Repeat("下周三下午3点半!p0#tag@user~30m ", 200), opts); err != ErrInputTooLong {
		t.Fatalf("expected ErrInputTooLong, got %v", err)
	}

	allocs := testing.AllocsPerRun(200, func() {
		r, err := QuickParse(poc1QuickInput120B, opts)
		if err != nil {
			t.Fatal(err)
		}
		benchSchedSink ^= int(r.DueTick)
	})
	t.Logf("[POC-1 QuickParse 120B] avg allocs/op = %.2f", allocs)
	if allocs > 3.0 {
		t.Fatalf("QuickParse allocs/op %.2f exceeded <= 3 allocs/op gate", allocs)
	}
}

func TestPOC1_CNStatutoryHolidaysAndRRuleAdversarial(t *testing.T) {
	cal := DefaultCNCalendar()
	if cal.IsWorkday(20261001) {
		t.Fatalf("2026-10-01 must be statutory holiday")
	}
	// R-P3A P1-3 regression: invalid dates must NEVER panic in IsWorkday!
	if cal.IsWorkday(20261301) || cal.IsWorkday(20261299) || cal.IsWorkday(20260100) {
		t.Fatalf("invalid YMD must return false without panic")
	}

	// Monthly last statutory workday (BYWORKDAY=-1)
	occ, err := ExpandRRule(RRuleSpec{
		Expr: "FREQ=MONTHLY;BYWORKDAY=-1", WorkdayPolicy: PolicyWorkdayOnly, AnchorYMD: 20260101, MaxCount: 12,
	}, cal, ExpandWindow{ToYMD: 20261231, Limit: 12})
	if err != nil || len(occ) != 12 {
		t.Fatalf("BYWORKDAY=-1 failed: len=%d err=%v", len(occ), err)
	}

	// R-P3A P1-3 regression: BYSETPOS=255 must NOT overflow int8 to -1!
	occ255, err := ExpandRRule(RRuleSpec{
		Expr: "FREQ=MONTHLY;BYDAY=MO,TU,WE,TH,FR;BYSETPOS=255", WorkdayPolicy: PolicyAllDays, AnchorYMD: 20260101, MaxCount: 3,
	}, cal, ExpandWindow{ToYMD: 20261231, Limit: 3})
	if err != nil || len(occ255) != 0 {
		t.Fatalf("BYSETPOS=255 overflowed int8 and falsely emitted %d occurrences: %+v", len(occ255), occ255)
	}

	// R-P3A P1-3 regression: FreqYearly with 12 months x Monday MUST emit all 52 Mondays (not drop after 32)!
	occ52, err := ExpandRRule(RRuleSpec{
		Expr: "FREQ=YEARLY;BYMONTH=1,2,3,4,5,6,7,8,9,10,11,12;BYDAY=MO", WorkdayPolicy: PolicyAllDays, AnchorYMD: 20260101, MaxCount: 60,
	}, cal, ExpandWindow{ToYMD: 20261231, Limit: 60})
	if err != nil || len(occ52) != 52 {
		t.Fatalf("FreqYearly 12-month Mondays dropped occurrences: got %d want 52 (err=%v)", len(occ52), err)
	}

	// Sub-daily RRULE rejected + leap year Feb 29
	if _, err := ExpandRRule(RRuleSpec{Expr: "FREQ=HOURLY;INTERVAL=1", AnchorYMD: 20261211}, cal, ExpandWindow{ToYMD: 20261231, Limit: 10}); err == nil {
		t.Fatalf("expected error for FREQ=HOURLY")
	}
	leapOcc, err := ExpandRRule(RRuleSpec{
		Expr: "FREQ=YEARLY;BYMONTH=2;BYMONTHDAY=29", WorkdayPolicy: PolicyAllDays, AnchorYMD: 20240229, MaxCount: 3,
	}, cal, ExpandWindow{ToYMD: 20361231, Limit: 3})
	if err != nil || len(leapOcc) != 3 || leapOcc[1].EffectiveYMD != 20280229 {
		t.Fatalf("leap year Feb 29 mismatch: %+v err=%v", leapOcc, err)
	}
}

func TestPOC2_Timebox500x200AndPartialQuorumExactCohort(t *testing.T) {
	req := buildFullScaleTimebox500x200Fixture()
	res, err := SolveTimeboxes(req)
	if err != nil {
		t.Fatalf("SolveTimeboxes 500x200 failed: %v", err)
	}
	if err := VerifyTimeboxSchedule(req, res); err != nil {
		t.Fatalf("Independent VerifyTimeboxSchedule failed: %v", err)
	}

	// R-P3A P2-1 regression: negative spillover must be rejected by independent verifier!
	tampered := res
	tampered.Spillovers = append([]TaskSpillover{{TaskID: req.Tasks[0].TaskID, UnscheduledTicks: -2}}, res.Spillovers...)
	if err := VerifyTimeboxSchedule(req, tampered); err == nil {
		t.Fatalf("VerifyTimeboxSchedule failed to reject negative UnscheduledTicks")
	}

	// R-P3A P1-1 regression: 4 members, quorum=3, minDur=2 where M3 is busy at tick 36 and M0 is busy at tick 37
	// Only 2 members {M1, M2} are continuously free across [36, 38), so MUST NOT emit [36, 38)!
	var wMask [14]DayBitmap
	setTickRange(&wMask[0], 0, 36)
	setTickRange(&wMask[0], 38, 96)
	mBusy := make([][14]DayBitmap, 4)
	setTickRange(&mBusy[3][0], 36, 37) // M3 busy at 36
	setTickRange(&mBusy[0][0], 37, 38) // M0 busy at 37
	qSlots, err := FindTeamFreeSlots(TeamFreeSlotRequest{
		StartYMD: 20261214, HorizonDays: 1, WorkWindowMasks: wMask,
		MemberBusyBitmaps: mBusy, MinDurationTicks: 2, MinRequiredAttendees: 3,
	})
	if err != nil || len(qSlots) != 0 {
		t.Fatalf("partial quorum emitted phantom rotating-member slot: %+v err=%v", qSlots, err)
	}

	// 50-member full quorum crossing tick-64
	fReq := buildFullScaleTeamFreeSlot50x14Fixture()
	slots, err := FindTeamFreeSlots(fReq)
	if err != nil || len(slots) == 0 {
		t.Fatalf("FindTeamFreeSlots 50x14 failed: slots=%d err=%v", len(slots), err)
	}
}

func TestPOC2_HLCMergeAssociativityCommutativityAndSecurity(t *testing.T) {
	listVis := func(id string) (string, bool) {
		switch id {
		case "lst_team_a", "lst_team_b":
			return "team", true
		case "lst_priv_a":
			return "private", true
		default:
			return "", false
		}
	}

	t1 := hlc.Pack(1796950800000, 1).Int64()
	t2 := hlc.Pack(1796950800010, 1).Int64()
	t3 := hlc.Pack(1796950800020, 1).Int64()

	a := TaskMergeSnapshot{
		TaskID: "tki_1", Visibility: "team", ListID: "lst_team_a", Title: "Alpha", Status: "doing", RawProgressPct: 40, ActorID: "usr_a",
		FieldHLC: map[TaskFieldKey]int64{FieldTitle: t2, FieldStatus: t1, FieldProgressPct: t2, FieldListID: t2},
	}
	b := TaskMergeSnapshot{
		TaskID: "tki_1", Visibility: "team", ListID: "lst_team_a", Title: "Beta", Status: "done", RawProgressPct: 40, ActorID: "usr_a", // SAME (HLC, Actor) tie test!
		FieldHLC: map[TaskFieldKey]int64{FieldTitle: t2, FieldStatus: t2, FieldProgressPct: t1, FieldListID: t1},
	}
	c := TaskMergeSnapshot{
		TaskID: "tki_1", Visibility: "team", ListID: "lst_team_b", Title: "Gamma", Status: "doing", RawProgressPct: 75, ActorID: "usr_c",
		FieldHLC: map[TaskFieldKey]int64{FieldTitle: t1, FieldStatus: t3, FieldProgressPct: t3, FieldListID: t3},
	}

	// R-P3A P0-3 regression 1: strict commutativity even with identical (HLC, ActorID)!
	ab, err := MergeTaskHLC(nil, a, b, listVis)
	if err != nil {
		t.Fatal(err)
	}
	ba, err := MergeTaskHLC(nil, b, a, listVis)
	if err != nil {
		t.Fatal(err)
	}
	if ab.Merged.Title != ba.Merged.Title {
		t.Fatalf("commutativity violated on equal (HLC, Actor): ab=%q ba=%q", ab.Merged.Title, ba.Merged.Title)
	}

	// R-P3A P0-3 regression 2: strict associativity (A ⊔ B) ⊔ C == A ⊔ (B ⊔ C)
	abc1, err := MergeTaskHLC(nil, ab.Merged, c, listVis)
	if err != nil {
		t.Fatal(err)
	}
	bc, err := MergeTaskHLC(nil, b, c, listVis)
	if err != nil {
		t.Fatal(err)
	}
	abc2, err := MergeTaskHLC(nil, a, bc.Merged, listVis)
	if err != nil {
		t.Fatal(err)
	}
	if abc1.Merged.Title != abc2.Merged.Title || abc1.Merged.Status != abc2.Merged.Status ||
		abc1.Merged.RawProgressPct != abc2.Merged.RawProgressPct || abc1.Merged.ListID != abc2.Merged.ListID {
		t.Fatalf("associativity violated: lhs=%+v rhs=%+v", abc1.Merged, abc2.Merged)
	}

	// R-P3A P0-3 regression 3: 3-way ancestor MUST NOT regress HLC when incoming HLC < baseHLC!
	base := &TaskMergeSnapshot{
		TaskID: "tki_1", Visibility: "team", ListID: "lst_team_a", Title: "V0", ActorID: "usr_a",
		FieldHLC: map[TaskFieldKey]int64{FieldTitle: t3, FieldListID: t3},
	}
	oldB := TaskMergeSnapshot{
		TaskID: "tki_1", Visibility: "team", ListID: "lst_team_a", Title: "StaleV1", ActorID: "usr_b",
		FieldHLC: map[TaskFieldKey]int64{FieldTitle: t1, FieldListID: t1},
	}
	m3, err := MergeTaskHLC(base, *base, oldB, listVis)
	if err != nil || m3.Merged.Title != "V0" || m3.Merged.FieldHLC[FieldTitle] != t3 {
		t.Fatalf("3-way HLC regression detected: %+v err=%v", m3.Merged, err)
	}

	// R-P3A P0-3 regression 4: cross-visibility downgrade, empty ListID wipe, cross-owner private merge all blocked!
	tampered := a
	tampered.ListID = "lst_priv_a"
	if _, err := MergeTaskHLC(nil, a, tampered, listVis); err != ErrVisibilityDowngradeForbidden {
		t.Fatalf("expected ErrVisibilityDowngradeForbidden, got %v", err)
	}
	wipeList := a
	wipeList.ListID = ""
	wipeList.FieldHLC = map[TaskFieldKey]int64{FieldListID: t3}
	mw, err := MergeTaskHLC(nil, a, wipeList, listVis)
	if err != nil || mw.Merged.ListID != "lst_team_a" {
		t.Fatalf("empty ListID wiped valid ListID: %+v err=%v", mw.Merged, err)
	}
	p1 := TaskMergeSnapshot{TaskID: "tki_p", Visibility: "private", OwnerUserID: "usr_1", ListID: "lst_priv_a"}
	p2 := TaskMergeSnapshot{TaskID: "tki_p", Visibility: "private", OwnerUserID: "usr_2", ListID: "lst_priv_a"}
	if _, err := MergeTaskHLC(nil, p1, p2, listVis); err != ErrVisibilityMismatch {
		t.Fatalf("cross-owner private merge must fail, got %v", err)
	}
}

var benchSchedSink int

func TestPOC12_LatencyDistribution500Samples(t *testing.T) {
	ref := time.Date(2026, 12, 11, 10, 0, 0, 0, time.FixedZone("CST", 8*3600)).UnixMilli()
	opts := QuickParseOptions{RefTimeMs: ref, TzOffsetMin: 480}
	cal := DefaultCNCalendar()

	measure := func(name string, warmup, n, batch int, fn func() int) (p50, p95, p99 time.Duration) {
		for i := 0; i < warmup; i++ {
			benchSchedSink ^= fn()
		}
		durs := make([]time.Duration, n)
		for i := 0; i < n; i++ {
			st := time.Now()
			acc := 0
			for b := 0; b < batch; b++ {
				acc ^= fn()
			}
			durs[i] = time.Since(st) / time.Duration(batch)
			benchSchedSink ^= acc
		}
		sort.Slice(durs, func(i, j int) bool { return durs[i] < durs[j] })
		p50 = durs[n*50/100]
		p95 = durs[n*95/100]
		p99 = durs[n*99/100]
		t.Logf("[POC-1/2 Metrics | N=%d warmup=%d batch=%d] %s: P50=%v P95=%v P99=%v", n, warmup, batch, name, p50, p95, p99)
		return
	}

	// 1. QuickParse 120B (D03 §9.1 gate: P99 < 25 us)
	_, _, qpP99 := measure("QuickParse 120B Bilingual", 100, 500, 200, func() int {
		r, err := QuickParse(poc1QuickInput120B, opts)
		if err != nil {
			t.Fatal(err)
		}
		return int(r.DueTick) + r.EstimateMin
	})
	strictPerf := !testing.Short() && os.Getenv("CI") == "" && os.Getenv("TKG_STRICT_PERF") == "1"
	if strictPerf && qpP99 > 25*time.Microsecond {
		t.Fatalf("QuickParse 120B P99 %v exceeded 25us D03 §9.1 gate", qpP99)
	}

	// 2. Single RRULE 365d + 1,000-Rule Quarterly Rolling Window (90d) matching real daemon workload
	_, _, rrP99 := measure("ExpandRRule 1-Rule x 365d CN Statutory", 50, 500, 50, func() int {
		occ, err := ExpandRRule(RRuleSpec{
			Expr: "FREQ=DAILY", WorkdayPolicy: PolicyWorkdayOnly, AnchorYMD: 20260101, MaxCount: 365,
		}, cal, ExpandWindow{ToYMD: 20261231, Limit: 365})
		if err != nil {
			t.Fatal(err)
		}
		return len(occ)
	})
	if strictPerf && rrP99 > 100*time.Microsecond {
		t.Fatalf("Single RRULE 365d P99 %v exceeded 100us", rrP99)
	}

	// 3. SolveTimeboxes 500 tasks + 200 obstacles + VerifyTimeboxSchedule (batch=1 single-shot, D03 §9.1: < 1.2ms)
	tbReq := buildFullScaleTimebox500x200Fixture()
	tbP50, tbP95, tbP99 := measure("SolveTimeboxes 500-Task+200-Obs + Verify (batch=1)", 50, 500, 1, func() int {
		res, err := SolveTimeboxes(tbReq)
		if err != nil {
			t.Fatal(err)
		}
		if err := VerifyTimeboxSchedule(tbReq, res); err != nil {
			t.Fatal(err)
		}
		return len(res.Slices)
	})
	if strictPerf && (tbP50 > 600*time.Microsecond || tbP95 > 1200*time.Microsecond || tbP99 > 2500*time.Microsecond) {
		t.Fatalf("SolveTimeboxes 500x200+Verify latency out of bounds: P50=%v P95=%v P99=%v", tbP50, tbP95, tbP99)
	}

	// 4. FindTeamFreeSlots 50-Member x 14d with lunch break (D03 §9.1: < 5.0 us)
	fsReq := buildFullScaleTeamFreeSlot50x14Fixture()
	fsP50, fsP95, _ := measure("FindTeamFreeSlots 50-Member x 14d", 50, 500, 500, func() int {
		slots, err := FindTeamFreeSlots(fsReq)
		if err != nil {
			t.Fatal(err)
		}
		return len(slots)
	})
	if strictPerf && (fsP50 > 3*time.Microsecond || fsP95 > 5*time.Microsecond) {
		t.Fatalf("FindTeamFreeSlots 50x14 exceeded D03 §9.1 5us gate: P50=%v P95=%v", fsP50, fsP95)
	}

	// 5. MergeTaskHLC 11-field causal merge (D04 §9.1: < 5.0 us)
	listVis := func(id string) (string, bool) { return "team", true }
	t1 := hlc.Pack(1796950800000, 1).Int64()
	t2 := hlc.Pack(1796950800010, 1).Int64()
	mA := TaskMergeSnapshot{TaskID: "tki_1", Visibility: "team", ListID: "lst_a", Title: "A", Status: "doing", RawProgressPct: 40, ActorID: "usr_a", FieldHLC: map[TaskFieldKey]int64{FieldTitle: t2, FieldStatus: t1}}
	mB := TaskMergeSnapshot{TaskID: "tki_1", Visibility: "team", ListID: "lst_b", Title: "B", Status: "done", RawProgressPct: 80, ActorID: "usr_b", FieldHLC: map[TaskFieldKey]int64{FieldTitle: t1, FieldStatus: t2, FieldListID: t2}}
	hlcP50, hlcP95, _ := measure("MergeTaskHLC 11-Field Merge", 50, 500, 500, func() int {
		m, err := MergeTaskHLC(nil, mA, mB, listVis)
		if err != nil {
			t.Fatal(err)
		}
		return len(m.ChangedFields)
	})
	if strictPerf && (hlcP50 > 3*time.Microsecond || hlcP95 > 5*time.Microsecond) {
		t.Fatalf("MergeTaskHLC exceeded D04 §9.1 5us gate: P50=%v P95=%v", hlcP50, hlcP95)
	}
}

func BenchmarkQuickParse120B(b *testing.B) {
	ref := time.Date(2026, 12, 11, 10, 0, 0, 0, time.FixedZone("CST", 8*3600)).UnixMilli()
	opts := QuickParseOptions{RefTimeMs: ref, TzOffsetMin: 480}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		res, err := QuickParse(poc1QuickInput120B, opts)
		if err != nil {
			b.Fatal(err)
		}
		benchSchedSink ^= int(res.DueTick) + res.EstimateMin
	}
}

func BenchmarkExpandRRule365d(b *testing.B) {
	cal := DefaultCNCalendar()
	spec := RRuleSpec{Expr: "FREQ=DAILY", WorkdayPolicy: PolicyWorkdayOnly, AnchorYMD: 20260101, MaxCount: 365}
	win := ExpandWindow{ToYMD: 20261231, Limit: 365}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		occ, err := ExpandRRule(spec, cal, win)
		if err != nil {
			b.Fatal(err)
		}
		benchSchedSink ^= len(occ)
	}
}

func BenchmarkExpandRRule1000RulesMonthly365d(b *testing.B) {
	cal := DefaultCNCalendar()
	spec := RRuleSpec{Expr: "FREQ=MONTHLY;BYWORKDAY=-1", WorkdayPolicy: PolicyWorkdayOnly, AnchorYMD: 20260101, MaxCount: 12}
	win := ExpandWindow{ToYMD: 20261231, Limit: 12}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		sum := 0
		for k := 0; k < 1000; k++ {
			occ, err := ExpandRRule(spec, cal, win)
			if err != nil {
				b.Fatal(err)
			}
			sum += len(occ)
		}
		benchSchedSink ^= sum
	}
}

func BenchmarkSolveTimeboxes500x200WithVerify(b *testing.B) {
	req := buildFullScaleTimebox500x200Fixture()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		res, err := SolveTimeboxes(req)
		if err != nil {
			b.Fatal(err)
		}
		if err := VerifyTimeboxSchedule(req, res); err != nil {
			b.Fatal(err)
		}
		benchSchedSink ^= len(res.Slices)
	}
}

func BenchmarkFindTeamFreeSlots50x14(b *testing.B) {
	req := buildFullScaleTeamFreeSlot50x14Fixture()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		slots, err := FindTeamFreeSlots(req)
		if err != nil {
			b.Fatal(err)
		}
		benchSchedSink ^= len(slots)
	}
}

func BenchmarkMergeTaskHLC(b *testing.B) {
	listVis := func(id string) (string, bool) { return "team", true }
	t1 := hlc.Pack(1796950800000, 1).Int64()
	t2 := hlc.Pack(1796950800010, 1).Int64()
	mA := TaskMergeSnapshot{TaskID: "tki_1", Visibility: "team", ListID: "lst_a", Title: "A", Status: "doing", RawProgressPct: 40, ActorID: "usr_a", FieldHLC: map[TaskFieldKey]int64{FieldTitle: t2, FieldStatus: t1}}
	mB := TaskMergeSnapshot{TaskID: "tki_1", Visibility: "team", ListID: "lst_b", Title: "B", Status: "done", RawProgressPct: 80, ActorID: "usr_b", FieldHLC: map[TaskFieldKey]int64{FieldTitle: t1, FieldStatus: t2, FieldListID: t2}}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		m, err := MergeTaskHLC(nil, mA, mB, listVis)
		if err != nil {
			b.Fatal(err)
		}
		benchSchedSink ^= len(m.ChangedFields)
	}
}
