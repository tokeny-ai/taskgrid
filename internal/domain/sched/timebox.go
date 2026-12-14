package sched

import (
	"math/bits"
	"sort"
)

// hiSentinelMask permanently sets bits 32..63 of DayBitmap[1] (ticks 96..127) to 1
// so bits.TrailingZeros64(^bm[1]) naturally terminates at tick 96 without branches.
const hiSentinelMask uint64 = 0xFFFFFFFF00000000

// DayBitmap encodes 96 15-minute slots of a single day:
//   - word[0] bits 0..63 -> ticks 0..63 (00:00..16:00)
//   - word[1] bits 0..31 -> ticks 64..95 (16:00..24:00), bits 32..63 = hiSentinelMask
type DayBitmap [2]uint64

// SchedTaskInput describes a candidate task for SolveTimeboxes (D03 §5.2).
type SchedTaskInput struct {
	TaskID           string
	Title            string
	Visibility       string // "private" | "team"
	Priority         string // "p0" | "p1" | "p2" | "p3"
	NeedTicks        int16  // required 15m ticks (>= 1)
	MinChunkTicks    int16  // per-task minimum contiguous block (<= 0 falls back to req.MinChunkTicks)
	DueDayIdx        int16  // offset relative to StartYMD; 32767 if no due date
	DueTick          int16  // 0..96 (< 0 all-day due normalized to 96)
	RemoteIsCritical bool   // PhaseGrid critical-path leaf task (-24h virtual deadline boost)
}

// FixedObstacle represents an immovable calendar anchor (meeting, locked block, external event).
type FixedObstacle struct {
	DayIdx    int16
	StartTick int16
	EndTick   int16
}

// TimeboxSolveRequest specifies a 1..14 day 15m auto-timeboxing problem.
type TimeboxSolveRequest struct {
	StartYMD          int
	HorizonDays       int16   // 1..14
	NowDayIdx         int16   // 0 when StartYMD is today ([0, NowTick) masked as elapsed)
	NowTick           int16   // ceil((secOfDay+899)/900) injected by caller (zero time.Now()!)
	WorkStartTick     int16
	WorkEndTick       int16
	BreakStartTick    int16
	BreakEndTick      int16
	DailyCapTicks     int16   // max daily focus ticks (e.g. 360m = 24 ticks; <=0 means unlimited up to window)
	PreUsedDailyTicks []int16 // daily capacity ticks already consumed by locked/completed task blocks
	MinChunkTicks     int16   // default minimum contiguous block (default 2 = 30m)
	MaxChunkTicks     int16   // default maximum single block before 1-tick breather (default 8 = 120m)
	WorkdayFlags      uint16  // bit d (0..13) == 1 indicates day d accepts work tasks
	FixedObstacles    []FixedObstacle
	Tasks             []SchedTaskInput
}

// PlannedSlice is an assigned half-open 15m interval [StartTick, EndTick) on DayIdx.
type PlannedSlice struct {
	TaskID    string
	DayIdx    int16
	DayYMD    int
	StartTick int16
	EndTick   int16
}

// TaskSpillover reports unscheduled capacity shortfall or deadline tardiness for a task.
type TaskSpillover struct {
	TaskID           string
	RequestedTicks   int16
	ScheduledTicks   int16
	UnscheduledTicks int16
	LateTicks        int16
	Reason           string
}

// TimeboxSolveResult holds verified non-overlapping slices and spillover diagnostics.
type TimeboxSolveResult struct {
	Slices     []PlannedSlice
	Spillovers []TaskSpillover
	DailyTicks []int16
}

// TeamFreeSlotRequest specifies a 50-member zero-privacy-leak free-slot intersection query.
type TeamFreeSlotRequest struct {
	StartYMD             int
	HorizonDays          int16           // 1..14
	WorkWindowMasks      [14]DayBitmap   // non-working ticks set to 1
	MemberBusyBitmaps    [][14]DayBitmap // len <= 50; private+team busy ticks folded with zero text
	MinDurationTicks     int16           // >= 1
	MinRequiredAttendees int             // 1..len(MemberBusyBitmaps)
}

