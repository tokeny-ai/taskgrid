package sched

const (
	cnBaseYear = 2024
	cnMaxYear  = 2049
	cnNumYears = cnMaxYear - cnBaseYear + 1
)

// cnYearBitmap packs 366 days of statutory holiday & weekend makeup flags into
// two [6]uint64 bitsets (96 bytes/year; 26 years < 3 KB static memory).
type cnYearBitmap struct {
	HolidayBits [6]uint64
	MakeupBits  [6]uint64
	Jan1Weekday uint8 // 0=Mon .. 6=Sun
}

var cnStatutoryTable [cnNumYears]cnYearBitmap

// CalendarOverride defines an enterprise-level custom holiday or makeup workday override.
type CalendarOverride struct {
	YMD       int    `json:"ymd"`
	IsWorkday bool   `json:"isWorkday"`
	Label     string `json:"label,omitempty"`
}

// CalendarBitmap evaluates statutory and enterprise workdays in O(1) time.
type CalendarBitmap struct {
	WorkDaysMask    uint8              // bit0=Mon .. bit6=Sun (default 31 = 0b0011111 Mon..Fri)
	UseCNStatutory  bool               // overlay 2024..2049 State Council statutory table
	OverridesSorted []CalendarOverride // sorted ascending by YMD
}

var defaultCNCalendar = CalendarBitmap{
	WorkDaysMask:   31,
	UseCNStatutory: true,
}

// DefaultCNCalendar returns a shared read-only standard China statutory workday calendar
// (Monday–Friday + 2024..2049 State Council statutory holidays and makeup weekends).
func DefaultCNCalendar() *CalendarBitmap {
	cal := defaultCNCalendar
	return &cal
}

func setDOYBit(bits *[6]uint64, year, month, day int) {
	if year < cnBaseYear || year > cnMaxYear {
		return
	}
	md := daysInMonth(year, month)
	if month < 1 || month > 12 || day < 1 || day > md {
		return
	}
	doy := dayOfYear0(year, month, day)
	bits[doy>>6] |= uint64(1) << uint(doy&63)
}

func setYMDRangeBits(bits *[6]uint64, startYMD, endYMD int) {
	for cur := startYMD; cur <= endYMD; cur = addDaysYMD(cur, 1) {
		y, m, d := splitYMD(cur)
		setDOYBit(bits, y, m, d)
	}
}

