package codec

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
	"unicode/utf8"

	"taskgrid/internal/platform/crypto"
)

const (
	// RFC 5545 §3.1 physical line folding limits (octets excluding CRLF).
	MaxICSFirstLineOctets = 75
	MaxICSContLineOctets  = 74 // 75 minus 1 leading folding space

	// Hard safety limits for external .ics import (D04 §6.4.2 & §8.1 TKG_CODEC_ICS_TOO_LARGE).
	MaxICSStreamBytes       = 4 << 20 // 4 MiB unified ceiling
	MaxICSLogicalLineBytes  = 8192
	MaxICSPhysicalLines     = 100_000
	MaxICSVEventCount       = 2000
	MaxICSSingleEventDays   = 14
)

var (
	ErrICSTooLarge      = errors.New("codec: TKG_CODEC_ICS_TOO_LARGE (exceeds 4MiB, 8KiB logical line, 100k lines, or 2000 VEVENTs)")
	ErrICSInvalidFormat = errors.New("codec: TKG_CODEC_ICS_INVALID_FORMAT (malformed RFC 5545 VCALENDAR stream)")
)

// Private mask modes for read-only `.ics` feeds (`tkg_ical_feeds.private_mask_mode`, D04 §4.1 & §5.1.4).
const (
	PrivateMaskBusyPlaceholder = "busy_placeholder" // Default: outputs "个人专注时段（已占用）" + HMAC-anonymized UID
	PrivateMaskExclude         = "exclude"          // Completely omits private blocks
	PrivateMaskFullDetail      = "full_detail"      // Owner explicitly opted into showing private block titles
)

// writeFoldedICSLine writes rawLine folded strictly at <= 75 UTF-8 octets per physical line
// without EVER splitting a multi-byte UTF-8 rune across `\r\n ` boundaries (D04 §6.4.1 & T-06).
func writeFoldedICSLine(w io.Writer, rawLine string) error {
	b := []byte(rawLine)
	limit := MaxICSFirstLineOctets
	for len(b) > limit {
		cut := limit
		// Step backward if cut lands on a UTF-8 continuation byte (10xxxxxx, i.e. b[cut]&0xC0 == 0x80).
		for cut > 0 && (b[cut]&0xC0) == 0x80 {
			cut--
		}
		if cut == 0 {
			return ErrICSInvalidFormat
		}
		if _, err := w.Write(b[:cut]); err != nil {
			return err
		}
		if _, err := w.Write([]byte("\r\n ")); err != nil {
			return err
		}
		b = b[cut:]
		limit = MaxICSContLineOctets
	}
	if _, err := w.Write(b); err != nil {
		return err
	}
	_, err := w.Write([]byte("\r\n"))
	return err
}

// WriteFoldedICSLine exports the UTF-8 rune-boundary safe RFC 5545 75-octet line folder.
func WriteFoldedICSLine(w io.Writer, rawLine string) error {
	return writeFoldedICSLine(w, rawLine)
}

