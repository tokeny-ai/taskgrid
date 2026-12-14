package sched

// WorkdayPolicy controls statutory holiday & weekend resolution during RRULE expansion.
type WorkdayPolicy string

const (
	PolicyAllDays     WorkdayPolicy = "all_days"
	PolicyWorkdayOnly WorkdayPolicy = "workday_only"
	PolicyNextWorkday WorkdayPolicy = "next_workday"
	PolicyPrevWorkday WorkdayPolicy = "prev_workday"
)

// RRuleSpec defines a recurrence expansion input contract (D03 §5.2).
type RRuleSpec struct {
	Expr          string
	WorkdayPolicy WorkdayPolicy
	AnchorYMD     int
	UntilYMD      int   // 0 means unbounded up to MaxRRuleHorizonYMD (20491231)
	MaxCount      int   // 0 means unbounded; >0 capped at MaxRRuleCount (500), strictly counted from AnchorYMD
	ExdatesSorted []int // sorted ascending YYYYMMDD exclusion list
}

// ExpandWindow bounds the desired output slice of ExpandRRule.
type ExpandWindow struct {
	AfterYMD int // emit only occurrences with EffectiveYMD > AfterYMD (0 includes AnchorYMD)
	ToYMD    int // upper bound YYYYMMDD (<= 20491231)
	Limit    int // maximum returned items (1..500; <=0 defaults to MaxRRuleCount)
}

// Occurrence represents one resolved recurrence instance after statutory shift policy.
type Occurrence struct {
	NominalYMD    int
	EffectiveYMD  int
	ShiftedReason string
}

type rruleFreq uint8

const (
	freqNone rruleFreq = iota
	FreqDaily
	FreqWeekly
	FreqMonthly
	FreqYearly
	freqSubDaily
)

type byDayRule struct {
	weekday uint8 // 0=Mon .. 6=Sun
	nth     int8  // 0 means every occurrence in month/week; 1..5 or -5..-1 for ordinal BYDAY
}

// RRuleAST is a zero-heap-allocation parsed representation of an RFC 5545 RRULE.
type RRuleAST struct {
	Freq          rruleFreq
	Interval      int
	Count         int
	UntilYMD      int
	ByDayMask     uint8 // bit0=Mon .. bit6=Sun (for fast WEEKLY lookup)
	ByDays        [8]byDayRule
	ByDayCount    uint8
	ByMonthDays   [12]int8
	ByMonthDayCnt uint8
	ByMonths      [12]uint8
	ByMonthCnt    uint8
	ByWorkday     int8 // TaskGrid extension: BYWORKDAY=1..-1 (e.g. -1 = last statutory workday of month)
	HasByWorkday  bool
	BySetPos      int16
	HasBySetPos   bool
}

func asciiUpper(b byte) byte {
	if b >= 'a' && b <= 'z' {
		return b - ('a' - 'A')
	}
	return b
}

func eqASCIIFold(s, upperTarget string) bool {
	if len(s) != len(upperTarget) {
		return false
	}
	for i := 0; i < len(s); i++ {
		if asciiUpper(s[i]) != upperTarget[i] {
			return false
		}
	}
	return true
}

func parseSmallSignedInt(s string) (int, bool) {
	if len(s) == 0 {
		return 0, false
	}
	sign := 1
	idx := 0
	if s[0] == '+' {
		idx = 1
	} else if s[0] == '-' {
		sign = -1
		idx = 1
	}
	if idx >= len(s) {
		return 0, false
	}
	val := 0
	for ; idx < len(s); idx++ {
		c := s[idx]
		if c < '0' || c > '9' {
			return 0, false
		}
		val = val*10 + int(c-'0')
		if val > 100_000_000 {
			// Cap before int overflow while preserving > MaxRRuleCount detection.
			val = 100_000_000
		}
	}
	return sign * val, true
}

func parseWeekdayCode2(s string) (uint8, bool) {
	if len(s) != 2 {
		return 0, false
	}
	c0, c1 := asciiUpper(s[0]), asciiUpper(s[1])
	switch {
	case c0 == 'M' && c1 == 'O':
		return 0, true
	case c0 == 'T' && c1 == 'U':
		return 1, true
	case c0 == 'W' && c1 == 'E':
		return 2, true
	case c0 == 'T' && c1 == 'H':
		return 3, true
	case c0 == 'F' && c1 == 'R':
		return 4, true
	case c0 == 'S' && c1 == 'A':
		return 5, true
	case c0 == 'S' && c1 == 'U':
		return 6, true
	default:
		return 0, false
	}
}

