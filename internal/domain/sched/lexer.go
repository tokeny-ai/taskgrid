package sched

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// TokenKind enumerates the 6 capsule token types shared between Go QuickParse
// and web/src/interaction/quickLexer.ts.
type TokenKind uint8

const (
	TokenDateTime TokenKind = iota + 1
	TokenDuration
	TokenPriority
	TokenTag
	TokenAssignee
	TokenRecurrence
)

func (k TokenKind) String() string {
	switch k {
	case TokenDateTime:
		return "datetime"
	case TokenDuration:
		return "duration"
	case TokenPriority:
		return "priority"
	case TokenTag:
		return "tag"
	case TokenAssignee:
		return "assignee"
	case TokenRecurrence:
		return "recurrence"
	default:
		return "unknown"
	}
}

// TokenSpan records half-open UTF-8 byte offsets [StartByte, EndByte) of a recognized capsule.
type TokenSpan struct {
	StartByte uint16    `json:"startByte"`
	EndByte   uint16    `json:"endByte"`
	Kind      TokenKind `json:"kind"`
}

// QuickParseOptions supplies deterministic temporal reference coordinates (zero time.Now()!).
type QuickParseOptions struct {
	RefTimeMs   int64 // explicit reference UTC milliseconds
	TzOffsetMin int   // minutes offset from UTC (e.g. +480 for Asia/Shanghai)
}

// ParsedRecurrence captures a natural-language recurrence phrase mapped to RFC 5545 RRULE.
type ParsedRecurrence struct {
	RRuleExpr     string        `json:"rruleExpr"`
	WorkdayPolicy WorkdayPolicy `json:"workdayPolicy"`
	TriggerMode   string        `json:"triggerMode"`
}

// QuickParseResult holds the extracted structured task metadata and clean title.
type QuickParseResult struct {
	CleanTitle   string
	DueYMD       int   // 0 if no date recognized
	DueTick      int16 // -1 for all-day due, 0..96 for 15m tick slot
	DueAtMs      int64 // 0 if no due date/time
	EstimateMin  int   // 0 if unspecified
	Priority     string
	Tags         []string
	AssigneeHint string
	Recurrence   *ParsedRecurrence
	Spans        []TokenSpan
}

// quickParseArena packs common-case return slices & recurrence into a single
// <240-byte heap object so QuickParse achieves 1..2 allocs/op (<= 3 allocs/op gate).
type quickParseArena struct {
	rec   ParsedRecurrence
	tags  [4]string
	spans [10]TokenSpan
}

type timePeriod uint8

const (
	periodNone timePeriod = iota
	periodDawn            // 凌晨 / am (12 -> 00)
	periodMorning         // 早上 / 早晨 / 上午
	periodNoon            // 中午 / 正午
	periodAfternoon       // 下午 / 傍晚
	periodNight           // 晚上 / 今晚 / 明晚 (12点 -> 23:59:59 tick 96)
	periodPM              // pm (1..11 -> +12, 12 -> 12)
)

type parsedDateTime struct {
	YMD     int
	Hour    int
	Minute  int
	Second  int
	Tick    int16
	HasDate bool
	HasTime bool
}

// isTriggerDelimiter strictly limits pre-trigger boundaries for # / @ / ! / ~
// to sentence start, whitespace, or opening brackets / comma / semicolon / colon.
func isTriggerDelimiter(r rune) bool {
	if unicode.IsSpace(r) {
		return true
	}
	switch r {
	case ',', '，', '、', ';', '；', ':', '：', '(', '（', '[', '【':
		return true
	default:
		return false
	}
}

func isTokenStopRune(r rune) bool {
	if unicode.IsSpace(r) {
		return true
	}
	switch r {
	case ',', '，', '、', ';', '；', ':', '：', '(', '（', ')', '）', '[', '【', ']', '】',
		'!', '！', '~', '～', '#', '＃', '@':
		return true
	default:
		return false
	}
}

func isASCIIWordCont(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '_'
}

