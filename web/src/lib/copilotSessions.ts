import { finalizeBlocks, type TimelineBlock, type UsageMeta } from './copilotTimeline';

export interface TurnImage {
  thumbUrl: string;
  dataUrl?: string;
}

export interface ChatTurn {
  id: string;
  role: 'user' | 'assistant';
  text: string;
  images?: TurnImage[];
  blocks?: TimelineBlock[];
  usage?: UsageMeta;
  warnings?: string[];
  errorCode?: string;
  timestamp: number;
  status: 'streaming' | 'done' | 'aborted' | 'error';
}

export interface CopilotSession {
  id: string;
  title: string;
  createdAt: number;
  updatedAt: number;
  turns: ChatTurn[];
}

export interface SessionBucket {
  sessions: CopilotSession[];
  activeId: string;
}

const STORAGE_PREFIX = 'tkg_copilot_sessions_v2:';
const MAX_STORED_SESSIONS = 20;
const MAX_STORED_TURNS = 40;
const MAX_STORED_REASONING = 4000;
const NEW_TITLE = '新对话';

export function makeId(prefix: string): string {
  return `${prefix}_${Date.now().toString(36)}_${Math.random().toString(36).slice(2, 7)}`;
}

export function copilotScopeKey(userId: string, workspaceId: string): string {
  return `${userId || 'local'}:${workspaceId || 'default'}`;
}

export function deriveSessionTitle(firstPrompt: string): string {
  const cleaned = firstPrompt.replace(/\s+/g, ' ').trim();
  if (!cleaned) return NEW_TITLE;
  return cleaned.length > 18 ? `${cleaned.slice(0, 18)}…` : cleaned;
}

export function formatRelativeTime(ts: number, now = Date.now()): string {
  const diffSec = Math.max(0, Math.floor((now - ts) / 1000));
  if (diffSec < 45) return '刚刚';
  const diffMin = Math.floor(diffSec / 60);
  if (diffMin < 60) return `${diffMin} 分钟前`;
  const diffHr = Math.floor(diffMin / 60);
  if (diffHr < 24) return `${diffHr} 小时前`;
  const diffDay = Math.floor(diffHr / 24);
  if (diffDay === 1) return '昨天';
  if (diffDay < 7) return `${diffDay} 天前`;
  const d = new Date(ts);
  return `${d.getMonth() + 1}/${d.getDate()}`;
}

function blankSession(now = Date.now()): CopilotSession {
  return { id: makeId('ses'), title: NEW_TITLE, createdAt: now, updatedAt: now, turns: [] };
}

export function newBucket(): SessionBucket {
  const s = blankSession();
  return { sessions: [s], activeId: s.id };
}

function storageTurn(turn: ChatTurn, now: number): ChatTurn {
  const blocks = finalizeBlocks(turn.blocks, turn.status === 'error' ? 'error' : 'done', now)?.map((b) => {
    if (b.kind !== 'process' || !(b.item.bodyText && b.item.bodyText.length > MAX_STORED_REASONING)) return b;
    return { ...b, item: { ...b.item, bodyText: `${b.item.bodyText.slice(0, MAX_STORED_REASONING)}…` } };
  });
  const out: ChatTurn = {
    ...turn,
    ...(blocks ? { blocks } : {}),
    ...(turn.images ? { images: turn.images.map(({ thumbUrl }) => ({ thumbUrl })) } : {}),
  };
  if (out.status === 'streaming') {
    out.status = 'aborted';
    if (!out.text) out.text = '对话在页面刷新时中断';
  }
  return out;
}

export function sanitizeForStorage(bucket: SessionBucket, now = Date.now()): SessionBucket {
  const sessions = bucket.sessions.slice(0, MAX_STORED_SESSIONS).map((s) => ({
    ...s,
    turns: s.turns.slice(-MAX_STORED_TURNS).map((t) => storageTurn(t, now)),
  }));
  const activeId = sessions.some((s) => s.id === bucket.activeId) ? bucket.activeId : (sessions[0]?.id ?? '');
  return { sessions, activeId };
}

export function loadBucket(key: string): SessionBucket {
  try {
    const raw = window.localStorage.getItem(STORAGE_PREFIX + key);
    if (raw) {
      const parsed = JSON.parse(raw) as Partial<SessionBucket>;
      const sessions = Array.isArray(parsed.sessions)
        ? parsed.sessions.filter(
            (s): s is CopilotSession =>
              Boolean(s && typeof s.id === 'string' && typeof s.title === 'string' && Array.isArray(s.turns)),
          )
        : [];
      if (sessions.length > 0) {
        const activeId = sessions.some((s) => s.id === parsed.activeId) ? parsed.activeId! : sessions[0].id;
        return sanitizeForStorage({ sessions, activeId });
      }
    }
  } catch {
    // ignore corrupted local storage
  }
  return newBucket();
}

