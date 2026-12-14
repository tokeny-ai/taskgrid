// Chinese calendar helpers: lunar date (农历), 干支/生肖, 24 solar terms (节气), festivals.
// Lunar data table covers 1900..2049 (sufficient for the 2024..2049 statutory holiday range).

const LUNAR_INFO = [
  0x04bd8, 0x04ae0, 0x0a570, 0x054d5, 0x0d260, 0x0d950, 0x16554, 0x056a0, 0x09ad0, 0x055d2, // 1900-1909
  0x04ae0, 0x0a5b6, 0x0a4d0, 0x0d250, 0x1d255, 0x0b540, 0x0d6a0, 0x0ada2, 0x095b0, 0x14977, // 1910-1919
  0x04970, 0x0a4b0, 0x0b4b5, 0x06a50, 0x06d40, 0x1ab54, 0x02b60, 0x09570, 0x052f2, 0x04970, // 1920-1929
  0x06566, 0x0d4a0, 0x0ea50, 0x16a95, 0x05ad0, 0x02b60, 0x186e3, 0x092e0, 0x1c8d7, 0x0c950, // 1930-1939
  0x0d4a0, 0x1d8a6, 0x0b550, 0x056a0, 0x1a5b4, 0x025d0, 0x092d0, 0x0d2b2, 0x0a950, 0x0b557, // 1940-1949
  0x06ca0, 0x0b550, 0x15355, 0x04da0, 0x0a5b0, 0x14573, 0x052b0, 0x0a9a8, 0x0e950, 0x06aa0, // 1950-1959
  0x0aea6, 0x0ab50, 0x04b60, 0x0aae4, 0x0a570, 0x05260, 0x0f263, 0x0d950, 0x05b57, 0x056a0, // 1960-1969
  0x096d0, 0x04dd5, 0x04ad0, 0x0a4d0, 0x0d4d4, 0x0d250, 0x0d558, 0x0b540, 0x0b6a0, 0x195a6, // 1970-1979
  0x095b0, 0x049b0, 0x0a974, 0x0a4b0, 0x0b27a, 0x06a50, 0x06d40, 0x0af46, 0x0ab60, 0x09570, // 1980-1989
  0x04af5, 0x04970, 0x064b0, 0x074a3, 0x0ea50, 0x06b58, 0x05ac0, 0x0ab60, 0x096d5, 0x092e0, // 1990-1999
  0x0c960, 0x0d954, 0x0d4a0, 0x0da50, 0x07552, 0x056a0, 0x0abb7, 0x025d0, 0x092d0, 0x0cab5, // 2000-2009
  0x0a950, 0x0b4a0, 0x0baa4, 0x0ad50, 0x055d9, 0x04ba0, 0x0a5b0, 0x15176, 0x052b0, 0x0a930, // 2010-2019
  0x07954, 0x06aa0, 0x0ad50, 0x05b52, 0x04b60, 0x0a6e6, 0x0a4e0, 0x0d260, 0x0ea65, 0x0d530, // 2020-2029
  0x05aa0, 0x076a3, 0x096d0, 0x04afb, 0x04ad0, 0x0a4d0, 0x1d0b6, 0x0d250, 0x0d520, 0x0dd45, // 2030-2039
  0x0b5a0, 0x056d0, 0x055b2, 0x049b0, 0x0a577, 0x0a4b0, 0x0aa50, 0x1b255, 0x06d20, 0x0ada0, // 2040-2049
];
const MIN_YEAR = 1900;
const MAX_YEAR = MIN_YEAR + LUNAR_INFO.length - 1;

const leapMonthOf = (y: number) => LUNAR_INFO[y - MIN_YEAR] & 0xf;
const leapDaysOf = (y: number) => (leapMonthOf(y) ? (LUNAR_INFO[y - MIN_YEAR] & 0x10000 ? 30 : 29) : 0);
const monthDaysOf = (y: number, m: number) => (LUNAR_INFO[y - MIN_YEAR] & (0x10000 >> m) ? 30 : 29);
function yearDaysOf(y: number): number {
  let sum = 348;
  for (let i = 0x8000; i > 0x8; i >>= 1) sum += LUNAR_INFO[y - MIN_YEAR] & i ? 1 : 0;
  return sum + leapDaysOf(y);
}

