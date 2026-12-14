// TaskGrid App domain helpers: Dida365 (滴答清单) smart views, modules, tags, Eisenhower matrix, and date helpers
import type { ListItem, TaskItem, TaskPriority, TaskStatus, WorkspaceMember } from '../types';

export type AppModule = 'tasks' | 'calendar' | 'matrix' | 'focus' | 'habits' | 'notes' | 'summary';
export type SpaceKind = 'personal' | 'team';

export type SmartViewKey =
  | 'today'
  | 'next7'
  | 'inbox'
  | 'all'
  | 'assigned'
  | 'teamall'
  | 'completed'
  | 'abandoned';

export type ViewKey = SmartViewKey | `list:${string}` | `tag:${string}`;
export type ViewMode = 'list' | 'board';
export type ListDensity = 'classic' | 'compact';
export type CalendarSubMode = 'month' | 'week' | 'day';
export type BoardGroupBy = 'status' | 'priority' | 'assignee' | 'list';

export const APP_MODULES: {
  key: AppModule;
  label: string;
  shortLabel: string;
  color: string;
  personalOnly?: boolean;
}[] = [
  { key: 'tasks', label: '任务', shortLabel: '任务', color: '#4f46e5' },
  { key: 'calendar', label: '日历', shortLabel: '日历', color: '#7c3aed' },
  { key: 'matrix', label: '四象限', shortLabel: '四象限', color: '#e11d48' },
  { key: 'focus', label: '番茄专注', shortLabel: '专注', color: '#0891b2' },
  { key: 'habits', label: '习惯打卡', shortLabel: '习惯', color: '#16a34a', personalOnly: true },
  { key: 'notes', label: '随手贴', shortLabel: '便签', color: '#f59e0b' },
  { key: 'summary', label: '任务摘要', shortLabel: '摘要', color: '#d97706' },
];

export const spaceModules = (k: SpaceKind) => APP_MODULES.filter((m) => k === 'personal' || !m.personalOnly);
export const toolModules = (k: SpaceKind) => spaceModules(k).filter((m) => m.key !== 'tasks');

export const SMART_VIEWS: { key: SmartViewKey; label: string; color: string }[] = [
  { key: 'today', label: '今天', color: '#d97706' },
  { key: 'next7', label: '最近 7 天', color: '#0d9488' },
  { key: 'inbox', label: '收集箱', color: '#4f46e5' },
  { key: 'all', label: '所有', color: '#64748b' },
  { key: 'assigned', label: '分配给我', color: '#16a34a' },
  { key: 'teamall', label: '全部任务', color: '#4f46e5' },
  { key: 'completed', label: '已完成', color: '#16a34a' },
  { key: 'abandoned', label: '已放弃', color: '#94a3b8' },
];

export const PERSONAL_VIEWS: SmartViewKey[] = ['today', 'next7', 'inbox', 'all'];
export const TEAM_VIEWS: SmartViewKey[] = ['assigned', 'teamall'];
export const ARCHIVE_VIEWS: SmartViewKey[] = ['completed', 'abandoned'];

export const spaceViews = (k: SpaceKind) => (k === 'team' ? TEAM_VIEWS : PERSONAL_VIEWS);
export const defaultViewOf = (k: SpaceKind): SmartViewKey => (k === 'team' ? 'assigned' : 'today');

export const PRIORITY_META: Record<TaskPriority, { label: string; quadrant: string; sub: string; color: string; bg: string }> = {
  p0: { label: '高优先级', quadrant: 'I · 重要且紧急', sub: '立刻去做', color: '#c42b1c', bg: '#fde7e9' },
  p1: { label: '中优先级', quadrant: 'II · 重要不紧急', sub: '制定计划去做', color: '#d97706', bg: '#fef3c7' },
  p2: { label: '低优先级', quadrant: 'III · 紧急不重要', sub: '快速处理或委派', color: '#2563eb', bg: '#dbeafe' },
  p3: { label: '无优先级', quadrant: 'IV · 不重要不紧急', sub: '有空再做或精简', color: '#64748b', bg: '#f1f5f9' },
};

