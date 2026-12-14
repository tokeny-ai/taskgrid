import type {
  AgentChatRequest,
  AIProposal,
  AIQuotaSnapshot,
  AIWorkflowKind,
  APIKeyItem,
  AuditLogEntry,
  BootstrapResponse,
  ChecklistItem,
  ColumnarSnapshot,
  FocusOverview,
  HabitItem,
  ICalFeed,
  InviteLinkItem,
  InviteLinkPreview,
  JoinInviteLinkResult,
  ListItem,
  PhaseGridBadge,
  PhaseGridConnection,
  PhaseGridDiscoveredTask,
  SOPTemplate,
  StickyNoteFont,
  StickyNoteItem,
  StickyNoteShape,
  StickyNoteStyle,
  TaskItem,
  TaskPriority,
  TaskStatus,
  TimeblockItem,
  UserSearchItem,
  Visibility,
  WorkspaceMember,
  WorkspaceRole,
  WorkspaceSummary,
} from './types';

export class ApiError extends Error {
  status: number;
  code: string;
  details: Record<string, any>;

  constructor(status: number, code: string, message: string, details: Record<string, any> = {}) {
    super(message);
    this.status = status;
    this.code = code;
    this.details = details;
  }
}

let inMemoryCsrfToken = '';

export function setCsrfToken(token: string) {
  inMemoryCsrfToken = token || '';
}

export function getCsrfToken(): string {
  return inMemoryCsrfToken;
}

export function formatDisplayEmail(email?: string | null): string {
  const e = (email || '').trim();
  if (!e || e === 'Tokeny 统一账号' || /@sso\.tokeny\.local$/i.test(e)) {
    return 'Tokeny 统一账号';
  }
  return e;
}

export function scopedStorageKey(base: string, userId?: string | null): string {
  return `tkg:u:${userId || 'guest'}:${base}`;
}

export function formatTokenyCredits(quota?: AIQuotaSnapshot | null): string {
  if (!quota || quota.availablePoints === null || quota.availablePoints === undefined) {
    return '--';
  }
  const pts = quota.availablePoints;
  const rate = quota.pointsPerCredit && quota.pointsPerCredit > 0 ? quota.pointsPerCredit : 100;
  const credits = pts / rate;
  if (credits <= 0) return '0';
  if (credits < 0.01) return '<0.01';
  if (credits < 100) return Number(credits.toFixed(2)).toString();
  return Math.floor(credits).toLocaleString();
}

export function isTokenyQuotaExhausted(quota?: AIQuotaSnapshot | null): boolean {
  if (!quota || quota.engineMode !== 'managed' || !quota.authenticated) return false;
  return typeof quota.availablePoints === 'number' && quota.availablePoints <= 0;
}

export function sanitizeNextPath(rawNext?: string | null): string {
  const s = (rawNext || '').trim();
  if (!s || !s.startsWith('/') || s.startsWith('//') || s.startsWith('/\\') || /[\r\n\0]/.test(s)) {
    return '/app';
  }
  try {
    const u = new URL(s, window.location.origin);
    if (u.origin !== window.location.origin) return '/app';
    const cleanParams = new URLSearchParams();
    for (const key of ['tpl', 'workspaceId', 'ws', 'proposalId', 'view', 'task', 'mod']) {
      const val = u.searchParams.get(key);
      if (val && /^[\u4e00-\u9fa5A-Za-z0-9_:-]{1,64}$/.test(val)) {
        cleanParams.set(key, val);
      }
    }
    const qs = cleanParams.toString();
    return qs ? `${u.pathname}?${qs}` : u.pathname;
  } catch {
    return '/app';
  }
}

let unauthorizedHandler: (() => void) | null = null;
let lastUnauthorizedAt = 0;

export function setUnauthorizedHandler(fn: (() => void) | null): void {
  unauthorizedHandler = fn;
}

export function triggerUnauthorizedHandler(): void {
  const now = Date.now();
  if (unauthorizedHandler && now - lastUnauthorizedAt > 1500) {
    lastUnauthorizedAt = now;
    unauthorizedHandler();
  }
}