export function saveBucket(key: string, bucket: SessionBucket): void {
  let clean = sanitizeForStorage(bucket);
  for (;;) {
    try {
      window.localStorage.setItem(STORAGE_PREFIX + key, JSON.stringify(clean));
      return;
    } catch {
      if (clean.sessions.length <= 1) return;
      const keep = Math.max(1, Math.floor(clean.sessions.length / 2));
      const sessions = clean.sessions.slice(0, keep);
      if (!sessions.some((s) => s.id === clean.activeId)) {
        const active = clean.sessions.find((s) => s.id === clean.activeId);
        if (active) sessions[sessions.length - 1] = active;
      }
      clean = { sessions, activeId: clean.activeId };
    }
  }
}

export function activeSession(bucket: SessionBucket): CopilotSession {
  return bucket.sessions.find((s) => s.id === bucket.activeId) ?? bucket.sessions[0];
}

export function createSession(bucket: SessionBucket): SessionBucket {
  const current = activeSession(bucket);
  if (current && current.turns.length === 0) return bucket;
  const created = blankSession();
  return { sessions: [created, ...bucket.sessions].slice(0, MAX_STORED_SESSIONS), activeId: created.id };
}

export function switchSession(bucket: SessionBucket, id: string): SessionBucket {
  return bucket.sessions.some((s) => s.id === id) ? { ...bucket, activeId: id } : bucket;
}

export function deleteSession(bucket: SessionBucket, id: string): SessionBucket {
  const sessions = bucket.sessions.filter((s) => s.id !== id);
  if (sessions.length === 0) return newBucket();
  return { sessions, activeId: sessions.some((s) => s.id === bucket.activeId) ? bucket.activeId : sessions[0].id };
}

function mapSession(bucket: SessionBucket, id: string, fn: (s: CopilotSession) => CopilotSession): SessionBucket {
  let hit = false;
  const sessions = bucket.sessions.map((s) => {
    if (s.id !== id) return s;
    hit = true;
    return fn(s);
  });
  return hit ? { ...bucket, sessions } : bucket;
}

export function renameSession(bucket: SessionBucket, id: string, title: string): SessionBucket {
  const clean = title.trim();
  if (!clean) return bucket;
  return mapSession(bucket, id, (s) => ({ ...s, title: clean.slice(0, 40) }));
}

export function clearSession(bucket: SessionBucket, id: string): SessionBucket {
  return mapSession(bucket, id, (s) => ({ ...s, title: NEW_TITLE, turns: [], updatedAt: Date.now() }));
}

export function appendTurn(bucket: SessionBucket, sessionId: string, turn: ChatTurn): SessionBucket {
  const now = Date.now();
  return mapSession(bucket, sessionId, (s) => {
    const title = s.turns.length === 0 && turn.role === 'user' ? deriveSessionTitle(turn.text) : s.title;
    return { ...s, title, updatedAt: now, turns: [...s.turns, turn].slice(-MAX_STORED_TURNS) };
  });
}

export function patchTurn(
  bucket: SessionBucket,
  sessionId: string,
  turnId: string,
  updater: (t: ChatTurn) => ChatTurn,
): SessionBucket {
  return mapSession(bucket, sessionId, (s) => ({
    ...s,
    updatedAt: Date.now(),
    turns: s.turns.map((t) => (t.id === turnId ? updater(t) : t)),
  }));
}

export function branchSession(bucket: SessionBucket, sessionId: string, upToTurnId: string): SessionBucket {
  const src = bucket.sessions.find((s) => s.id === sessionId);
  if (!src) return bucket;
  const idx = src.turns.findIndex((t) => t.id === upToTurnId);
  if (idx < 0) return bucket;
  const now = Date.now();
  const branched: CopilotSession = {
    id: makeId('ses'),
    title: `${src.title.replace(/（分支）$/, '')}（分支）`,
    createdAt: now,
    updatedAt: now,
    turns: src.turns.slice(0, idx + 1),
  };
  return {
    sessions: [branched, ...bucket.sessions].slice(0, MAX_STORED_SESSIONS),
    activeId: branched.id,
  };
}