// FreeSlotWindow contains strictly numeric availability coordinates (zero private text/IDs).
type FreeSlotWindow struct {
	DayIdx           int16 `json:"-"`
	DayYMD           int   `json:"dayYmd"`
	StartTick        int16 `json:"startTick"`
	EndTick          int16 `json:"endTick"`
	DurationMin      int16 `json:"durationMin"`
	AvailableMembers int   `json:"availableMembers"`
}

// wordRangeMask returns a 64-bit mask with bits [lo, hi) set to 1 (0 <= lo < hi <= 64),
// immune to the uint64(1)<<64 shift trap.
func wordRangeMask(lo, hi int16) uint64 {
	width := hi - lo
	if width <= 0 {
		return 0
	}
	if width >= 64 {
		return ^uint64(0)
	}
	return ((uint64(1) << uint(width)) - 1) << uint(lo)
}

// setTickRange marks [startTick, endTick) as occupied (1) in bm across the tick-64 boundary.
func setTickRange(bm *DayBitmap, startTick, endTick int16) {
	st := clampInt16(startTick, 0, TicksPerDay)
	et := clampInt16(endTick, st, TicksPerDay)
	if st >= et {
		return
	}
	if st < 64 {
		bm[0] |= wordRangeMask(st, minInt16(et, 64))
	}
	if et > 64 {
		bm[1] |= wordRangeMask(maxInt16(st, 64)-64, et-64)
	}
}

// SetRange marks [startTick, endTick) as occupied in bm (exported helper for callers/tests).
func (bm *DayBitmap) SetRange(startTick, endTick int16) {
	bm[1] |= hiSentinelMask
	setTickRange(bm, startTick, endTick)
}

// nextFreeRun scans from cursor (0..96) for the next contiguous free (0-bit) interval
// [runStart, runEnd), seamlessly bridging word[0] and word[1] across 16:00 (tick 64).
func nextFreeRun(bm *DayBitmap, cursor int16) (int16, int16) {
	cur := clampInt16(cursor, 0, TicksPerDay)
	if cur >= TicksPerDay {
		return TicksPerDay, TicksPerDay
	}

	var runStart int16 = TicksPerDay
	if cur < 64 {
		masked0 := bm[0] | wordRangeMask(0, cur)
		tz := int16(bits.TrailingZeros64(^masked0))
		if tz < 64 {
			runStart = tz
		} else {
			cur = 64
		}
	}
	if runStart == TicksPerDay {
		masked1 := bm[1] | hiSentinelMask | wordRangeMask(0, cur-64)
		tz1 := int16(bits.TrailingZeros64(^masked1))
		if tz1 >= 32 {
			return TicksPerDay, TicksPerDay
		}
		runStart = 64 + tz1
	}

	if runStart < 64 {
		freeIn0 := int16(bits.TrailingZeros64(bm[0] >> uint(runStart)))
		runEnd := runStart + freeIn0
		if runEnd < 64 {
			return runStart, runEnd
		}
		// Seamlessly bridge across 16:00 (tick 64) into word[1]!
		freeIn1 := int16(bits.TrailingZeros64(bm[1] | hiSentinelMask))
		return runStart, 64 + freeIn1
	}
	freeIn1 := int16(bits.TrailingZeros64((bm[1] | hiSentinelMask) >> uint(runStart-64)))
	return runStart, minInt16(TicksPerDay, runStart+freeIn1)
}

func priorityRank(p string) uint8 {
	switch p {
	case "p0", "P0":
		return 0
	case "p1", "P1":
		return 1
	case "p2", "P2":
		return 2
	default:
		return 3
	}
}

