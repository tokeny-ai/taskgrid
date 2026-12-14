// 事格 TaskGrid — Dida365 × Team Collaboration Workbench powered by @tokeny/ui
import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { Link, useSearchParams } from 'react-router-dom';
import {
  AdaptiveNavigationShell,
  AdaptiveSheet,
  AiApprovalBar,
  AiWorkspaceProvider,
  Badge,
  Button,
  ConfirmDialog,
  Drawer,
  DropdownMenu,
  IconButton,
  Input,
  Segmented,
  useAiAction,
  useAiContext,
  useWindowSizeClass,
  type DropdownMenuItem,
  type ThemeMode,
} from '@tokeny/ui';
import {
  AlignJustify,
  ArrowUpDown,
  Ban,
  CalendarDays,
  CalendarRange,
  CheckCircle2,
  Columns3,
  Download,
  FileBarChart2,
  FileSpreadsheet,
  Flame,
  Hash,
  Inbox,
  LayoutGrid,
  LayoutList,
  Loader2,
  Moon,
  MoreHorizontal,
  PanelRight,
  Pencil,
  Rows2,
  Rows3,
  Search,
  Settings,
  Sparkles,
  StickyNote,
  Sun,
  Timer,
  Trash2,
  UserRound,
  Users,
  X,
} from 'lucide-react';
import { api, ApiError, scopedStorageKey } from '../api';
import { AIPanel } from '../components/AIPanel';
import {
  TokenyAppSwitcher,
  TokenyCreditsPill,
  TokenyLogoMark,
  TokenyUserMenu,
} from '../components/TokenyShell';
import type { AIQuotaSnapshot, BootstrapResponse, ListItem, TaskItem, TaskPriority, TaskStatus, WorkspaceSummary } from '../types';
import { AddTaskBar, type AddOptions } from './AddTaskBar';
import { BoardView, buildColumns } from './BoardView';
import { CalendarView } from './CalendarView';
import { FocusView } from './FocusView';
import { HabitsView } from './HabitsView';
import { MatrixView } from './MatrixView';
import {
  ARCHIVE_VIEWS,
  collectSpaceTags,
  dateFromYmd,
  defaultViewOf,
  effectiveTaskYmd,
  endOfDayMs,
  filterTasksForView,
  formatLongDate,
  isAbandoned,
  isDone,
  resolveView,
  sortTasks,
  spaceModules,
  spaceViews,
  type AppModule,
  type BoardGroupBy,
  type ListDensity,
  type SmartViewKey,
  type SortKey,
  type SpaceKind,
  type ViewKey,
  type ViewMode,
} from './model';
import { SettingsDialog, type SettingsTab } from './SettingsDialog';
import { buildAdaptiveNavItems, SidebarExtras } from './Sidebar';
import { SpaceSwitcher } from './SpaceSwitcher';
import { StickyNotesView } from './sticky/StickyNotesView';
import { SummaryView } from './SummaryView';
import { TaskDetailPanel } from './TaskDetailPanel';
import { TaskListView } from './TaskListView';
import { useWorkspaceData } from './useWorkspaceData';

type Toast = (msg: string, tone?: 'info' | 'success' | 'error') => void;

interface Props {
  boot: BootstrapResponse;
  quota: AIQuotaSnapshot | null;
  quotaLoading: boolean;
  theme: ThemeMode;
  onToggleTheme: () => void;
  onRefreshQuota: () => void;
  onRefreshBoot: () => Promise<void>;
  onLogout: () => void;
  onOpenAuthModal?: () => void;
  onToast: Toast;
}

const SORT_LABELS: Record<SortKey, string> = {
  default: '默认排序',
  due: '按截止日期',
  priority: '按优先级',
  created: '按创建时间',
  alpha: '按标题名称',
};

const GROUP_LABELS: Record<BoardGroupBy, string> = {
  status: '按进度',
  priority: '按优先级',
  assignee: '按负责人',
  list: '按清单',
};

const WIDE_DETAIL_BREAKPOINT = 1280;

function readPref<T extends string>(key: string, fallback: T, allowed: readonly T[]): T {
  try {
    const v = window.localStorage.getItem(key) as T | null;
    return v && allowed.includes(v) ? v : fallback;
  } catch {
    return fallback;
  }
}
function writePref(key: string, v: string) {
  try {
    window.localStorage.setItem(key, v);
  } catch {
    /* ignore */
  }
}

/* ------------------------------------------------------------------ */

export const TaskApp: React.FC<Props> = (props) => {
  const { boot } = props;
  const [params, setParams] = useSearchParams();
  const wsParam = params.get('ws');
  const workspace =
    boot.workspaces.find((w) => w.id === wsParam) ||
    boot.workspaces.find((w) => w.kind === 'personal' && w.isDefault) ||
    boot.workspaces.find((w) => w.kind === 'personal') ||
    boot.workspaces.find((w) => w.isDefault) ||
    boot.workspaces[0];

  if (!workspace) {
    return <NoWorkspace {...props} />;
  }
  return (
    <AiWorkspaceProvider key={workspace.id}>
      <TaskAppInner
        {...props}
        workspace={workspace}
        onSwitchWorkspace={(id) => {
          const target = boot.workspaces.find((w) => w.id === id);
          if (target) {
            props.onToast(
              target.kind === 'personal' ? `已切换至「${target.name}」` : `已切换至团队「${target.name}」`,
              'info',
            );
          }
          setParams({ ws: id }, { replace: false });
        }}
      />
    </AiWorkspaceProvider>
  );
};

const NoWorkspace: React.FC<Props> = ({ onRefreshBoot, onToast }) => {
  const [busy, setBusy] = useState(false);
  return (
    <div className="tg-app items-center justify-center">
      <div className="tg-empty">
        <h3>还没有个人空间</h3>
        <p className="mb-4">创建一个个人空间开始管理任务</p>
        <Button
          variant="primary"
          loading={busy}
          onClick={async () => {
            setBusy(true);
            try {
              await api.createWorkspace('我的个人空间', 'personal');
              await onRefreshBoot();
            } catch (e) {
              onToast(e instanceof ApiError ? e.message : '创建失败', 'error');
            } finally {
              setBusy(false);
            }
          }}
        >
          创建个人空间
        </Button>
      </div>
    </div>
  );
};

/* ------------------------------------------------------------------ */

interface InnerProps extends Props {
  workspace: WorkspaceSummary;
  onSwitchWorkspace: (id: string) => void;
}