// parseRRuleAST parses an RFC 5545 RRULE expression with zero heap allocations.
func parseRRuleAST(rawExpr string) (RRuleAST, error) {
	// Trim ASCII spaces.
	start, end := 0, len(rawExpr)
	for start < end && (rawExpr[start] == ' ' || rawExpr[start] == '\t' || rawExpr[start] == '\r' || rawExpr[start] == '\n') {
		start++
	}
	for end > start && (rawExpr[end-1] == ' ' || rawExpr[end-1] == '\t' || rawExpr[end-1] == '\r' || rawExpr[end-1] == '\n') {
		end--
	}
	expr := rawExpr[start:end]
	if len(expr) >= 6 && eqASCIIFold(expr[:6], "RRULE:") {
		expr = expr[6:]
	}
	if len(expr) == 0 {
		return RRuleAST{}, ErrRRuleInvalidSyntax
	}

	ast := RRuleAST{Interval: 1}
	seenFreq := false

	pos := 0
	for pos < len(expr) {
		semi := pos
		for semi < len(expr) && expr[semi] != ';' {
			semi++
		}
		part := expr[pos:semi]
		pos = semi + 1
		if len(part) == 0 {
			continue
		}
		eqIdx := -1
		for i := 0; i < len(part); i++ {
			if part[i] == '=' {
				eqIdx = i
				break
			}
		}
		if eqIdx <= 0 || eqIdx == len(part)-1 {
			return RRuleAST{}, ErrRRuleInvalidSyntax
		}
		key := part[:eqIdx]
		val := part[eqIdx+1:]

		switch {
		case eqASCIIFold(key, "FREQ"):
			seenFreq = true
			switch {
			case eqASCIIFold(val, "DAILY"):
				ast.Freq = FreqDaily
			case eqASCIIFold(val, "WEEKLY"):
				ast.Freq = FreqWeekly
			case eqASCIIFold(val, "MONTHLY"):
				ast.Freq = FreqMonthly
			case eqASCIIFold(val, "YEARLY"):
				ast.Freq = FreqYearly
			case eqASCIIFold(val, "SECONDLY") || eqASCIIFold(val, "MINUTELY") || eqASCIIFold(val, "HOURLY"):
				ast.Freq = freqSubDaily
			default:
				return RRuleAST{}, ErrRRuleInvalidSyntax
			}

		case eqASCIIFold(key, "INTERVAL"):
			iv, ok := parseSmallSignedInt(val)
			if !ok || iv < 1 {
				return RRuleAST{}, ErrRRuleInvalidSyntax
			}
			if iv > 10000 {
				return RRuleAST{}, ErrRRuleLimitExceeded
			}
			ast.Interval = iv

		case eqASCIIFold(key, "COUNT"):
			cnt, ok := parseSmallSignedInt(val)
			if !ok || cnt < 1 {
				return RRuleAST{}, ErrRRuleInvalidSyntax
			}
			ast.Count = cnt

		case eqASCIIFold(key, "UNTIL"):
			if len(val) < 8 {
				return RRuleAST{}, ErrRRuleInvalidSyntax
			}
			ymdVal, ok := parseSmallSignedInt(val[:8])
			if !ok || !validYMD(ymdVal) {
				return RRuleAST{}, ErrRRuleInvalidSyntax
			}
			if len(val) > 8 && val[8] != 'T' && val[8] != 't' {
				return RRuleAST{}, ErrRRuleInvalidSyntax
			}
			ast.UntilYMD = ymdVal

		case eqASCIIFold(key, "BYDAY"):
			p := 0
			for p < len(val) {
				c := p
				for c < len(val) && val[c] != ',' {
					c++
				}
				tok := val[p:c]
				p = c + 1
				if len(tok) < 2 {
					return RRuleAST{}, ErrRRuleInvalidSyntax
				}
				wdCode := tok[len(tok)-2:]
				wd, ok := parseWeekdayCode2(wdCode)
				if !ok {
					return RRuleAST{}, ErrRRuleInvalidSyntax
				}
				var nth int8
				if len(tok) > 2 {
					ord, ok := parseSmallSignedInt(tok[:len(tok)-2])
					if !ok || ord == 0 || ord < -5 || ord > 5 {
						return RRuleAST{}, ErrRRuleInvalidSyntax
					}
					nth = int8(ord)
				}
				if int(ast.ByDayCount) >= len(ast.ByDays) {
					return RRuleAST{}, ErrRRuleInvalidSyntax
				}
				ast.ByDayMask |= uint8(1) << wd
				ast.ByDays[ast.ByDayCount] = byDayRule{weekday: wd, nth: nth}
				ast.ByDayCount++
			}

		case eqASCIIFold(key, "BYMONTHDAY"):
			p := 0
			for p < len(val) {
				c := p
				for c < len(val) && val[c] != ',' {
					c++
				}
				tok := val[p:c]
				p = c + 1
				md, ok := parseSmallSignedInt(tok)
				if !ok || md == 0 || md < -31 || md > 31 {
					return RRuleAST{}, ErrRRuleInvalidSyntax
				}
				if int(ast.ByMonthDayCnt) >= len(ast.ByMonthDays) {
					return RRuleAST{}, ErrRRuleInvalidSyntax
				}
				ast.ByMonthDays[ast.ByMonthDayCnt] = int8(md)
				ast.ByMonthDayCnt++
			}
			// Sort ByMonthDays ascending by resolved nominal order within month via insertion sort.
			for i := uint8(1); i < ast.ByMonthDayCnt; i++ {
				cur := ast.ByMonthDays[i]
				j := int(i) - 1
				for j >= 0 && ast.ByMonthDays[j] > cur {
					ast.ByMonthDays[j+1] = ast.ByMonthDays[j]
					j--
				}
				ast.ByMonthDays[j+1] = cur
			}

		case eqASCIIFold(key, "BYMONTH"):
			p := 0
			for p < len(val) {
				c := p
				for c < len(val) && val[c] != ',' {
					c++
				}
				tok := val[p:c]
				p = c + 1
				mo, ok := parseSmallSignedInt(tok)
				if !ok || mo < 1 || mo > 12 {
					return RRuleAST{}, ErrRRuleInvalidSyntax
				}
				if int(ast.ByMonthCnt) >= len(ast.ByMonths) {
					return RRuleAST{}, ErrRRuleInvalidSyntax
				}
				ast.ByMonths[ast.ByMonthCnt] = uint8(mo)
				ast.ByMonthCnt++
			}
			for i := uint8(1); i < ast.ByMonthCnt; i++ {
				cur := ast.ByMonths[i]
				j := int(i) - 1
				for j >= 0 && ast.ByMonths[j] > cur {
					ast.ByMonths[j+1] = ast.ByMonths[j]
					j--
				}
				ast.ByMonths[j+1] = cur
			}

		case eqASCIIFold(key, "BYWORKDAY"):
			bw, ok := parseSmallSignedInt(val)
			if !ok || bw == 0 || bw < -31 || bw > 31 {
				return RRuleAST{}, ErrRRuleInvalidSyntax
			}
			ast.ByWorkday = int8(bw)
			ast.HasByWorkday = true

		case eqASCIIFold(key, "BYSETPOS"):
			sp, ok := parseSmallSignedInt(val)
			if !ok || sp == 0 || sp < -366 || sp > 366 {
				return RRuleAST{}, ErrRRuleInvalidSyntax
			}
			ast.BySetPos = int16(sp)
			ast.HasBySetPos = true

		case eqASCIIFold(key, "WKST"):
			if _, ok := parseWeekdayCode2(val); !ok {
				return RRuleAST{}, ErrRRuleInvalidSyntax
			}

		default:
			return RRuleAST{}, ErrRRuleInvalidSyntax
		}
	}

	if !seenFreq || ast.Freq == freqNone {
		return RRuleAST{}, ErrRRuleInvalidSyntax
	}
	// Hard circuit breaker: COUNT > MaxRRuleCount (e.g. FREQ=SECONDLY;COUNT=9999999)
	// or UNTIL > 20491231 trips ErrRRuleLimitExceeded immediately in O(1).
	if ast.Count > MaxRRuleCount || ast.UntilYMD > MaxRRuleHorizonYMD {
		return RRuleAST{}, ErrRRuleLimitExceeded
	}
	if ast.Freq == freqSubDaily {
		return RRuleAST{}, ErrUnsupportedFreq
	}
	if ast.Freq == FreqWeekly {
		for i := uint8(0); i < ast.ByDayCount; i++ {
			if ast.ByDays[i].nth != 0 {
				return RRuleAST{}, ErrRRuleInvalidSyntax
			}
		}
	}
	return ast, nil
}