const GAN = '甲乙丙丁戊己庚辛壬癸';
const ZHI = '子丑寅卯辰巳午未申酉戌亥';
const ANIMALS = '鼠牛虎兔龙蛇马羊猴鸡狗猪';
const MONTH_NAMES = ['正月', '二月', '三月', '四月', '五月', '六月', '七月', '八月', '九月', '十月', '冬月', '腊月'];
const DAY_PREFIX = ['初', '十', '廿', '三'];
const NUM = ['一', '二', '三', '四', '五', '六', '七', '八', '九', '十'];

export function lunarDayName(d: number): string {
  if (d === 10) return '初十';
  if (d === 20) return '二十';
  if (d === 30) return '三十';
  return DAY_PREFIX[Math.floor(d / 10)] + NUM[(d - 1) % 10];
}

export interface LunarDate {
  year: number;
  month: number; // 1..12
  day: number; // 1..30
  isLeap: boolean;
  monthDays: number; // days in this lunar month
  monthName: string; // e.g. 冬月 / 闰四月
  dayName: string; // e.g. 初一
  ganZhiYear: string; // e.g. 丙午
  animal: string; // e.g. 马
}

const cache = new Map<number, LunarDate | null>();

export function solarToLunar(y: number, m: number, d: number): LunarDate | null {
  const key = y * 10000 + m * 100 + d;
  if (cache.has(key)) return cache.get(key)!;
  if (y < MIN_YEAR || y > MAX_YEAR) {
    cache.set(key, null);
    return null;
  }
  let offset = Math.round((Date.UTC(y, m - 1, d) - Date.UTC(1900, 0, 31)) / 86400000);
  if (offset < 0) {
    cache.set(key, null);
    return null;
  }
  let ly = MIN_YEAR;
  let temp = 0;
  for (; ly <= MAX_YEAR && offset > 0; ly++) {
    temp = yearDaysOf(ly);
    offset -= temp;
  }
  if (offset < 0) {
    offset += temp;
    ly--;
  }
  if (ly > MAX_YEAR) {
    cache.set(key, null);
    return null;
  }
  const leap = leapMonthOf(ly);
  let isLeap = false;
  let lm = 1;
  for (; lm < 13 && offset > 0; lm++) {
    if (leap > 0 && lm === leap + 1 && !isLeap) {
      --lm;
      isLeap = true;
      temp = leapDaysOf(ly);
    } else {
      temp = monthDaysOf(ly, lm);
    }
    if (isLeap && lm === leap + 1) isLeap = false;
    offset -= temp;
  }
  if (offset === 0 && leap > 0 && lm === leap + 1) {
    if (isLeap) {
      isLeap = false;
    } else {
      isLeap = true;
      --lm;
    }
  }
  if (offset < 0) {
    offset += temp;
    --lm;
  }
  const lday = offset + 1;
  const monthDays = isLeap ? leapDaysOf(ly) : monthDaysOf(ly, lm);
  const gzIdx = (((ly - 4) % 60) + 60) % 60;
  const res: LunarDate = {
    year: ly,
    month: lm,
    day: lday,
    isLeap,
    monthDays,
    monthName: (isLeap ? '闰' : '') + MONTH_NAMES[lm - 1],
    dayName: lunarDayName(lday),
    ganZhiYear: GAN[gzIdx % 10] + ZHI[gzIdx % 12],
    animal: ANIMALS[gzIdx % 12],
  };
  cache.set(key, res);
  return res;
}

/* ---------------- 24 solar terms (寿星通用公式, 21st century) ---------------- */