async function request<T>(path: string, init: RequestInit = {}): Promise<T> {
  const method = (init.method || 'GET').toUpperCase();
  const headers = new Headers(init.headers || {});
  if (!(init.body instanceof FormData) && !headers.has('Content-Type') && method !== 'GET' && method !== 'HEAD') {
    headers.set('Content-Type', 'application/json');
  }
  if (method !== 'GET' && method !== 'HEAD' && method !== 'OPTIONS' && inMemoryCsrfToken) {
    headers.set('X-CSRF-Token', inMemoryCsrfToken);
  }

  const res = await fetch(path, {
    ...init,
    method,
    headers,
    credentials: 'same-origin',
  });

  const text = await res.text();
  let json: any = null;
  try {
    json = text ? JSON.parse(text) : null;
  } catch {
    throw new ApiError(res.status, 'TKG_HTTP_PARSE_ERROR', `请求返回异常状态 (${res.status})`);
  }

  if (!res.ok || !json?.ok) {
    if (res.status === 401 && !path.startsWith('/api/v1/auth/')) {
      triggerUnauthorizedHandler();
    }
    const errObj = json?.error || {};
    throw new ApiError(
      res.status,
      errObj.code || 'TKG_UNKNOWN_ERROR',
      errObj.message || `请求失败 (${res.status})`,
      errObj.details || {},
    );
  }
  return json.data as T;
}

const STATUS_ENUM: TaskStatus[] = ['triage', 'todo', 'doing', 'blocked', 'done', 'cancelled'];
const PRIO_ENUM: TaskPriority[] = ['p0', 'p1', 'p2', 'p3'];
const VIS_ENUM: Visibility[] = ['private', 'team'];
const BLOCK_ENUM: ('task_exec' | 'fixed_event' | 'focus_buffer')[] = ['task_exec', 'fixed_event', 'focus_buffer'];

// Unpacks D04 v1.1.0 string-interned columnar snapshot into normalized TaskItem[] & TimeblockItem[]
export function unpackColumnarSnapshot(snap: ColumnarSnapshot): {
  lists: ListItem[];
  members: WorkspaceMember[];
  tasks: TaskItem[];
  timeblocks: TimeblockItem[];
} {
  const str = (idx: number): string => (idx >= 0 && idx < snap.strings.length ? snap.strings[idx] : '');
  const pgBadges = snap.pgBadges || [];

  const tCols = snap.tasks?.columns || [];
  const tColIdx: Record<string, number> = {};
  tCols.forEach((c, i) => {
    tColIdx[c] = i;
  });

  const tasks: TaskItem[] = (snap.tasks?.rows || []).map((row) => {
    const get = (name: string) => row[tColIdx[name]];
    const idRaw = String(get('idSuffix') ?? '');
    const id = idRaw.startsWith('tki_') ? idRaw : `tki_${idRaw}`;
    const dueSecOff = get('dueSecOff');
    const dueAtMs = typeof dueSecOff === 'number' && dueSecOff !== 0 ? (snap.baseEpochSec + dueSecOff) * 1000 : null;
    const compSecOff = get('compSecOff');
    const completedAtMs = typeof compSecOff === 'number' && compSecOff !== 0 ? (snap.baseEpochSec + compSecOff) * 1000 : null;
    const tagIdxs: number[] = Array.isArray(get('tagIdxs')) ? get('tagIdxs') : [];
    const pgIdx = typeof get('pgBadgeIdx') === 'number' ? get('pgBadgeIdx') : -1;
    const assigneeIdx = typeof get('assigneeIdx') === 'number' ? get('assigneeIdx') : -1;

    return {
      id,
      workspaceId: snap.workspaceId,
      listId: str(get('listIdx') ?? -1),
      ownerUserId: str(get('ownerIdx') ?? -1),
      assigneeUserId: assigneeIdx >= 0 ? str(assigneeIdx) : null,
      visibility: VIS_ENUM[get('visCode') ?? 0] || 'private',
      title: String(get('title') ?? ''),
      notesMd: String(get('notesMd') ?? ''),
      status: STATUS_ENUM[get('statusCode') ?? 1] || 'todo',
      priority: PRIO_ENUM[get('prioCode') ?? 2] || 'p2',
      progressPct: Number(get('pct') ?? 0),
      driveProgressByChecklist: Boolean(get('drivePct') ?? true),
      estimateMin: Number(get('estMin') ?? 30),
      minChunkMin: Number(get('minChunk') ?? 30),
      actualFocusMin: Number(get('focusMin') ?? 0),
      planDayYmd: Number(get('planDayYmd') ?? 0),
      dueAtMs,
      dueTick: Number(get('dueTick') ?? -1),
      completedAtMs,
      blockedReason: String(get('blockedReason') ?? ''),
      tags: tagIdxs.map((ti) => str(ti)).filter(Boolean),
      sortKey: String(get('sortKey') ?? 'V'),
      hlcStr: String(get('hlcStr') ?? '0'),
      remoteReadonlyState: String(get('readonlyState') ?? 'none'),
      checklists: Array.isArray(get('checklists')) ? get('checklists') : [],
      recurrenceExpr: get('recExpr') ? String(get('recExpr')) : undefined,
      workdayPolicy: get('workdayPolicy') ? String(get('workdayPolicy')) : undefined,
      phasegridBadge: pgIdx >= 0 && pgIdx < pgBadges.length ? pgBadges[pgIdx] : null,
    };
  });

  const bCols = snap.timeblocks?.columns || [];
  const bColIdx: Record<string, number> = {};
  bCols.forEach((c, i) => {
    bColIdx[c] = i;
  });

  const timeblocks: TimeblockItem[] = (snap.timeblocks?.rows || []).map((row) => {
    const get = (name: string) => row[bColIdx[name]];
    const idRaw = String(get('idSuffix') ?? '');
    const id = idRaw.startsWith('tbk_') ? idRaw : `tbk_${idRaw}`;
    const taskStrIdx = typeof get('taskIdx') === 'number' ? get('taskIdx') : -1;
    return {
      id,
      workspaceId: snap.workspaceId,
      ownerUserId: str(get('ownerIdx') ?? -1),
      taskId: taskStrIdx >= 0 ? str(taskStrIdx) : null,
      blockKind: BLOCK_ENUM[get('kindCode') ?? 0] || 'task_exec',
      visibility: VIS_ENUM[get('visCode') ?? 0] || 'private',
      title: String(get('title') ?? ''),
      dayYmd: Number(get('dayYmd') ?? snap.todayYmd),
      startTick: Number(get('startTick') ?? 36),
      endTick: Number(get('endTick') ?? 40),
      colorHex: String(get('colorHex') ?? '#4f46e5'),
      isLocked: Boolean(get('locked') ?? false),
      hlcStr: String(get('hlcStr') ?? '0'),
    };
  });

  return {
    lists: snap.lists || [],
    members: snap.members || [],
    tasks,
    timeblocks,
  };
}