// SolveTimeboxes packs tasks into 15-minute slots across a 1..14 day [2]uint64 bitmap
// horizon using EDF slack + PhaseGrid critical-path virtual deadline boost and a
// two-pass Frobenius anti-starvation allocator, then self-verifies via VerifyTimeboxSchedule.
func SolveTimeboxes(req TimeboxSolveRequest) (TimeboxSolveResult, error) {
	if req.HorizonDays < 1 || req.HorizonDays > MaxSolveHorizonDays {
		return TimeboxSolveResult{}, ErrSolverHorizonExceeded
	}
	workStart := clampInt16(req.WorkStartTick, 0, TicksPerDay)
	workEnd := clampInt16(req.WorkEndTick, workStart, TicksPerDay)
	breakStart := clampInt16(req.BreakStartTick, 0, TicksPerDay)
	breakEnd := clampInt16(req.BreakEndTick, breakStart, TicksPerDay)
	nowTick := clampInt16(req.NowTick, 0, TicksPerDay)

	defaultMinChunk := req.MinChunkTicks
	if defaultMinChunk <= 0 {
		defaultMinChunk = 2
	}
	defaultMinChunk = clampInt16(defaultMinChunk, 1, TicksPerDay)

	maxChunk := req.MaxChunkTicks
	if maxChunk < defaultMinChunk {
		maxChunk = maxInt16(8, defaultMinChunk)
	}
	maxChunk = clampInt16(maxChunk, defaultMinChunk, TicksPerDay)

	// Precompute calendar YYYYMMDD for each horizon day on stack.
	var horizonYMD [MaxSolveHorizonDays]int
	baseYMD := req.StartYMD
	if !validYMD(baseYMD) {
		baseYMD = 20260101
	}
	for d := int16(0); d < req.HorizonDays; d++ {
		horizonYMD[d] = addDaysYMD(baseYMD, int(d))
	}

	// Deduplicate tasks by TaskID and normalize DueTick.
	dedupTasks := make([]SchedTaskInput, 0, len(req.Tasks))
	seenIDs := make(map[string]struct{}, len(req.Tasks))
	for _, tk := range req.Tasks {
		if tk.TaskID == "" || tk.NeedTicks <= 0 {
			continue
		}
		if _, dup := seenIDs[tk.TaskID]; dup {
			continue
		}
		seenIDs[tk.TaskID] = struct{}{}
		if tk.DueTick < 0 {
			tk.DueTick = TicksPerDay
		} else {
			tk.DueTick = clampInt16(tk.DueTick, 0, TicksPerDay)
		}
		dedupTasks = append(dedupTasks, tk)
	}

	// Phase 1: Initialize 224-byte stack DayBitmap array & PreUsedDailyTicks.
	var occupied [MaxSolveHorizonDays]DayBitmap
	dailyUsed := make([]int16, req.HorizonDays)
	for d := int16(0); d < req.HorizonDays; d++ {
		if int(d) < len(req.PreUsedDailyTicks) && req.PreUsedDailyTicks[d] > 0 {
			dailyUsed[d] = clampInt16(req.PreUsedDailyTicks[d], 0, TicksPerDay)
		}
		occupied[d][1] = hiSentinelMask
		if (req.WorkdayFlags>>uint(d))&1 == 0 {
			occupied[d][0], occupied[d][1] = ^uint64(0), ^uint64(0)
			continue
		}
		setTickRange(&occupied[d], 0, workStart)
		setTickRange(&occupied[d], breakStart, breakEnd)
		setTickRange(&occupied[d], workEnd, TicksPerDay)
		if d < req.NowDayIdx {
			occupied[d][0], occupied[d][1] = ^uint64(0), ^uint64(0)
		} else if d == req.NowDayIdx && nowTick > 0 {
			setTickRange(&occupied[d], 0, nowTick)
		}
	}
	for _, obs := range req.FixedObstacles {
		if obs.DayIdx >= 0 && obs.DayIdx < req.HorizonDays {
			setTickRange(&occupied[obs.DayIdx], obs.StartTick, obs.EndTick)
		}
	}

	// Phase 2: Monotonic virtual urgency sort (EDF slack + PhaseGrid 24h boost + Priority + TaskID).
	order := make([]int, len(dedupTasks))
	for i := range dedupTasks {
		order[i] = i
	}
	sort.Slice(order, func(a, b int) bool {
		ta, tb := &dedupTasks[order[a]], &dedupTasks[order[b]]
		hasDueA, hasDueB := ta.DueDayIdx < 30000, tb.DueDayIdx < 30000
		if hasDueA != hasDueB {
			return hasDueA
		}
		if hasDueA {
			dueA := int32(ta.DueDayIdx)*TicksPerDay + int32(ta.DueTick)
			dueB := int32(tb.DueDayIdx)*TicksPerDay + int32(tb.DueTick)
			if ta.RemoteIsCritical {
				dueA -= TicksPerDay
			}
			if tb.RemoteIsCritical {
				dueB -= TicksPerDay
			}
			slackA := dueA - int32(ta.NeedTicks)
			slackB := dueB - int32(tb.NeedTicks)
			if slackA != slackB {
				return slackA < slackB
			}
		}
		if ta.RemoteIsCritical != tb.RemoteIsCritical {
			return ta.RemoteIsCritical
		}
		pa, pb := priorityRank(ta.Priority), priorityRank(tb.Priority)
		if pa != pb {
			return pa < pb
		}
		return ta.TaskID < tb.TaskID
	})

	// Phase 3: Two-pass Frobenius anti-starvation packing with exact I4 single-tail equivalence.
	slices := make([]PlannedSlice, 0, len(dedupTasks)*2)
	var spillovers []TaskSpillover

	for _, idx := range order {
		task := dedupTasks[idx]
		taskMin := task.MinChunkTicks
		if taskMin <= 0 {
			taskMin = defaultMinChunk
		}
		taskMin = clampInt16(taskMin, 1, TicksPerDay)
		taskMax := maxInt16(maxChunk, taskMin)
		effMin := minInt16(task.NeedTicks, taskMin)

		rem := task.NeedTicks
		var lateTicks int16
		tailSliceEmitted := false

		// passMode:
		//   0 = Pass 1 (strict anti-sliver guard + Frobenius rem < 2*effMin single-wide-slot exemption)
		//   1 = Pass 2a (allows packing chunks >= effMin without anti-sliver block, plus exact full tail rem < effMin in one slice)
		//   2 = Pass 2b (if rem < effMin still unscheduled because all remaining gaps < rem, emit at most 1 partial tail slice >= 1 tick)
		packPass := func(passMode uint8) {
			for d := int16(0); d < req.HorizonDays && rem > 0; d++ {
				if passMode > 0 && tailSliceEmitted && rem < effMin {
					return
				}
				reqMin := effMin
				if passMode == 1 && rem < effMin {
					reqMin = rem // try to pack the entire remaining tail into a single sub-min slice first
				} else if passMode == 2 && rem < effMin && !tailSliceEmitted {
					reqMin = 1 // fallback: emit at most ONE partial tail slice (>= 1 tick)
				}

				capLeft := int16(TicksPerDay)
				if req.DailyCapTicks > 0 {
					capLeft = req.DailyCapTicks - dailyUsed[d]
					if capLeft < reqMin {
						continue
					}
				}

				cursor := int16(0)
				for cursor < TicksPerDay && rem > 0 {
					if passMode > 0 && tailSliceEmitted && rem < effMin {
						return
					}
					if passMode == 1 && rem < effMin {
						reqMin = rem
					} else if passMode == 2 && rem < effMin && !tailSliceEmitted {
						reqMin = 1
					} else {
						reqMin = effMin
					}

					runStart, runEnd := nextFreeRun(&occupied[d], cursor)
					if runStart >= TicksPerDay {
						break
					}
					cursor = runEnd
					runLen := runEnd - runStart
					if runLen < reqMin {
						continue
					}

					// Frobenius indivisible window exemption: when rem < 2*effMin (e.g. min=4, max=6, rem=7),
					// allow a single wide slot to absorb all of rem in one contiguous focus block.
					chunkCap := taskMax
					if rem < 2*effMin && rem > chunkCap {
						chunkCap = rem
					}
					maxAllowed := minInt16(rem, minInt16(runLen, chunkCap))
					if req.DailyCapTicks > 0 && capLeft < maxAllowed {
						maxAllowed = capLeft
					}
					if maxAllowed < reqMin {
						continue
					}

					alloc := maxAllowed
					if passMode == 0 {
						// Pass 1 strict Anti-Sliver Guard: never leave an unschedulable sliver 0 < rem-alloc < effMin.
						if rem-alloc > 0 && rem-alloc < effMin {
							if rem-effMin >= effMin && rem-effMin <= maxAllowed {
								alloc = rem - effMin
							} else {
								continue
							}
						}
					}

					if alloc < effMin {
						tailSliceEmitted = true
					}

					endTick := runStart + alloc
					setTickRange(&occupied[d], runStart, endTick)
					dailyUsed[d] += alloc
					capLeft -= alloc
					rem -= alloc

					if endTick < runEnd {
						if alloc >= taskMax && rem > 0 {
							// Leave a 1-tick (15m) breathing buffer after hitting single-block maxChunk.
							cursor = minInt16(TicksPerDay, endTick+1)
						} else {
							cursor = endTick
						}
					}

					if d > task.DueDayIdx {
						lateTicks += alloc
					} else if d == task.DueDayIdx && endTick > task.DueTick {
						lateTicks += endTick - maxInt16(runStart, task.DueTick)
					}

					slices = append(slices, PlannedSlice{
						TaskID:    task.TaskID,
						DayIdx:    d,
						DayYMD:    horizonYMD[d],
						StartTick: runStart,
						EndTick:   endTick,
					})
					if req.DailyCapTicks > 0 && capLeft <= 0 {
						break
					}
				}
			}
		}

		packPass(0)
		if rem > 0 {
			packPass(1)
			if rem > 0 && rem < effMin && !tailSliceEmitted {
				packPass(2)
			}
		}

		if rem > 0 || lateTicks > 0 {
			reason := "DEADLINE_EXCEEDED"
			if rem > 0 {
				reason = "CAPACITY_EXHAUSTED_IN_HORIZON"
			}
			spillovers = append(spillovers, TaskSpillover{
				TaskID:           task.TaskID,
				RequestedTicks:   task.NeedTicks,
				ScheduledTicks:   task.NeedTicks - rem,
				UnscheduledTicks: rem,
				LateTicks:        lateTicks,
				Reason:           reason,
			})
		}
	}

	res := TimeboxSolveResult{
		Slices:     slices,
		Spillovers: spillovers,
		DailyTicks: dailyUsed,
	}
	if err := VerifyTimeboxSchedule(req, res); err != nil {
		return TimeboxSolveResult{}, err
	}
	return res, nil
}