// advanceMonthNominal advances (anchorYear, anchorMonth) by stepMonths using
// pure integer arithmetic (strictly avoiding time.AddDate 1/31 -> 3/3 drift).
func advanceMonthNominal(anchorYear, anchorMonth, stepMonths, targetDom int) (ymd int, valid bool) {
	totalMonths := anchorYear*12 + (anchorMonth - 1) + stepMonths
	ny, nm := totalMonths/12, (totalMonths%12)+1
	maxDom := daysInMonth(ny, nm)
	if targetDom < 0 {
		dom := maxDom + 1 + targetDom // -1 -> maxDom
		if dom < 1 || dom > maxDom {
			return 0, false
		}
		return joinYMD(ny, nm, dom), true
	}
	if targetDom < 1 || targetDom > maxDom {
		return 0, false
	}
	return joinYMD(ny, nm, targetDom), true
}

// fastForwardStartAnchor performs an O(1) exact integer algebraic jump to
// (AfterYMD - 32 days) aligned on the recurrence period when MaxCount == 0,
// completely eliminating empty spin loops on multi-year daily/weekly rules.
func fastForwardStartAnchor(ast RRuleAST, anchorYMD, afterYMD int) (iterStartYMD int, initialStep int) {
	safeTarget := addDaysYMD(afterYMD, -32)
	if safeTarget <= anchorYMD {
		return anchorYMD, 0
	}
	switch ast.Freq {
	case FreqDaily:
		diffDays := daysBetweenYMD(anchorYMD, safeTarget)
		skips := diffDays / ast.Interval
		if skips <= 0 {
			return anchorYMD, 0
		}
		return addDaysYMD(anchorYMD, skips*ast.Interval), skips
	case FreqWeekly:
		ay, am, ad := splitYMD(anchorYMD)
		anchorWeekMon := addDaysYMD(anchorYMD, -weekdayMon0(ay, am, ad))
		diffDays := daysBetweenYMD(anchorWeekMon, safeTarget)
		skips := diffDays / (7 * ast.Interval)
		if skips <= 0 {
			return anchorYMD, 0
		}
		return addDaysYMD(anchorWeekMon, skips*7*ast.Interval), skips
	case FreqMonthly:
		ay, am, ad := splitYMD(anchorYMD)
		ty, tm, _ := splitYMD(safeTarget)
		diffMonths := (ty-ay)*12 + (tm - am)
		skips := diffMonths / ast.Interval
		if skips <= 0 {
			return anchorYMD, 0
		}
		totalM := ay*12 + (am - 1) + skips*ast.Interval
		ny, nm := totalM/12, (totalM%12)+1
		return joinYMD(ny, nm, minInt(ad, daysInMonth(ny, nm))), skips
	case FreqYearly:
		ay, am, ad := splitYMD(anchorYMD)
		ty, _, _ := splitYMD(safeTarget)
		skips := (ty - ay) / ast.Interval
		if skips <= 0 {
			return anchorYMD, 0
		}
		ny := ay + skips*ast.Interval
		return joinYMD(ny, am, minInt(ad, daysInMonth(ny, am))), skips
	default:
		return anchorYMD, 0
	}
}