export const STATUS_META: Record<TaskStatus, { label: string; color: string }> = {
  triage: { label: '待认领', color: '#a16207' },
  todo: { label: '待办', color: '#64748b' },
  doing: { label: '进行中', color: '#2563eb' },
  blocked: { label: '已阻塞', color: '#dc2626' },
  done: { label: '已完成', color: '#16a34a' },
  cancelled: { label: '已放弃', color: '#94a3b8' },
};

export const BOARD_STATUS_COLUMNS: { key: string; label: string; statuses: TaskStatus[]; dropStatus: TaskStatus }[] = [
  { key: 'todo', label: '未开始', statuses: ['triage', 'todo'], dropStatus: 'todo' },
  { key: 'doing', label: '进行中', statuses: ['doing'], dropStatus: 'doing' },
  { key: 'blocked', label: '已阻塞', statuses: ['blocked'], dropStatus: 'blocked' },
  { key: 'done', label: '已完成', statuses: ['done'], dropStatus: 'done' },
];

export const isDone = (t: TaskItem) => t.status === 'done' || t.status === 'cancelled';
export const isAbandoned = (t: TaskItem) => t.status === 'cancelled';
export const isImportant = (t: TaskItem) => t.priority === 'p0' || t.priority === 'p1';

export function ymdOf(d: Date): number {
  return d.getFullYear() * 10000 + (d.getMonth() + 1) * 100 + d.getDate();
}

export function dateFromYmd(ymd: number): Date {
  return new Date(Math.floor(ymd / 10000), Math.floor((ymd % 10000) / 100) - 1, ymd % 100);
}

export function addDaysYmd(ymd: number, days: number): number {
  const d = dateFromYmd(ymd);
  d.setDate(d.getDate() + days);
  return ymdOf(d);
}

export function endOfDayMs(d: Date): number {
  return new Date(d.getFullYear(), d.getMonth(), d.getDate(), 23, 59, 0, 0).getTime();
}

export const WEEKDAYS = ['周日', '周一', '周二', '周三', '周四', '周五', '周六'];

export function formatLongDate(d: Date): string {
  return `${d.getMonth() + 1}月${d.getDate()}日 ${WEEKDAYS[d.getDay()].replace('周', '星期')}`;
}

export function dayDiff(ms: number, now = new Date()): number {
  const a = new Date(ms);
  const da = new Date(a.getFullYear(), a.getMonth(), a.getDate()).getTime();
  const db = new Date(now.getFullYear(), now.getMonth(), now.getDate()).getTime();
  return Math.round((da - db) / 86400000);
}

/** Effective day YMD of a task (due date takes precedence, else planDayYmd). */
export function effectiveTaskYmd(t: TaskItem): number {
  if (t.dueAtMs) return ymdOf(new Date(t.dueAtMs));
  return t.planDayYmd > 0 ? t.planDayYmd : 0;
}

export function formatDue(t: TaskItem, todayYmd?: number): { text: string; overdue: boolean; today: boolean } | null {
  if (!t.dueAtMs && (!t.planDayYmd || t.planDayYmd <= 0)) return null;
  const nowRef = todayYmd ? dateFromYmd(todayYmd) : new Date();
  if (t.dueAtMs) {
    const diff = dayDiff(t.dueAtMs, nowRef);
    const d = new Date(t.dueAtMs);
    const hasTime = t.dueTick >= 0;
    const time = hasTime ? ` ${String(d.getHours()).padStart(2, '0')}:${String(d.getMinutes()).padStart(2, '0')}` : '';
    let text: string;
    if (diff === 0) text = `今天${time}`;
    else if (diff === 1) text = `明天${time}`;
    else if (diff === -1) text = `昨天${time}`;
    else if (diff > 1 && diff < 7) text = `${WEEKDAYS[d.getDay()]}${time}`;
    else text = `${d.getMonth() + 1}月${d.getDate()}日${time}`;
    const overdue = !isDone(t) && (hasTime ? t.dueAtMs < Date.now() : diff < 0);
    return { text, overdue, today: diff === 0 };
  }
  const d = dateFromYmd(t.planDayYmd);
  const diff = dayDiff(d.getTime(), nowRef);
  let text: string;
  if (diff === 0) text = '今天';
  else if (diff === 1) text = '明天';
  else if (diff === -1) text = '昨天';
  else text = `${d.getMonth() + 1}月${d.getDate()}日`;
  return { text, overdue: !isDone(t) && diff < 0, today: diff === 0 };
}