const TERM_NAMES = [
  '小寒', '大寒', '立春', '雨水', '惊蛰', '春分', '清明', '谷雨', '立夏', '小满', '芒种', '夏至',
  '小暑', '大暑', '立秋', '处暑', '白露', '秋分', '寒露', '霜降', '立冬', '小雪', '大雪', '冬至',
];
const TERM_C = [
  5.4055, 20.12, 3.87, 18.73, 5.63, 20.646, 4.81, 20.1, 5.52, 21.04, 5.678, 21.37,
  7.108, 22.83, 7.5, 23.13, 7.646, 23.042, 8.318, 23.438, 7.438, 22.36, 7.18, 21.94,
];
const TERM_FIX: Record<string, number> = {
  '2019-0': -1,
  '2026-3': -1,
  '2008-9': 1,
  '2016-12': 1,
  '2002-14': 1,
  '2082-1': 1,
  '2084-5': 1,
  '2089-19': 1,
  '2089-20': 1,
};

/** Returns the solar term name on this Gregorian date, or ''. */
export function solarTermOf(y: number, m: number, d: number): string {
  if (y < 2000 || y > 2099) return '';
  const Y = y % 100;
  for (const k of [0, 1]) {
    const idx = (m - 1) * 2 + k;
    const L = idx < 4 ? Math.floor((Y - 1) / 4) : Math.floor(Y / 4);
    const day = Math.floor(Y * 0.2422 + TERM_C[idx]) - L + (TERM_FIX[`${y}-${idx}`] || 0);
    if (day === d) return TERM_NAMES[idx];
  }
  return '';
}

/* ---------------- festivals ---------------- */

const SOLAR_FESTIVALS: Record<string, string> = {
  '1-1': '元旦',
  '2-14': '情人节',
  '3-8': '妇女节',
  '3-12': '植树节',
  '5-1': '劳动节',
  '5-4': '青年节',
  '6-1': '儿童节',
  '7-1': '建党节',
  '8-1': '建军节',
  '9-10': '教师节',
  '10-1': '国庆节',
  '12-24': '平安夜',
  '12-25': '圣诞节',
};
const LUNAR_FESTIVALS: Record<string, string> = {
  '1-1': '春节',
  '1-15': '元宵节',
  '2-2': '龙抬头',
  '5-5': '端午节',
  '7-7': '七夕',
  '7-15': '中元节',
  '8-15': '中秋节',
  '9-9': '重阳节',
  '12-8': '腊八节',
  '12-23': '小年',
};

/** Major festivals are rendered in red, minor ones in accent color. */
const MAJOR = new Set(['元旦', '春节', '元宵节', '清明', '劳动节', '端午节', '中秋节', '国庆节', '除夕', '七夕']);

export interface DayInfo {
  lunar: LunarDate | null;
  festival: string; // highest-priority festival name
  term: string; // solar term
  label: string; // short text to show under the day number
  labelKind: 'festival' | 'term' | 'month' | 'day';
  isMajor: boolean;
}

export function dayInfo(y: number, m: number, d: number): DayInfo {
  const lunar = solarToLunar(y, m, d);
  const term = solarTermOf(y, m, d);
  let festival = '';
  if (lunar && !lunar.isLeap) {
    if (lunar.month === 12 && lunar.day === lunar.monthDays) festival = '除夕';
    else festival = LUNAR_FESTIVALS[`${lunar.month}-${lunar.day}`] || '';
  }
  if (!festival) festival = SOLAR_FESTIVALS[`${m}-${d}`] || '';
  if (!festival) {
    const dow = new Date(y, m - 1, d).getDay();
    if (m === 5 && dow === 0 && d >= 8 && d <= 14) festival = '母亲节';
    if (m === 6 && dow === 0 && d >= 15 && d <= 21) festival = '父亲节';
  }
  if (festival) return { lunar, festival, term, label: festival, labelKind: 'festival', isMajor: MAJOR.has(festival) };
  if (term) return { lunar, festival, term, label: term, labelKind: 'term', isMajor: term === '清明' };
  if (lunar && lunar.day === 1) return { lunar, festival, term, label: lunar.monthName, labelKind: 'month', isMajor: false };
  return { lunar, festival, term, label: lunar?.dayName || '', labelKind: 'day', isMajor: false };
}

export function lunarFullText(l: LunarDate | null): string {
  if (!l) return '';
  return `${l.ganZhiYear}${l.animal}年 ${l.monthName}${l.dayName}`;
}