// QuickParse executes a zero-backtracking, single-pass bilingual DFA lexer
// (P99 < 25 us, <= 3 allocs/op, 2048-byte O(1) DoS cutoff).
func QuickParse(input string, opts QuickParseOptions) (QuickParseResult, error) {
	if len(input) > MaxQuickParseInputBytes {
		return QuickParseResult{}, ErrInputTooLong
	}
	if len(strings.TrimSpace(input)) == 0 {
		return QuickParseResult{}, ErrEmptyTitle
	}

	localSec := (opts.RefTimeMs / 1000) + int64(opts.TzOffsetMin)*60
	if opts.RefTimeMs < 0 && opts.RefTimeMs%1000 != 0 {
		localSec--
	}
	refYMD, refWeekday := unixSecToYMDAndWeekday(localSec)

	var spanBuf [16]TokenSpan
	spanCount := 0
	var tagBuf [8]string
	tagCount := 0
	var recVal ParsedRecurrence
	hasRec := false

	var res QuickParseResult
	res.DueTick = -1

	n := len(input)
	pos := 0
	allowTrigger := true // Only start-of-input, whitespace, or explicit opening/punctuation delimiters!
	allowWord := true    // ASCII word boundary or after CJK/punctuation
	lastReschedPos := -1
	reschedScanned := false

	for pos < n {
		r, width := utf8.DecodeRuneInString(input[pos:])
		if unicode.IsSpace(r) {
			allowTrigger = true
			allowWord = true
			pos += width
			continue
		}

		// 1. Strict boundary-guarded explicit modifier triggers (! / ~ / # / @)
		if allowTrigger && spanCount < len(spanBuf) {
			switch r {
			case '!', '！':
				if prio, endPos, ok := scanPriorityDFA(input, pos+width); ok {
					res.Priority = prio
					spanBuf[spanCount] = TokenSpan{StartByte: uint16(pos), EndByte: uint16(endPos), Kind: TokenPriority}
					spanCount++
					pos = endPos
					allowTrigger = false
					allowWord = true
					continue
				}
			case '~', '～':
				if mins, endPos, ok := scanDurationDFA(input, pos+width); ok {
					res.EstimateMin = clampInt(mins, 5, 1440)
					spanBuf[spanCount] = TokenSpan{StartByte: uint16(pos), EndByte: uint16(endPos), Kind: TokenDuration}
					spanCount++
					pos = endPos
					allowTrigger = false
					allowWord = true
					continue
				}
			case '#', '＃':
				if tag, endPos, ok := scanTagDFA(input, pos+width); ok && tagCount < len(tagBuf) {
					dup := false
					for i := 0; i < tagCount; i++ {
						if tagBuf[i] == tag {
							dup = true
							break
						}
					}
					if !dup {
						tagBuf[tagCount] = tag
						tagCount++
					}
					spanBuf[spanCount] = TokenSpan{StartByte: uint16(pos), EndByte: uint16(endPos), Kind: TokenTag}
					spanCount++
					pos = endPos
					allowTrigger = false
					allowWord = true
					continue
				}
			case '@':
				if userHint, endPos, ok := scanAssigneeDFA(input, pos+width); ok && res.AssigneeHint == "" {
					res.AssigneeHint = userHint
					spanBuf[spanCount] = TokenSpan{StartByte: uint16(pos), EndByte: uint16(endPos), Kind: TokenAssignee}
					spanCount++
					pos = endPos
					allowTrigger = false
					allowWord = true
					continue
				}
			}
		}

		// 2. Bilingual recurrence prefix Trie ("每天", "每个工作日", "每月最后一个工作日", "every weekday", ...)
		if !hasRec && spanCount < len(spanBuf) && isRecurrenceLeadRune(r, allowWord) {
			if recSpec, endPos, ok := scanRecurrenceTrie(input, pos); ok {
				recVal = recSpec
				hasRec = true
				spanBuf[spanCount] = TokenSpan{StartByte: uint16(pos), EndByte: uint16(endPos), Kind: TokenRecurrence}
				spanCount++
				pos = endPos
				allowTrigger = false
				allowWord = true
				continue
			}
		}

		// 3. Bilingual relative/explicit date & exact time slot machine (incl. '凌', 12:30am, 今晚12点, 裸"周X")
		if (res.DueYMD == 0 || res.DueTick == -1) && spanCount < len(spanBuf) && isDateTimeLeadRune(r, allowWord) {
			if dt, endPos, ok := scanDateTimeDFA(input, pos, refYMD, refWeekday, allowWord); ok {
				if isSourceTimePreposition(input, pos, &lastReschedPos, &reschedScanned) {
					// Skip the entire source datetime phrase (e.g. "明天下午3点") so target time ("下周五上午10点") wins!
					pos = endPos
					allowTrigger = false
					allowWord = true
					continue
				}
				if res.DueYMD == 0 {
					res.DueYMD = dt.YMD
					res.DueTick = dt.Tick
					res.DueAtMs = ymdHMSToUTCMs(dt.YMD, dt.Hour, dt.Minute, dt.Second, opts.TzOffsetMin)
					spanBuf[spanCount] = TokenSpan{StartByte: uint16(pos), EndByte: uint16(endPos), Kind: TokenDateTime}
					spanCount++
					pos = endPos
					allowTrigger = false
					allowWord = true
					continue
				} else if res.DueTick == -1 && !dt.HasDate && dt.HasTime {
					// Merge trailing standalone time into an earlier date-only token.
					res.DueTick = dt.Tick
					res.DueAtMs = ymdHMSToUTCMs(res.DueYMD, dt.Hour, dt.Minute, dt.Second, opts.TzOffsetMin)
					spanBuf[spanCount] = TokenSpan{StartByte: uint16(pos), EndByte: uint16(endPos), Kind: TokenDateTime}
					spanCount++
					pos = endPos
					allowTrigger = false
					allowWord = true
					continue
				}
			}
		}

		// 4. Ordinary title character single-rune step.
		// Only explicit trigger delimiters allow the next rune to trigger #/@/!/~!
		allowTrigger = isTriggerDelimiter(r)
		allowWord = (!unicode.IsLetter(r) && !unicode.IsDigit(r)) || unicode.Is(unicode.Han, r)
		pos += width
	}

	res.CleanTitle = buildCleanTitle(input, spanBuf[:spanCount])
	if res.CleanTitle == "" {
		res.CleanTitle = recoverFallbackTitleFromDateSpan(input, spanBuf[:spanCount])
		if res.CleanTitle == "" {
			return QuickParseResult{}, ErrEmptyTitle
		}
	}

	if spanCount > 0 || tagCount > 0 || hasRec {
		if spanCount <= 10 && tagCount <= 4 {
			arena := new(quickParseArena)
			if hasRec {
				arena.rec = recVal
				res.Recurrence = &arena.rec
			}
			if tagCount > 0 {
				copy(arena.tags[:tagCount], tagBuf[:tagCount])
				res.Tags = arena.tags[:tagCount:tagCount]
			}
			if spanCount > 0 {
				copy(arena.spans[:spanCount], spanBuf[:spanCount])
				res.Spans = arena.spans[:spanCount:spanCount]
			}
		} else {
			if hasRec {
				rc := recVal
				res.Recurrence = &rc
			}
			if tagCount > 0 {
				tags := make([]string, tagCount)
				copy(tags, tagBuf[:tagCount])
				res.Tags = tags
			}
			if spanCount > 0 {
				spans := make([]TokenSpan, spanCount)
				copy(spans, spanBuf[:spanCount])
				res.Spans = spans
			}
		}
	}

	return res, nil
}

// scanPriorityDFA recognizes Eisenhower 4-quadrant priority markers in longest-prefix order.
func scanPriorityDFA(s string, p int) (prio string, endPos int, ok bool) {
	rem := s[p:]
	if len(rem) == 0 {
		return "", 0, false
	}

	// Longest-prefix Chinese priority dictionary.
	cnRules := []struct {
		kw   string
		prio string
	}{
		{"重要且紧急", "p0"},
		{"紧急且重要", "p0"},
		{"重要紧急", "p0"},
		{"紧急重要", "p0"},
		{"重要不紧急", "p1"},
		{"高优先级", "p1"},
		{"重要", "p1"},
		{"高优", "p1"},
		{"紧急不重要", "p2"},
		{"紧急", "p2"},
		{"不重要不紧急", "p3"},
		{"低优先级", "p3"},
		{"低优", "p3"},
		{"常规", "p3"},
	}
	for i := 0; i < len(cnRules); i++ {
		kw := cnRules[i].kw
		if strings.HasPrefix(rem, kw) {
			return cnRules[i].prio, p + len(kw), true
		}
	}

	// ASCII priority tokens (require clean non-identifier boundary right after).
	if len(rem) >= 2 && (rem[0] == 'p' || rem[0] == 'P') && rem[1] >= '0' && rem[1] <= '3' {
		end := p + 2
		if end == len(s) || !isASCIIWordCont(s[end]) {
			switch rem[1] {
			case '0':
				return "p0", end, true
			case '1':
				return "p1", end, true
			case '2':
				return "p2", end, true
			case '3':
				return "p3", end, true
			}
		}
	}

	asciiRules := []struct {
		upper string
		prio  string
	}{
		{"URGENT", "p2"},
		{"HIGH", "p1"},
		{"LOW", "p3"},
	}
	for i := 0; i < len(asciiRules); i++ {
		kw := asciiRules[i].upper
		if len(rem) >= len(kw) && eqASCIIFold(rem[:len(kw)], kw) {
			end := p + len(kw)
			if end == len(s) || !isASCIIWordCont(s[end]) {
				return asciiRules[i].prio, end, true
			}
		}
	}
	return "", 0, false
}