func init() {
	// 1. Precompute Jan 1 weekday (0=Mon..6=Sun) and baseline solar statutory
	// holidays for all years 2024..2049.
	for y := cnBaseYear; y <= cnMaxYear; y++ {
		idx := y - cnBaseYear
		z := daysFromCivil(y, 1, 1)
		wd := (z + 3) % 7
		if wd < 0 {
			wd += 7
		}
		cnStatutoryTable[idx].Jan1Weekday = uint8(wd)

		if y >= 2027 {
			// Baseline solar statutory holidays for future years (2027..2049):
			// New Year (Jan 1), Qingming (Apr 4..6), Labor Day (May 1..5), National Day (Oct 1..7).
			hb := &cnStatutoryTable[idx].HolidayBits
			mb := &cnStatutoryTable[idx].MakeupBits
			setDOYBit(hb, y, 1, 1)
			setYMDRangeBits(hb, joinYMD(y, 4, 4), joinYMD(y, 4, 6))
			setYMDRangeBits(hb, joinYMD(y, 5, 1), joinYMD(y, 5, 5))
			setYMDRangeBits(hb, joinYMD(y, 10, 1), joinYMD(y, 10, 7))

			// Standard National Day adjacent weekend makeup workday (first Saturday after Oct 7).
			for d := 8; d <= 14; d++ {
				wdOct := (int(cnStatutoryTable[idx].Jan1Weekday) + dayOfYear0(y, 10, d)) % 7
				if wdOct == 5 { // Saturday
					setDOYBit(mb, y, 10, d)
					break
				}
			}
			// Standard Labor Day adjacent weekend makeup workday (Saturday after May 5 if May 1..5 spans >=3 weekdays).
			for d := 6; d <= 11; d++ {
				wdMay := (int(cnStatutoryTable[idx].Jan1Weekday) + dayOfYear0(y, 5, d)) % 7
				if wdMay == 5 { // Saturday
					setDOYBit(mb, y, 5, d)
					break
				}
			}
		}
	}

	// 2. Exact State Council published schedules for 2024, 2025, 2026 + lunar baselines 2027..2030.

	// === 2024 (国办发明电〔2023〕7号) ===
	{
		yb := &cnStatutoryTable[2024-cnBaseYear]
		setDOYBit(&yb.HolidayBits, 2024, 1, 1)
		setYMDRangeBits(&yb.HolidayBits, 20240210, 20240217) // Spring Festival
		setYMDRangeBits(&yb.HolidayBits, 20240404, 20240406) // Qingming
		setYMDRangeBits(&yb.HolidayBits, 20240501, 20240505) // Labor Day
		setYMDRangeBits(&yb.HolidayBits, 20240608, 20240610) // Dragon Boat
		setYMDRangeBits(&yb.HolidayBits, 20240915, 20240917) // Mid-Autumn
		setYMDRangeBits(&yb.HolidayBits, 20241001, 20241007) // National Day

		for _, m := range []int{20240204, 20240218, 20240407, 20240428, 20240511, 20240914, 20240929, 20241012} {
			y, mo, d := splitYMD(m)
			setDOYBit(&yb.MakeupBits, y, mo, d)
		}
	}

	// === 2025 (国办发明电〔2024〕12号, 新修订法定节假日办法) ===
	{
		yb := &cnStatutoryTable[2025-cnBaseYear]
		setDOYBit(&yb.HolidayBits, 2025, 1, 1)
		setYMDRangeBits(&yb.HolidayBits, 20250128, 20250204) // Spring Festival (除夕..初七)
		setYMDRangeBits(&yb.HolidayBits, 20250404, 20250406) // Qingming
		setYMDRangeBits(&yb.HolidayBits, 20250501, 20250505) // Labor Day
		setYMDRangeBits(&yb.HolidayBits, 20250531, 20250602) // Dragon Boat
		setYMDRangeBits(&yb.HolidayBits, 20251001, 20251008) // National Day + Mid-Autumn

		for _, m := range []int{20250126, 20250208, 20250427, 20250928, 20251011} {
			y, mo, d := splitYMD(m)
			setDOYBit(&yb.MakeupBits, y, mo, d)
		}
	}

	// === 2026 (法定节假日与周末调休补班表，含 2026-10-01..07 国庆长假与 2026-10-10 周六补班) ===
	{
		yb := &cnStatutoryTable[2026-cnBaseYear]
		setYMDRangeBits(&yb.HolidayBits, 20260101, 20260103) // New Year
		setYMDRangeBits(&yb.HolidayBits, 20260216, 20260223) // Spring Festival (除夕..初七)
		setYMDRangeBits(&yb.HolidayBits, 20260404, 20260406) // Qingming
		setYMDRangeBits(&yb.HolidayBits, 20260501, 20260505) // Labor Day
		setYMDRangeBits(&yb.HolidayBits, 20260619, 20260621) // Dragon Boat
		setYMDRangeBits(&yb.HolidayBits, 20260925, 20260927) // Mid-Autumn
		setYMDRangeBits(&yb.HolidayBits, 20261001, 20261007) // National Day

		for _, m := range []int{20260104, 20260214, 20260228, 20260509, 20260920, 20261010} {
			y, mo, d := splitYMD(m)
			setDOYBit(&yb.MakeupBits, y, mo, d)
		}
	}

	// === 2027..2030 Lunar Spring Festival overlays ===
	setYMDRangeBits(&cnStatutoryTable[2027-cnBaseYear].HolidayBits, 20270205, 20270212)
	setDOYBit(&cnStatutoryTable[2027-cnBaseYear].MakeupBits, 2027, 1, 31)
	setDOYBit(&cnStatutoryTable[2027-cnBaseYear].MakeupBits, 2027, 2, 13)

	setYMDRangeBits(&cnStatutoryTable[2028-cnBaseYear].HolidayBits, 20280125, 20280201)
	setDOYBit(&cnStatutoryTable[2028-cnBaseYear].MakeupBits, 2028, 1, 22)
	setDOYBit(&cnStatutoryTable[2028-cnBaseYear].MakeupBits, 2028, 2, 5)

	setYMDRangeBits(&cnStatutoryTable[2029-cnBaseYear].HolidayBits, 20290212, 20290219)
	setDOYBit(&cnStatutoryTable[2029-cnBaseYear].MakeupBits, 2029, 2, 10)
	setDOYBit(&cnStatutoryTable[2029-cnBaseYear].MakeupBits, 2029, 2, 24)

	setYMDRangeBits(&cnStatutoryTable[2030-cnBaseYear].HolidayBits, 20300202, 20300209)
	setDOYBit(&cnStatutoryTable[2030-cnBaseYear].MakeupBits, 2030, 2, 10)
}

