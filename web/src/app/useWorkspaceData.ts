// Workspace data store with optimistic mutations and realtime refresh
import { useCallback, useEffect, useRef, useState } from 'react';
import { api, ApiError, triggerUnauthorizedHandler, unpackColumnarSnapshot } from '../api';
import type { ChecklistItem, ListItem, TaskItem, TaskPriority, TaskStatus, TimeblockItem, Visibility, WorkspaceMember } from '../types';
import { ymdOf } from './model';

type Toast = (msg: string, tone?: 'info' | 'success' | 'error') => void;

export interface NewTaskInput {
  quickInput: string;
  listId?: string;
  planDayYmd?: number;
  priority?: TaskPriority;
  dueAtMs?: number | null;
  assigneeUserId?: string | null;
  status?: TaskStatus;
}

export function useWorkspaceData(workspaceId: string, onToast: Toast) {
  const [lists, setLists] = useState<ListItem[]>([]);
  const [tasks, setTasks] = useState<TaskItem[]>([]);
  const [members, setMembers] = useState<WorkspaceMember[]>([]);
  const [timeblocks, setTimeblocks] = useState<TimeblockItem[]>([]);
  const [todayYmd, setTodayYmd] = useState<number>(() => ymdOf(new Date()));
  const [loading, setLoading] = useState(true);
  const [connected, setConnected] = useState(false);
  const reloadTimer = useRef<number | null>(null);
  const toastRef = useRef(onToast);
  toastRef.current = onToast;

  const reload = useCallback(async () => {
    if (!workspaceId) return;
    try {
      const snap = await api.getSnapshot(workspaceId);
      const u = unpackColumnarSnapshot(snap);
      setLists(u.lists);
      setTasks(u.tasks);
      setMembers(u.members);
      setTimeblocks(u.timeblocks);
      if (snap.todayYmd) setTodayYmd(snap.todayYmd);
    } catch (e) {
      toastRef.current(e instanceof ApiError ? e.message : '加载数据失败', 'error');
    } finally {
      setLoading(false);
    }
  }, [workspaceId]);

  const scheduleReload = useCallback(
    (delay = 250) => {
      if (reloadTimer.current) window.clearTimeout(reloadTimer.current);
      reloadTimer.current = window.setTimeout(() => void reload(), delay);
    },
    [reload],
  );

  useEffect(() => {
    setLoading(true);
    void reload();
  }, [reload]);

  useEffect(() => {
    if (!workspaceId) return;
    let closed = false;
    let ws: WebSocket | null = null;
    let retry: number | null = null;
    let attempt = 0;

    const scheduleReconnect = () => {
      if (closed || document.hidden) return;
      const base = Math.min(30000, 1000 * Math.pow(2, attempt));
      const jitter = Math.floor(Math.random() * 600);
      attempt = Math.min(attempt + 1, 6);
      retry = window.setTimeout(connect, base + jitter);
    };

    const connect = () => {
      if (closed || document.hidden) return;
      const proto = window.location.protocol === 'https:' ? 'wss:' : 'ws:';
      ws = new WebSocket(`${proto}//${window.location.host}/ws/v1/workspaces/${workspaceId}`);
      ws.onopen = () => {
        attempt = 0;
        setConnected(true);
      };
      ws.onmessage = () => scheduleReload(400);
      ws.onclose = (ev) => {
        setConnected(false);
        if (closed) return;
        // Stop reconnecting on auth revocation / forbidden close codes (4401 / 4403 / 1008 policy limit).
        if (ev.code === 4401 || ev.code === 4403) {
          triggerUnauthorizedHandler();
          return;
        }
        if (ev.code === 1008) return;
        scheduleReconnect();
      };
    };

    const onVisibility = () => {
      if (!document.hidden && !closed && (!ws || ws.readyState === WebSocket.CLOSED)) {
        if (retry) window.clearTimeout(retry);
        attempt = 0;
        connect();
      }
    };
    document.addEventListener('visibilitychange', onVisibility);
    connect();
    return () => {
      closed = true;
      document.removeEventListener('visibilitychange', onVisibility);
      if (retry) window.clearTimeout(retry);
      ws?.close();
    };
  }, [workspaceId, scheduleReload]);

  const fail = useCallback(
    (e: unknown, fallback: string) => {
      toastRef.current(e instanceof ApiError ? e.message : fallback, 'error');
      scheduleReload(0);
    },
    [scheduleReload],
  );

  const localPatch = (id: string, partial: Partial<TaskItem>) =>
    setTasks((prev) => prev.map((t) => (t.id === id ? { ...t, ...partial } : t)));

  const addTask = useCallback(
    async (input: NewTaskInput): Promise<TaskItem | null> => {
      try {
        const res = await api.createTask(workspaceId, {
          quickInput: input.quickInput,
          listId: input.listId,
          planDayYmd: input.planDayYmd,
          priority: input.priority,
          dueAtMs: input.dueAtMs ?? undefined,
          assigneeUserId: input.assigneeUserId ?? undefined,
          ...(input.status ? { status: input.status } : {}),
        } as any);
        const t = { ...res.task, checklists: res.task.checklists || [] } as TaskItem;
        setTasks((prev) => [t, ...prev]);
        scheduleReload();
        return t;
      } catch (e) {
        fail(e, '添加任务失败');
        return null;
      }
    },
    [workspaceId, scheduleReload, fail],
  );

  const patchTask = useCallback(
    async (id: string, patch: Record<string, unknown>, optimistic: Partial<TaskItem> = {}) => {
      localPatch(id, optimistic);
      try {
        await api.updateTask(workspaceId, id, patch);
        scheduleReload();
      } catch (e) {
        fail(e, '更新任务失败');
      }
    },
    [workspaceId, scheduleReload, fail],
  );

  const deleteTask = useCallback(
    async (id: string) => {
      setTasks((prev) => prev.filter((t) => t.id !== id));
      try {
        await api.deleteTask(workspaceId, id);
        scheduleReload();
      } catch (e) {
        fail(e, '删除任务失败');
      }
    },
    [workspaceId, scheduleReload, fail],
  );

  const addStep = useCallback(
    async (taskId: string, title: string) => {
      const temp: ChecklistItem = {
        id: `tmp_${Date.now()}`,
        taskId,
        visibility: 'private',
        title,
        isChecked: false,
        estimateMin: 15,
        sortKey: 'Z',
        hlcStr: '0',
      };
      setTasks((prev) => prev.map((t) => (t.id === taskId ? { ...t, checklists: [...(t.checklists || []), temp] } : t)));
      try {
        await api.addChecklist(workspaceId, taskId, title, 15);
        scheduleReload(0);
      } catch (e) {
        fail(e, '添加步骤失败');
      }
    },
    [workspaceId, scheduleReload, fail],
  );

  const toggleStep = useCallback(
    async (taskId: string, itemId: string, checked: boolean) => {
      setTasks((prev) =>
        prev.map((t) =>
          t.id === taskId
            ? { ...t, checklists: (t.checklists || []).map((c) => (c.id === itemId ? { ...c, isChecked: checked } : c)) }
            : t,
        ),
      );
      try {
        const res = await api.toggleChecklist(workspaceId, taskId, itemId, checked);
        localPatch(taskId, { progressPct: res.taskProgressPct });
        scheduleReload();
      } catch (e) {
        fail(e, '更新步骤失败');
      }
    },
    [workspaceId, scheduleReload, fail],
  );

  const deleteStep = useCallback(
    async (taskId: string, itemId: string) => {
      setTasks((prev) =>
        prev.map((t) => (t.id === taskId ? { ...t, checklists: (t.checklists || []).filter((c) => c.id !== itemId) } : t)),
      );
      try {
        await api.deleteChecklist(workspaceId, taskId, itemId);
        scheduleReload();
      } catch (e) {
        fail(e, '删除步骤失败');
      }
    },
    [workspaceId, scheduleReload, fail],
  );

  const createList = useCallback(
    async (name: string, kind: 'personal' | 'team'): Promise<ListItem | null> => {
      try {
        const res = await api.createList(workspaceId, {
          name,
          kind,
          colorHex: kind === 'team' ? '#4f46e5' : '#0ea5e9',
        });
        setLists((prev) => [...prev, res.list]);
        scheduleReload();
        return res.list;
      } catch (e) {
        fail(e, '创建列表失败');
        return null;
      }
    },
    [workspaceId, scheduleReload, fail],
  );

  const updateList = useCallback(
    async (listId: string, patch: { name?: string; isArchived?: boolean }) => {
      if (patch.isArchived) setLists((prev) => prev.filter((l) => l.id !== listId));
      if (patch.name) setLists((prev) => prev.map((l) => (l.id === listId ? { ...l, name: patch.name! } : l)));
      try {
        await api.updateList(workspaceId, listId, patch);
        scheduleReload();
      } catch (e) {
        fail(e, '更新列表失败');
      }
    },
    [workspaceId, scheduleReload, fail],
  );

  const createBlock = useCallback(
    async (task: TaskItem, startTick: number, durationTicks: number, dayYmd?: number) => {
      try {
        await api.createTimeblock(workspaceId, {
          taskId: task.id,
          blockKind: 'task_exec',
          visibility: task.visibility as Visibility,
          title: task.title,
          dayYmd: dayYmd || todayYmd,
          startTick,
          endTick: Math.min(96, startTick + durationTicks),
          colorHex: task.visibility === 'private' ? '#0ea5e9' : '#4f46e5',
        });
        scheduleReload(0);
      } catch (e) {
        fail(e, '安排时间失败');
      }
    },
    [workspaceId, todayYmd, scheduleReload, fail],
  );

  const moveBlock = useCallback(
    async (block: TimeblockItem, startTick: number, nextDayYmd?: number) => {
      const dur = block.endTick - block.startTick;
      const st = Math.max(0, Math.min(96 - dur, startTick));
      const dy = nextDayYmd || block.dayYmd;
      setTimeblocks((prev) => prev.map((b) => (b.id === block.id ? { ...b, dayYmd: dy, startTick: st, endTick: st + dur } : b)));
      try {
        await api.patchTimeblock(workspaceId, block.id, { dayYmd: dy, startTick: st, endTick: st + dur });
        scheduleReload();
      } catch (e) {
        fail(e, '调整时间失败');
      }
    },
    [workspaceId, scheduleReload, fail],
  );

  const resizeBlock = useCallback(
    async (block: TimeblockItem, endTick: number) => {
      const et = Math.max(block.startTick + 1, Math.min(96, endTick));
      setTimeblocks((prev) => prev.map((b) => (b.id === block.id ? { ...b, endTick: et } : b)));
      try {
        await api.patchTimeblock(workspaceId, block.id, { endTick: et });
        scheduleReload();
      } catch (e) {
        fail(e, '调整时长失败');
      }
    },
    [workspaceId, scheduleReload, fail],
  );

  const deleteBlock = useCallback(
    async (blockId: string) => {
      setTimeblocks((prev) => prev.filter((b) => b.id !== blockId));
      try {
        await api.deleteTimeblock(workspaceId, blockId);
        scheduleReload();
      } catch (e) {
        fail(e, '移除时间段失败');
      }
    },
    [workspaceId, scheduleReload, fail],
  );

  const autoSchedule = useCallback(async () => {
    try {
      const res = await api.autoSolveTimeboxes(workspaceId, { dayYmd: todayYmd, horizonDays: 1, includePrivate: true, apply: true });
      toastRef.current(
        res.placedBlocks.length > 0 ? `已为 ${res.placedBlocks.length} 项任务安排时间` : '今天的空闲时段已排满或没有待安排任务',
        res.placedBlocks.length > 0 ? 'success' : 'info',
      );
      scheduleReload(0);
    } catch (e) {
      fail(e, '自动安排失败');
    }
  }, [workspaceId, todayYmd, scheduleReload, fail]);

  return {
    lists,
    tasks,
    members,
    timeblocks,
    todayYmd,
    loading,
    connected,
    reload,
    addTask,
    patchTask,
    deleteTask,
    addStep,
    toggleStep,
    deleteStep,
    createList,
    updateList,
    createBlock,
    moveBlock,
    resizeBlock,
    deleteBlock,
    autoSchedule,
  };
}

export type WorkspaceStore = ReturnType<typeof useWorkspaceData>;