type nominalIterator struct {
	ast       RRuleAST
	cal       *CalendarBitmap
	anchorYMD int
	ay, am, ad int

	// Daily / Weekly state
	curYMD      int
	weekMonYMD  int
	weekDayIdx  uint8
	byDayMask   uint8

	// Monthly / Yearly state
	periodStep   int
	yearMonthIdx uint8
	buf          [32]int
	bufLen       int
	bufIdx       int
}

func newNominalIterator(ast RRuleAST, anchorYMD, iterStartYMD, initialStep int, cal *CalendarBitmap) nominalIterator {
	ay, am, ad := splitYMD(anchorYMD)
	it := nominalIterator{
		ast:        ast,
		cal:        cal,
		anchorYMD:  anchorYMD,
		ay:         ay,
		am:         am,
		ad:         ad,
		periodStep: initialStep,
	}

	switch ast.Freq {
	case FreqDaily:
		it.curYMD = iterStartYMD
	case FreqWeekly:
		mask := ast.ByDayMask
		if mask == 0 {
			mask = uint8(1) << uint(weekdayMon0(ay, am, ad))
		}
		it.byDayMask = mask
		if initialStep > 0 {
			it.weekMonYMD = iterStartYMD
		} else {
			it.weekMonYMD = addDaysYMD(anchorYMD, -weekdayMon0(ay, am, ad))
		}
	}
	return it
}