// scanDurationDFA parses ~45m, ~1.5h, ~90min, ~2小时, ~半小时, ~1h30m, ~1小时30分.
func scanDurationDFA(s string, p int) (mins int, endPos int, ok bool) {
	rem := s[p:]
	if len(rem) == 0 {
		return 0, 0, false
	}

	cnFixed := []struct {
		kw   string
		mins int
	}{
		{"一个半小时", 90},
		{"半个小时", 30},
		{"半小时", 30},
		{"两个小时", 120},
		{"两小时", 120},
		{"一个小时", 60},
		{"一小时", 60},
		{"一刻钟", 15},
	}
	for i := 0; i < len(cnFixed); i++ {
		if strings.HasPrefix(rem, cnFixed[i].kw) {
			return cnFixed[i].mins, p + len(cnFixed[i].kw), true
		}
	}

	// Parse leading integer + optional single decimal fraction (e.g. 1.5 or 1.25).
	cur := p
	if cur >= len(s) || s[cur] < '0' || s[cur] > '9' {
		return 0, 0, false
	}
	whole := 0
	for cur < len(s) && s[cur] >= '0' && s[cur] <= '9' {
		whole = whole*10 + int(s[cur]-'0')
		if whole > 100000 {
			return 0, 0, false
		}
		cur++
	}
	fracNum := 0
	fracDen := 1
	hasFrac := false
	if cur+1 < len(s) && s[cur] == '.' && s[cur+1] >= '0' && s[cur+1] <= '9' {
		hasFrac = true
		cur++
		for cur < len(s) && s[cur] >= '0' && s[cur] <= '9' && fracDen < 1000 {
			fracNum = fracNum*10 + int(s[cur]-'0')
			fracDen *= 10
			cur++
		}
	}

	uRem := s[cur:]
	if len(uRem) == 0 {
		return 0, 0, false
	}

	// Check hour units first.
	hourUnitLen := 0
	addHalfHour := false
	isASCIIUnit := false
	switch {
	case strings.HasPrefix(uRem, "个半小时"):
		hourUnitLen = len("个半小时")
		addHalfHour = true
	case strings.HasPrefix(uRem, "个小时"):
		hourUnitLen = len("个小时")
	case strings.HasPrefix(uRem, "小时"):
		hourUnitLen = len("小时")
	default:
		for _, hu := range []string{"HOURS", "HOUR", "HRS", "HR", "H"} {
			if len(uRem) >= len(hu) && eqASCIIFold(uRem[:len(hu)], hu) {
				hourUnitLen = len(hu)
				isASCIIUnit = true
				break
			}
		}
	}

	if hourUnitLen > 0 {
		afterH := cur + hourUnitLen
		totalMin := whole*60 + (fracNum*60+fracDen/2)/fracDen
		if addHalfHour {
			totalMin += 30
		}
		// Optional compound minutes right after hour unit: e.g. ~1h30m, ~1小时30分, ~1小时半
		if !hasFrac && !addHalfHour && afterH < len(s) {
			tail := s[afterH:]
			if strings.HasPrefix(tail, "半") {
				return totalMin + 30, afterH + len("半"), true
			}
			if tail[0] >= '0' && tail[0] <= '9' {
				mc := afterH
				subMin := 0
				for mc < len(s) && s[mc] >= '0' && s[mc] <= '9' {
					subMin = subMin*10 + int(s[mc]-'0')
					if subMin > 1000 {
						break
					}
					mc++
				}
				mTail := s[mc:]
				mUnitLen := 0
				mASCII := false
				switch {
				case strings.HasPrefix(mTail, "分钟"):
					mUnitLen = len("分钟")
				case strings.HasPrefix(mTail, "分"):
					mUnitLen = len("分")
				default:
					for _, mu := range []string{"MINUTES", "MINUTE", "MINS", "MIN", "M"} {
						if len(mTail) >= len(mu) && eqASCIIFold(mTail[:len(mu)], mu) {
							mUnitLen = len(mu)
							mASCII = true
							break
						}
					}
				}
				if mUnitLen > 0 {
					endM := mc + mUnitLen
					if !mASCII || endM == len(s) || !isASCIIWordCont(s[endM]) {
						return totalMin + subMin, endM, true
					}
				}
			}
		}
		if isASCIIUnit && afterH < len(s) && isASCIIWordCont(s[afterH]) {
			return 0, 0, false
		}
		if totalMin <= 0 {
			return 0, 0, false
		}
		return totalMin, afterH, true
	}

	// Minute units.
	minUnitLen := 0
	switch {
	case strings.HasPrefix(uRem, "分钟"):
		minUnitLen = len("分钟")
	case strings.HasPrefix(uRem, "分"):
		minUnitLen = len("分")
	default:
		for _, mu := range []string{"MINUTES", "MINUTE", "MINS", "MIN", "M"} {
			if len(uRem) >= len(mu) && eqASCIIFold(uRem[:len(mu)], mu) {
				minUnitLen = len(mu)
				isASCIIUnit = true
				break
			}
		}
	}
	if minUnitLen > 0 {
		afterM := cur + minUnitLen
		if isASCIIUnit && afterM < len(s) && isASCIIWordCont(s[afterM]) {
			return 0, 0, false
		}
		totalMin := whole + (fracNum+fracDen/2)/fracDen
		if totalMin <= 0 {
			return 0, 0, false
		}
		return totalMin, afterM, true
	}

	return 0, 0, false
}

// scanTagDFA extracts a #tag up to 32 bytes while rejecting pure numeric tokens
// (#1, #123) so issue numbers and building numbers are never swallowed as tags.
func scanTagDFA(s string, p int) (tag string, endPos int, ok bool) {
	cur := p
	allDigits := true
	for cur < len(s) {
		r, w := utf8.DecodeRuneInString(s[cur:])
		if isTokenStopRune(r) {
			break
		}
		if !((r >= '0' && r <= '9') || (r >= '０' && r <= '９')) {
			allDigits = false
		}
		cur += w
		if cur-p > 32 {
			return "", 0, false
		}
	}
	if cur == p || allDigits {
		return "", 0, false
	}
	return s[p:cur], cur, true
}

var domainTLDSuffixes = []string{
	".COM", ".CN", ".NET", ".ORG", ".IO", ".DEV", ".LOCAL",
	".GOV", ".EDU", ".CO", ".AI", ".APP", ".TECH", ".ME", ".CC", ".BIZ", ".INFO",
}

func looksLikeDomainOrEmail(tok string) bool {
	if strings.IndexByte(tok, '@') >= 0 {
		return true
	}
	dotIdx := strings.LastIndexByte(tok, '.')
	if dotIdx <= 0 || dotIdx == len(tok)-1 {
		return false
	}
	suffix := tok[dotIdx:]
	for i := 0; i < len(domainTLDSuffixes); i++ {
		if eqASCIIFold(suffix, domainTLDSuffixes[i]) {
			return true
		}
	}
	return false
}