func (cal *CalendarBitmap) lookupOverride(ymd int) (overridden bool, isWork bool) {
	if cal == nil || len(cal.OverridesSorted) == 0 {
		return false, false
	}
	lo, hi := 0, len(cal.OverridesSorted)-1
	for lo <= hi {
		mid := int(uint(lo+hi) >> 1)
		mv := cal.OverridesSorted[mid].YMD
		if mv == ymd {
			return true, cal.OverridesSorted[mid].IsWorkday
		}
		if mv < ymd {
			lo = mid + 1
		} else {
			hi = mid - 1
		}
	}
	return false, false
}

// IsCNStatutoryHoliday reports whether ymd is a State Council statutory holiday (2024..2049).
func IsCNStatutoryHoliday(ymd int) bool {
	year, month, day := splitYMD(ymd)
	if year < cnBaseYear || year > cnMaxYear || month < 1 || month > 12 || day < 1 || day > daysInMonth(year, month) {
		return false
	}
	doy := dayOfYear0(year, month, day)
	yb := &cnStatutoryTable[year-cnBaseYear]
	return (yb.HolidayBits[doy>>6]>>uint(doy&63))&1 == 1
}

// IsCNStatutoryMakeupWorkday reports whether ymd is a State Council weekend makeup workday (2024..2049).
func IsCNStatutoryMakeupWorkday(ymd int) bool {
	year, month, day := splitYMD(ymd)
	if year < cnBaseYear || year > cnMaxYear || month < 1 || month > 12 || day < 1 || day > daysInMonth(year, month) {
		return false
	}
	doy := dayOfYear0(year, month, day)
	yb := &cnStatutoryTable[year-cnBaseYear]
	return (yb.MakeupBits[doy>>6]>>uint(doy&63))&1 == 1
}

// CNYearCalendar lists all statutory holidays and weekend makeup workdays of a year
// (empty slices outside the supported 2024..2049 range).
func CNYearCalendar(year int) (holidays []int, makeups []int) {
	holidays, makeups = []int{}, []int{}
	if year < cnBaseYear || year > cnMaxYear {
		return
	}
	for m := 1; m <= 12; m++ {
		for d := 1; d <= daysInMonth(year, m); d++ {
			ymd := joinYMD(year, m, d)
			if IsCNStatutoryHoliday(ymd) {
				holidays = append(holidays, ymd)
			} else if IsCNStatutoryMakeupWorkday(ymd) {
				makeups = append(makeups, ymd)
			}
		}
	}
	return
}

// IsWorkday evaluates enterprise overrides, 64-bit State Council holiday/makeup
// bitmaps, and the calendar's weekly workday mask in O(1) time.
func (cal *CalendarBitmap) IsWorkday(ymd int) bool {
	if !validYMD(ymd) {
		return false
	}
	if cal == nil {
		cal = &defaultCNCalendar
	}
	if overridden, isWork := cal.lookupOverride(ymd); overridden {
		return isWork
	}
	year, month, day := splitYMD(ymd)
	if cal.UseCNStatutory && year >= cnBaseYear && year <= cnMaxYear {
		doy := dayOfYear0(year, month, day)
		wordIdx, bitIdx := doy>>6, uint(doy&63)
		yb := &cnStatutoryTable[year-cnBaseYear]
		if (yb.HolidayBits[wordIdx]>>bitIdx)&1 == 1 {
			return false
		}
		if (yb.MakeupBits[wordIdx]>>bitIdx)&1 == 1 {
			return true
		}
	}
	wd := weekdayMon0(year, month, day)
	return (cal.WorkDaysMask>>uint(wd))&1 == 1
}