const TaskAppInner: React.FC<InnerProps> = ({
  boot,
  quota,
  quotaLoading,
  theme,
  onToggleTheme,
  onRefreshQuota,
  onRefreshBoot,
  onLogout,
  onOpenAuthModal,
  onToast,
  workspace,
  onSwitchWorkspace,
}) => {
  const [params, setParams] = useSearchParams();
  const store = useWorkspaceData(workspace.id, onToast);
  const { lists, tasks, members, timeblocks, todayYmd, loading } = store;
  const meId = boot.user?.id || '';
  const space: SpaceKind = workspace.kind === 'team' ? 'team' : 'personal';
  const isTeamSpace = space === 'team';
  const defaultView = defaultViewOf(space);
  const allowedSmartViews = useMemo(() => [...spaceViews(space), ...ARCHIVE_VIEWS], [space]);
  const allowedModules = useMemo(() => spaceModules(space), [space]);
  const spaceLists = useMemo(
    () => lists.filter((l) => l.visibility === (isTeamSpace ? 'team' : 'private')),
    [lists, isTeamSpace],
  );
  const spaceTags = useMemo(() => collectSpaceTags(tasks, lists, space), [tasks, lists, space]);
  const prefKey = (k: string) => scopedStorageKey(`tg.${workspace.id}.${k}`, meId);

  /* ---------- URL & Module state ---------- */
  const rawMod = (params.get('mod') || 'tasks') as AppModule;
  const module: AppModule = allowedModules.some((m) => m.key === rawMod) ? rawMod : 'tasks';

  const rawView = (params.get('view') || defaultView) as ViewKey;
  const viewExists =
    allowedSmartViews.includes(rawView as SmartViewKey) ||
    rawView.startsWith('tag:') ||
    (rawView.startsWith('list:') && spaceLists.some((l) => `list:${l.id}` === rawView));
  const view: ViewKey = viewExists || loading ? rawView : defaultView;
  const selectedId = params.get('task');
  const ctx = resolveView(view, spaceLists);
  const [query, setQuery] = useState('');

  const updateParams = useCallback(
    (patch: Record<string, string | null>, replace = false) => {
      setParams(
        (prev) => {
          const next = new URLSearchParams(prev);
          next.set('ws', workspace.id);
          for (const [k, v] of Object.entries(patch)) {
            if (v === null || v === '') next.delete(k);
            else next.set(k, v);
          }
          return next;
        },
        { replace },
      );
    },
    [setParams, workspace.id],
  );

  const selectModule = useCallback(
    (m: AppModule) => {
      setQuery('');
      updateParams({ mod: m === 'tasks' ? null : m, ...(m !== 'tasks' ? { task: null } : {}) });
    },
    [updateParams],
  );

  const selectView = useCallback(
    (v: ViewKey) => {
      setQuery('');
      updateParams({ mod: null, view: v, task: null });
    },
    [updateParams],
  );

  const selectTask = useCallback((t: TaskItem | null) => updateParams({ task: t?.id || null }, true), [updateParams]);

  /* ---------- UI & Responsive Layout state ---------- */
  const [aiOpen, setAiOpen] = useState(false);
  const [settingsOpen, setSettingsOpen] = useState(() => Boolean(params.get('settings')));
  const [settingsTab, setSettingsTab] = useState<SettingsTab>(() => {
    const raw = params.get('settings');
    if (raw === 'workspace' || raw === 'phasegrid' || raw === 'calendar' || raw === 'templates' || raw === 'data') {
      return raw;
    }
    return 'workspace';
  });
  useEffect(() => {
    if (params.get('settings')) {
      updateParams({ settings: null }, true);
    }
    // run once on mount for the newly switched workspace
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);
  const { width: viewportWidth, isCompact } = useWindowSizeClass({ medium: 600, expanded: 1024 });
  const isWideScreen = viewportWidth >= WIDE_DETAIL_BREAKPOINT;
  const [sidebarCollapsed, setSidebarCollapsed] = useState(false);
  const [mobileSearchOpen, setMobileSearchOpen] = useState(false);
  const [quickAddOpen, setQuickAddOpen] = useState(false);
  const [detailCollapsedManual, setDetailCollapsedManual] = useState(false);
  const [focusTaskId, setFocusTaskId] = useState<string | null>(null);

  const [renamingTitle, setRenamingTitle] = useState(false);
  const [titleDraft, setTitleDraft] = useState('');
  const [newWsOpen, setNewWsOpen] = useState(false);
  const [newWsName, setNewWsName] = useState('');
  const [newWsBusy, setNewWsBusy] = useState(false);
  const [confirmState, setConfirmState] = useState<
    | { kind: 'delete-task'; task: TaskItem }
    | { kind: 'delete-list'; list: ListItem }
    | null
  >(null);
  const [prefTick, setPrefTick] = useState(0);
  const searchRef = useRef<HTMLInputElement>(null);

  useEffect(() => {
    if (!isCompact) setMobileSearchOpen(false);
  }, [isCompact]);

  const defaultMode: ViewMode =
    view === 'teamall' || (ctx.list && ctx.isTeam && ctx.list.kind !== 'triage') ? 'board' : 'list';
  const allowedModes: ViewMode[] = ctx.isArchive ? ['list'] : ['list', 'board'];
  // eslint-disable-next-line react-hooks/exhaustive-deps
  const mode = useMemo(() => readPref<ViewMode>(prefKey(`mode.${view}`), defaultMode, allowedModes), [view, defaultMode, prefTick]);
  // eslint-disable-next-line react-hooks/exhaustive-deps
  const sort = useMemo(() => readPref<SortKey>(prefKey(`sort.${view}`), 'default', Object.keys(SORT_LABELS) as SortKey[]), [view, prefTick]);
  // eslint-disable-next-line react-hooks/exhaustive-deps
  const listDensity = useMemo<ListDensity>(() => readPref<ListDensity>(prefKey('listDensity'), 'classic', ['classic', 'compact']), [prefTick]);
  const groupOptions: BoardGroupBy[] = ctx.list
    ? isTeamSpace
      ? ['status', 'assignee', 'priority']
      : ['status', 'priority']
    : isTeamSpace
      ? view === 'assigned'
        ? ['status', 'priority', 'list']
        : ['status', 'assignee', 'priority', 'list']
      : ['status', 'priority', 'list'];
  const groupLabel = (g: BoardGroupBy) => (g === 'list' ? (isTeamSpace ? '按计划' : '按清单') : GROUP_LABELS[g]);
  // eslint-disable-next-line react-hooks/exhaustive-deps
  const groupBy = useMemo(() => readPref<BoardGroupBy>(prefKey(`group.${view}`), 'status', groupOptions), [view, prefTick, groupOptions.join()]);

  const setMode = (m: ViewMode) => {
    writePref(prefKey(`mode.${view}`), m);
    setPrefTick((x) => x + 1);
  };
  const setSort = (s: SortKey) => {
    writePref(prefKey(`sort.${view}`), s);
    setPrefTick((x) => x + 1);
  };
  const setListDensity = (d: ListDensity) => {
    writePref(prefKey('listDensity'), d);
    setPrefTick((x) => x + 1);
  };
  const setGroupBy = (g: BoardGroupBy) => {
    writePref(prefKey(`group.${view}`), g);
    setPrefTick((x) => x + 1);
  };

  /* ---------- Derived workspace tasks & counts ---------- */
  const inbox = lists.find((l) => l.kind === 'inbox');
  const firstTeamList =
    lists.find((l) => l.visibility === 'team' && l.kind !== 'triage') || lists.find((l) => l.visibility === 'team');

  const spaceAllTasks = useMemo(() => {
    const live = new Set(spaceLists.map((l) => l.id));
    return tasks.filter((t) => live.has(t.listId));
  }, [tasks, spaceLists]);

  const counts = useMemo(() => {
    const c: Record<string, number> = {};
    const keys: ViewKey[] = [...allowedSmartViews, ...spaceLists.map((l) => `list:${l.id}` as ViewKey)];
    for (const k of keys) {
      const arr = filterTasksForView(k, tasks, lists, meId, todayYmd, space);
      c[k] = k === 'completed' || k === 'abandoned' ? arr.length : arr.filter((t) => !isDone(t)).length;
    }
    return c;
  }, [tasks, lists, spaceLists, allowedSmartViews, meId, todayYmd, space]);

  const overdueCount = useMemo(
    () =>
      spaceAllTasks.filter((t) => {
        if (isDone(t)) return false;
        const ymd = effectiveTaskYmd(t);
        return ymd > 0 && ymd < todayYmd;
      }).length,
    [spaceAllTasks, todayYmd],
  );

  const searching = query.trim().length > 0;
  const visibleTasks = useMemo(() => {
    if (searching) {
      const q = query.trim().toLowerCase();
      return sortTasks(
        spaceAllTasks.filter(
          (t) =>
            t.status !== 'cancelled' &&
            (t.title.toLowerCase().includes(q) ||
              t.notesMd.toLowerCase().includes(q) ||
              (t.tags || []).some((tg) => tg.toLowerCase().includes(q))),
        ),
        'default',
      );
    }
    return sortTasks(filterTasksForView(view, tasks, lists, meId, todayYmd, space), sort);
  }, [searching, query, spaceAllTasks, tasks, lists, view, meId, todayYmd, space, sort]);

  const effectiveMode: ViewMode = searching ? 'list' : mode;
  const explicitSelectedTask = selectedId ? spaceAllTasks.find((t) => t.id === selectedId) || null : null;

  const canDockPermanentDetail = isWideScreen && (module === 'tasks' || searching) && effectiveMode === 'list';
  const showDetailPane = explicitSelectedTask !== null || (canDockPermanentDetail && !detailCollapsedManual);
  const detailTask: TaskItem | null =
    explicitSelectedTask ||
    (canDockPermanentDetail && !detailCollapsedManual
      ? visibleTasks.find((t) => !isDone(t)) || visibleTasks[0] || null
      : null);

  const handleSelectTask = useCallback(
    (t: TaskItem) => {
      setDetailCollapsedManual(false);
      selectTask(t);
    },
    [selectTask],
  );

  const handleCloseDetail = useCallback(() => {
    selectTask(null);
    if (canDockPermanentDetail) {
      setDetailCollapsedManual(true);
    }
  }, [selectTask, canDockPermanentDetail]);

  const handleToggleDetailButton = useCallback(() => {
    if (showDetailPane) {
      handleCloseDetail();
    } else {
      setDetailCollapsedManual(false);
      const first = visibleTasks.find((t) => !isDone(t)) || visibleTasks[0] || null;
      if (!canDockPermanentDetail && first) selectTask(first);
    }
  }, [showDetailPane, handleCloseDetail, visibleTasks, canDockPermanentDetail, selectTask]);

  const startFocusForTask = useCallback(
    (t: TaskItem) => {
      setFocusTaskId(t.id);
      setQuery('');
      updateParams({ mod: 'focus', task: null });
    },
    [updateParams],
  );

  /* ---------- Template deep-link (?tpl=slug) ---------- */
  const tplHandled = useRef(false);
  useEffect(() => {
    const slug = params.get('tpl');
    if (!slug || tplHandled.current || loading) return;
    tplHandled.current = true;
    (async () => {
      try {
        const { templates } = await api.listTemplates(workspace.id);
        const tpl = templates.find((t) => t.slug === slug || t.id === slug);
        if (!tpl) {
          updateParams({ tpl: null }, true);
          return;
        }
        const res = await api.instantiateTemplate(workspace.id, tpl.id, { visibility: isTeamSpace ? 'team' : 'private' });
        onToast(`已从模板「${tpl.title}」创建 ${res.createdCount} 项任务`, 'success');
        await store.reload();
        updateParams({ tpl: null, mod: null, view: `list:${res.list.id}`, task: null }, true);
      } catch (e) {
        onToast(e instanceof ApiError ? e.message : '模板创建失败', 'error');
        updateParams({ tpl: null }, true);
      }
    })();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [loading]);

  /* ---------- Keyboard shortcuts ---------- */
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      const target = e.target as HTMLElement;
      const typing =
        target &&
        (target.tagName === 'INPUT' || target.tagName === 'TEXTAREA' || target.tagName === 'SELECT' || target.isContentEditable);
      if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 'k') {
        e.preventDefault();
        searchRef.current?.focus();
        return;
      }
      if (e.key === 'Escape' && !settingsOpen && !newWsOpen && !confirmState) {
        const inDetail = Boolean(target?.closest?.('.tg-detail'));
        if (typing && !inDetail) return;
        if (typing && inDetail) target.blur();
        if (explicitSelectedTask) selectTask(null);
        else if (aiOpen) setAiOpen(false);
      }
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [explicitSelectedTask, selectTask, aiOpen, settingsOpen, newWsOpen, confirmState]);

  /* ---------- Task mutations ---------- */
  const toggleDone = useCallback(
    (t: TaskItem) => {
      const status: TaskStatus = isDone(t) ? 'todo' : 'done';
      void store.patchTask(t.id, { status }, { status, progressPct: status === 'done' ? 100 : Math.min(t.progressPct, 99) });
    },
    [store],
  );

  const toggleImportant = useCallback(
    (t: TaskItem) => {
      const priority: TaskPriority = t.priority === 'p0' || t.priority === 'p1' ? 'p2' : 'p1';
      void store.patchTask(t.id, { priority }, { priority });
    },
    [store],
  );

  const toggleAbandon = useCallback(
    (t: TaskItem) => {
      const restoring = isAbandoned(t);
      const next: TaskStatus = restoring ? 'todo' : 'cancelled';
      void store.patchTask(t.id, { status: next }, { status: next });
      onToast(restoring ? '已恢复为待办任务' : '已归入「已放弃」', 'info');
    },
    [store, onToast],
  );

  const publish = useCallback(
    async (t: TaskItem, teamListId: string) => {
      try {
        await api.publishTaskToTeam(workspace.id, t.id, teamListId);
        onToast('已共享到团队计划', 'success');
        await store.reload();
      } catch (e) {
        onToast(e instanceof ApiError ? e.message : '共享失败', 'error');
      }
    },
    [workspace.id, onToast, store],
  );

  const removeTask = useCallback((t: TaskItem) => {
    setConfirmState({ kind: 'delete-task', task: t });
  }, []);

  const contextDefaults = (): {
    listId?: string;
    assigneeUserId?: string | null;
    planDayYmd?: number;
    dueAtMs?: number;
    tag?: string;
  } => {
    if (ctx.list) return { listId: ctx.list.id };
    if (ctx.tag) return { listId: isTeamSpace ? firstTeamList?.id : inbox?.id, tag: ctx.tag };
    if (isTeamSpace) {
      return {
        listId: firstTeamList?.id,
        assigneeUserId: view === 'assigned' ? meId : undefined,
      };
    }
    switch (view) {
      case 'today':
      case 'next7':
        return { listId: inbox?.id, dueAtMs: endOfDayMs(dateFromYmd(todayYmd)), planDayYmd: todayYmd };
      default:
        return { listId: inbox?.id };
    }
  };

  const addFromBar = async (text: string, opts: AddOptions): Promise<boolean> => {
    const d = contextDefaults();
    const withTag = d.tag && !text.includes(`#${d.tag}`) ? `${text} #${d.tag}` : text;
    const t = await store.addTask({
      quickInput: withTag,
      listId: d.listId,
      planDayYmd: !isTeamSpace && (opts.myDay || d.planDayYmd) ? todayYmd : undefined,
      priority: opts.important ? 'p1' : undefined,
      dueAtMs: opts.dueAtMs ?? d.dueAtMs ?? undefined,
      assigneeUserId: d.assigneeUserId ?? undefined,
    });
    if (t && !searching && !filterTasksForView(view, [t], lists, meId, todayYmd, space).length) {
      onToast(`已添加到「${lists.find((l) => l.id === t.listId)?.name || '收集箱'}」`, 'success');
    }
    return Boolean(t);
  };

  const matrixQuickAdd = async (prio: TaskPriority, title: string): Promise<boolean> => {
    const t = await store.addTask({
      quickInput: title,
      listId: isTeamSpace ? firstTeamList?.id : inbox?.id,
      priority: prio,
      assigneeUserId: isTeamSpace ? meId : undefined,
    });
    return Boolean(t);
  };

  const boardQuickAdd = async (colKey: string, title: string): Promise<boolean> => {
    const d = contextDefaults();
    const input: Parameters<typeof store.addTask>[0] = {
      quickInput: title,
      listId: d.listId,
      planDayYmd: d.planDayYmd,
      dueAtMs: d.dueAtMs,
      assigneeUserId: d.assigneeUserId,
    };
    if (groupBy === 'status') input.status = colKey as TaskStatus;
    if (groupBy === 'priority') input.priority = colKey as TaskPriority;
    if (groupBy === 'assignee') input.assigneeUserId = colKey || null;
    if (groupBy === 'list') input.listId = colKey;
    const t = await store.addTask(input);
    return Boolean(t);
  };

  const boardMove = (t: TaskItem, colKey: string) => {
    switch (groupBy) {
      case 'status': {
        const status = colKey as TaskStatus;
        void store.patchTask(t.id, { status }, { status, ...(status === 'done' ? { progressPct: 100 } : {}) });
        break;
      }
      case 'priority':
        void store.patchTask(t.id, { priority: colKey }, { priority: colKey as TaskPriority });
        break;
      case 'assignee': {
        if (colKey === '__other') return;
        if (t.visibility !== 'team') return;
        const claim = colKey && t.status === 'triage';
        void store.patchTask(
          t.id,
          { assigneeUserId: colKey, ...(claim ? { status: 'todo' } : {}) },
          { assigneeUserId: colKey || null, ...(claim ? { status: 'todo' as TaskStatus } : {}) },
        );
        break;
      }
      case 'list':
        moveToList(t, colKey);
        break;
    }
  };

  const moveToList = (t: TaskItem, listId: string) => {
    const target = lists.find((l) => l.id === listId);
    if (!target || target.id === t.listId) return;
    if (target.visibility !== t.visibility) return;
    void store.patchTask(t.id, { listId }, { listId });
    onToast(`已移动到「${target.name}」`, 'success');
  };

  const calendarMove = (t: TaskItem, ymd: number) => {
    const d = dateFromYmd(ymd);
    const keepTime = t.dueAtMs && t.dueTick >= 0;
    const old = t.dueAtMs ? new Date(t.dueAtMs) : null;
    const ms =
      keepTime && old
        ? new Date(d.getFullYear(), d.getMonth(), d.getDate(), old.getHours(), old.getMinutes()).getTime()
        : endOfDayMs(d);
    void store.patchTask(t.id, { dueAtMs: ms, planDayYmd: ymd }, { dueAtMs: ms, planDayYmd: ymd });
    onToast(`已排期到 ${d.getMonth() + 1}月${d.getDate()}日`, 'success');
  };

  const calendarQuickAdd = async (ymd: number, title: string): Promise<boolean> => {
    const t = await store.addTask({
      quickInput: title,
      listId: isTeamSpace ? firstTeamList?.id : inbox?.id,
      assigneeUserId: isTeamSpace ? meId : undefined,
      dueAtMs: endOfDayMs(dateFromYmd(ymd)),
      planDayYmd: isTeamSpace ? undefined : ymd,
    });
    return Boolean(t);
  };

  const dropOnView = (v: ViewKey, taskId: string) => {
    const t = tasks.find((x) => x.id === taskId);
    if (!t) return;
    if (v === 'today') {
      const ms = endOfDayMs(dateFromYmd(todayYmd));
      void store.patchTask(t.id, { dueAtMs: ms, planDayYmd: todayYmd }, { dueAtMs: ms, planDayYmd: todayYmd });
      onToast('已排入「今天」', 'success');
    } else if (v === 'inbox') {
      if (inbox) moveToList(t, inbox.id);
    } else if (v.startsWith('tag:')) {
      const tg = v.slice(4);
      const curr = t.tags || [];
      if (!curr.includes(tg)) {
        const next = [...curr, tg].slice(0, 12);
        void store.patchTask(t.id, { tags: next }, { tags: next });
        onToast(`已打上标签 #${tg}`, 'success');
      }
    } else if (v.startsWith('list:')) {
      moveToList(t, v.slice(5));
    }
  };

  /* ---------- List & Team Workspace actions ---------- */
  const createList = async (name: string, kind: 'personal' | 'team') => {
    const l = await store.createList(name, kind);
    if (l) selectView(`list:${l.id}`);
  };
  const deleteList = (l: ListItem) => {
    setConfirmState({ kind: 'delete-list', list: l });
  };

  const createWorkspace = async () => {
    const name = newWsName.trim();
    if (!name) return;
    setNewWsBusy(true);
    try {
      const res = await api.createWorkspace(name, 'team');
      await onRefreshBoot();
      setNewWsOpen(false);
      setNewWsName('');
      onToast(`团队「${res.workspace.name}」已创建，可在成员管理中邀请同事`, 'success');
      setParams({ ws: res.workspace.id }, { replace: false });
    } catch (e) {
      onToast(e instanceof ApiError ? e.message : '创建失败', 'error');
    } finally {
      setNewWsBusy(false);
    }
  };

  const openSettings = (tab: SettingsTab) => {
    setSettingsTab(tab);
    setSettingsOpen(true);
  };

  /* ---------- Header titles & icons ---------- */
  const today = dateFromYmd(todayYmd);
  const moduleMeta: Record<Exclude<AppModule, 'tasks'>, { title: string; sub: string; icon: React.ReactNode }> = {
    calendar: { title: '日历', sub: '农历节气 · 法定休班 · 月/周/日时间块拖拽排期', icon: <CalendarRange size={21} color="#7c3aed" /> },
    matrix: { title: '四象限', sub: '艾森豪威尔重要紧急矩阵', icon: <LayoutGrid size={21} color="#e11d48" /> },
    focus: { title: '番茄专注', sub: '绑定任务进入心流，自动累计专注时长', icon: <Timer size={21} color="#0891b2" /> },
    habits: { title: '习惯打卡', sub: '每日微习惯追踪与连续坚持统计', icon: <Flame size={21} color="#16a34a" /> },
    notes: {
      title: '随手贴',
      sub: '多风格造型贴纸 · AI 插画背景工坊 · 拟真贴上与撕纸动效',
      icon: <StickyNote size={21} color="#f59e0b" />,
    },
    summary: { title: '任务摘要', sub: '一键汇总今日/本周完成成果与周报 Markdown', icon: <FileBarChart2 size={21} color="#d97706" /> },
  };

  const smartIcon: Record<string, React.ReactNode> = {
    today: <Sun size={21} color="#d97706" />,
    next7: <CalendarDays size={21} color="#0d9488" />,
    inbox: <Inbox size={21} color="var(--tg-accent)" />,
    all: <Sparkles size={21} className="text-fg-muted" />,
    assigned: <UserRound size={21} color="#16a34a" />,
    teamall: <LayoutGrid size={21} color="var(--tg-accent)" />,
    completed: <CheckCircle2 size={21} color="#16a34a" />,
    abandoned: <Ban size={21} className="text-fg-dim" />,
  };

  const activeTitle = searching
    ? `搜索“${query.trim()}”`
    : module !== 'tasks'
      ? moduleMeta[module].title
      : ctx.title;

  /* ---------- @tokeny/ui Embedded AI Context & Safe Actions Bridge ---------- */
  useAiContext({
    id: 'tg-space',
    label: '空间',
    value: isTeamSpace ? `团队 · ${workspace.name}` : '我的个人空间',
    priority: 30,
    data: { workspaceId: workspace.id, kind: space },
  });
  useAiContext({
    id: 'tg-view',
    label: '视图',
    value: `${activeTitle} (${visibleTasks.length})`,
    priority: 20,
    data: { module, view, count: visibleTasks.length, density: listDensity },
  });
  useAiContext(
    detailTask
      ? {
          id: 'tg-selected-task',
          label: '当前任务',
          value: detailTask.title,
          priority: 40,
          data: {
            id: detailTask.id,
            priority: detailTask.priority,
            status: detailTask.status,
            estimateMin: detailTask.estimateMin,
          },
        }
      : null,
  );

  useAiAction(
    {
      name: 'schedule_selected_today',
      title: '排入「今天」待办',
      description: '将当前选中任务截止日期与计划日设为今天，支持一键撤回。',
      requiresApproval: true,
      handler: async () => {
        if (!detailTask) return { summary: '当前未选中任务' };
        const prevDue = detailTask.dueAtMs;
        const prevPlan = detailTask.planDayYmd;
        const targetId = detailTask.id;
        const ms = endOfDayMs(dateFromYmd(todayYmd));
        await store.patchTask(targetId, { dueAtMs: ms, planDayYmd: todayYmd }, { dueAtMs: ms, planDayYmd: todayYmd });
        return {
          summary: `已将「${detailTask.title}」排入今天`,
          undo: async () => {
            await store.patchTask(
              targetId,
              { dueAtMs: prevDue, planDayYmd: prevPlan },
              { dueAtMs: prevDue, planDayYmd: prevPlan },
            );
            onToast('已撤回排期调整', 'info');
          },
        };
      },
    },
    Boolean(detailTask),
  );

  useAiAction(
    {
      name: 'set_selected_priority',
      title: '提升任务为高优先级',
      description: '将当前选中任务优先级调整为重要且紧急 (P0)，支持一键撤回。',
      requiresApproval: true,
      parameters: {
        type: 'object',
        properties: {
          priority: { type: 'string', enum: ['p0', 'p1', 'p2', 'p3'], description: '目标优先级' },
        },
      },
      handler: async (args) => {
        if (!detailTask) return { summary: '当前未选中任务' };
        const nextPrio = (args.priority as TaskPriority) || 'p0';
        const prevPrio = detailTask.priority;
        const targetId = detailTask.id;
        await store.patchTask(targetId, { priority: nextPrio }, { priority: nextPrio });
        return {
          summary: `已将「${detailTask.title}」设为 ${nextPrio.toUpperCase()}`,
          undo: async () => {
            await store.patchTask(targetId, { priority: prevPrio }, { priority: prevPrio });
            onToast('已恢复原优先级', 'info');
          },
        };
      },
    },
    Boolean(detailTask),
  );

  useAiAction(
    {
      name: 'start_focus_selected',
      title: '开启番茄专注',
      description: '绑定当前选中任务进入番茄专注模式。',
      requiresApproval: false,
      handler: () => {
        if (!detailTask) return { summary: '请先选中一条任务' };
        startFocusForTask(detailTask);
        return { summary: `已进入「${detailTask.title}」番茄专注` };
      },
    },
    Boolean(detailTask),
  );

  useAiAction({
    name: 'switch_list_density',
    title: '切换列表视图密度',
    description: '在经典两行卡片与紧凑单行列表间切换。',
    requiresApproval: false,
    parameters: {
      type: 'object',
      properties: {
        density: { type: 'string', enum: ['classic', 'compact'], description: '视图密度' },
      },
    },
    handler: (args) => {
      const next: ListDensity =
        args.density === 'classic' || args.density === 'compact'
          ? args.density
          : listDensity === 'classic'
            ? 'compact'
            : 'classic';
      setListDensity(next);
      return { summary: `已切换为${next === 'classic' ? '经典视图' : '紧凑视图'}` };
    },
  });

  const sortMenuItems: DropdownMenuItem[] = (Object.keys(SORT_LABELS) as SortKey[]).map((k) => ({
    id: k,
    label: SORT_LABELS[k],
    checked: sort === k,
    onSelect: () => setSort(k),
  }));

  const groupMenuItems: DropdownMenuItem[] = groupOptions.map((g) => ({
    id: g,
    label: groupLabel(g),
    checked: groupBy === g,
    onSelect: () => setGroupBy(g),
  }));

  const moreMenuItems: DropdownMenuItem[] = [
    ...(module === 'tasks' && ctx.list
      ? [
          {
            id: 'rename',
            label: isTeamSpace ? '重命名计划' : '重命名清单',
            icon: <Pencil size={14} />,
            onSelect: () => {
              setTitleDraft(ctx.list!.name);
              setRenamingTitle(true);
            },
          },
        ]
      : []),
    {
      id: 'pdf',
      label: isTeamSpace ? '导出本周团队周报（PDF）' : '导出今日计划（PDF）',
      icon: <Download size={14} />,
      dividerBefore: Boolean(module === 'tasks' && ctx.list),
      onSelect: () =>
        window.open(
          isTeamSpace
            ? `/api/v1/workspaces/${workspace.id}/export/pdf/weekly-report`
            : `/api/v1/workspaces/${workspace.id}/export/pdf/daily-planner?dayYmd=${todayYmd}`,
          '_blank',
          'noopener',
        ),
    },
    {
      id: 'csv',
      label: '导出全部任务（表格）',
      icon: <FileSpreadsheet size={14} />,
      onSelect: () => window.open(`/api/v1/workspaces/${workspace.id}/export/csv`, '_blank', 'noopener'),
    },
    ...(module === 'tasks' && ctx.list && !ctx.list.isSystemAnchor
      ? [
          {
            id: 'del',
            label: isTeamSpace ? '删除计划' : '删除清单',
            icon: <Trash2 size={14} />,
            danger: true,
            dividerBefore: true,
            onSelect: () => deleteList(ctx.list!),
          },
        ]
      : []),
  ];

  const emptyState = () => {
    const map: Record<string, { icon: React.ReactNode; bgCls: string; h: string; p: string }> = {
      today: { icon: <Sun size={30} className="text-amber-500" />, bgCls: 'bg-amber-500/15', h: '今天没有待办任务', p: '所有今天到期与过期的事项都会自动汇总到这里，绝不漏事。' },
      next7: { icon: <CalendarDays size={30} className="text-teal-500" />, bgCls: 'bg-teal-500/15', h: '最近 7 天暂无安排', p: '输入“明天下午3点 开会 #工作”即可快速排入未来一周。' },
      inbox: { icon: <Inbox size={30} className="text-brand" />, bgCls: 'bg-brand-soft', h: '收集箱已清空', p: '随时把临时想到的灵感或琐事丢进收集箱，稍后再归类排期。' },
      all: { icon: <Sparkles size={30} className="text-fg-muted" />, bgCls: 'bg-muted', h: '还没有待办任务', p: '在上方输入一句话并回车即可快速创建。' },
      assigned: { icon: <UserRound size={30} className="text-emerald-500" />, bgCls: 'bg-emerald-500/15', h: '没有分配给你的任务', p: '团队计划中指派给你的任务会集中显示在这里。' },
      teamall: { icon: <LayoutGrid size={30} className="text-brand" />, bgCls: 'bg-brand-soft', h: '团队还没有任务', p: '在上方添加任务，或新建团队计划开始协作。' },
      completed: { icon: <CheckCircle2 size={30} className="text-emerald-500" />, bgCls: 'bg-emerald-500/15', h: '还没有已完成的任务', p: '勾选完成的任务会自动归档在此，随时可回溯。' },
      abandoned: { icon: <Ban size={30} className="text-fg-muted" />, bgCls: 'bg-muted', h: '没有已放弃的任务', p: '决定不再执行的任务可标记为「放弃」，既保持列表清爽又留有记录。' },
    };
    const e = searching
      ? { icon: <Search size={30} className="text-fg-muted" />, bgCls: 'bg-muted', h: '没有找到匹配的任务', p: '支持按标题、备注或 #标签 搜索' }
      : ctx.tag
        ? { icon: <Hash size={30} className="text-brand" />, bgCls: 'bg-brand-soft', h: `标签 #${ctx.tag} 下暂无任务`, p: '在上方输入会自动带上此标签' }
        : map[view] || { icon: <LayoutList size={30} className="text-brand" />, bgCls: 'bg-brand-soft', h: '清单还是空的', p: '在上方添加第一项任务吧。' };
    return (
      <div className="tg-empty">
        <div className={`tg-empty-icon ${e.bgCls}`}>{e.icon}</div>
        <h3>{e.h}</h3>
        <p>{e.p}</p>
      </div>
    );
  };

  const adaptiveNavItems = useMemo(
    () =>
      buildAdaptiveNavItems({
        space,
        lists: spaceLists,
        counts,
        overdueCount,
        memberCount: members.length,
        onOpenMembers: () => openSettings('workspace'),
      }),
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [space, spaceLists, counts, overdueCount, members.length],
  );

  const activeNavId = searching
    ? '__search'
    : module !== 'tasks'
      ? `mod:${module}`
      : `view:${view}`;

  const handleAdaptiveNavChange = useCallback(
    (id: string) => {
      if (id.startsWith('mod:')) {
        selectModule(id.slice(4) as AppModule);
      } else if (id.startsWith('view:')) {
        selectView(id.slice(5) as ViewKey);
      }
    },
    [selectModule, selectView],
  );

  const isCloudOrSso = Boolean(boot.ssoEnabled || boot.mode === 'cloud');

  const brandNode = (
    <div className="flex min-w-0 items-center gap-1.5" data-testid="top-navbar-brand">
      {isCloudOrSso && <TokenyAppSwitcher align="start" />}
      <Link to="/" className="tg-brand min-w-0" title="返回首页">
        <TokenyLogoMark size={22} />
        <span className="tg-brand-name truncate">事格</span>
      </Link>
      {isTeamSpace && (
        <Badge size="sm" tone="success" className="hidden truncate xl:inline-flex">
          团队
        </Badge>
      )}
    </div>
  );

  const compactBrandNode = (
    <Link to="/" className="tg-brand min-w-0 px-1" title="返回首页">
      <TokenyLogoMark size={22} />
      <span className="tg-brand-name truncate">事格</span>
    </Link>
  );

  const searchBoxNode = (
    <div className="tg-search w-full">
      <Search size={14} />
      <input
        ref={searchRef}
        value={query}
        placeholder={isTeamSpace ? `在「${workspace.name}」中搜索任务或 #标签` : '搜索任务或 #标签 (Ctrl+K)'}
        aria-label="搜索任务"
        onChange={(e) => setQuery(e.target.value)}
        onKeyDown={(e) => {
          if (e.key === 'Escape') {
            setQuery('');
            setMobileSearchOpen(false);
            (e.target as HTMLInputElement).blur();
          }
        }}
      />
      {query && (
        <button type="button" className="tg-search-clear" aria-label="清除搜索" onClick={() => setQuery('')}>
          <X size={14} />
        </button>
      )}
    </div>
  );

  const detailPanelElement = (
    <TaskDetailPanel
      key={detailTask?.id || '__empty'}
      task={detailTask}
      lists={spaceLists}
      allTags={spaceTags.map((x) => x.tag)}
      members={members}
      todayYmd={todayYmd}
      store={store}
      onClose={handleCloseDetail}
      onToggleDone={toggleDone}
      onAbandon={toggleAbandon}
      onStartFocus={startFocusForTask}
      onPublish={(t, id) => void publish(t, id)}
      onDelete={removeTask}
    />
  );

  return (
    <div className="tg-app" data-testid="top-navbar">
      <AdaptiveNavigationShell
        breakpoints={{ medium: 600, expanded: 1024 }}
        collapsible
        collapsed={sidebarCollapsed}
        onCollapsedChange={setSidebarCollapsed}
        drawerScope="container"
        brand={brandNode}
        compactBrand={compactBrandNode}
        items={adaptiveNavItems}
        activeId={activeNavId}
        onChange={handleAdaptiveNavChange}
        createLabel="新建任务"
        compactCreatePlacement="fab"
        onCreate={() => setQuickAddOpen(true)}
        topbarLeft={
          isCompact ? (
            isTeamSpace ? (
              <Badge size="sm" tone="success" className="max-w-[96px] truncate">
                {workspace.name}
              </Badge>
            ) : undefined
          ) : (
            <div className="flex min-w-0 flex-1 items-center gap-2.5">
              <div className="w-full min-w-[200px] max-w-[400px]">{searchBoxNode}</div>
              {isTeamSpace && (
                <Badge size="sm" tone="success" className="hidden shrink-0 lg:inline-flex">
                  团队 · {workspace.name}
                </Badge>
              )}
            </div>
          )
        }
        topbarRight={
          <div className="flex items-center gap-1.5">
            {isCompact && (
              <IconButton
                size="sm"
                variant={mobileSearchOpen || searching ? 'soft' : 'ghost'}
                label="搜索任务"
                data-testid="mobile-search-toggle"
                onClick={() => {
                  setMobileSearchOpen((v) => !v);
                  window.setTimeout(() => searchRef.current?.focus(), 60);
                }}
              >
                <Search size={16} />
              </IconButton>
            )}
            {isCompact ? (
              <IconButton
                size="sm"
                variant={aiOpen ? 'soft' : 'ghost'}
                label="AI 助手"
                data-testid="ai-toggle-btn"
                onClick={() => setAiOpen((v) => !v)}
              >
                <Sparkles size={16} />
              </IconButton>
            ) : (
              <Button
                size="sm"
                variant={aiOpen ? 'soft' : 'secondary'}
                leadingIcon={<Sparkles size={13} />}
                data-testid="ai-toggle-btn"
                title="AI 助手：整理群聊纪要、拆解子步骤、规划时间块"
                onClick={() => setAiOpen((v) => !v)}
              >
                <span className="tg-hide-narrow">AI 助手</span>
              </Button>
            )}
            <IconButton
              size="sm"
              data-testid="theme-toggle"
              label={theme === 'dark' ? '切换浅色主题' : '切换深色主题'}
              onClick={onToggleTheme}
            >
              {theme === 'dark' ? <Sun size={16} className="text-amber-400" /> : <Moon size={16} />}
            </IconButton>
            {!isCompact && isCloudOrSso && (
              <span className="hidden md:inline-flex">
                <TokenyCreditsPill quota={quota} loading={quotaLoading} onRefresh={onRefreshQuota} />
              </span>
            )}
            <IconButton size="sm" label="设置" data-testid="settings-btn" onClick={() => openSettings('workspace')}>
              <Settings size={16} />
            </IconButton>
            <TokenyUserMenu
              boot={boot}
              theme={theme}
              onToggleTheme={onToggleTheme}
              onOpenSettings={() => openSettings('workspace')}
              onLogout={onLogout}
              onOpenAuthModal={onOpenAuthModal}
            />
          </div>
        }
        sidebarExtra={({ closeDrawer }) => (
          <SidebarExtras
            space={space}
            module={searching ? 'tasks' : module}
            lists={spaceLists}
            tags={spaceTags}
            view={searching ? ('__search' as ViewKey) : view}
            counts={counts}
            onSelectView={selectView}
            onCreateList={createList}
            onRenameList={(l, name) => void store.updateList(l.id, { name })}
            onDeleteList={deleteList}
            onOpenTemplates={() => openSettings('templates')}
            onDropTask={dropOnView}
            onCloseDrawer={closeDrawer}
          />
        )}
        sidebarFooter={({ closeDrawer }) => (
          <SpaceSwitcher
            embedded
            workspaces={boot.workspaces}
            active={workspace}
            memberCount={members.length}
            onSelect={(id) => {
              closeDrawer();
              onSwitchWorkspace(id);
            }}
            onCreateTeam={() => {
              closeDrawer();
              setNewWsOpen(true);
            }}
          />
        )}
        railFooter={
          <SpaceSwitcher
            compact
            embedded
            workspaces={boot.workspaces}
            active={workspace}
            memberCount={members.length}
            onSelect={onSwitchWorkspace}
            onCreateTeam={() => setNewWsOpen(true)}
          />
        }
        className="h-full min-h-0 flex-1"
      >
        <div className="tg-stage">
          <div className="tg-main">
            {isCompact && (mobileSearchOpen || searching) && (
              <div className="border-b border-line bg-surface px-3.5 py-2" data-testid="mobile-search-bar">
                {searchBoxNode}
              </div>
            )}

            <div className="tg-main-hdr">
            <div className="min-w-0">
              <div className="tg-title-wrap">
                {!searching && module !== 'tasks' && moduleMeta[module].icon}
                {!searching && module === 'tasks' && !ctx.list && !ctx.tag && smartIcon[view]}
                {!searching && module === 'tasks' && ctx.tag && <Hash size={21} className="text-brand" />}
                {!searching &&
                  module === 'tasks' &&
                  ctx.list &&
                  (ctx.list.kind === 'triage' ? (
                    <Inbox size={21} color={ctx.list.colorHex} />
                  ) : ctx.isTeam ? (
                    <Users size={21} color={ctx.list.colorHex} />
                  ) : (
                    <LayoutList size={21} color={ctx.list.colorHex} />
                  ))}

                {renamingTitle && module === 'tasks' && ctx.list ? (
                  <input
                    className="tg-inline-input"
                    style={{ fontSize: 19, fontWeight: 700, height: 34, width: 280 }}
                    autoFocus
                    value={titleDraft}
                    onChange={(e) => setTitleDraft(e.target.value)}
                    onBlur={() => {
                      const n = titleDraft.trim();
                      if (n && n !== ctx.list!.name) void store.updateList(ctx.list!.id, { name: n });
                      setRenamingTitle(false);
                    }}
                    onKeyDown={(e) => {
                      if (e.key === 'Enter') (e.target as HTMLInputElement).blur();
                      if (e.key === 'Escape') setRenamingTitle(false);
                    }}
                  />
                ) : (
                  <h1
                    className="tg-title"
                    onDoubleClick={() => {
                      if (module === 'tasks' && ctx.list) {
                        setTitleDraft(ctx.list.name);
                        setRenamingTitle(true);
                      }
                    }}
                  >
                    {activeTitle}
                  </h1>
                )}

                {!searching && module === 'tasks' && ctx.list && (
                  <Badge size="sm" tone={ctx.isTeam ? 'success' : 'info'}>
                    {ctx.isTeam ? `团队 · ${members.length} 位成员` : '仅自己可见'}
                  </Badge>
                )}
              </div>

              {!searching && module !== 'tasks' && <div className="tg-subtitle">{moduleMeta[module].sub}</div>}
              {!searching && module === 'tasks' && view === 'today' && <div className="tg-subtitle">{formatLongDate(today)}</div>}
              {searching && <div className="tg-subtitle">共找到 {visibleTasks.length} 项匹配任务</div>}
            </div>

            {!searching && module === 'tasks' && (
              <div className="tg-toolbar">
                {allowedModes.length > 1 && (
                  <Segmented
                    size="sm"
                    ariaLabel="任务展示模式"
                    value={effectiveMode}
                    onValueChange={(next) => setMode(next as ViewMode)}
                    options={[
                      { value: 'list', label: '列表', icon: <Rows3 size={13} />, testId: 'mode-list' },
                      { value: 'board', label: '看板', icon: <Columns3 size={13} />, testId: 'mode-board' },
                    ]}
                  />
                )}

                {effectiveMode === 'list' && (
                  <Segmented
                    size="sm"
                    ariaLabel="列表视图密度"
                    value={listDensity}
                    onValueChange={(next) => setListDensity(next as ListDensity)}
                    options={[
                      { value: 'classic', label: '经典', icon: <Rows2 size={13} />, testId: 'density-classic' },
                      { value: 'compact', label: '紧凑', icon: <AlignJustify size={13} />, testId: 'density-compact' },
                    ]}
                  />
                )}

                {effectiveMode === 'list' && !ctx.isArchive && (
                  <DropdownMenu
                    align="end"
                    items={sortMenuItems}
                    trigger={
                      isCompact ? (
                        <IconButton
                          size="sm"
                          variant={sort === 'default' ? 'ghost' : 'soft'}
                          label={sort === 'default' ? '排序' : `排序：${SORT_LABELS[sort]}`}
                        >
                          <ArrowUpDown size={15} />
                        </IconButton>
                      ) : (
                        <Button variant="ghost" size="sm" leadingIcon={<ArrowUpDown size={13} />}>
                          {sort === 'default' ? '排序' : SORT_LABELS[sort]}
                        </Button>
                      )
                    }
                  />
                )}

                {effectiveMode === 'board' && (
                  <DropdownMenu
                    align="end"
                    items={groupMenuItems}
                    trigger={
                      <Button variant="ghost" size="sm" leadingIcon={<Columns3 size={13} />}>
                        {groupLabel(groupBy)}
                      </Button>
                    }
                  />
                )}

                {!isCompact && (
                  <IconButton
                    size="sm"
                    variant={showDetailPane ? 'soft' : 'ghost'}
                    label={showDetailPane ? '收起右侧详情栏' : '展开右侧详情栏'}
                    data-testid="detail-toggle-btn"
                    onClick={handleToggleDetailButton}
                  >
                    <PanelRight size={16} />
                  </IconButton>
                )}

                <DropdownMenu
                  align="end"
                  items={moreMenuItems}
                  trigger={
                    <IconButton size="sm" label="更多操作">
                      <MoreHorizontal size={16} />
                    </IconButton>
                  }
                />
              </div>
            )}
          </div>

          <AiApprovalBar testId="ai-approval-bar" className="mx-6 mb-2 shrink-0" />

          <div
            className={`tg-content tk-scrollbar${!searching && module === 'tasks' && effectiveMode === 'board' ? ' board' : ''}${
              !searching && (module === 'calendar' || module === 'matrix' || module === 'notes') ? ' full' : ''
            }`}
          >
            {loading && tasks.length === 0 ? (
              <div className="tg-loading">
                <Loader2 size={16} className="animate-spin" /> 正在加载…
              </div>
            ) : !searching && module === 'calendar' ? (
              <CalendarView
                tasks={spaceAllTasks}
                timeblocks={timeblocks}
                todayYmd={todayYmd}
                selectedId={selectedId}
                onSelect={handleSelectTask}
                onMoveTask={calendarMove}
                onQuickAdd={calendarQuickAdd}
                onCreateBlock={(t, st, dur, dy) => void store.createBlock(t, st, dur, dy)}
                onMoveBlock={(b, st, dy) => void store.moveBlock(b, st, dy)}
                onResizeBlock={(b, et) => void store.resizeBlock(b, et)}
                onDeleteBlock={(id) => void store.deleteBlock(id)}
                onAutoSchedule={() => void store.autoSchedule()}
              />
            ) : !searching && module === 'matrix' ? (
              <MatrixView
                tasks={spaceAllTasks}
                lists={spaceLists}
                members={members}
                todayYmd={todayYmd}
                selectedId={selectedId}
                onSelect={handleSelectTask}
                onToggleDone={toggleDone}
                onChangePriority={(t, p) => void store.patchTask(t.id, { priority: p }, { priority: p })}
                onQuickAdd={matrixQuickAdd}
                onStartFocus={startFocusForTask}
              />
            ) : !searching && module === 'focus' ? (
              <FocusView
                workspaceId={workspace.id}
                tasks={spaceAllTasks}
                initialTaskId={focusTaskId}
                onLogged={() => void store.reload()}
                onToast={onToast}
              />
            ) : !searching && module === 'habits' ? (
              <HabitsView workspaceId={workspace.id} onToast={onToast} />
            ) : !searching && module === 'notes' ? (
              <StickyNotesView
                workspaceId={workspace.id}
                isTeamSpace={isTeamSpace}
                onConvertToTask={async (title, notesMd) => {
                  const targetList = isTeamSpace ? firstTeamList?.id : inbox?.id;
                  const created = await store.addTask({
                    quickInput: title,
                    listId: targetList,
                    assigneeUserId: isTeamSpace ? meId : undefined,
                  });
                  if (created) {
                    if (notesMd.trim()) {
                      void store.patchTask(created.id, { notesMd }, { notesMd });
                    }
                    onToast(`已将「${title}」转为${isTeamSpace ? '团队任务' : '收集箱任务'}`, 'success');
                  }
                }}
                onToast={onToast}
              />
            ) : !searching && module === 'summary' ? (
              <SummaryView
                workspaceId={workspace.id}
                workspaceName={workspace.name}
                space={space}
                tasks={spaceAllTasks}
                lists={spaceLists}
                todayYmd={todayYmd}
                onToast={onToast}
              />
            ) : effectiveMode === 'board' ? (
              <BoardView
                columns={buildColumns(groupBy, visibleTasks, spaceLists, members)}
                lists={spaceLists}
                members={members}
                showListName={!ctx.list && groupBy !== 'list'}
                selectedId={selectedId}
                onSelect={handleSelectTask}
                onToggleDone={toggleDone}
                onToggleImportant={toggleImportant}
                onMove={boardMove}
                onQuickAdd={boardQuickAdd}
              />
            ) : (
              <>
                {!searching && !ctx.isArchive && (
                  <AddTaskBar
                    key={view}
                    placeholder={
                      view === 'today'
                        ? '添加任务到「今天」，支持“明天下午3点 报销 #财务 !高”'
                        : view === 'inbox'
                          ? '添加任务到「收集箱」，支持日期、#标签 与 !优先级 自动识别'
                          : view === 'assigned'
                            ? '添加分配给我的任务'
                            : ctx.tag
                              ? `添加带 #${ctx.tag} 的任务`
                              : ctx.list
                                ? `添加任务到「${ctx.list.name}」`
                                : '添加任务，回车保存'
                    }
                    defaultMyDay={!isTeamSpace && view === 'today'}
                    hideMyDay={isTeamSpace || view === 'today'}
                    onAdd={addFromBar}
                  />
                )}
                <TaskListView
                  tasks={visibleTasks}
                  lists={spaceLists}
                  members={members}
                  todayYmd={todayYmd}
                  selectedId={detailTask?.id || null}
                  density={listDensity}
                  showListName={searching || !ctx.list}
                  groupByDay={!searching && (view === 'today' || view === 'next7') && sort === 'default'}
                  archiveMode={!searching && ctx.isArchive}
                  empty={emptyState()}
                  onSelect={handleSelectTask}
                  onToggleDone={toggleDone}
                  onStartFocus={startFocusForTask}
                  onSelectTag={(tg) => selectView(`tag:${tg}`)}
                />
              </>
            )}
          </div>
          </div>

          {/* Wide desktop (>= 1280px): Permanent docked Detail Panel */}
          {showDetailPane && isWideScreen && detailPanelElement}

          {/* Medium / Narrow Desktop (600-1279px): Container-scoped right Drawer */}
          {!isWideScreen && !isCompact && (
            <Drawer
              open={showDetailPane && Boolean(detailTask)}
              onClose={handleCloseDetail}
              side="right"
              size="md"
              contained
              title="任务详情"
              bodyClassName="p-0 overflow-hidden flex flex-col"
              testId="detail-contained-drawer"
            >
              {detailPanelElement}
            </Drawer>
          )}

          {/* Compact Mobile (< 600px): Swipe-down BottomSheet via AdaptiveSheet */}
          {isCompact && (
            <AdaptiveSheet
              open={showDetailPane && Boolean(detailTask)}
              onOpenChange={(next) => {
                if (!next) handleCloseDetail();
              }}
              presentation="sheet"
              height="full"
              title="任务详情"
              bodyClassName="p-0 overflow-hidden flex flex-col"
              testId="detail-mobile-sheet"
            >
              {detailPanelElement}
            </AdaptiveSheet>
          )}

          {/* Wide desktop (>= 1280px): Docked 380px AI Panel */}
          {aiOpen && isWideScreen && (
            <div className="tg-ai-drawer">
              <AIPanel
                workspaceId={workspace.id}
                spaceKind={space}
                selectedTask={detailTask}
                quota={quota}
                onRefreshQuota={onRefreshQuota}
                onApplied={() => void store.reload()}
                onClose={() => setAiOpen(false)}
                onToast={onToast}
              />
            </div>
          )}

          {/* Medium / Narrow Desktop (600-1279px): Container-scoped AI Drawer */}
          {!isWideScreen && !isCompact && (
            <Drawer
              open={aiOpen}
              onClose={() => setAiOpen(false)}
              side="right"
              size="md"
              contained
              title="Tokeny AI 助手"
              bodyClassName="p-0 overflow-hidden flex flex-col"
              testId="ai-contained-drawer"
            >
              <AIPanel
                hideHeader
                workspaceId={workspace.id}
                spaceKind={space}
                selectedTask={detailTask}
                quota={quota}
                onRefreshQuota={onRefreshQuota}
                onApplied={() => void store.reload()}
                onClose={() => setAiOpen(false)}
                onToast={onToast}
              />
            </Drawer>
          )}

          {/* Compact Mobile (< 600px): Full-height Swipeable AI BottomSheet */}
          {isCompact && (
            <AdaptiveSheet
              open={aiOpen}
              onOpenChange={setAiOpen}
              presentation="sheet"
              height="full"
              title="Tokeny AI 助手"
              bodyClassName="p-0 overflow-hidden flex flex-col"
              testId="ai-mobile-sheet"
            >
              <AIPanel
                hideHeader
                workspaceId={workspace.id}
                spaceKind={space}
                selectedTask={detailTask}
                quota={quota}
                onRefreshQuota={onRefreshQuota}
                onApplied={() => void store.reload()}
                onClose={() => setAiOpen(false)}
                onToast={onToast}
              />
            </AdaptiveSheet>
          )}
        </div>
      </AdaptiveNavigationShell>

      {/* Quick-Add AdaptiveSheet (triggered by Sidebar / Rail / Mobile FAB "+ 新建任务") */}
      <AdaptiveSheet
        open={quickAddOpen}
        onOpenChange={setQuickAddOpen}
        title="快速新建任务"
        description="支持自然语言识别日期、时长、#标签与 !优先级，例如“明天下午3点 评审方案 ~45m #工作 !p1”。"
        size="md"
        height="auto"
        testId="quick-add-sheet"
      >
        <AddTaskBar
          key={`sheet-${view}`}
          placeholder="输入任务标题，回车或点击添加…"
          defaultMyDay={!isTeamSpace && view === 'today'}
          hideMyDay={isTeamSpace}
          onAdd={async (text, opts) => {
            const ok = await addFromBar(text, opts);
            if (ok) setQuickAddOpen(false);
            return ok;
          }}
        />
      </AdaptiveSheet>

      <SettingsDialog
        open={settingsOpen}
        tab={settingsTab}
        onTabChange={setSettingsTab}
        onClose={() => setSettingsOpen(false)}
        boot={boot}
        workspace={workspace}
        members={members}
        lists={lists}
        tasks={tasks}
        todayYmd={todayYmd}
        onDataChanged={() => {
          void store.reload();
          void onRefreshBoot();
        }}
        onTeamCreated={async (ws) => {
          await onRefreshBoot();
          setParams({ ws: ws.id, settings: 'workspace' }, { replace: false });
        }}
        onWorkspaceLeft={async (leftName) => {
          setSettingsOpen(false);
          await onRefreshBoot();
          const fallback =
            boot.workspaces.find((w) => w.kind === 'personal') ||
            boot.workspaces.find((w) => w.id !== workspace.id);
          if (fallback) {
            setParams({ ws: fallback.id }, { replace: true });
          } else {
            setParams({}, { replace: true });
          }
          onToast(`已退出团队「${leftName}」`, 'info');
        }}
        onTemplateCreated={(listId) => {
          setSettingsOpen(false);
          void store.reload().then(() => selectView(`list:${listId}`));
        }}
        onToast={onToast}
      />

      <AdaptiveSheet
        open={newWsOpen}
        onOpenChange={setNewWsOpen}
        title="新建团队空间"
        description="创建后即可邀请成员共同推进团队计划；您的个人空间始终保持独立私有。"
        size="sm"
        height="auto"
        testId="new-team-sheet"
        footer={
          <>
            <Button variant="secondary" size="sm" onClick={() => setNewWsOpen(false)}>
              取消
            </Button>
            <Button
              variant="primary"
              size="sm"
              loading={newWsBusy}
              disabled={!newWsName.trim()}
              onClick={() => void createWorkspace()}
            >
              创建团队
            </Button>
          </>
        }
      >
        <form
          onSubmit={(e) => {
            e.preventDefault();
            void createWorkspace();
          }}
        >
          <Input
            label="团队名称"
            wrapperClassName="w-full"
            required
            autoFocus
            value={newWsName}
            maxLength={60}
            placeholder="例如：产品研发部"
            onChange={(e) => setNewWsName(e.target.value)}
          />
        </form>
      </AdaptiveSheet>

      {confirmState && (
        <ConfirmDialog
          open
          danger
          title={
            confirmState.kind === 'delete-task'
              ? '确定彻底删除此任务？'
              : `删除${isTeamSpace ? '计划' : '清单'}「${confirmState.list.name}」？`
          }
          message={
            confirmState.kind === 'delete-task'
              ? `任务「${confirmState.task.title}」删除后不可恢复。如果只是暂不打算执行，也可点击底部「放弃任务」保留归档记录。`
              : `删除后，该${isTeamSpace ? '计划' : '清单'}下的任务将一并归档移除。`
          }
          confirmLabel="确认删除"
          onClose={() => setConfirmState(null)}
          onConfirm={() => {
            if (confirmState.kind === 'delete-task') {
              if (selectedId === confirmState.task.id) selectTask(null);
              void store.deleteTask(confirmState.task.id);
              onToast('任务已删除', 'info');
            } else {
              const l = confirmState.list;
              void store.updateList(l.id, { isArchived: true });
              if (view === `list:${l.id}`) selectView(defaultView);
              onToast(`${isTeamSpace ? '计划' : '清单'}已删除`, 'info');
            }
          }}
        />
      )}
    </div>
  );
};

export default TaskApp;