// FindTeamFreeSlots computes common available meeting intervals across up to 50
// members × 14 days via bitwise 64-bit intersections (< 5 us, zero private metadata).
func FindTeamFreeSlots(req TeamFreeSlotRequest) ([]FreeSlotWindow, error) {
	memberCount := len(req.MemberBusyBitmaps)
	if req.HorizonDays < 1 || req.HorizonDays > MaxSolveHorizonDays || memberCount > MaxTeamFreeSlotMembers {
		return nil, ErrSolverHorizonExceeded
	}
	if memberCount == 0 {
		return nil, nil
	}
	minTicks := req.MinDurationTicks
	if minTicks < 1 {
		minTicks = 1
	}
	if minTicks > TicksPerDay || req.MinRequiredAttendees > memberCount {
		return []FreeSlotWindow{}, nil
	}
	reqAttendees := req.MinRequiredAttendees
	if reqAttendees <= 0 {
		reqAttendees = memberCount
	}

	baseYMD := req.StartYMD
	if !validYMD(baseYMD) {
		baseYMD = 20260101
	}

	out := make([]FreeSlotWindow, 0, int(req.HorizonDays)*2)

	// Fast path: full attendance required (pure 64-bit OR across all member busy bitmaps).
	if reqAttendees == memberCount {
		for d := int16(0); d < req.HorizonDays; d++ {
			dayYMD := addDaysYMD(baseYMD, int(d))
			union := req.WorkWindowMasks[d]
			union[1] |= hiSentinelMask
			for m := 0; m < memberCount; m++ {
				union[0] |= req.MemberBusyBitmaps[m][d][0]
				union[1] |= req.MemberBusyBitmaps[m][d][1]
			}
			cursor := int16(0)
			for cursor < TicksPerDay {
				runStart, runEnd := nextFreeRun(&union, cursor)
				if runStart >= TicksPerDay {
					break
				}
				cursor = runEnd
				durTicks := runEnd - runStart
				if durTicks >= minTicks {
					out = append(out, FreeSlotWindow{
						DayIdx:           d,
						DayYMD:           dayYMD,
						StartTick:        runStart,
						EndTick:          runEnd,
						DurationMin:      durTicks * MinutesPerTick,
						AvailableMembers: memberCount,
					})
				}
			}
		}
		return out, nil
	}

	// Partial quorum path (1 <= reqAttendees < memberCount): exact 64-bit member bitmask per tick
	// (memberCount <= 50 <= 64) guaranteeing the SAME >= reqAttendees members remain continuously free!
	allMembersMask := (uint64(1) << uint(memberCount)) - 1
	for d := int16(0); d < req.HorizonDays; d++ {
		dayYMD := addDaysYMD(baseYMD, int(d))
		wMask0 := req.WorkWindowMasks[d][0]
		wMask1 := req.WorkWindowMasks[d][1] | hiSentinelMask

		var availMask [TicksPerDay]uint64
		for t := 0; t < 64; t++ {
			if (wMask0>>uint(t))&1 == 0 {
				availMask[t] = allMembersMask
			}
		}
		for t := 0; t < 32; t++ {
			if (wMask1>>uint(t))&1 == 0 {
				availMask[64+t] = allMembersMask
			}
		}

		for m := 0; m < memberCount; m++ {
			clearBit := ^(uint64(1) << uint(m))
			b0 := req.MemberBusyBitmaps[m][d][0] & ^wMask0
			for b0 != 0 {
				tz := bits.TrailingZeros64(b0)
				availMask[tz] &= clearBit
				b0 &= b0 - 1
			}
			b1 := req.MemberBusyBitmaps[m][d][1] & ^wMask1
			for b1 != 0 {
				tz := bits.TrailingZeros64(b1)
				availMask[64+tz] &= clearBit
				b1 &= b1 - 1
			}
		}

		t := int16(0)
		for t+minTicks <= TicksPerDay {
			if bits.OnesCount64(availMask[t]) < reqAttendees {
				t++
				continue
			}
			// Verify contiguous intersection across [t, t+minTicks)
			common := availMask[t]
			ok := true
			for k := int16(1); k < minTicks; k++ {
				common &= availMask[t+k]
				if bits.OnesCount64(common) < reqAttendees {
					ok = false
					break
				}
			}
			if !ok {
				t++
				continue
			}
			// Extend greedily while the same >= reqAttendees cohort remains continuously free
			end := t + minTicks
			for end < TicksPerDay {
				nextCommon := common & availMask[end]
				if bits.OnesCount64(nextCommon) < reqAttendees {
					break
				}
				common = nextCommon
				end++
			}
			out = append(out, FreeSlotWindow{
				DayIdx:           d,
				DayYMD:           dayYMD,
				StartTick:        t,
				EndTick:          end,
				DurationMin:      (end - t) * MinutesPerTick,
				AvailableMembers: bits.OnesCount64(common),
			})
			t = end
		}
	}
	return out, nil
}