func (it *nominalIterator) matchesByMonth(month int) bool {
	if it.ast.ByMonthCnt == 0 {
		return true
	}
	for i := uint8(0); i < it.ast.ByMonthCnt; i++ {
		if int(it.ast.ByMonths[i]) == month {
			return true
		}
	}
	return false
}

func resolveNthWeekdayInMonth(year, month int, weekday uint8, nth int8) (int, bool) {
	maxDom := daysInMonth(year, month)
	if nth > 0 {
		firstWD := weekdayMon0(year, month, 1)
		offset := (int(weekday) - firstWD + 7) % 7
		dom := 1 + offset + int(nth-1)*7
		if dom > maxDom {
			return 0, false
		}
		return joinYMD(year, month, dom), true
	}
	if nth < 0 {
		lastWD := weekdayMon0(year, month, maxDom)
		offset := (lastWD - int(weekday) + 7) % 7
		dom := maxDom - offset + int(nth+1)*7
		if dom < 1 {
			return 0, false
		}
		return joinYMD(year, month, dom), true
	}
	return 0, false
}

func resolveNthWorkdayInMonth(year, month int, nth int8, cal *CalendarBitmap) (int, bool) {
	maxDom := daysInMonth(year, month)
	if nth > 0 {
		cnt := int8(0)
		for d := 1; d <= maxDom; d++ {
			ymd := joinYMD(year, month, d)
			if cal.IsWorkday(ymd) {
				cnt++
				if cnt == nth {
					return ymd, true
				}
			}
		}
		return 0, false
	}
	if nth < 0 {
		target := -nth
		cnt := int8(0)
		for d := maxDom; d >= 1; d-- {
			ymd := joinYMD(year, month, d)
			if cal.IsWorkday(ymd) {
				cnt++
				if cnt == target {
					return ymd, true
				}
			}
		}
		return 0, false
	}
	return 0, false
}

func appendSortedUniqueBuf(buf *[32]int, curLen int, ymd int) int {
	for i := 0; i < curLen; i++ {
		if buf[i] == ymd {
			return curLen
		}
		if buf[i] > ymd {
			if curLen < len(buf) {
				copy(buf[i+1:curLen+1], buf[i:curLen])
				buf[i] = ymd
				return curLen + 1
			}
			return curLen
		}
	}
	if curLen < len(buf) {
		buf[curLen] = ymd
		return curLen + 1
	}
	return curLen
}

func (it *nominalIterator) populateMonthCandidates(ny, nm int) {
	if !it.matchesByMonth(nm) {
		return
	}
	// 1. TaskGrid statutory workday selector (e.g. BYWORKDAY=-1 or BYWORKDAY=1)
	if it.ast.HasByWorkday {
		if ymd, ok := resolveNthWorkdayInMonth(ny, nm, it.ast.ByWorkday, it.cal); ok {
			it.bufLen = appendSortedUniqueBuf(&it.buf, it.bufLen, ymd)
		}
		return
	}
	// 2. Explicit BYMONTHDAY list
	if it.ast.ByMonthDayCnt > 0 {
		for i := uint8(0); i < it.ast.ByMonthDayCnt; i++ {
			dom := int(it.ast.ByMonthDays[i])
			maxDom := daysInMonth(ny, nm)
			actual := dom
			if dom < 0 {
				actual = maxDom + 1 + dom
			}
			if actual >= 1 && actual <= maxDom {
				it.bufLen = appendSortedUniqueBuf(&it.buf, it.bufLen, joinYMD(ny, nm, actual))
			}
		}
		return
	}
	// 3. BYDAY in MONTHLY/YEARLY (supports ordinal -1FR, 2TU or all matching weekdays + optional BYSETPOS)
	if it.ast.ByDayCount > 0 {
		var tmp [32]int
		tmpLen := 0
		maxDom := daysInMonth(ny, nm)
		for i := uint8(0); i < it.ast.ByDayCount; i++ {
			bd := it.ast.ByDays[i]
			if bd.nth != 0 {
				if ymd, ok := resolveNthWeekdayInMonth(ny, nm, bd.weekday, bd.nth); ok {
					tmpLen = appendSortedUniqueBuf(&tmp, tmpLen, ymd)
				}
			} else {
				firstWD := weekdayMon0(ny, nm, 1)
				offset := (int(bd.weekday) - firstWD + 7) % 7
				for d := 1 + offset; d <= maxDom; d += 7 {
					tmpLen = appendSortedUniqueBuf(&tmp, tmpLen, joinYMD(ny, nm, d))
				}
			}
		}
		if it.ast.HasBySetPos && tmpLen > 0 {
			pos := int(it.ast.BySetPos)
			idx := -1
			if pos > 0 && pos <= tmpLen {
				idx = pos - 1
			} else if pos < 0 && tmpLen+pos >= 0 {
				idx = tmpLen + pos
			}
			if idx >= 0 {
				it.bufLen = appendSortedUniqueBuf(&it.buf, it.bufLen, tmp[idx])
			}
			return
		}
		for i := 0; i < tmpLen; i++ {
			it.bufLen = appendSortedUniqueBuf(&it.buf, it.bufLen, tmp[i])
		}
		return
	}
	// 4. Default monthly day-of-month anchored to AnchorYMD (pure integer, skips short months on 31st!)
	if ymd, ok := advanceMonthNominal(ny, nm, 0, it.ad); ok {
		it.bufLen = appendSortedUniqueBuf(&it.buf, it.bufLen, ymd)
	}
}

