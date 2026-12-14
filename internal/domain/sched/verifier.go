package sched

type verifyTaskStat struct {
	need   int16
	effMin int16
	sched  int16
	spill  int16
	tails  uint8
}

// VerifyTimeboxSchedule is a 100% independent mathematical verifier that shares
// ZERO DayBitmap bit-manipulation code with SolveTimeboxes. Using a plain 2D boolean
// matrix [MaxSolveHorizonDays][TicksPerDay]bool, it checks invariants I1..I5:
//   - I1: Horizon & tick range validity + task existence
//   - I2: Pairwise non-overlapping slices
//   - I3: Zero intrusion into non-workdays, non-working hours, break window, past ticks, or FixedObstacles
//   - I4: Every slice >= 1 tick, and at most 1 tail slice (< effMin) per task
//   - I5: Duration conservation (scheduled + unscheduled == requested) & DailyCapTicks adherence
func VerifyTimeboxSchedule(req TimeboxSolveRequest, res TimeboxSolveResult) error {
	if req.HorizonDays < 1 || req.HorizonDays > MaxSolveHorizonDays {
		return ErrSolverHorizonExceeded
	}
	workStart := clampInt16(req.WorkStartTick, 0, TicksPerDay)
	workEnd := clampInt16(req.WorkEndTick, workStart, TicksPerDay)
	breakStart := clampInt16(req.BreakStartTick, 0, TicksPerDay)
	breakEnd := clampInt16(req.BreakEndTick, breakStart, TicksPerDay)
	nowTick := clampInt16(req.NowTick, 0, TicksPerDay)

	var slotTaken [MaxSolveHorizonDays][TicksPerDay]bool
	var hardBlocked [MaxSolveHorizonDays][TicksPerDay]bool

	for d := int16(0); d < req.HorizonDays; d++ {
		isWorkday := (req.WorkdayFlags>>uint(d))&1 == 1
		for t := int16(0); t < TicksPerDay; t++ {
			if !isWorkday || t < workStart || t >= workEnd ||
				(t >= breakStart && t < breakEnd) ||
				d < req.NowDayIdx || (d == req.NowDayIdx && t < nowTick) {
				hardBlocked[d][t] = true
			}
		}
	}
	for _, obs := range req.FixedObstacles {
		if obs.DayIdx >= 0 && obs.DayIdx < req.HorizonDays {
			st := clampInt16(obs.StartTick, 0, TicksPerDay)
			et := clampInt16(obs.EndTick, st, TicksPerDay)
			for t := st; t < et; t++ {
				hardBlocked[obs.DayIdx][t] = true
			}
		}
	}

	defaultMinChunk := req.MinChunkTicks
	if defaultMinChunk <= 0 {
		defaultMinChunk = 2
	}
	defaultMinChunk = clampInt16(defaultMinChunk, 1, TicksPerDay)

	taskIdxByID := make(map[string]int, len(req.Tasks))
	stats := make([]verifyTaskStat, 0, len(req.Tasks))

	for _, tk := range req.Tasks {
		if tk.TaskID == "" || tk.NeedTicks <= 0 {
			continue
		}
		if _, dup := taskIdxByID[tk.TaskID]; dup {
			continue
		}
		tMin := tk.MinChunkTicks
		if tMin <= 0 {
			tMin = defaultMinChunk
		}
		tMin = clampInt16(tMin, 1, TicksPerDay)
		taskIdxByID[tk.TaskID] = len(stats)
		stats = append(stats, verifyTaskStat{
			need:   tk.NeedTicks,
			effMin: minInt16(tk.NeedTicks, tMin),
		})
	}

	var dailySum [MaxSolveHorizonDays]int16
	for d := int16(0); d < req.HorizonDays && int(d) < len(req.PreUsedDailyTicks); d++ {
		if req.PreUsedDailyTicks[d] > 0 {
			dailySum[d] = clampInt16(req.PreUsedDailyTicks[d], 0, TicksPerDay)
		}
	}

	for _, sl := range res.Slices {
		// I1: Horizon & tick interval bounds + registered task check.
		if sl.DayIdx < 0 || sl.DayIdx >= req.HorizonDays ||
			sl.StartTick < 0 || sl.EndTick > TicksPerDay || sl.StartTick >= sl.EndTick {
			return ErrInvariantViolation
		}
		tIdx, exists := taskIdxByID[sl.TaskID]
		if !exists {
			return ErrInvariantViolation
		}
		st := &stats[tIdx]
		chunkLen := sl.EndTick - sl.StartTick

		// I4: Minimum contiguous block & unique tail-slice invariant.
		if chunkLen < st.effMin {
			st.tails++
			if st.tails > 1 {
				return ErrInvariantViolation
			}
		}

		for t := sl.StartTick; t < sl.EndTick; t++ {
			// I3: Zero intrusion on hard obstacles / non-working windows / elapsed past.
			if hardBlocked[sl.DayIdx][t] {
				return ErrInvariantViolation
			}
			// I2: Pairwise non-overlap.
			if slotTaken[sl.DayIdx][t] {
				return ErrInvariantViolation
			}
			slotTaken[sl.DayIdx][t] = true
		}

		st.sched += chunkLen
		dailySum[sl.DayIdx] += chunkLen
		if req.DailyCapTicks > 0 && dailySum[sl.DayIdx] > req.DailyCapTicks {
			return ErrInvariantViolation
		}
	}

	// I5: Exact duration conservation across scheduled slices + unscheduled spillovers (guarding negative/duplicate spillovers).
	seenSpill := make([]bool, len(stats))
	for _, sp := range res.Spillovers {
		if sp.UnscheduledTicks < 0 {
			return ErrInvariantViolation
		}
		tIdx, exists := taskIdxByID[sp.TaskID]
		if !exists {
			return ErrInvariantViolation
		}
		if seenSpill[tIdx] {
			return ErrInvariantViolation
		}
		seenSpill[tIdx] = true
		stats[tIdx].spill = sp.UnscheduledTicks
	}
	for i := range stats {
		if stats[i].sched+stats[i].spill != stats[i].need {
			return ErrInvariantViolation
		}
	}
	if len(res.DailyTicks) == int(req.HorizonDays) {
		for d := int16(0); d < req.HorizonDays; d++ {
			if res.DailyTicks[d] != dailySum[d] {
				return ErrInvariantViolation
			}
		}
	}
	return nil
}