// 96-bit daily bitmap encoded as 3 x Uint32 (zero JS 53-bit float loss!)
export type DayBitmap96 = readonly [number, number, number];

export function buildDayBitmap96(blocks: TimeblockItem[], dayYmd: number): DayBitmap96 {
  let w0 = 0;
  let w1 = 0;
  let w2 = 0;
  for (const b of blocks) {
    if (b.dayYmd !== dayYmd) continue;
    const st = Math.max(0, Math.min(96, b.startTick));
    const et = Math.max(st, Math.min(96, b.endTick));
    for (let t = st; t < et; t++) {
      if (t < 32) w0 = (w0 | (1 << t)) >>> 0;
      else if (t < 64) w1 = (w1 | (1 << (t - 32))) >>> 0;
      else w2 = (w2 | (1 << (t - 64))) >>> 0;
    }
  }
  return [w0, w1, w2] as const;
}

export const api = {
  async bootstrap(): Promise<BootstrapResponse> {
    const data = await request<BootstrapResponse>('/api/v1/auth/bootstrap');
    if (data.csrfToken) {
      setCsrfToken(data.csrfToken);
    }
    return data;
  },

  loginLocal(email: string, password: string) {
    return request<{ user: any }>('/api/v1/auth/login', {
      method: 'POST',
      body: JSON.stringify({ email, password }),
    });
  },

  registerLocal(email: string, password: string, displayName: string) {
    return request<{ user: any }>('/api/v1/auth/register', {
      method: 'POST',
      body: JSON.stringify({ email, password, displayName }),
    });
  },

  logout() {
    return request<{ loggedOut: boolean }>('/api/v1/auth/logout', { method: 'POST' });
  },

  mintConfirmToken(action: string, workspaceId: string, targetId: string, params: Record<string, string>) {
    return request<{ confirmToken: string; expiresAtMs: number }>('/api/v1/auth/confirm-tokens', {
      method: 'POST',
      body: JSON.stringify({ action, workspaceId, targetId, params }),
    });
  },

  createWorkspace(name: string, kind: 'personal' | 'team') {
    return request<{ workspace: WorkspaceSummary }>('/api/v1/workspaces', {
      method: 'POST',
      body: JSON.stringify({ name, kind }),
    });
  },

  updateWorkspace(workspaceId: string, patch: Partial<{ name: string; dailyCapacityMin: number }>) {
    return request<{ workspace: WorkspaceSummary }>(`/api/v1/workspaces/${workspaceId}`, {
      method: 'PATCH',
      body: JSON.stringify(patch),
    });
  },

  searchUsers(q: string, opts?: { workspaceId?: string; limit?: number; signal?: AbortSignal }) {
    const qs = new URLSearchParams({ q });
    if (opts?.workspaceId) qs.set('workspaceId', opts.workspaceId);
    if (opts?.limit) qs.set('limit', String(opts.limit));
    return request<{ users: UserSearchItem[] }>(`/api/v1/users/search?${qs.toString()}`, {
      signal: opts?.signal,
    }).then((r) => r.users || []);
  },

  listWorkspaceMembers(workspaceId: string) {
    return request<{ members: WorkspaceMember[] }>(`/api/v1/workspaces/${workspaceId}/members`).then(
      (r) => r.members || [],
    );
  },

  addWorkspaceMember(workspaceId: string, email: string, role: WorkspaceRole = 'member') {
    return request<{ member: WorkspaceMember }>(`/api/v1/workspaces/${workspaceId}/members`, {
      method: 'POST',
      body: JSON.stringify({ email, role }),
    });
  },

  addWorkspaceMemberByUserId(workspaceId: string, userId: string, role: WorkspaceRole = 'member') {
    return request<{ member: WorkspaceMember }>(`/api/v1/workspaces/${workspaceId}/members`, {
      method: 'POST',
      body: JSON.stringify({ userId, role }),
    });
  },

  updateWorkspaceMemberRole(workspaceId: string, userId: string, role: WorkspaceRole) {
    return request<{ member: WorkspaceMember }>(`/api/v1/workspaces/${workspaceId}/members/${userId}`, {
      method: 'PATCH',
      body: JSON.stringify({ role }),
    });
  },

  removeWorkspaceMember(workspaceId: string, userId: string) {
    return request<{ removed: boolean }>(`/api/v1/workspaces/${workspaceId}/members/${userId}`, {
      method: 'DELETE',
    });
  },

  leaveWorkspace(workspaceId: string) {
    return request<{ left: boolean }>(`/api/v1/workspaces/${workspaceId}/leave`, {
      method: 'POST',
      body: JSON.stringify({}),
    });
  },

  listInviteLinks(workspaceId: string) {
    return request<{ links: InviteLinkItem[] }>(`/api/v1/workspaces/${workspaceId}/invite-links`).then(
      (r) => r.links || [],
    );
  },

  createInviteLink(workspaceId: string, opts: { role: 'member' | 'viewer'; expiresInHours: number; maxUses: number }) {
    return request<{ link: InviteLinkItem }>(`/api/v1/workspaces/${workspaceId}/invite-links`, {
      method: 'POST',
      body: JSON.stringify(opts),
    }).then((r) => r.link);
  },

  revokeInviteLink(workspaceId: string, linkId: string) {
    return request<{ revoked: boolean }>(`/api/v1/workspaces/${workspaceId}/invite-links/${linkId}`, {
      method: 'DELETE',
    });
  },

  getInviteLinkPreview(token: string) {
    return request<InviteLinkPreview>(`/api/v1/invite-links/${encodeURIComponent(token)}`);
  },

  joinInviteLink(token: string) {
    return request<JoinInviteLinkResult>(`/api/v1/invite-links/${encodeURIComponent(token)}/join`, {
      method: 'POST',
      body: JSON.stringify({}),
    });
  },

  getCNCalendar(year: number) {
    return request<{ year: number; holidays: number[]; makeups: number[] }>(`/api/v1/calendar/cn?year=${year}`);
  },

  getSnapshot(workspaceId: string) {
    return request<ColumnarSnapshot>(`/api/v1/workspaces/${workspaceId}/snapshot`);
  },

  createList(workspaceId: string, body: { name: string; kind: 'personal' | 'team'; colorHex?: string }) {
    return request<{ list: ListItem }>(`/api/v1/workspaces/${workspaceId}/lists`, {
      method: 'POST',
      body: JSON.stringify(body),
    });
  },

  updateList(workspaceId: string, listId: string, patch: { name?: string; colorHex?: string; isArchived?: boolean }) {
    return request<{ list: ListItem }>(`/api/v1/workspaces/${workspaceId}/lists/${listId}`, {
      method: 'PATCH',
      body: JSON.stringify(patch),
    });
  },

  createTask(
    workspaceId: string,
    body: {
      listId?: string;
      quickInput?: string;
      title?: string;
      visibility?: Visibility;
      priority?: TaskPriority;
      estimateMin?: number;
      planDayYmd?: number;
      dueAtMs?: number | null;
      assigneeUserId?: string | null;
    },
  ) {
    return request<{ task: TaskItem; undoOpId?: string }>(`/api/v1/workspaces/${workspaceId}/tasks`, {
      method: 'POST',
      body: JSON.stringify(body),
    });
  },

  updateTask(workspaceId: string, taskId: string, patch: Record<string, any>) {
    return request<{ task: TaskItem; forwardHlcStr: string }>(`/api/v1/workspaces/${workspaceId}/tasks/${taskId}`, {
      method: 'PATCH',
      body: JSON.stringify(patch),
    });
  },

  deleteTask(workspaceId: string, taskId: string) {
    return request<{ deleted: boolean }>(`/api/v1/workspaces/${workspaceId}/tasks/${taskId}`, {
      method: 'DELETE',
    });
  },

  triageTask(
    workspaceId: string,
    taskId: string,
    body: { action: 'claim' | 'assign' | 'reject'; assigneeUserId?: string; targetListId?: string; priority?: TaskPriority },
  ) {
    return request<{ task: TaskItem }>(`/api/v1/workspaces/${workspaceId}/tasks/${taskId}/triage`, {
      method: 'POST',
      body: JSON.stringify(body),
    });
  },

  publishTaskToTeam(workspaceId: string, taskId: string, targetTeamListId: string) {
    return request<{ task: TaskItem }>(`/api/v1/workspaces/${workspaceId}/tasks/${taskId}/publish-to-team`, {
      method: 'POST',
      body: JSON.stringify({ targetTeamListId }),
    });
  },

  moveTask(workspaceId: string, taskId: string, body: { targetListId: string; prevTaskId?: string | null; nextTaskId?: string | null }) {
    return request<{ task: TaskItem }>(`/api/v1/workspaces/${workspaceId}/tasks/${taskId}/move`, {
      method: 'POST',
      body: JSON.stringify(body),
    });
  },

  addChecklist(workspaceId: string, taskId: string, title: string, estimateMin = 15) {
    return request<{ item: ChecklistItem; taskProgressPct: number }>(
      `/api/v1/workspaces/${workspaceId}/tasks/${taskId}/checklists`,
      {
        method: 'POST',
        body: JSON.stringify({ title, estimateMin }),
      },
    );
  },

  toggleChecklist(workspaceId: string, taskId: string, itemId: string, isChecked: boolean) {
    return request<{ item: ChecklistItem; taskProgressPct: number; forwardHlcStr: string }>(
      `/api/v1/workspaces/${workspaceId}/tasks/${taskId}/checklists/${itemId}`,
      {
        method: 'PATCH',
        body: JSON.stringify({ isChecked }),
      },
    );
  },

  deleteChecklist(workspaceId: string, taskId: string, itemId: string) {
    return request<{ deleted: boolean; taskProgressPct: number }>(
      `/api/v1/workspaces/${workspaceId}/tasks/${taskId}/checklists/${itemId}`,
      { method: 'DELETE' },
    );
  },

  createTimeblock(
    workspaceId: string,
    body: {
      taskId?: string | null;
      blockKind: 'task_exec' | 'fixed_event' | 'focus_buffer';
      visibility: Visibility;
      title: string;
      dayYmd: number;
      startTick: number;
      endTick: number;
      colorHex?: string;
    },
  ) {
    return request<{ timeblock: TimeblockItem }>(`/api/v1/workspaces/${workspaceId}/timeblocks`, {
      method: 'POST',
      body: JSON.stringify(body),
    });
  },

  patchTimeblock(
    workspaceId: string,
    blockId: string,
    patch: Partial<{ dayYmd: number; startTick: number; endTick: number; isLocked: boolean; title: string; clientHlc: string }>,
  ) {
    return request<{ timeblock: TimeblockItem; forwardHlcStr: string }>(
      `/api/v1/workspaces/${workspaceId}/timeblocks/${blockId}`,
      {
        method: 'PATCH',
        body: JSON.stringify(patch),
      },
    );
  },

  deleteTimeblock(workspaceId: string, blockId: string) {
    return request<{ deleted: boolean }>(`/api/v1/workspaces/${workspaceId}/timeblocks/${blockId}`, {
      method: 'DELETE',
    });
  },

  autoSolveTimeboxes(workspaceId: string, body: { dayYmd: number; horizonDays: number; includePrivate: boolean; apply: boolean }) {
    return request<{
      placedBlocks: TimeblockItem[];
      spillover: { taskId: string; title: string; unscheduledMin: number; reason: string }[];
    }>(`/api/v1/workspaces/${workspaceId}/timeblocks/auto-solve`, {
      method: 'POST',
      body: JSON.stringify(body),
    });
  },

  logFocusSession(workspaceId: string, body: { taskId?: string | null; actualMin: number; mode: 'pomodoro' | 'stopwatch'; noteText?: string }) {
    return request<{ logged: boolean; taskActualFocusMin: number }>(`/api/v1/workspaces/${workspaceId}/focus/complete`, {
      method: 'POST',
      body: JSON.stringify(body),
    });
  },

  getFocusLogs(workspaceId: string) {
    return request<FocusOverview>(`/api/v1/workspaces/${workspaceId}/focus/logs`);
  },

  listHabits(workspaceId: string) {
    return request<{ habits: HabitItem[]; todayYmd: number }>(`/api/v1/workspaces/${workspaceId}/habits`);
  },

  createHabit(
    workspaceId: string,
    body: { title: string; icon?: string; colorHex?: string; freqMask?: number; goalPerDay?: number; unitLabel?: string },
  ) {
    return request<{ habit: HabitItem }>(`/api/v1/workspaces/${workspaceId}/habits`, {
      method: 'POST',
      body: JSON.stringify(body),
    });
  },

  checkinHabit(workspaceId: string, habitId: string, body: { dayYmd?: number; count?: number } = {}) {
    return request<{ doneCount: number }>(`/api/v1/workspaces/${workspaceId}/habits/${habitId}/checkin`, {
      method: 'POST',
      body: JSON.stringify(body),
    });
  },

  deleteHabit(workspaceId: string, habitId: string) {
    return request<{ deleted: boolean }>(`/api/v1/workspaces/${workspaceId}/habits/${habitId}`, {
      method: 'DELETE',
    });
  },

  listStickyNotes(workspaceId: string) {
    return request<{ notes: StickyNoteItem[]; tornNotes: StickyNoteItem[] }>(
      `/api/v1/workspaces/${workspaceId}/notes`,
    );
  },

  createStickyNote(
    workspaceId: string,
    body: {
      title?: string;
      content?: string;
      styleKind?: StickyNoteStyle;
      shapeKind?: StickyNoteShape;
      colorKey?: string;
      bgImageUrl?: string;
      fontStyle?: StickyNoteFont;
      posX?: number;
      posY?: number;
      width?: number;
      height?: number;
      rotation?: number;
    },
  ) {
    return request<{ note: StickyNoteItem }>(`/api/v1/workspaces/${workspaceId}/notes`, {
      method: 'POST',
      body: JSON.stringify(body),
    });
  },

  patchStickyNote(
    workspaceId: string,
    noteId: string,
    patch: Partial<{
      title: string;
      content: string;
      styleKind: StickyNoteStyle;
      shapeKind: StickyNoteShape;
      colorKey: string;
      bgImageUrl: string;
      fontStyle: StickyNoteFont;
      posX: number;
      posY: number;
      width: number;
      height: number;
      rotation: number;
      zIndex: number;
      pinned: boolean;
    }>,
  ) {
    return request<{ note: StickyNoteItem }>(`/api/v1/workspaces/${workspaceId}/notes/${noteId}`, {
      method: 'PATCH',
      body: JSON.stringify(patch),
    });
  },

  tearStickyNote(workspaceId: string, noteId: string) {
    return request<{ torn: boolean }>(`/api/v1/workspaces/${workspaceId}/notes/${noteId}/tear`, {
      method: 'POST',
      body: JSON.stringify({}),
    });
  },

  restoreStickyNote(workspaceId: string, noteId: string) {
    return request<{ note: StickyNoteItem }>(`/api/v1/workspaces/${workspaceId}/notes/${noteId}/restore`, {
      method: 'POST',
      body: JSON.stringify({}),
    });
  },

  deleteStickyNotePermanent(workspaceId: string, noteId: string) {
    return request<{ deleted: boolean }>(`/api/v1/workspaces/${workspaceId}/notes/${noteId}`, {
      method: 'DELETE',
    });
  },

  undo(workspaceId: string) {
    return request<{ undone: boolean; message: string }>(`/api/v1/workspaces/${workspaceId}/history/undo`, {
      method: 'POST',
    });
  },

  redo(workspaceId: string) {
    return request<{ redone: boolean; message: string }>(`/api/v1/workspaces/${workspaceId}/history/redo`, {
      method: 'POST',
    });
  },

  listTemplates(workspaceId: string) {
    return request<{ templates: SOPTemplate[] }>(`/api/v1/workspaces/${workspaceId}/templates`);
  },

  instantiateTemplate(workspaceId: string, templateId: string, body: { visibility: Visibility; listName?: string; planDayYmd?: number }) {
    return request<{ list: ListItem; createdCount: number }>(
      `/api/v1/workspaces/${workspaceId}/templates/${templateId}/instantiate`,
      {
        method: 'POST',
        body: JSON.stringify(body),
      },
    );
  },

  // AI Quota & 4 Typed Workflows (D06 & D07 v1.1.0)
  getAIQuota(workspaceId?: string) {
    const qs = workspaceId ? `?workspaceId=${encodeURIComponent(workspaceId)}` : '';
    return request<AIQuotaSnapshot>(`/api/v1/ai/quota${qs}`);
  },

  listAIProposals(workspaceId: string) {
    return request<{ proposals: AIProposal[] }>(`/api/v1/workspaces/${workspaceId}/ai/proposals?status=pending`);
  },

  async streamAgent(workspaceId: string, body: AgentChatRequest, signal?: AbortSignal): Promise<Response> {
    const headers: Record<string, string> = {
      'Content-Type': 'application/json',
      Accept: 'text/event-stream',
    };
    if (inMemoryCsrfToken) {
      headers['X-CSRF-Token'] = inMemoryCsrfToken;
    }
    const resp = await fetch(`/api/v1/workspaces/${workspaceId}/ai/agent`, {
      method: 'POST',
      credentials: 'include',
      headers,
      body: JSON.stringify(body),
      signal,
    });
    if (!resp.ok) {
      const txt = await resp.text().catch(() => '');
      let parsed: any = null;
      try {
        parsed = txt ? JSON.parse(txt) : null;
      } catch {
        // plain error text
      }
      const errObj = parsed?.error || {};
      if (resp.status === 401) {
        triggerUnauthorizedHandler();
      }
      throw new ApiError(
        resp.status,
        errObj.code || (resp.status === 402 ? 'INSUFFICIENT_CREDITS' : 'TKG_AI_STREAM_ERROR'),
        errObj.message || `AI 请求失败 (HTTP ${resp.status})`,
        errObj.details || {},
      );
    }
    return resp;
  },

  async runAIWorkflow(
    workspaceId: string,
    workflow: AIWorkflowKind,
    payload: Record<string, any>,
    files: File[] = [],
  ): Promise<{ proposal: AIProposal; replyMarkdown: string }> {
    const endpointMap: Record<AIWorkflowKind, string> = {
      chaos_extract: 'chaos-extract',
      auto_timebox: 'auto-timebox',
      micro_breakdown: 'micro-breakdown',
      eod_reconcile: 'eod-reconcile',
    };
    const url = `/api/v1/workspaces/${workspaceId}/ai/${endpointMap[workflow]}`;
    if (files.length > 0) {
      const fd = new FormData();
      fd.append('payload', JSON.stringify(payload));
      for (const f of files) {
        fd.append('screenshots', f);
      }
      return request<{ proposal: AIProposal; replyMarkdown: string }>(url, {
        method: 'POST',
        body: fd,
      });
    }
    return request<{ proposal: AIProposal; replyMarkdown: string }>(url, {
      method: 'POST',
      body: JSON.stringify(payload),
    });
  },

  applyAIProposal(workspaceId: string, proposalId: string, selectedIndices?: number[]) {
    return request<{ applied: boolean; summary: string }>(
      `/api/v1/workspaces/${workspaceId}/ai/proposals/${proposalId}/apply`,
      {
        method: 'POST',
        body: JSON.stringify({ selectedIndices }),
      },
    );
  },

  rejectAIProposal(workspaceId: string, proposalId: string) {
    return request<{ rejected: boolean }>(
      `/api/v1/workspaces/${workspaceId}/ai/proposals/${proposalId}/reject`,
      { method: 'POST' },
    );
  },

  getAISettings(workspaceId: string) {
    return request<{ providerName: string; baseUrl: string; modelName: string; keyLast4: string; isEnabled: boolean }>(
      `/api/v1/workspaces/${workspaceId}/ai/settings`,
    );
  },

  saveAISettings(workspaceId: string, body: { providerName: string; baseUrl: string; modelName: string; apiKey?: string; isEnabled: boolean }) {
    return request<{ saved: boolean }>(`/api/v1/workspaces/${workspaceId}/ai/settings`, {
      method: 'PUT',
      body: JSON.stringify(body),
    });
  },

  // PhaseGrid Bidirectional Bridge (D05 v1.1.0)
  listPhaseGridConnections(workspaceId: string) {
    return request<{ connections: PhaseGridConnection[] }>(`/api/v1/workspaces/${workspaceId}/bridge/phasegrid/connections`);
  },

  probePhaseGridWorkspaces(workspaceId: string, baseUrl: string, apiKey: string) {
    return request<{ remoteWorkspaces: { id: string; name: string }[] }>(
      `/api/v1/workspaces/${workspaceId}/bridge/phasegrid/probe`,
      {
        method: 'POST',
        body: JSON.stringify({ baseUrl, apiKey }),
      },
    );
  },

  createPhaseGridConnection(
    workspaceId: string,
    body: { name: string; baseUrl: string; remoteWorkspaceId: string; remoteWorkspaceName: string; apiKey: string; scopeVisibility: Visibility },
  ) {
    return request<{ connection: PhaseGridConnection }>(`/api/v1/workspaces/${workspaceId}/bridge/phasegrid/connections`, {
      method: 'POST',
      body: JSON.stringify(body),
    });
  },

  discoverPhaseGridTasks(workspaceId: string, connId: string) {
    return request<{ tasks: PhaseGridDiscoveredTask[] }>(
      `/api/v1/workspaces/${workspaceId}/bridge/phasegrid/connections/${connId}/discover`,
    );
  },

  importPhaseGridTasks(workspaceId: string, connId: string, body: { items: { remoteProjectId: string; remoteTaskId: string }[]; targetListId?: string }) {
    return request<{ importedCount: number; syncMode: string }>(
      `/api/v1/workspaces/${workspaceId}/bridge/phasegrid/connections/${connId}/import`,
      {
        method: 'POST',
        body: JSON.stringify(body),
      },
    );
  },

  syncPhaseGridNow(workspaceId: string, connId: string) {
    return request<{ pulledUpdated: number; pushedUpdated: number }>(
      `/api/v1/workspaces/${workspaceId}/bridge/phasegrid/connections/${connId}/sync`,
      { method: 'POST' },
    );
  },

  pushPhaseGridTimesheetDraft(workspaceId: string, body: { localTaskId: string; workDate: string; minutes: number; description: string }) {
    return request<{ entryId: string; totalDayTaskMinutes: number }>(
      `/api/v1/workspaces/${workspaceId}/bridge/phasegrid/timesheets/push`,
      {
        method: 'POST',
        body: JSON.stringify(body),
      },
    );
  },

  deletePhaseGridConnection(workspaceId: string, connId: string, confirmToken: string) {
    return request<{ deleted: boolean }>(
      `/api/v1/workspaces/${workspaceId}/bridge/phasegrid/connections/${connId}`,
      {
        method: 'DELETE',
        headers: { 'X-TaskGrid-Confirm-Token': confirmToken },
      },
    );
  },

  // Read-only .ics feeds, CSV import, API/MCP keys & Governance
  listICalFeeds(workspaceId: string) {
    return request<{ feeds: ICalFeed[] }>(`/api/v1/workspaces/${workspaceId}/ical-feeds`);
  },

  createICalFeed(workspaceId: string, body: { name: string; includePrivate: boolean; privateMaskMode: 'busy_placeholder' | 'full_title' | 'exclude' }) {
    return request<{ feed: ICalFeed }>(`/api/v1/workspaces/${workspaceId}/ical-feeds`, {
      method: 'POST',
      body: JSON.stringify(body),
    });
  },

  revokeICalFeed(workspaceId: string, feedId: string) {
    return request<{ revoked: boolean }>(`/api/v1/workspaces/${workspaceId}/ical-feeds/${feedId}`, {
      method: 'DELETE',
    });
  },

  importCSV(workspaceId: string, csvText: string, listId: string) {
    return request<{ importedCount: number }>(`/api/v1/workspaces/${workspaceId}/csv/import`, {
      method: 'POST',
      body: JSON.stringify({ csvText, listId }),
    });
  },

  listAPIKeys(workspaceId: string) {
    return request<{ keys: APIKeyItem[] }>(`/api/v1/auth/api-keys?workspaceId=${encodeURIComponent(workspaceId)}`);
  },

  createAPIKey(body: { workspaceId: string; name: string; scopes: string[]; allowPrivateVault: boolean }) {
    return request<{ key: APIKeyItem }>('/api/v1/auth/api-keys', {
      method: 'POST',
      body: JSON.stringify(body),
    });
  },

  revokeAPIKey(keyId: string) {
    return request<{ revoked: boolean }>(`/api/v1/auth/api-keys/${keyId}`, { method: 'DELETE' });
  },

  listAuditLogs(workspaceId: string) {
    return request<{ logs: AuditLogEntry[]; chainIntact: boolean }>(`/api/v1/workspaces/${workspaceId}/governance/audit-logs`);
  },

  executeOffboarding(workspaceId: string, body: { departingUserId: string; targetUserId: string }, confirmToken: string) {
    return request<{ transferredTasksCount: number; transferredListsCount: number; privateVaultUntouched: boolean }>(
      `/api/v1/workspaces/${workspaceId}/governance/offboarding/execute`,
      {
        method: 'POST',
        headers: { 'X-TaskGrid-Confirm-Token': confirmToken },
        body: JSON.stringify(body),
      },
    );
  },

  purgePrivateVault(workspaceId: string, confirmToken: string) {
    return request<{ purged: boolean }>(`/api/v1/workspaces/${workspaceId}/privacy/purge-private-vault`, {
      method: 'POST',
      headers: { 'X-TaskGrid-Confirm-Token': confirmToken },
    });
  },
};