func (it *nominalIterator) Next() (int, bool) {
	switch it.ast.Freq {
	case FreqDaily:
		for {
			if it.curYMD > MaxRRuleHorizonYMD {
				return 0, false
			}
			out := it.curYMD
			it.curYMD = addDaysYMD(it.curYMD, it.ast.Interval)
			if it.ast.ByMonthCnt > 0 {
				_, m, _ := splitYMD(out)
				if !it.matchesByMonth(m) {
					continue
				}
			}
			if it.ast.ByDayMask != 0 {
				y, m, d := splitYMD(out)
				wd := weekdayMon0(y, m, d)
				if (it.ast.ByDayMask>>uint(wd))&1 == 0 {
					continue
				}
			}
			return out, true
		}

	case FreqWeekly:
		for {
			if it.weekMonYMD > MaxRRuleHorizonYMD+7 {
				return 0, false
			}
			for it.weekDayIdx < 7 {
				wd := it.weekDayIdx
				it.weekDayIdx++
				if (it.byDayMask>>wd)&1 == 0 {
					continue
				}
				cand := addDaysYMD(it.weekMonYMD, int(wd))
				if cand < it.anchorYMD {
					continue
				}
				if it.ast.ByMonthCnt > 0 {
					_, m, _ := splitYMD(cand)
					if !it.matchesByMonth(m) {
						continue
					}
				}
				return cand, true
			}
			it.weekDayIdx = 0
			it.weekMonYMD = addDaysYMD(it.weekMonYMD, 7*it.ast.Interval)
		}

	case FreqMonthly:
		// Guard internal empty-month loop (e.g. BYMONTH=2;BYMONTHDAY=31) to at most 480 months.
		for guard := 0; guard < 480; guard++ {
			for it.bufIdx < it.bufLen {
				cand := it.buf[it.bufIdx]
				it.bufIdx++
				if cand < it.anchorYMD {
					continue
				}
				return cand, true
			}
			it.bufIdx = 0
			it.bufLen = 0
			totalMonths := it.ay*12 + (it.am - 1) + it.periodStep*it.ast.Interval
			it.periodStep++
			ny, nm := totalMonths/12, (totalMonths%12)+1
			if ny > 2050 {
				return 0, false
			}
			it.populateMonthCandidates(ny, nm)
		}
		return 0, false

	case FreqYearly:
		for guard := 0; guard < 200; guard++ {
			for it.bufIdx < it.bufLen {
				cand := it.buf[it.bufIdx]
				it.bufIdx++
				if cand < it.anchorYMD {
					continue
				}
				return cand, true
			}
			it.bufIdx = 0
			it.bufLen = 0
			ny := it.ay + it.periodStep*it.ast.Interval
			if ny > 2050 {
				return 0, false
			}
			if it.ast.ByMonthCnt > 0 {
				if it.yearMonthIdx >= it.ast.ByMonthCnt {
					it.yearMonthIdx = 0
					it.periodStep++
					continue
				}
				nm := int(it.ast.ByMonths[it.yearMonthIdx])
				it.yearMonthIdx++
				if it.yearMonthIdx >= it.ast.ByMonthCnt {
					it.yearMonthIdx = 0
					it.periodStep++
				}
				it.populateMonthCandidates(ny, nm)
			} else {
				it.periodStep++
				it.populateMonthCandidates(ny, it.am)
			}
		}
		return 0, false
	}
	return 0, false
}

