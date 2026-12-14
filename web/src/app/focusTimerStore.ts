import { useEffect, useState } from 'react';

export type FocusTimerMode = 'pomodoro' | 'stopwatch';
export type FocusTimerStatus = 'idle' | 'running' | 'paused';

export interface FocusTimerState {
  mode: FocusTimerMode;
  plannedMin: number;
  taskId: string;
  note: string;
  status: FocusTimerStatus;
  accumulatedSec: number;
  startedAtMs: number | null;
}

const STORAGE_PREFIX = 'tkg_focus_timer_v1:';

const DEFAULT_STATE: FocusTimerState = {
  mode: 'pomodoro',
  plannedMin: 25,
  taskId: '',
  note: '',
  status: 'idle',
  accumulatedSec: 0,
  startedAtMs: null,
};

const cache = new Map<string, FocusTimerState>();
const listeners = new Map<string, Set<() => void>>();

export function focusTimerScopeKey(userId: string, workspaceId: string): string {
  return `${userId || 'local'}:${workspaceId || 'default'}`;
}

function sanitizeState(raw: Partial<FocusTimerState> | null | undefined): FocusTimerState {
  if (!raw || typeof raw !== 'object') return { ...DEFAULT_STATE };
  const mode: FocusTimerMode = raw.mode === 'stopwatch' ? 'stopwatch' : 'pomodoro';
  const plannedMin =
    typeof raw.plannedMin === 'number' && Number.isFinite(raw.plannedMin) && raw.plannedMin >= 1 && raw.plannedMin <= 240
      ? Math.round(raw.plannedMin)
      : 25;
  const taskId = typeof raw.taskId === 'string' ? raw.taskId : '';
  const note = typeof raw.note === 'string' ? raw.note.slice(0, 200) : '';
  const accumulatedSec =
    typeof raw.accumulatedSec === 'number' && Number.isFinite(raw.accumulatedSec) && raw.accumulatedSec >= 0
      ? Math.floor(raw.accumulatedSec)
      : 0;
  const startedAtMs =
    typeof raw.startedAtMs === 'number' && Number.isFinite(raw.startedAtMs) && raw.startedAtMs > 0
      ? Math.floor(raw.startedAtMs)
      : null;

  let status: FocusTimerStatus =
    raw.status === 'running' || raw.status === 'paused' || raw.status === 'idle' ? raw.status : 'idle';
  if (status === 'running' && startedAtMs === null) {
    status = accumulatedSec > 0 ? 'paused' : 'idle';
  }
  return { mode, plannedMin, taskId, note, status, accumulatedSec, startedAtMs };
}

export function getFocusTimerState(scopeKey: string): FocusTimerState {
  const hit = cache.get(scopeKey);
  if (hit) return hit;
  let loaded: FocusTimerState = { ...DEFAULT_STATE };
  try {
    if (typeof window !== 'undefined') {
      const raw = window.localStorage.getItem(STORAGE_PREFIX + scopeKey);
      if (raw) loaded = sanitizeState(JSON.parse(raw) as Partial<FocusTimerState>);
    }
  } catch {
    loaded = { ...DEFAULT_STATE };
  }
  cache.set(scopeKey, loaded);
  return loaded;
}

function commitState(scopeKey: string, next: FocusTimerState): FocusTimerState {
  const clean = sanitizeState(next);
  cache.set(scopeKey, clean);
  try {
    if (typeof window !== 'undefined') {
      window.localStorage.setItem(STORAGE_PREFIX + scopeKey, JSON.stringify(clean));
    }
  } catch {
    // ignore storage quota errors
  }
  listeners.get(scopeKey)?.forEach((fn) => fn());
  return clean;
}

export function computeElapsedSec(state: FocusTimerState, nowMs = Date.now()): number {
  if (state.status === 'idle') return 0;
  let total = state.accumulatedSec;
  if (state.status === 'running' && state.startedAtMs !== null) {
    total += Math.max(0, Math.floor((nowMs - state.startedAtMs) / 1000));
  }
  if (state.mode === 'pomodoro') {
    const cap = state.plannedMin * 60;
    if (total > cap) total = cap;
  }
  return total;
}