// EscapeICSText escapes `\`, `;`, `,`, and newlines per RFC 5545 §3.3.11.
func EscapeICSText(s string) string {
	var b strings.Builder
	b.Grow(len(s) + 8)
	for _, r := range s {
		switch r {
		case '\\':
			b.WriteString(`\\`)
		case ';':
			b.WriteString(`\;`)
		case ',':
			b.WriteString(`\,`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			// skip bare CR
		default:
			if r >= 0x20 || r == '\t' {
				b.WriteRune(r)
			}
		}
	}
	return b.String()
}

// UnescapeICSText reverses EscapeICSText during `.ics` unfolding/parsing.
func UnescapeICSText(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) {
			i++
			switch s[i] {
			case 'n', 'N':
				b.WriteByte('\n')
			case '\\', ';', ',':
				b.WriteByte(s[i])
			default:
				b.WriteByte(s[i])
			}
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// ICSCalendarMeta configures a read-only `.ics` feed stream (`GET /api/v1/public/ical/{feedToken}.ics`).
type ICSCalendarMeta struct {
	CalendarName    string
	Timezone        string // Default "Asia/Shanghai"
	TokenHash       string // Used to HMAC-anonymize private VEVENT UIDs under busy_placeholder
	PrivateMaskMode string // busy_placeholder | exclude | full_detail
	GeneratedAtUTC  time.Time
}

// ICSTimeblockItem represents a 15-minute timeblock or due-date event to serialize into VCALENDAR.
type ICSTimeblockItem struct {
	ID         string // e.g. tbk_01je9x1100aabbccdde1
	Visibility string // "team" | "private"
	Priority   string // "p0".."p3" or ""
	Title      string
	DayYMD     int // YYYYMMDD in workspace timezone
	StartTick  int // 0..95 (15m ticks)
	EndTick    int // 1..96
	AllDay     bool
	Notes      string
}

// StreamReadOnlyCalendarICS streams a complete RFC 5545 VCALENDAR with default private timeblock masking
// and HMAC-SHA256 UID anonymization (`D04 §5.1.4 & §6.4.1`).
func StreamReadOnlyCalendarICS(w io.Writer, meta ICSCalendarMeta, items []ICSTimeblockItem) error {
	tz := meta.Timezone
	if tz == "" {
		tz = "Asia/Shanghai"
	}
	calName := meta.CalendarName
	if calName == "" {
		calName = "事格 TaskGrid · 我的时间块日程"
	}
	maskMode := meta.PrivateMaskMode
	if maskMode == "" {
		maskMode = PrivateMaskBusyPlaceholder
	}
	dtStamp := meta.GeneratedAtUTC.UTC()
	if meta.GeneratedAtUTC.IsZero() {
		dtStamp = time.Now().UTC()
	}
	dtStampStr := dtStamp.Format("20060102T150405Z")

	headerLines := []string{
		"BEGIN:VCALENDAR",
		"VERSION:2.0",
		"PRODID:-//TaskGrid//ReadOnly Calendar Feed v1.1//CN",
		"CALSCALE:GREGORIAN",
		"METHOD:PUBLISH",
		"X-WR-CALNAME:" + EscapeICSText(calName),
		"X-WR-TIMEZONE:" + tz,
		"REFRESH-INTERVAL;VALUE=DURATION:PT15M",
		"X-PUBLISHED-TTL:PT15M",
		"BEGIN:VTIMEZONE",
		"TZID:Asia/Shanghai",
		"BEGIN:STANDARD",
		"DTSTART:19700101T000000",
		"TZOFFSETFROM:+0800",
		"TZOFFSETTO:+0800",
		"TZNAME:CST",
		"END:STANDARD",
		"END:VTIMEZONE",
	}
	for _, ln := range headerLines {
		if err := writeFoldedICSLine(w, ln); err != nil {
			return err
		}
	}

	hmacKey := []byte(meta.TokenHash)
	if len(hmacKey) == 0 {
		hmacKey = []byte("tkg-default-ics-uid-mask")
	}

	for _, it := range items {
		isPriv := it.Visibility == "private"
		if isPriv && maskMode == PrivateMaskExclude {
			continue
		}

		uid := it.ID + "@taskgrid.local"
		summary := it.Title
		if it.Priority != "" && !isPriv {
			summary = "[" + strings.ToUpper(it.Priority) + "] " + summary
		}
		classVal := "PUBLIC"
		desc := it.Notes

		if isPriv {
			classVal = "PRIVATE"
			if maskMode != PrivateMaskFullDetail {
				// Anonymize UID via HMAC-SHA256(token_hash, tbk.id)[:20] so ULID timestamp order is never leaked (D04 §5.1.4)!
				anonHex := crypto.SignHMACSHA256Hex(hmacKey, []byte(it.ID))
				uid = "priv_" + anonHex[:20] + "@taskgrid.local"
				summary = "个人专注时段（已占用）"
				desc = ""
			}
		}

		dtStartLine, dtEndLine := formatEventTimeLines(tz, it.DayYMD, it.StartTick, it.EndTick, it.AllDay)

		eventLines := []string{
			"BEGIN:VEVENT",
			"UID:" + uid,
			"DTSTAMP:" + dtStampStr,
			dtStartLine,
			dtEndLine,
			"SUMMARY:" + EscapeICSText(summary),
		}
		if desc != "" {
			eventLines = append(eventLines, "DESCRIPTION:"+EscapeICSText(desc))
		}
		eventLines = append(eventLines,
			"CLASS:"+classVal,
			"TRANSP:OPAQUE",
			"STATUS:CONFIRMED",
			"END:VEVENT",
		)
		for _, ln := range eventLines {
			if err := writeFoldedICSLine(w, ln); err != nil {
				return err
			}
		}
	}

	return writeFoldedICSLine(w, "END:VCALENDAR")
}

func formatEventTimeLines(tz string, dayYMD, startTick, endTick int, allDay bool) (string, string) {
	y := dayYMD / 10000
	m := (dayYMD / 100) % 100
	d := dayYMD % 100
	if allDay {
		t0 := time.Date(y, time.Month(m), d, 0, 0, 0, 0, time.UTC)
		t1 := t0.AddDate(0, 0, 1)
		return "DTSTART;VALUE=DATE:" + t0.Format("20060102"), "DTEND;VALUE=DATE:" + t1.Format("20060102")
	}
	if startTick < 0 {
		startTick = 0
	}
	if endTick <= startTick {
		endTick = startTick + 1
	}
	if endTick > 96 {
		endTick = 96
	}
	sh, sm := (startTick*15)/60, (startTick*15)%60
	dtStart := fmt.Sprintf("DTSTART;TZID=%s:%04d%02d%02dT%02d%02d00", tz, y, m, d, sh, sm)

	if endTick == 96 {
		nextDay := time.Date(y, time.Month(m), d, 0, 0, 0, 0, time.UTC).AddDate(0, 0, 1)
		dtEnd := fmt.Sprintf("DTEND;TZID=%s:%sT000000", tz, nextDay.Format("20060102"))
		return dtStart, dtEnd
	}
	eh, em := (endTick*15)/60, (endTick*15)%60
	dtEnd := fmt.Sprintf("DTEND;TZID=%s:%04d%02d%02dT%02d%02d00", tz, y, m, d, eh, em)
	return dtStart, dtEnd
}

// UnfoldICSStream unfolds an RFC 5545 `.ics` stream while enforcing all four D04 §6.4.2 anti-bomb circuit breakers:
// `<= 4 MiB` total size, `<= 8,192 Bytes` per logical unfolded line, `<= 100,000` physical lines, and valid UTF-8.
func UnfoldICSStream(r io.Reader) ([]string, error) {
	limited := &byteLimitReader{r: r, maxBytes: MaxICSStreamBytes}
	scanner := bufio.NewScanner(limited)
	buf := make([]byte, 0, 16*1024)
	scanner.Buffer(buf, MaxICSLogicalLineBytes+4)

	var logicalLines []string
	var curr bytes.Buffer
	hasCurr := false
	physLines := 0
	veventCount := 0

	flushCurr := func() error {
		if !hasCurr {
			return nil
		}
		s := curr.String()
		if !utf8.ValidString(s) {
			return ErrICSInvalidFormat
		}
		if strings.EqualFold(s, "BEGIN:VEVENT") {
			veventCount++
			if veventCount > MaxICSVEventCount {
				return ErrICSTooLarge
			}
		}
		logicalLines = append(logicalLines, s)
		curr.Reset()
		hasCurr = false
		return nil
	}

	for scanner.Scan() {
		physLines++
		if physLines > MaxICSPhysicalLines {
			return nil, ErrICSTooLarge
		}
		line := strings.TrimSuffix(scanner.Text(), "\r")
		if len(line) > 0 && (line[0] == ' ' || line[0] == '\t') {
			if !hasCurr {
				return nil, ErrICSInvalidFormat
			}
			if curr.Len()+len(line)-1 > MaxICSLogicalLineBytes {
				return nil, ErrICSTooLarge
			}
			curr.WriteString(line[1:])
			continue
		}
		if err := flushCurr(); err != nil {
			return nil, err
		}
		if len(line) > MaxICSLogicalLineBytes {
			return nil, ErrICSTooLarge
		}
		curr.WriteString(line)
		hasCurr = true
	}
	if err := scanner.Err(); err != nil {
		if errors.Is(err, ErrICSTooLarge) || errors.Is(err, bufio.ErrTooLong) {
			return nil, ErrICSTooLarge
		}
		return nil, err
	}
	if err := flushCurr(); err != nil {
		return nil, err
	}
	if len(logicalLines) == 0 || !strings.EqualFold(logicalLines[0], "BEGIN:VCALENDAR") {
		return nil, ErrICSInvalidFormat
	}
	return logicalLines, nil
}

// SplitDayTimeblock represents an intra-day `[startTick, endTick)` fixed_event sliced at workspace local midnight `00:00`.
type SplitDayTimeblock struct {
	DayYMD      int
	StartTick   int
	EndTick     int
	ExternalUID string // `uid + "#" + YYYYMMDD` for idempotent re-import (D04 §6.4.2 & T-10)
}

// SplitCrossMidnightVEvent slices a cross-midnight `[startLocal, endLocal)` VEVENT at each day's `00:00`
// into intra-day `fixed_event` timeblocks (clamped at `<= 14` days, D04 §6.4.2 & T-10).
func SplitCrossMidnightVEvent(uid string, startLocal, endLocal time.Time) ([]SplitDayTimeblock, error) {
	if !endLocal.After(startLocal) {
		return nil, ErrICSInvalidFormat
	}
	maxEnd := startLocal.AddDate(0, 0, MaxICSSingleEventDays)
	if endLocal.After(maxEnd) {
		endLocal = maxEnd
	}

	loc := startLocal.Location()
	var out []SplitDayTimeblock
	cursor := startLocal
	for cursor.Before(endLocal) {
		y, m, d := cursor.Date()
		nextMidnight := time.Date(y, m, d, 0, 0, 0, 0, loc).AddDate(0, 0, 1)
		segEnd := endLocal
		if segEnd.After(nextMidnight) {
			segEnd = nextMidnight
		}

		startMin := cursor.Hour()*60 + cursor.Minute()
		startTick := startMin / 15
		var endTick int
		if segEnd.Equal(nextMidnight) {
			endTick = 96
		} else {
			endMin := segEnd.Hour()*60 + segEnd.Minute()
			endTick = (endMin + 14) / 15
		}
		if endTick > startTick {
			ymd := y*10000 + int(m)*100 + d
			out = append(out, SplitDayTimeblock{
				DayYMD:      ymd,
				StartTick:   startTick,
				EndTick:     endTick,
				ExternalUID: fmt.Sprintf("%s#%08d", uid, ymd),
			})
		}
		cursor = nextMidnight
	}
	return out, nil
}

type byteLimitReader struct {
	r        io.Reader
	read     int64
	maxBytes int64
}

func (b *byteLimitReader) Read(p []byte) (int, error) {
	n, err := b.r.Read(p)
	b.read += int64(n)
	if b.read > b.maxBytes {
		return n, ErrICSTooLarge
	}
	return n, err
}