func binarySearchInt(sorted []int, target int) bool {
	lo, hi := 0, len(sorted)-1
	for lo <= hi {
		mid := int(uint(lo+hi) >> 1)
		mv := sorted[mid]
		if mv == target {
			return true
		}
		if mv < target {
			lo = mid + 1
		} else {
			hi = mid - 1
		}
	}
	return false
}

func classifyShiftReason(nominalYMD int, cal *CalendarBitmap, isNext bool) string {
	if overridden, _ := cal.lookupOverride(nominalYMD); overridden {
		if isNext {
			return "CUSTOM_OVERRIDE_SHIFT_NEXT"
		}
		return "CUSTOM_OVERRIDE_SHIFT_PREV"
	}
	if cal.UseCNStatutory && IsCNStatutoryHoliday(nominalYMD) {
		_, m, d := splitYMD(nominalYMD)
		if m == 10 && d >= 1 && d <= 8 {
			if isNext {
				return "CN_NATIONAL_DAY_HOLIDAY_SHIFT_NEXT"
			}
			return "CN_NATIONAL_DAY_HOLIDAY_SHIFT_PREV"
		}
		if isNext {
			return "CN_STATUTORY_HOLIDAY_SHIFT_NEXT"
		}
		return "CN_STATUTORY_HOLIDAY_SHIFT_PREV"
	}
	if isNext {
		return "WEEKEND_SHIFT_NEXT"
	}
	return "WEEKEND_SHIFT_PREV"
}

// applyWorkdayPolicy applies the 4 statutory workday policies with a hard 31-day
// probe cap to prevent infinite loops on all-holiday custom calendars.
func applyWorkdayPolicy(nominalYMD int, policy WorkdayPolicy, cal *CalendarBitmap) (effYMD int, reason string, keep bool) {
	switch policy {
	case "", PolicyAllDays:
		return nominalYMD, "ALL_DAYS_NOMINAL", true

	case PolicyWorkdayOnly:
		if cal.IsWorkday(nominalYMD) {
			return nominalYMD, "EXACT_WORKDAY", true
		}
		return 0, "", false

	case PolicyNextWorkday:
		if cal.IsWorkday(nominalYMD) {
			return nominalYMD, "EXACT_WORKDAY", true
		}
		for delta := 1; delta <= 31; delta++ {
			cand := addDaysYMD(nominalYMD, delta)
			if cal.IsWorkday(cand) {
				return cand, classifyShiftReason(nominalYMD, cal, true), true
			}
		}
		return 0, "", false

	case PolicyPrevWorkday:
		if cal.IsWorkday(nominalYMD) {
			return nominalYMD, "EXACT_WORKDAY", true
		}
		for delta := 1; delta <= 31; delta++ {
			cand := addDaysYMD(nominalYMD, -delta)
			if cal.IsWorkday(cand) {
				return cand, classifyShiftReason(nominalYMD, cal, false), true
			}
		}
		return 0, "", false

	default:
		return 0, "", false
	}
}