export function formatTimerClock(state: FocusTimerState, nowMs = Date.now()): { mm: string; ss: string; elapsedSec: number; displaySec: number } {
  const elapsedSec = computeElapsedSec(state, nowMs);
  const displaySec = state.mode === 'pomodoro' ? Math.max(0, state.plannedMin * 60 - elapsedSec) : elapsedSec;
  const mm = String(Math.floor(displaySec / 60)).padStart(2, '0');
  const ss = String(displaySec % 60).padStart(2, '0');
  return { mm, ss, elapsedSec, displaySec };
}

export function startFocusTimer(scopeKey: string, nowMs = Date.now()): FocusTimerState {
  const cur = getFocusTimerState(scopeKey);
  if (cur.status === 'running') return cur;
  return commitState(scopeKey, {
    ...cur,
    status: 'running',
    startedAtMs: nowMs,
  });
}

export function pauseFocusTimer(scopeKey: string, nowMs = Date.now()): FocusTimerState {
  const cur = getFocusTimerState(scopeKey);
  if (cur.status !== 'running') return cur;
  const elapsed = computeElapsedSec(cur, nowMs);
  return commitState(scopeKey, {
    ...cur,
    status: 'paused',
    accumulatedSec: elapsed,
    startedAtMs: null,
  });
}

export function resetFocusTimer(scopeKey: string, clearNote = false): FocusTimerState {
  const cur = getFocusTimerState(scopeKey);
  return commitState(scopeKey, {
    ...cur,
    status: 'idle',
    accumulatedSec: 0,
    startedAtMs: null,
    note: clearNote ? '' : cur.note,
  });
}

export function patchFocusTimer(
  scopeKey: string,
  patch: Partial<Pick<FocusTimerState, 'mode' | 'plannedMin' | 'taskId' | 'note'>>,
): FocusTimerState {
  const cur = getFocusTimerState(scopeKey);
  const locked = cur.status !== 'idle';
  return commitState(scopeKey, {
    ...cur,
    mode: !locked && patch.mode ? patch.mode : cur.mode,
    plannedMin: !locked && typeof patch.plannedMin === 'number' ? patch.plannedMin : cur.plannedMin,
    taskId: typeof patch.taskId === 'string' ? patch.taskId : cur.taskId,
    note: typeof patch.note === 'string' ? patch.note : cur.note,
  });
}

export function bindFocusTaskIfIdle(scopeKey: string, taskId: string): void {
  const cur = getFocusTimerState(scopeKey);
  if (cur.status === 'idle' && taskId) {
    commitState(scopeKey, { ...cur, taskId });
  }
}

export function useFocusTimer(scopeKey: string): {
  state: FocusTimerState;
  nowMs: number;
} {
  const [state, setState] = useState<FocusTimerState>(() => getFocusTimerState(scopeKey));
  const [nowMs, setNowMs] = useState<number>(() => Date.now());

  useEffect(() => {
    setState(getFocusTimerState(scopeKey));
    setNowMs(Date.now());

    let set = listeners.get(scopeKey);
    if (!set) {
      set = new Set();
      listeners.set(scopeKey, set);
    }
    const onLocalChange = () => {
      setState(getFocusTimerState(scopeKey));
      setNowMs(Date.now());
    };
    set.add(onLocalChange);

    const onStorage = (e: StorageEvent) => {
      if (e.key === STORAGE_PREFIX + scopeKey) {
        cache.delete(scopeKey);
        onLocalChange();
      }
    };
    window.addEventListener('storage', onStorage);
    return () => {
      set?.delete(onLocalChange);
      window.removeEventListener('storage', onStorage);
    };
  }, [scopeKey]);

  useEffect(() => {
    if (state.status !== 'running') return;
    const syncNow = () => setNowMs(Date.now());
    const id = window.setInterval(syncNow, 500);
    const onVis = () => {
      if (document.visibilityState === 'visible') syncNow();
    };
    document.addEventListener('visibilitychange', onVis);
    window.addEventListener('focus', syncNow);
    return () => {
      window.clearInterval(id);
      document.removeEventListener('visibilitychange', onVis);
      window.removeEventListener('focus', syncNow);
    };
  }, [state.status]);

  return { state, nowMs };
}