// scanAssigneeDFA extracts @Name or @username while rejecting domains/emails (@company.com).
func scanAssigneeDFA(s string, p int) (userHint string, endPos int, ok bool) {
	cur := p
	for cur < len(s) {
		r, w := utf8.DecodeRuneInString(s[cur:])
		if isTokenStopRune(r) {
			break
		}
		validChar := unicode.Is(unicode.Han, r) ||
			(r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') ||
			(r >= '0' && r <= '9') || r == '_' || r == '-' || r == '.'
		if !validChar {
			break
		}
		cur += w
		if cur-p > 48 {
			return "", 0, false
		}
	}
	// Trim trailing '.' if sentence ended with period.
	for cur > p && s[cur-1] == '.' {
		cur--
	}
	if cur == p {
		return "", 0, false
	}
	candidate := s[p:cur]
	if looksLikeDomainOrEmail(candidate) {
		return "", 0, false
	}
	return candidate, cur, true
}

func isRecurrenceLeadRune(r rune, allowWord bool) bool {
	switch r {
	case '每', '工', '隔':
		return true
	case 'e', 'E', 'd', 'D', 'w', 'W', 'b', 'B', 'm', 'M', 'y', 'Y', 'a', 'A':
		return allowWord
	default:
		return false
	}
}

var rruleWeekdayCodes = [8]string{"", "MO", "TU", "WE", "TH", "FR", "SA", "SU"}

func parseChineseWeekdayRune(r rune) (int, bool) {
	switch r {
	case '一', '1':
		return 1, true
	case '二', '2':
		return 2, true
	case '三', '3':
		return 3, true
	case '四', '4':
		return 4, true
	case '五', '5':
		return 5, true
	case '六', '6':
		return 6, true
	case '日', '天', '7':
		return 7, true
	default:
		return 0, false
	}
}

func parseEnglishWeekdayPrefix(s string) (wd int, consumed int, ok bool) {
	enDays := []struct {
		upper string
		wd    int
	}{
		{"WEDNESDAY", 3}, {"THURSDAY", 4}, {"SATURDAY", 6},
		{"TUESDAY", 2}, {"MONDAY", 1}, {"FRIDAY", 5}, {"SUNDAY", 7},
		{"WED", 3}, {"THU", 4}, {"TUE", 2}, {"MON", 1}, {"FRI", 5}, {"SAT", 6}, {"SUN", 7},
	}
	for i := 0; i < len(enDays); i++ {
		kw := enDays[i].upper
		if len(s) >= len(kw) && eqASCIIFold(s[:len(kw)], kw) {
			if len(s) == len(kw) || !isASCIIWordCont(s[len(kw)]) {
				return enDays[i].wd, len(kw), true
			}
		}
	}
	return 0, 0, false
}

// scanRecurrenceTrie performs bounded forward matching of bilingual recurrence phrases.
func scanRecurrenceTrie(s string, pos int) (ParsedRecurrence, int, bool) {
	rem := s[pos:]
	// 1. Exact longest-prefix Chinese recurrence phrases.
	cnExact := []struct {
		kw     string
		expr   string
		policy WorkdayPolicy
	}{
		{"每月最后一个工作日", "FREQ=MONTHLY;INTERVAL=1;BYWORKDAY=-1", PolicyWorkdayOnly},
		{"每月最后1个工作日", "FREQ=MONTHLY;INTERVAL=1;BYWORKDAY=-1", PolicyWorkdayOnly},
		{"每月第一个工作日", "FREQ=MONTHLY;INTERVAL=1;BYWORKDAY=1", PolicyWorkdayOnly},
		{"每月首个工作日", "FREQ=MONTHLY;INTERVAL=1;BYWORKDAY=1", PolicyWorkdayOnly},
		{"每月最后一天", "FREQ=MONTHLY;INTERVAL=1;BYMONTHDAY=-1", PolicyAllDays},
		{"每个工作日", "FREQ=DAILY;INTERVAL=1", PolicyWorkdayOnly},
		{"每工作日", "FREQ=DAILY;INTERVAL=1", PolicyWorkdayOnly},
		{"工作日每天", "FREQ=DAILY;INTERVAL=1", PolicyWorkdayOnly},
		{"每月底", "FREQ=MONTHLY;INTERVAL=1;BYMONTHDAY=-1", PolicyAllDays},
		{"每月月末", "FREQ=MONTHLY;INTERVAL=1;BYMONTHDAY=-1", PolicyAllDays},
		{"每两周", "FREQ=WEEKLY;INTERVAL=2", PolicyAllDays},
		{"隔周", "FREQ=WEEKLY;INTERVAL=2", PolicyAllDays},
		{"每天", "FREQ=DAILY;INTERVAL=1", PolicyAllDays},
		{"每日", "FREQ=DAILY;INTERVAL=1", PolicyAllDays},
	}
	for i := 0; i < len(cnExact); i++ {
		if strings.HasPrefix(rem, cnExact[i].kw) {
			return ParsedRecurrence{
				RRuleExpr:     cnExact[i].expr,
				WorkdayPolicy: cnExact[i].policy,
				TriggerMode:   "fixed_schedule",
			}, pos + len(cnExact[i].kw), true
		}
	}

	// 2. "每周X" / "每星期X" / "每礼拜X" / "每周" / "每月X号/日" / "每月" / "每年"
	for _, wkPrefix := range []string{"每星期", "每礼拜", "每周"} {
		if strings.HasPrefix(rem, wkPrefix) {
			after := pos + len(wkPrefix)
			if after < len(s) {
				r, w := utf8.DecodeRuneInString(s[after:])
				if wd, ok := parseChineseWeekdayRune(r); ok {
					return ParsedRecurrence{
						RRuleExpr:     "FREQ=WEEKLY;INTERVAL=1;BYDAY=" + rruleWeekdayCodes[wd],
						WorkdayPolicy: PolicyAllDays,
						TriggerMode:   "fixed_schedule",
					}, after + w, true
				}
			}
			return ParsedRecurrence{
				RRuleExpr:     "FREQ=WEEKLY;INTERVAL=1",
				WorkdayPolicy: PolicyAllDays,
				TriggerMode:   "fixed_schedule",
			}, after, true
		}
	}

	for _, moPrefix := range []string{"每个月", "每月"} {
		if strings.HasPrefix(rem, moPrefix) {
			after := pos + len(moPrefix)
			dom, nextP, ok := scanSmallDigits(s, after, 2)
			if ok && dom >= 1 && dom <= 31 && nextP < len(s) {
				r, w := utf8.DecodeRuneInString(s[nextP:])
				if r == '日' || r == '号' {
					endP := nextP + w
					pol := PolicyAllDays
					if strings.HasPrefix(s[endP:], "遇假顺延") {
						pol = PolicyNextWorkday
						endP += len("遇假顺延")
					} else if strings.HasPrefix(s[endP:], "遇假提前") {
						pol = PolicyPrevWorkday
						endP += len("遇假提前")
					}
					return ParsedRecurrence{
						RRuleExpr:     "FREQ=MONTHLY;INTERVAL=1;BYMONTHDAY=" + smallIntStr(dom),
						WorkdayPolicy: pol,
						TriggerMode:   "fixed_schedule",
					}, endP, true
				}
			}
			return ParsedRecurrence{
				RRuleExpr:     "FREQ=MONTHLY;INTERVAL=1",
				WorkdayPolicy: PolicyAllDays,
				TriggerMode:   "fixed_schedule",
			}, after, true
		}
	}

	if strings.HasPrefix(rem, "每年") {
		after := pos + len("每年")
		mo, p1, ok1 := scanSmallDigits(s, after, 2)
		if ok1 && mo >= 1 && mo <= 12 && strings.HasPrefix(s[p1:], "月") {
			p2 := p1 + len("月")
			dom, p3, ok2 := scanSmallDigits(s, p2, 2)
			if ok2 && dom >= 1 && dom <= 31 && p3 < len(s) {
				r, w := utf8.DecodeRuneInString(s[p3:])
				if r == '日' || r == '号' {
					return ParsedRecurrence{
						RRuleExpr:     "FREQ=YEARLY;INTERVAL=1;BYMONTH=" + smallIntStr(mo) + ";BYMONTHDAY=" + smallIntStr(dom),
						WorkdayPolicy: PolicyAllDays,
						TriggerMode:   "fixed_schedule",
					}, p3 + w, true
				}
			}
		}
		return ParsedRecurrence{
			RRuleExpr:     "FREQ=YEARLY;INTERVAL=1",
			WorkdayPolicy: PolicyAllDays,
			TriggerMode:   "fixed_schedule",
		}, after, true
	}

	// 3. English recurrence phrases at ASCII word boundary.
	enExact := []struct {
		upper  string
		expr   string
		policy WorkdayPolicy
	}{
		{"EVERY LAST WORKDAY OF MONTH", "FREQ=MONTHLY;INTERVAL=1;BYWORKDAY=-1", PolicyWorkdayOnly},
		{"EVERY WEEKDAY", "FREQ=DAILY;INTERVAL=1", PolicyWorkdayOnly},
		{"EVERY WORKDAY", "FREQ=DAILY;INTERVAL=1", PolicyWorkdayOnly},
		{"EVERY 2 WEEKS", "FREQ=WEEKLY;INTERVAL=2", PolicyAllDays},
		{"EVERY MONTH END", "FREQ=MONTHLY;INTERVAL=1;BYMONTHDAY=-1", PolicyAllDays},
		{"EVERY DAY", "FREQ=DAILY;INTERVAL=1", PolicyAllDays},
		{"EVERY WEEK", "FREQ=WEEKLY;INTERVAL=1", PolicyAllDays},
		{"EVERY MONTH", "FREQ=MONTHLY;INTERVAL=1", PolicyAllDays},
		{"EVERY YEAR", "FREQ=YEARLY;INTERVAL=1", PolicyAllDays},
		{"WEEKDAYS", "FREQ=DAILY;INTERVAL=1", PolicyWorkdayOnly},
		{"BIWEEKLY", "FREQ=WEEKLY;INTERVAL=2", PolicyAllDays},
		{"DAILY", "FREQ=DAILY;INTERVAL=1", PolicyAllDays},
		{"WEEKLY", "FREQ=WEEKLY;INTERVAL=1", PolicyAllDays},
		{"MONTHLY", "FREQ=MONTHLY;INTERVAL=1", PolicyAllDays},
		{"YEARLY", "FREQ=YEARLY;INTERVAL=1", PolicyAllDays},
		{"ANNUALLY", "FREQ=YEARLY;INTERVAL=1", PolicyAllDays},
	}
	for i := 0; i < len(enExact); i++ {
		kw := enExact[i].upper
		if len(rem) >= len(kw) && eqASCIIFold(rem[:len(kw)], kw) {
			end := pos + len(kw)
			if end == len(s) || !isASCIIWordCont(s[end]) {
				return ParsedRecurrence{
					RRuleExpr:     enExact[i].expr,
					WorkdayPolicy: enExact[i].policy,
					TriggerMode:   "fixed_schedule",
				}, end, true
			}
		}
	}

	if len(rem) > 6 && eqASCIIFold(rem[:6], "EVERY ") {
		after := pos + 6
		for after < len(s) && s[after] == ' ' {
			after++
		}
		if wd, consumed, ok := parseEnglishWeekdayPrefix(s[after:]); ok {
			return ParsedRecurrence{
				RRuleExpr:     "FREQ=WEEKLY;INTERVAL=1;BYDAY=" + rruleWeekdayCodes[wd],
				WorkdayPolicy: PolicyAllDays,
				TriggerMode:   "fixed_schedule",
			}, after + consumed, true
		}
	}

	return ParsedRecurrence{}, 0, false
}

var smallDecimalTable = [32]string{
	"0", "1", "2", "3", "4", "5", "6", "7", "8", "9",
	"10", "11", "12", "13", "14", "15", "16", "17", "18", "19",
	"20", "21", "22", "23", "24", "25", "26", "27", "28", "29",
	"30", "31",
}

func smallIntStr(v int) string {
	if v >= 0 && v < len(smallDecimalTable) {
		return smallDecimalTable[v]
	}
	return "1"
}

func scanSmallDigits(s string, p int, maxDigits int) (val int, nextPos int, ok bool) {
	if p >= len(s) || s[p] < '0' || s[p] > '9' {
		return 0, p, false
	}
	cur := p
	cnt := 0
	for cur < len(s) && s[cur] >= '0' && s[cur] <= '9' && cnt < maxDigits {
		val = val*10 + int(s[cur]-'0')
		cur++
		cnt++
	}
	if cur < len(s) && s[cur] >= '0' && s[cur] <= '9' {
		return 0, p, false
	}
	return val, cur, true
}

func isDateTimeLeadRune(r rune, allowWord bool) bool {
	switch r {
	case '今', '明', '后', '大', '本', '这', '下', '周', '星', '礼', '月', '年',
		'凌', '早', '上', '中', '正', '午', '傍', '晚', '夜':
		return true
	}
	if r >= '0' && r <= '9' {
		return allowWord
	}
	if allowWord {
		switch r {
		case 't', 'T', 'm', 'M', 'w', 'W', 'f', 'F', 's', 'S', 'n', 'N', 'e', 'E', 'i', 'I':
			return true
		}
	}
	return false
}

// isSourceTimePreposition implements D03 Q-02 deterministic disambiguation in O(N) total time:
// in "把明天下午3点的会改到下周五上午10点" or "原定明天下午改到周五", skip the entire old time phrase
// immediately preceded by "把" / "原定" / "原本" so the target action time wins.
func isSourceTimePreposition(s string, pos int, lastVerbPos *int, scanned *bool) bool {
	end := pos
	for end > 0 && (s[end-1] == ' ' || s[end-1] == '\t') {
		end--
	}
	prefix := s[:end]
	if !(strings.HasSuffix(prefix, "把") || strings.HasSuffix(prefix, "原定") || strings.HasSuffix(prefix, "原本")) {
		return false
	}
	if !*scanned {
		*scanned = true
		*lastVerbPos = -1
		for _, kw := range [6]string{"改到", "改为", "推迟到", "延至", "移到", "调整到"} {
			if idx := strings.LastIndex(s, kw); idx > *lastVerbPos {
				*lastVerbPos = idx
			}
		}
	}
	return *lastVerbPos > pos
}

// scanDateTimeDFA recognizes relative/calendar dates and exact 12/24h times in a single forward scan.
func scanDateTimeDFA(s string, pos int, refYMD, refWeekday int, allowWord bool) (parsedDateTime, int, bool) {
	ymd, impliedPeriod, afterDatePos, hasDate := scanDatePart(s, pos, refYMD, refWeekday, allowWord)

	curPos := pos
	if hasDate {
		curPos = afterDatePos
	}

	// Attempt immediate time scan (e.g. "下周三下午3点半", "12:30am", "下午15:10", "今晚12点").
	hour, min, sec, tick, afterTimePos, hasTime := scanTimePart(s, curPos, impliedPeriod, hasDate, allowWord || hasDate)
	if !hasTime && hasDate && curPos < len(s) && (s[curPos] == ' ' || s[curPos] == '\t') {
		// Peek past horizontal spaces for "明天 15:30" or "next wed 3:30pm".
		spPos := curPos
		for spPos < len(s) && (s[spPos] == ' ' || s[spPos] == '\t') {
			spPos++
		}
		if h2, m2, s2, tk2, end2, ok2 := scanTimePart(s, spPos, impliedPeriod, true, true); ok2 {
			hour, min, sec, tick, afterTimePos, hasTime = h2, m2, s2, tk2, end2, true
		}
	}

	if !hasDate && !hasTime {
		return parsedDateTime{}, 0, false
	}

	endPos := afterDatePos
	if hasTime {
		endPos = afterTimePos
	}
	if !hasDate {
		ymd = refYMD
	}
	if !hasTime {
		if impliedPeriod == periodNight {
			hour, min, sec, tick = 23, 59, 59, 96
		} else if impliedPeriod == periodMorning {
			hour, min, sec, tick = 9, 0, 0, 36
		} else {
			hour, min, sec, tick = 23, 59, 59, -1
		}
	}

	// Optional trailing "之前" or "前" (e.g. "明天下午4点前核对..." -> CleanTitle starts cleanly at "核对"),
	// guarding compound words starting with "前" ("前往", "前端", "前台", "前期", "前置", ...).
	if strings.HasPrefix(s[endPos:], "之前") {
		endPos += len("之前")
	} else if strings.HasPrefix(s[endPos:], "前") {
		afterQian := endPos + len("前")
		if !startsQianCompoundWord(s[afterQian:]) {
			endPos = afterQian
		}
	}

	return parsedDateTime{
		YMD:     ymd,
		Hour:    hour,
		Minute:  min,
		Second:  sec,
		Tick:    tick,
		HasDate: hasDate,
		HasTime: hasTime,
	}, endPos, true
}

func startsQianCompoundWord(rest string) bool {
	if len(rest) == 0 {
		return false
	}
	r, _ := utf8.DecodeRuneInString(rest)
	switch r {
	case '往', '端', '台', '期', '置', '面', '方', '提', '景', '线', '辈', '沿',
		'夕', '奏', '瞻', '进', '途', '程', '哨', '锋', '驱', '科', '任', '身', '言', '缀', '导':
		return true
	default:
		return false
	}
}

func scanDatePart(s string, pos int, refYMD, refWeekday int, allowWord bool) (ymd int, impliedPeriod timePeriod, nextPos int, ok bool) {
	rem := s[pos:]
	ry, rm, rd := splitYMD(refYMD)

	// 1. Fixed Chinese relative day prefixes (longest first).
	switch {
	case strings.HasPrefix(rem, "大后天"):
		return addDaysYMD(refYMD, 3), periodNone, pos + len("大后天"), true
	case strings.HasPrefix(rem, "后天"):
		return addDaysYMD(refYMD, 2), periodNone, pos + len("后天"), true
	case strings.HasPrefix(rem, "明天"):
		return addDaysYMD(refYMD, 1), periodNone, pos + len("明天"), true
	case strings.HasPrefix(rem, "明日"):
		return addDaysYMD(refYMD, 1), periodNone, pos + len("明日"), true
	case strings.HasPrefix(rem, "明早"):
		return addDaysYMD(refYMD, 1), periodMorning, pos + len("明早"), true
	case strings.HasPrefix(rem, "明晨"):
		return addDaysYMD(refYMD, 1), periodMorning, pos + len("明晨"), true
	case strings.HasPrefix(rem, "明晚"):
		return addDaysYMD(refYMD, 1), periodNight, pos + len("明晚"), true
	case strings.HasPrefix(rem, "今天"):
		return refYMD, periodNone, pos + len("今天"), true
	case strings.HasPrefix(rem, "今日"):
		return refYMD, periodNone, pos + len("今日"), true
	case strings.HasPrefix(rem, "今晚"):
		return refYMD, periodNight, pos + len("今晚"), true
	case strings.HasPrefix(rem, "今夜"):
		return refYMD, periodNight, pos + len("今夜"), true
	case strings.HasPrefix(rem, "本月月底"):
		return joinYMD(ry, rm, daysInMonth(ry, rm)), periodNone, pos + len("本月月底"), true
	case strings.HasPrefix(rem, "本月底"):
		return joinYMD(ry, rm, daysInMonth(ry, rm)), periodNone, pos + len("本月底"), true
	case strings.HasPrefix(rem, "月底"):
		return joinYMD(ry, rm, daysInMonth(ry, rm)), periodNone, pos + len("月底"), true
	case strings.HasPrefix(rem, "今年底"):
		return joinYMD(ry, 12, 31), periodNone, pos + len("今年底"), true
	case strings.HasPrefix(rem, "年底"):
		return joinYMD(ry, 12, 31), periodNone, pos + len("年底"), true
	}

	// 2. Chinese week-relative days: 下下周X / 下周X / 本周X / 这周X / 裸"周X" (向前滚动!)
	for _, pfx := range []string{"下下星期", "下下礼拜", "下下周"} {
		if strings.HasPrefix(rem, pfx) {
			after := pos + len(pfx)
			if after < len(s) {
				r, w := utf8.DecodeRuneInString(s[after:])
				if wd, ok := parseChineseWeekdayRune(r); ok {
					return addDaysYMD(refYMD, (14-refWeekday)+wd), periodNone, after + w, true
				}
			}
		}
	}
	for _, pfx := range []string{"下个星期", "下个礼拜", "下星期", "下礼拜", "下周"} {
		if strings.HasPrefix(rem, pfx) {
			after := pos + len(pfx)
			if after < len(s) {
				r, w := utf8.DecodeRuneInString(s[after:])
				if r == '末' {
					return addDaysYMD(refYMD, (7-refWeekday)+7), periodNone, after + w, true
				}
				if wd, ok := parseChineseWeekdayRune(r); ok {
					return addDaysYMD(refYMD, (7-refWeekday)+wd), periodNone, after + w, true
				}
			}
		}
	}
	for _, pfx := range []string{"本星期", "这星期", "本礼拜", "这礼拜", "本周", "这周"} {
		if strings.HasPrefix(rem, pfx) {
			after := pos + len(pfx)
			if after < len(s) {
				r, w := utf8.DecodeRuneInString(s[after:])
				if r == '末' {
					return addDaysYMD(refYMD, 7-refWeekday), periodNone, after + w, true
				}
				if wd, ok := parseChineseWeekdayRune(r); ok {
					return addDaysYMD(refYMD, wd-refWeekday), periodNone, after + w, true
				}
			}
		}
	}
	// Bare "星期X" / "礼拜X" / "周X" -> forward-rolling: (targetWD - refWeekday + 7) % 7
	for _, pfx := range []string{"星期", "礼拜", "周"} {
		if strings.HasPrefix(rem, pfx) {
			after := pos + len(pfx)
			if after < len(s) {
				r, w := utf8.DecodeRuneInString(s[after:])
				if pfx == "周" && r == '末' {
					return addDaysYMD(refYMD, (7-refWeekday+7)%7), periodNone, after + w, true
				}
				// For bare "周", avoid matching digits like "周1" if someone wrote "第1周", only match Chinese weekday characters.
				if pfx == "周" && r >= '1' && r <= '7' {
					break
				}
				if wd, ok := parseChineseWeekdayRune(r); ok {
					offset := (wd - refWeekday + 7) % 7
					return addDaysYMD(refYMD, offset), periodNone, after + w, true
				}
			}
		}
	}

	// 3. Explicit numeric calendar dates: YYYY-MM-DD, YYYY/MM/DD, YYYY年M月D日/号, M月D日/号
	if allowWord && len(rem) > 0 && rem[0] >= '0' && rem[0] <= '9' {
		if yr, p1, okY := scanSmallDigits(s, pos, 4); okY && p1-pos == 4 && yr >= 1970 && yr <= 2099 {
			if p1 < len(s) && (s[p1] == '-' || s[p1] == '/') {
				sep := s[p1]
				if mo, p2, okM := scanSmallDigits(s, p1+1, 2); okM && mo >= 1 && mo <= 12 && p2 < len(s) && s[p2] == sep {
					if dom, p3, okD := scanSmallDigits(s, p2+1, 2); okD && dom >= 1 && dom <= daysInMonth(yr, mo) {
						if p3 == len(s) || (s[p3] != sep && !isASCIIWordCont(s[p3])) {
							return joinYMD(yr, mo, dom), periodNone, p3, true
						}
					}
				}
			} else if strings.HasPrefix(s[p1:], "年") {
				p2 := p1 + len("年")
				if mo, p3, okM := scanSmallDigits(s, p2, 2); okM && mo >= 1 && mo <= 12 && strings.HasPrefix(s[p3:], "月") {
					p4 := p3 + len("月")
					if dom, p5, okD := scanSmallDigits(s, p4, 2); okD && dom >= 1 && dom <= daysInMonth(yr, mo) && p5 < len(s) {
						r, w := utf8.DecodeRuneInString(s[p5:])
						if r == '日' || r == '号' {
							return joinYMD(yr, mo, dom), periodNone, p5 + w, true
						}
					}
				}
			}
		}
		// M月D日 / M月D号 (auto-roll to refYear + 1 if earlier than refMonth/refDay per D03 §6.1.3)
		if mo, p1, okM := scanSmallDigits(s, pos, 2); okM && mo >= 1 && mo <= 12 && strings.HasPrefix(s[p1:], "月") {
			p2 := p1 + len("月")
			if dom, p3, okD := scanSmallDigits(s, p2, 2); okD && dom >= 1 && dom <= 31 && p3 < len(s) {
				r, w := utf8.DecodeRuneInString(s[p3:])
				if r == '日' || r == '号' {
					targetYr := ry
					if mo < rm || (mo == rm && dom < rd) {
						targetYr = ry + 1
					}
					if dom <= daysInMonth(targetYr, mo) {
						return joinYMD(targetYr, mo, dom), periodNone, p3 + w, true
					}
				}
			}
		}
	}

	// 4. English relative date phrases at ASCII word boundary.
	if allowWord {
		enFixed := []struct {
			upper  string
			offset int
			per    timePeriod
		}{
			{"TOMORROW", 1, periodNone},
			{"TONIGHT", 0, periodNight},
			{"TODAY", 0, periodNone},
			{"TMR", 1, periodNone},
			{"TOM", 1, periodNone},
			{"TOD", 0, periodNone},
		}
		for i := 0; i < len(enFixed); i++ {
			kw := enFixed[i].upper
			if len(rem) >= len(kw) && eqASCIIFold(rem[:len(kw)], kw) {
				end := pos + len(kw)
				if end == len(s) || !isASCIIWordCont(s[end]) {
					return addDaysYMD(refYMD, enFixed[i].offset), enFixed[i].per, end, true
				}
			}
		}
		if len(rem) >= 3 && eqASCIIFold(rem[:3], "EOM") && (len(rem) == 3 || !isASCIIWordCont(rem[3])) {
			return joinYMD(ry, rm, daysInMonth(ry, rm)), periodNone, pos + 3, true
		}
		if len(rem) > 5 && eqASCIIFold(rem[:5], "NEXT ") {
			after := pos + 5
			for after < len(s) && s[after] == ' ' {
				after++
			}
			if wd, consumed, ok := parseEnglishWeekdayPrefix(s[after:]); ok {
				return addDaysYMD(refYMD, (7-refWeekday)+wd), periodNone, after + consumed, true
			}
		}
		if len(rem) > 5 && eqASCIIFold(rem[:5], "THIS ") {
			after := pos + 5
			for after < len(s) && s[after] == ' ' {
				after++
			}
			if wd, consumed, ok := parseEnglishWeekdayPrefix(s[after:]); ok {
				return addDaysYMD(refYMD, wd-refWeekday), periodNone, after + consumed, true
			}
		}
		if len(rem) > 3 && eqASCIIFold(rem[:3], "IN ") {
			after := pos + 3
			for after < len(s) && s[after] == ' ' {
				after++
			}
			if nDays, p1, okN := scanSmallDigits(s, after, 4); okN && nDays >= 1 && nDays <= 3650 && p1 < len(s) && s[p1] == ' ' {
				p2 := p1
				for p2 < len(s) && s[p2] == ' ' {
					p2++
				}
				for _, du := range []string{"DAYS", "DAY"} {
					if len(s)-p2 >= len(du) && eqASCIIFold(s[p2:p2+len(du)], du) {
						end := p2 + len(du)
						if end == len(s) || !isASCIIWordCont(s[end]) {
							return addDaysYMD(refYMD, nDays), periodNone, end, true
						}
					}
				}
			}
		}
		if wd, consumed, ok := parseEnglishWeekdayPrefix(rem); ok {
			// Avoid misparsing common English nouns "sun" / "sat" unless followed by time or full name used.
			isAmbigShort := consumed == 3 && (eqASCIIFold(rem[:3], "SUN") || eqASCIIFold(rem[:3], "SAT"))
			if !isAmbigShort {
				offset := (wd - refWeekday + 7) % 7
				return addDaysYMD(refYMD, offset), periodNone, pos + consumed, true
			}
		}
	}

	return 0, periodNone, pos, false
}

func scanChineseClockNumber(s string, p int) (val int, nextPos int, ok bool) {
	if v, np, okD := scanSmallDigits(s, p, 2); okD {
		return v, np, true
	}
	rem := s[p:]
	cnNums := []struct {
		kw string
		v  int
	}{
		{"二十四", 24}, {"二十三", 23}, {"二十二", 22}, {"二十一", 21}, {"二十", 20},
		{"十九", 19}, {"十八", 18}, {"十七", 17}, {"十六", 16}, {"十五", 15},
		{"十四", 14}, {"十三", 13}, {"十二", 12}, {"十一", 11}, {"十", 10},
		{"九", 9}, {"八", 8}, {"七", 7}, {"六", 6}, {"五", 5},
		{"四", 4}, {"三", 3}, {"两", 2}, {"二", 2}, {"一", 1}, {"零", 0},
	}
	for i := 0; i < len(cnNums); i++ {
		if strings.HasPrefix(rem, cnNums[i].kw) {
			return cnNums[i].v, p + len(cnNums[i].kw), true
		}
	}
	return 0, p, false
}

func startsNonClockDianNoun(rest string) bool {
	for _, noun := range []string{"意见", "建议", "要求", "问题", "原因", "注意", "说明", "看法", "体会", "总结"} {
		if strings.HasPrefix(rest, noun) {
			return true
		}
	}
	return false
}

func scanAMPMSuffix(s string, p int) (per timePeriod, nextPos int, ok bool) {
	cur := p
	if cur < len(s) && s[cur] == ' ' {
		cur++
	}
	rem := s[cur:]
	if len(rem) >= 2 && (eqASCIIFold(rem[:2], "AM") || eqASCIIFold(rem[:2], "PM")) {
		end := cur + 2
		if end == len(s) || !isASCIIWordCont(s[end]) {
			if asciiUpper(rem[0]) == 'A' {
				return periodDawn, end, true
			}
			return periodPM, end, true
		}
	}
	return periodNone, p, false
}

func scanTimePart(s string, pos int, impliedPeriod timePeriod, hasDate bool, allowASCIIStart bool) (hour, minute, second int, tick int16, nextPos int, ok bool) {
	if pos >= len(s) {
		return 0, 0, 0, -1, pos, false
	}

	cur := pos
	per := impliedPeriod
	hasExplicitPeriod := false

	// 1. Optional Chinese period prefix (including '凌' -> "凌晨"!).
	rem := s[cur:]
	cnPeriods := []struct {
		kw  string
		per timePeriod
	}{
		{"凌晨", periodDawn},
		{"早上", periodMorning},
		{"早晨", periodMorning},
		{"上午", periodMorning},
		{"中午", periodNoon},
		{"正午", periodNoon},
		{"下午", periodAfternoon},
		{"傍晚", periodAfternoon},
		{"晚上", periodNight},
		{"夜里", periodNight},
		{"夜间", periodNight},
	}
	for i := 0; i < len(cnPeriods); i++ {
		if strings.HasPrefix(rem, cnPeriods[i].kw) {
			per = cnPeriods[i].per
			cur += len(cnPeriods[i].kw)
			hasExplicitPeriod = true
			break
		}
	}

	// 2. Try HH:MM (with optional :SS and optional am/pm) or <H>am/<H>pm.
	if hasExplicitPeriod || allowASCIIStart {
		if h, p1, okH := scanSmallDigits(s, cur, 2); okH {
			if p1+2 < len(s) && s[p1] == ':' && s[p1+1] >= '0' && s[p1+1] <= '5' && s[p1+2] >= '0' && s[p1+2] <= '9' {
				m := int(s[p1+1]-'0')*10 + int(s[p1+2]-'0')
				endT := p1 + 3
				sec := 0
				if endT+2 < len(s) && s[endT] == ':' && s[endT+1] >= '0' && s[endT+1] <= '5' && s[endT+2] >= '0' && s[endT+2] <= '9' {
					sec = int(s[endT+1]-'0')*10 + int(s[endT+2]-'0')
					endT += 3
				}
				// Ensure not part of a longer number/colon sequence (e.g. MAC address).
				if endT == len(s) || (s[endT] != ':' && !(s[endT] >= '0' && s[endT] <= '9')) {
					effPer := per
					if sufPer, p2, okSuf := scanAMPMSuffix(s, endT); okSuf {
						effPer = sufPer
						endT = p2
					} else if endT < len(s) && isASCIIWordCont(s[endT]) {
						// Reject malformed suffix like "12:30xyz".
						return 0, 0, 0, -1, pos, false
					}
					if nh, nm, ns, tk, valid := resolveClockHMS(h, m, sec, effPer); valid {
						return nh, nm, ns, tk, endT, true
					}
				}
			} else if sufPer, p2, okSuf := scanAMPMSuffix(s, p1); okSuf && h >= 1 && h <= 12 {
				if nh, nm, ns, tk, valid := resolveClockHMS(h, 0, 0, sufPer); valid {
					return nh, nm, ns, tk, p2, true
				}
			}
		}
	}

	// 3. Try Chinese "<H>点..." / "<H>时..."
	if h, p1, okH := scanChineseClockNumber(s, cur); okH && h >= 0 && h <= 24 && p1 < len(s) {
		isDian := strings.HasPrefix(s[p1:], "点")
		isShi := !isDian && (hasDate || hasExplicitPeriod) && strings.HasPrefix(s[p1:], "时")
		if isDian || isShi {
			p2 := p1 + len("点")
			if isShi {
				p2 = p1 + len("时")
			}
			m := 0
			hasMinDetail := false
			tail := s[p2:]
			switch {
			case strings.HasPrefix(tail, "半"):
				m = 30
				p2 += len("半")
				hasMinDetail = true
			case strings.HasPrefix(tail, "一刻"):
				m = 15
				p2 += len("一刻")
				hasMinDetail = true
			case strings.HasPrefix(tail, "三刻"):
				m = 45
				p2 += len("三刻")
				hasMinDetail = true
			case strings.HasPrefix(tail, "整"):
				p2 += len("整")
				hasMinDetail = true
			case strings.HasPrefix(tail, "钟"):
				p2 += len("钟")
				hasMinDetail = true
			default:
				if mv, pm, okM := scanChineseClockNumber(s, p2); okM && mv >= 0 && mv <= 59 {
					if strings.HasPrefix(s[pm:], "分钟") {
						m = mv
						p2 = pm + len("分钟")
						hasMinDetail = true
					} else if strings.HasPrefix(s[pm:], "分") {
						m = mv
						p2 = pm + len("分")
						hasMinDetail = true
					} else if pm-p2 == 2 && s[p2] >= '0' && s[p2] <= '5' {
						// Support colloquial "下午3点30开会"
						m = mv
						p2 = pm
						hasMinDetail = true
					}
				}
			}

			// Protect non-time phrases like "提出3点建议" when no date/period/minute qualifier exists.
			if !hasDate && !hasExplicitPeriod && !hasMinDetail && startsNonClockDianNoun(s[p2:]) {
				return 0, 0, 0, -1, pos, false
			}

			if nh, nm, ns, tk, valid := resolveClockHMS(h, m, 0, per); valid {
				return nh, nm, ns, tk, p2, true
			}
		}
	}

	// 4. Date + standalone Chinese period without explicit hour (e.g. "明天下午开会"),
	// guarding compound nouns like "下午茶".
	if hasDate && hasExplicitPeriod && !strings.HasPrefix(s[cur:], "茶") {
		switch per {
		case periodDawn:
			return 6, 0, 0, 24, cur, true
		case periodMorning:
			return 12, 0, 0, 48, cur, true
		case periodNoon:
			return 13, 0, 0, 52, cur, true
		case periodAfternoon:
			return 18, 0, 0, 72, cur, true
		case periodNight:
			return 23, 59, 59, 96, cur, true
		}
	}

	return 0, 0, 0, -1, pos, false
}

// resolveClockHMS disambiguates 12/24-hour, dawn ("12:30am" / "凌晨12点30分" -> 00:30),
// and midnight ("今晚12点" / "晚上12点" / "24:00" -> 23:59:59, DueTick=96).
func resolveClockHMS(hour, minute, second int, per timePeriod) (nh, nm, ns int, tick int16, ok bool) {
	if minute < 0 || minute > 59 || second < 0 || second > 59 || hour < 0 || hour > 24 {
		return 0, 0, 0, -1, false
	}
	if hour == 24 {
		if minute == 0 && second == 0 {
			return 23, 59, 59, 96, true
		}
		return 0, 0, 0, -1, false
	}
	// D03 §6.1.3: "今晚12点" / "晚上12点" -> end of today 23:59:59 (DueTick = 96).
	if per == periodNight && hour == 12 && minute == 0 && second == 0 {
		return 23, 59, 59, 96, true
	}

	switch per {
	case periodDawn:
		if hour == 12 {
			hour = 0
		} else if hour > 12 {
			return 0, 0, 0, -1, false
		}
	case periodNoon:
		if hour >= 1 && hour <= 3 {
			hour += 12
		}
	case periodAfternoon, periodPM:
		if hour >= 1 && hour <= 11 {
			hour += 12
		}
	case periodNight:
		if hour >= 1 && hour <= 11 {
			hour += 12
		} else if hour == 12 {
			// e.g. "晚上12点半" -> 23:59:59 clamp on same day or 00:30; keep 00:minute if dawn, else 23:59:59
			return 23, 59, 59, 96, true
		}
	}

	if hour < 0 || hour > 23 {
		return 0, 0, 0, -1, false
	}
	totalMin := hour*60 + minute
	tk := int16((totalMin + 14) / 15)
	if tk > TicksPerDay {
		tk = TicksPerDay
	}
	return hour, minute, second, tk, true
}

// buildCleanTitle strips recognized capsule spans in O(N) time.
// When the remaining non-whitespace title forms a single contiguous slice of input
// (the 90%+ common case), it returns a zero-copy substring of input with 0 allocations!
func buildCleanTitle(input string, spans []TokenSpan) string {
	if len(spans) == 0 {
		return strings.TrimSpace(input)
	}

	var nonEmptySegs [17][2]int
	segCnt := 0
	cursor := 0
	for i := 0; i < len(spans); i++ {
		s := int(spans[i].StartByte)
		e := int(spans[i].EndByte)
		if s > cursor {
			ts, te := trimSpaceBounds(input, cursor, s)
			if te > ts {
				nonEmptySegs[segCnt] = [2]int{ts, te}
				segCnt++
			}
		}
		if e > cursor {
			cursor = e
		}
	}
	if cursor < len(input) {
		ts, te := trimSpaceBounds(input, cursor, len(input))
		if te > ts {
			nonEmptySegs[segCnt] = [2]int{ts, te}
			segCnt++
		}
	}

	if segCnt == 0 {
		return ""
	}
	if segCnt == 1 {
		return input[nonEmptySegs[0][0]:nonEmptySegs[0][1]]
	}

	var buf [MaxQuickParseInputBytes]byte
	w := 0
	for i := 0; i < segCnt; i++ {
		if i > 0 && w < len(buf) {
			buf[w] = ' '
			w++
		}
		seg := input[nonEmptySegs[i][0]:nonEmptySegs[i][1]]
		n := copy(buf[w:], seg)
		w += n
	}
	return string(buf[:w])
}

func trimSpaceBounds(s string, lo, hi int) (int, int) {
	for lo < hi {
		r, w := utf8.DecodeRuneInString(s[lo:hi])
		if !unicode.IsSpace(r) {
			break
		}
		lo += w
	}
	for hi > lo {
		r, w := utf8.DecodeLastRuneInString(s[lo:hi])
		if !unicode.IsSpace(r) {
			break
		}
		hi -= w
	}
	return lo, hi
}

// recoverFallbackTitleFromDateSpan handles edge inputs where the entire input was
// only modifier tokens vs a standalone temporal noun: pure modifiers ("!p0 #商务")
// MUST return "" (-> ErrEmptyTitle per D03 §8.1).
func recoverFallbackTitleFromDateSpan(_ string, _ []TokenSpan) string {
	return ""
}