// ExpandRRule expands an RFC 5545 recurrence rule over a 64-bit China statutory
// holiday/makeup workday calendar (1,000 rules over 365 days P99 < 1.0 ms).
func ExpandRRule(spec RRuleSpec, cal *CalendarBitmap, win ExpandWindow) ([]Occurrence, error) {
	if cal == nil {
		cal = &defaultCNCalendar
	}
	if !validYMD(spec.AnchorYMD) {
		return nil, ErrRRuleInvalidSyntax
	}
	if spec.AnchorYMD > MaxRRuleHorizonYMD || spec.UntilYMD > MaxRRuleHorizonYMD {
		return nil, ErrRRuleLimitExceeded
	}
	if spec.MaxCount < 0 || spec.MaxCount > MaxRRuleCount || win.Limit > MaxRRuleCount {
		return nil, ErrRRuleLimitExceeded
	}
	switch spec.WorkdayPolicy {
	case "", PolicyAllDays, PolicyWorkdayOnly, PolicyNextWorkday, PolicyPrevWorkday:
	default:
		return nil, ErrRRuleInvalidSyntax
	}

	ast, err := parseRRuleAST(spec.Expr)
	if err != nil {
		return nil, err
	}

	effMaxCount := spec.MaxCount
	if ast.Count > 0 && (effMaxCount == 0 || ast.Count < effMaxCount) {
		effMaxCount = ast.Count
	}
	if effMaxCount > MaxRRuleCount {
		return nil, ErrRRuleLimitExceeded
	}

	horizonYMD := MaxRRuleHorizonYMD
	if spec.UntilYMD > 0 && spec.UntilYMD < horizonYMD {
		horizonYMD = spec.UntilYMD
	}
	if ast.UntilYMD > 0 && ast.UntilYMD < horizonYMD {
		horizonYMD = ast.UntilYMD
	}
	if win.ToYMD > 0 && win.ToYMD < horizonYMD {
		horizonYMD = win.ToYMD
	}
	if horizonYMD < spec.AnchorYMD {
		return nil, nil
	}

	limit := win.Limit
	if limit <= 0 {
		limit = MaxRRuleCount
	}
	if effMaxCount > 0 && effMaxCount < limit {
		limit = effMaxCount
	}

	// O(1) algebraic jump when effMaxCount == 0 and AfterYMD > AnchorYMD.
	// When effMaxCount > 0, strictly accumulate from AnchorYMD (0 double-counting).
	iterStartYMD := spec.AnchorYMD
	initialStep := 0
	if effMaxCount == 0 && win.AfterYMD > spec.AnchorYMD {
		iterStartYMD, initialStep = fastForwardStartAnchor(ast, spec.AnchorYMD, win.AfterYMD)
	}

	// Size initial slice tightly to avoid wasted zeroing or growth reallocations.
	capHint := minInt(limit, 16)
	winFrom := spec.AnchorYMD
	if win.AfterYMD > winFrom {
		winFrom = win.AfterYMD
	}
	if horizonYMD >= winFrom {
		spanDays := daysBetweenYMD(winFrom, horizonYMD) + 1
		switch ast.Freq {
		case FreqYearly:
			capHint = minInt(limit, maxInt(2, spanDays/365+2))
		case FreqMonthly:
			capHint = minInt(limit, maxInt(4, spanDays/28+2))
		case FreqWeekly:
			perWeek := maxInt(1, int(ast.ByDayCount))
			capHint = minInt(limit, maxInt(4, (spanDays/7+2)*perWeek))
		case FreqDaily:
			capHint = minInt(limit, maxInt(8, spanDays/maxInt(1, ast.Interval)+2))
		}
	}

	out := make([]Occurrence, 0, capHint)
	emittedTotal := 0
	lastEffectiveYMD := 0
	steps := 0

	// For next_workday/prev_workday, nominal dates slightly past horizonYMD might
	// shift backwards into horizonYMD (prev_workday), so allow nominal up to +31d
	// when PolicyPrevWorkday is active while strictly clamping effYMD <= horizonYMD.
	nominalStopYMD := horizonYMD
	if spec.WorkdayPolicy == PolicyPrevWorkday {
		nominalStopYMD = minInt(MaxRRuleHorizonYMD, addDaysYMD(horizonYMD, 31))
	}

	iter := newNominalIterator(ast, spec.AnchorYMD, iterStartYMD, initialStep, cal)
	for {
		steps++
		if steps > MaxRRuleExpandSteps {
			if len(out) == 0 {
				return nil, ErrRRuleLimitExceeded
			}
			break
		}

		nominalYMD, ok := iter.Next()
		if !ok || nominalYMD > nominalStopYMD {
			break
		}
		if len(spec.ExdatesSorted) > 0 && binarySearchInt(spec.ExdatesSorted, nominalYMD) {
			continue
		}

		effYMD, reason, keep := applyWorkdayPolicy(nominalYMD, spec.WorkdayPolicy, cal)
		// Guard effYMD >= spec.AnchorYMD (prevents prev_workday on first occurrence from leaking before AnchorYMD!)
		if !keep || effYMD < spec.AnchorYMD || effYMD > horizonYMD || effYMD > MaxRRuleHorizonYMD {
			continue
		}
		if len(spec.ExdatesSorted) > 0 && binarySearchInt(spec.ExdatesSorted, effYMD) {
			continue
		}
		// Deduplicate holiday-compressed collisions (e.g. daily rule shifting 7 National Day days to Oct 8).
		if effYMD <= lastEffectiveYMD {
			continue
		}
		lastEffectiveYMD = effYMD

		emittedTotal++
		if effMaxCount > 0 && emittedTotal > effMaxCount {
			break
		}
		if effYMD > win.AfterYMD {
			out = append(out, Occurrence{
				NominalYMD:    nominalYMD,
				EffectiveYMD:  effYMD,
				ShiftedReason: reason,
			})
			if len(out) >= limit {
				break
			}
		}
	}
	return out, nil
}