export function inputDateValue(ms: number | null, fallbackYmd = 0): string {
  if (!ms && fallbackYmd > 0) {
    const d = dateFromYmd(fallbackYmd);
    return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`;
  }
  if (!ms) return '';
  const d = new Date(ms);
  return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`;
}

export function parseInputDate(v: string): number | null {
  if (!v) return null;
  const [y, m, d] = v.split('-').map(Number);
  if (!y || !m || !d) return null;
  return new Date(y, m - 1, d, 23, 59, 0, 0).getTime();
}

export function tickToTime(tick: number): string {
  const h = Math.floor(tick / 4);
  const m = (tick % 4) * 15;
  return `${String(h).padStart(2, '0')}:${String(m).padStart(2, '0')}`;
}

export function memberName(members: WorkspaceMember[], userId: string | null | undefined): string {
  if (!userId) return '';
  return members.find((m) => m.userId === userId)?.displayName || '成员';
}

export function initialOf(name: string): string {
  return (name.trim()[0] || '?').toUpperCase();
}

const AVATAR_COLORS = ['#4f46e5', '#0891b2', '#16a34a', '#d97706', '#db2777', '#7c3aed', '#0d9488'];
export function avatarColor(seed: string): string {
  let h = 0;
  for (let i = 0; i < seed.length; i++) h = (h * 31 + seed.charCodeAt(i)) >>> 0;
  return AVATAR_COLORS[h % AVATAR_COLORS.length];
}

export interface ViewContext {
  key: ViewKey;
  title: string;
  list: ListItem | null;
  tag: string | null;
  isTeam: boolean;
  isArchive: boolean;
}

export function resolveView(key: ViewKey, lists: ListItem[]): ViewContext {
  if (key.startsWith('list:')) {
    const id = key.slice(5);
    const list = lists.find((l) => l.id === id) || null;
    return { key, title: list?.name || '清单', list, tag: null, isTeam: list?.visibility === 'team', isArchive: false };
  }
  if (key.startsWith('tag:')) {
    const tag = key.slice(4);
    return { key, title: `#${tag}`, list: null, tag, isTeam: false, isArchive: false };
  }
  const sv = SMART_VIEWS.find((s) => s.key === key);
  return {
    key,
    title: sv?.label || '任务',
    list: null,
    tag: null,
    isTeam: key === 'assigned' || key === 'teamall',
    isArchive: key === 'completed' || key === 'abandoned',
  };
}

/** Collects all distinct #tags with incomplete task counts for the current space. */
export function collectSpaceTags(tasks: TaskItem[], lists: ListItem[], space: SpaceKind): { tag: string; count: number }[] {
  const wantVis = space === 'team' ? 'team' : 'private';
  const liveIds = new Set(lists.filter((l) => l.visibility === wantVis).map((l) => l.id));
  const map = new Map<string, number>();
  for (const t of tasks) {
    if (t.visibility !== wantVis || !liveIds.has(t.listId) || t.status === 'cancelled') continue;
    for (const raw of t.tags || []) {
      const tg = raw.trim();
      if (!tg) continue;
      if (!map.has(tg)) map.set(tg, 0);
      if (t.status !== 'done') map.set(tg, (map.get(tg) || 0) + 1);
    }
  }
  return Array.from(map.entries())
    .map(([tag, count]) => ({ tag, count }))
    .sort((a, b) => b.count - a.count || a.tag.localeCompare(b.tag, 'zh-CN'));
}

export function filterTasksForView(
  key: ViewKey,
  tasks: TaskItem[],
  lists: ListItem[],
  meId: string,
  todayYmd: number,
  space: SpaceKind = 'personal',
): TaskItem[] {
  const wantVis = space === 'team' ? 'team' : 'private';
  const liveListIds = new Set(lists.filter((l) => l.visibility === wantVis).map((l) => l.id));
  const inbox = lists.find((l) => l.kind === 'inbox');
  const allInSpace = tasks.filter((t) => t.visibility === wantVis && liveListIds.has(t.listId));

  if (key === 'completed') {
    return allInSpace.filter((t) => t.status === 'done');
  }
  if (key === 'abandoned') {
    return allInSpace.filter((t) => t.status === 'cancelled');
  }

  const base = allInSpace.filter((t) => t.status !== 'cancelled');
  const max7Ymd = addDaysYmd(todayYmd, 6);

  switch (key) {
    case 'today':
      // Dida365 今天: automatically aggregates overdue unfinished + due today + planned for today!
      return base.filter((t) => {
        const ymd = effectiveTaskYmd(t);
        if (!ymd) return false;
        if (ymd === todayYmd) return true;
        return ymd < todayYmd && !isDone(t);
      });
    case 'next7':
      // Dida365 最近 7 天: overdue unfinished + today through today+6
      return base.filter((t) => {
        const ymd = effectiveTaskYmd(t);
        if (!ymd) return false;
        if (ymd >= todayYmd && ymd <= max7Ymd) return true;
        return ymd < todayYmd && !isDone(t);
      });
    case 'inbox':
      return base.filter((t) => t.listId === inbox?.id);
    case 'all':
      return base;
    case 'assigned':
      return base.filter((t) => t.assigneeUserId === meId);
    case 'teamall':
      return base;
    default: {
      if (key.startsWith('tag:')) {
        const tag = key.slice(4);
        return base.filter((t) => (t.tags || []).includes(tag));
      }
      const id = key.slice(5);
      return base.filter((t) => t.listId === id);
    }
  }
}

export type SortKey = 'default' | 'due' | 'priority' | 'created' | 'alpha';

export function sortTasks(tasks: TaskItem[], sort: SortKey): TaskItem[] {
  const arr = [...tasks];
  const prioRank: Record<string, number> = { p0: 0, p1: 1, p2: 2, p3: 3 };
  switch (sort) {
    case 'due':
      return arr.sort((a, b) => (a.dueAtMs || Infinity) - (b.dueAtMs || Infinity));
    case 'priority':
      return arr.sort((a, b) => prioRank[a.priority] - prioRank[b.priority]);
    case 'alpha':
      return arr.sort((a, b) => a.title.localeCompare(b.title, 'zh-CN'));
    case 'created':
      return arr.sort((a, b) => (b.id > a.id ? 1 : -1));
    default:
      return arr.sort((a, b) => (a.sortKey < b.sortKey ? 1 : a.sortKey > b.sortKey ? -1 : 0));
  }
}

/** Dida365 day-section bucket for 今天 / 最近 7 天 views. */
export function didaDayBucket(t: TaskItem, todayYmd: number): { key: string; label: string; danger?: boolean; order: number } {
  const ymd = effectiveTaskYmd(t);
  if (!ymd) return { key: 'nodate', label: '无日期', order: 99 };
  const d = dateFromYmd(ymd);
  const ref = dateFromYmd(todayYmd);
  const diff = dayDiff(d.getTime(), ref);
  if (diff < 0) return { key: 'overdue', label: '已过期', danger: true, order: -1 };
  if (diff === 0) return { key: 'today', label: '今天', order: 0 };
  if (diff === 1) return { key: 'tomorrow', label: `明天 · ${d.getMonth() + 1}月${d.getDate()}日 ${WEEKDAYS[d.getDay()]}`, order: 1 };
  if (diff < 7)
    return {
      key: `d${ymd}`,
      label: `${WEEKDAYS[d.getDay()]} · ${d.getMonth() + 1}月${d.getDate()}日`,
      order: diff,
    };
  return { key: 'later', label: '更远日期', order: 50 };
}
