package sched

// Pure-integer Gregorian calendar arithmetic (Howard Hinnant civil algorithms).
// Completely eliminates time.Date / time.AddDate drift and zero-allocates on stack.

var (
	stdMonthDays = [13]int{0, 31, 28, 31, 30, 31, 30, 31, 31, 30, 31, 30, 31}
	cumMonthDays = [2][13]int{
		{0, 0, 31, 59, 90, 120, 151, 181, 212, 243, 273, 304, 334},
		{0, 0, 31, 60, 91, 121, 152, 182, 213, 244, 274, 305, 335},
	}
)

func isLeapYear(year int) bool {
	return (year%4 == 0 && year%100 != 0) || (year%400 == 0)
}

func daysInMonth(year, month int) int {
	if month < 1 || month > 12 {
		return 0
	}
	if month == 2 && isLeapYear(year) {
		return 29
	}
	return stdMonthDays[month]
}

func splitYMD(ymd int) (year, month, day int) {
	year = ymd / 10000
	rem := ymd % 10000
	month = rem / 100
	day = rem % 100
	return year, month, day
}

func joinYMD(year, month, day int) int {
	return year*10000 + month*100 + day
}

func validYMD(ymd int) bool {
	if ymd < 19700101 || ymd > 99991231 {
		return false
	}
	y, m, d := splitYMD(ymd)
	if m < 1 || m > 12 {
		return false
	}
	md := daysInMonth(y, m)
	return d >= 1 && d <= md
}

// dayOfYear0 returns the 0-based day index within year (0..365).
func dayOfYear0(year, month, day int) int {
	leap := 0
	if isLeapYear(year) {
		leap = 1
	}
	return cumMonthDays[leap][month] + day - 1
}

// daysFromCivil returns the number of days since 1970-01-01 (can be negative).
func daysFromCivil(y, m, d int) int {
	if m <= 2 {
		y--
	}
	era := y / 400
	if y < 0 && y%400 != 0 {
		era--
	}
	yoe := y - era*400
	mp := m - 3
	if m <= 2 {
		mp = m + 9
	}
	doy := (153*mp+2)/5 + d - 1
	doe := yoe*365 + yoe/4 - yoe/100 + doy
	return era*146097 + doe - 719468
}

// civilFromDays converts days since 1970-01-01 to Gregorian (year, month, day).
func civilFromDays(z int) (y, m, d int) {
	z += 719468
	era := z / 146097
	if z < 0 && z%146097 != 0 {
		era--
	}
	doe := z - era*146097
	yoe := (doe - doe/1460 + doe/36524 - doe/146096) / 365
	y = yoe + era*400
	doy := doe - (365*yoe + yoe/4 - yoe/100)
	mp := (5*doy + 2) / 153
	d = doy - (153*mp+2)/5 + 1
	if mp < 10 {
		m = mp + 3
	} else {
		m = mp - 9
	}
	if m <= 2 {
		y++
	}
	return y, m, d
}

// weekdayMon0 returns 0=Monday .. 6=Sunday.
func weekdayMon0(year, month, day int) int {
	if year >= cnBaseYear && year <= cnMaxYear {
		doy := dayOfYear0(year, month, day)
		return (int(cnStatutoryTable[year-cnBaseYear].Jan1Weekday) + doy) % 7
	}
	z := daysFromCivil(year, month, day)
	wd := (z + 3) % 7
	if wd < 0 {
		wd += 7
	}
	return wd
}

// weekdayMon1YMD returns 1=Monday .. 7=Sunday for a YYYYMMDD date.
func weekdayMon1YMD(ymd int) int {
	y, m, d := splitYMD(ymd)
	return weekdayMon0(y, m, d) + 1
}

func addDaysYMD(ymd int, deltaDays int) int {
	if deltaDays == 0 {
		return ymd
	}
	y, m, d := splitYMD(ymd)
	// Fast in-month path avoids full epoch conversion for small steps.
	nd := d + deltaDays
	if nd >= 1 {
		md := daysInMonth(y, m)
		if nd <= md {
			return joinYMD(y, m, nd)
		}
	}
	ny, nm, nd2 := civilFromDays(daysFromCivil(y, m, d) + deltaDays)
	return joinYMD(ny, nm, nd2)
}

func daysBetweenYMD(fromYMD, toYMD int) int {
	fy, fm, fd := splitYMD(fromYMD)
	ty, tm, td := splitYMD(toYMD)
	return daysFromCivil(ty, tm, td) - daysFromCivil(fy, fm, fd)
}

// unixSecToYMDAndWeekday converts a local Unix timestamp (seconds) into
// YYYYMMDD and 1-based weekday (1=Monday .. 7=Sunday).
func unixSecToYMDAndWeekday(localSec int64) (ymd int, weekdayMon1 int) {
	days := localSec / 86400
	if localSec < 0 && localSec%86400 != 0 {
		days--
	}
	y, m, d := civilFromDays(int(days))
	wd0 := int((days + 3) % 7)
	if wd0 < 0 {
		wd0 += 7
	}
	return joinYMD(y, m, d), wd0 + 1
}

// ymdHMSToUTCMs converts a local date + exact (hour, minute, second) and
// timezone offset (minutes relative to UTC, e.g. +480 for Asia/Shanghai)
// into an exact UTC millisecond timestamp without 15m tick quantization loss.
func ymdHMSToUTCMs(ymd, hour, minute, second, tzOffsetMin int) int64 {
	y, m, d := splitYMD(ymd)
	days := int64(daysFromCivil(y, m, d))
	localSec := days*86400 + int64(hour)*3600 + int64(minute)*60 + int64(second)
	utcSec := localSec - int64(tzOffsetMin)*60
	return utcSec * 1000
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func clampInt16(v, lo, hi int16) int16 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func minInt16(a, b int16) int16 {
	if a < b {
		return a
	}
	return b
}

func maxInt16(a, b int16) int16 {
	if a > b {
		return a
	}
	return b
}
