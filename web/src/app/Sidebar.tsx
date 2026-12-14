// Adaptive navigation builders & sidebar extra sections (Custom Lists, #Tags, Archive)
// Integrates directly with @tokeny/ui AdaptiveNavigationShell across Desktop / Tablet / Mobile.
import React, { useState } from 'react';
import {
  DropdownMenu,
  IconButton,
  isImeComposing,
  type AdaptiveNavItem,
  type DropdownMenuItem,
} from '@tokeny/ui';
import {
  Archive,
  Ban,
  CalendarDays,
  CalendarRange,
  CheckCircle2,
  ChevronDown,
  ChevronRight,
  FileBarChart2,
  Flame,
  Hash,
  Inbox,
  Layers,
  LayoutGrid,
  LayoutTemplate,
  List,
  ListTodo,
  Lock,
  MoreHorizontal,
  Pencil,
  Plus,
  StickyNote,
  Sun,
  Timer,
  Trash2,
  UserRound,
  Users,
  UsersRound,
} from 'lucide-react';
import type { ListItem } from '../types';
import {
  ARCHIVE_VIEWS,
  SMART_VIEWS,
  type AppModule,
  type SmartViewKey,
  type SpaceKind,
  type ViewKey,
} from './model';

const MODULE_ICONS: Record<AppModule, React.ReactNode> = {
  tasks: <ListTodo size={16} strokeWidth={1.85} />,
  calendar: <CalendarRange size={16} strokeWidth={1.85} />,
  matrix: <LayoutGrid size={16} strokeWidth={1.85} />,
  focus: <Timer size={16} strokeWidth={1.85} />,
  habits: <Flame size={16} strokeWidth={1.85} />,
  notes: <StickyNote size={16} strokeWidth={1.85} />,
  summary: <FileBarChart2 size={16} strokeWidth={1.85} />,
};

const SMART_ICONS: Record<SmartViewKey, React.ReactNode> = {
  today: <Sun size={16} strokeWidth={1.85} />,
  next7: <CalendarDays size={16} strokeWidth={1.85} />,
  inbox: <Inbox size={16} strokeWidth={1.85} />,
  all: <Layers size={16} strokeWidth={1.85} />,
  assigned: <UserRound size={16} strokeWidth={1.85} />,
  teamall: <ListTodo size={16} strokeWidth={1.85} />,
  completed: <CheckCircle2 size={15} strokeWidth={1.85} />,
  abandoned: <Ban size={15} strokeWidth={1.85} />,
};

export interface BuildAdaptiveNavParams {
  space: SpaceKind;
  lists: ListItem[];
  counts: Record<string, number>;
  overdueCount: number;
  memberCount: number;
  onOpenMembers: () => void;
}

/**
 * Builds the unified AdaptiveNavItem list consumed by @tokeny/ui AdaptiveNavigationShell:
 * - Expanded (>= 1024px): Full 240px sidebar with primary views + grouped planning/collab tools
 * - Medium (600-1023px) & collapsed desktop: 76px Material 3 NavigationRail
 * - Compact (< 600px): Material 3 BottomNavigationBar (4 pinned primary tabs + automatic "更多" Drawer)
 */
export function buildAdaptiveNavItems({
  space,
  lists,
  counts,
  overdueCount,
  memberCount,
  onOpenMembers,
}: BuildAdaptiveNavParams): AdaptiveNavItem[] {
  const isTeam = space === 'team';
  const triage = isTeam ? lists.find((l) => l.kind === 'triage') : undefined;
  const toolGroup = isTeam ? '协作视图' : '规划与专注';

  const primary: AdaptiveNavItem[] = isTeam
    ? [
        {
          id: 'view:assigned',
          label: '分配给我',
          shortLabel: '我的',
          icon: SMART_ICONS.assigned,
          badge: counts.assigned || undefined,
          showInBottomBar: true,
          showInRail: true,
          testId: 'nav-view-assigned',
        },
        {
          id: 'view:teamall',
          label: '全部任务',
          shortLabel: '全部',
          icon: SMART_ICONS.teamall,
          badge: counts.teamall || undefined,
          showInBottomBar: true,
          showInRail: true,
          testId: 'nav-view-teamall',
        },
        ...(triage
          ? [
              {
                id: `view:list:${triage.id}`,
                label: triage.name,
                shortLabel: '待认领',
                icon: SMART_ICONS.inbox,
                badge: counts[`list:${triage.id}`] || undefined,
                showInBottomBar: false,
                showInRail: true,
                testId: 'nav-view-triage',
              },
            ]
          : []),
        {
          id: 'action:members',
          label: '成员',
          shortLabel: '成员',
          icon: <UsersRound size={16} strokeWidth={1.85} />,
          badge: memberCount || undefined,
          onClick: onOpenMembers,
          showInBottomBar: false,
          showInRail: true,
          testId: 'nav-action-members',
        },
      ]
    : [
        {
          id: 'view:today',
          label: '今天',
          shortLabel: '今天',
          icon: SMART_ICONS.today,
          badge: counts.today || undefined,
          badgeTone: overdueCount > 0 ? 'danger' : 'brand',
          showInBottomBar: true,
          showInRail: true,
          testId: 'nav-view-today',
        },
        {
          id: 'view:next7',
          label: '最近 7 天',
          shortLabel: '近7天',
          icon: SMART_ICONS.next7,
          badge: counts.next7 || undefined,
          showInBottomBar: true,
          showInRail: true,
          testId: 'nav-view-next7',
        },
        {
          id: 'view:inbox',
          label: '收集箱',
          shortLabel: '收集箱',
          icon: SMART_ICONS.inbox,
          badge: counts.inbox || undefined,
          showInBottomBar: false,
          showInRail: true,
          testId: 'nav-view-inbox',
        },
        {
          id: 'view:all',
          label: '所有',
          shortLabel: '所有',
          icon: SMART_ICONS.all,
          badge: counts.all || undefined,
          showInBottomBar: false,
          showInRail: false,
          testId: 'nav-view-all',
        },
      ];

  const tools: AdaptiveNavItem[] = [
    {
      id: 'mod:calendar',
      label: '日历',
      shortLabel: '日历',
      icon: MODULE_ICONS.calendar,
      group: toolGroup,
      showInBottomBar: true,
      showInRail: true,
      testId: 'nav-mod-calendar',
    },
    {
      id: 'mod:notes',
      label: '随手贴',
      shortLabel: '便签',
      icon: MODULE_ICONS.notes,
      group: toolGroup,
      showInBottomBar: true,
      showInRail: true,
      testId: 'nav-mod-notes',
    },
    {
      id: 'mod:matrix',
      label: '四象限',
      shortLabel: '四象限',
      icon: MODULE_ICONS.matrix,
      group: toolGroup,
      showInBottomBar: true,
      showInRail: true,
      testId: 'nav-mod-matrix',
    },
    {
      id: 'mod:focus',
      label: '番茄专注',
      shortLabel: '专注',
      icon: MODULE_ICONS.focus,
      group: toolGroup,
      showInBottomBar: true,
      showInRail: true,
      testId: 'nav-mod-focus',
    },
    ...(!isTeam
      ? [
          {
            id: 'mod:habits',
            label: '习惯打卡',
            shortLabel: '习惯',
            icon: MODULE_ICONS.habits,
            group: toolGroup,
            showInBottomBar: true,
            showInRail: true,
            testId: 'nav-mod-habits',
          },
        ]
      : []),
    {
      id: 'mod:summary',
      label: '任务摘要',
      shortLabel: '摘要',
      icon: MODULE_ICONS.summary,
      group: toolGroup,
      showInBottomBar: true,
      showInRail: true,
      testId: 'nav-mod-summary',
    },
  ];

  return [...primary, ...tools];
}

interface SidebarExtrasProps {
  space: SpaceKind;
  module: AppModule;
  lists: ListItem[];
  tags: { tag: string; count: number }[];
  view: ViewKey;
  counts: Record<string, number>;
  onSelectView: (v: ViewKey) => void;
  onCreateList: (name: string, kind: 'personal' | 'team') => Promise<void>;
  onRenameList: (list: ListItem, name: string) => void;
  onDeleteList: (list: ListItem) => void;
  onOpenTemplates: () => void;
  onDropTask: (target: ViewKey, taskId: string) => void;
  onCloseDrawer?: () => void;
}

export const SidebarExtras: React.FC<SidebarExtrasProps> = ({
  space,
  module,
  lists,
  tags,
  view,
  counts,
  onSelectView,
  onCreateList,
  onRenameList,
  onDeleteList,
  onOpenTemplates,
  onDropTask,
  onCloseDrawer,
}) => {
  const [creating, setCreating] = useState(false);
  const [newName, setNewName] = useState('');
  const [renaming, setRenaming] = useState<string | null>(null);
  const [renameText, setRenameText] = useState('');
  const renameInputRef = React.useRef<HTMLInputElement | null>(null);
  const renameOpenedAtRef = React.useRef(0);

  React.useEffect(() => {
    if (!renaming) return;
    renameOpenedAtRef.current = performance.now();
    const t = window.setTimeout(() => {
      renameInputRef.current?.focus();
      renameInputRef.current?.select();
    }, 30);
    return () => window.clearTimeout(t);
  }, [renaming]);
  const [dropOver, setDropOver] = useState<string | null>(null);
  const [tagsExpanded, setTagsExpanded] = useState(true);
  const [archiveExpanded, setArchiveExpanded] = useState(false);

  const isTeam = space === 'team';
  const myLists = isTeam
    ? lists.filter((l) => l.visibility === 'team' && l.kind !== 'triage')
    : lists.filter((l) => l.visibility === 'private' && l.kind !== 'inbox');
  const listKind: 'personal' | 'team' = isTeam ? 'team' : 'personal';

  const pickView = (v: ViewKey) => {
    onSelectView(v);
    onCloseDrawer?.();
  };

  const submitNew = async () => {
    const name = newName.trim();
    setCreating(false);
    setNewName('');
    if (name) {
      await onCreateList(name, listKind);
      onCloseDrawer?.();
    }
  };

  const dropProps = (key: ViewKey) => ({
    onDragOver: (e: React.DragEvent) => {
      if (e.dataTransfer.types.includes('text/tg-task')) {
        e.preventDefault();
        e.dataTransfer.dropEffect = 'move';
        if (dropOver !== key) setDropOver(key);
      }
    },
    onDragLeave: () => setDropOver((d) => (d === key ? null : d)),
    onDrop: (e: React.DragEvent) => {
      const id = e.dataTransfer.getData('text/tg-task');
      setDropOver(null);
      if (id) {
        e.preventDefault();
        onDropTask(key, id);
      }
    },
  });

  const renderList = (l: ListItem) => {
    const key: ViewKey = `list:${l.id}`;
    if (renaming === l.id) {
      const commitRename = () => {
        const next = renameText.trim();
        if (next && next !== l.name) onRenameList(l, next);
        setRenaming(null);
      };
      return (
        <div key={l.id} className="py-0.5">
          <input
            ref={renameInputRef}
            data-testid="sidebar-list-rename-input"
            className="tg-inline-input"
            autoFocus
            value={renameText}
            maxLength={60}
            onChange={(e) => setRenameText(e.target.value)}
            onBlur={() => {
              if (performance.now() - renameOpenedAtRef.current < 160) {
                window.setTimeout(() => {
                  renameInputRef.current?.focus();
                  renameInputRef.current?.select();
                }, 0);
                return;
              }
              commitRename();
            }}
            onKeyDown={(e) => {
              if (isImeComposing(e)) return;
              if (e.key === 'Enter') {
                e.preventDefault();
                commitRename();
              }
              if (e.key === 'Escape') {
                e.preventDefault();
                setRenaming(null);
              }
            }}
          />
        </div>
      );
    }
    const isActive = module === 'tasks' && view === key;
    const listMenuItems: DropdownMenuItem[] = [
      {
        id: 'rename',
        label: isTeam ? '重命名计划' : '重命名清单',
        icon: <Pencil size={14} />,
        onSelect: () => {
          setRenameText(l.name);
          setRenaming(l.id);
        },
      },
      ...(!l.isSystemAnchor
        ? [
            {
              id: 'delete',
              label: isTeam ? '删除计划' : '删除清单',
              icon: <Trash2 size={14} />,
              danger: true,
              dividerBefore: true,
              onSelect: () => onDeleteList(l),
            },
          ]
        : []),
    ];

    return (
      <div
        key={l.id}
        className={`tg-nav-item${isActive ? ' active' : ''}${dropOver === key ? ' drop-target' : ''}`}
        role="button"
        tabIndex={0}
        onClick={() => pickView(key)}
        onKeyDown={(e) => {
          if (e.key === 'Enter' || e.key === ' ') {
            e.preventDefault();
            pickView(key);
          }
        }}
        {...dropProps(key)}
      >
        <span className="tg-list-dot">
          <span
            className="h-2 w-2 rounded-full"
            style={{ backgroundColor: l.colorHex || 'var(--tg-accent)' }}
          />
        </span>
        <span className="tg-nav-label">{l.name}</span>
        <span className="tg-nav-count">{counts[key] || ''}</span>
        <span className="tg-nav-more" onClick={(e) => e.stopPropagation()} onKeyDown={(e) => e.stopPropagation()}>
          <DropdownMenu
            align="end"
            items={listMenuItems}
            trigger={
              <span className="tg-icon-btn sm" role="button" tabIndex={0} aria-label="列表操作">
                <MoreHorizontal size={14} />
              </span>
            }
          />
        </span>
      </div>
    );
  };

  const newListMenuItems: DropdownMenuItem[] = [
    {
      id: 'blank',
      label: isTeam ? '空白团队计划' : '空白清单',
      icon: isTeam ? <Users size={14} /> : <List size={14} />,
      onSelect: () => setCreating(true),
    },
    {
      id: 'tpl',
      label: '从模板创建…',
      icon: <LayoutTemplate size={14} />,
      onSelect: () => {
        onCloseDrawer?.();
        onOpenTemplates();
      },
    },
  ];

  return (
    <div className="space-y-3" data-testid="sidebar-extras">
      {/* Custom Lists / Team Plans */}
      <div>
        <div className="tg-side-section-hdr">
          <span className="inline-flex items-center gap-1.5">
            {isTeam ? <Users size={11} /> : <Lock size={11} />} {isTeam ? '团队计划' : '我的清单'}
          </span>
          <IconButton
            size="sm"
            className="h-6 w-6"
            label={isTeam ? '新建团队计划' : '新建清单'}
            onClick={() => setCreating(true)}
          >
            <Plus size={14} />
          </IconButton>
        </div>
        {myLists.map((l) => renderList(l))}
        {myLists.length === 0 && !creating && (
          <div className="px-2.5 py-1 text-xs text-fg-dim">
            {isTeam ? '还没有团队计划' : '还没有自定义清单'}
          </div>
        )}
        {creating && (
          <input
            className="tg-inline-input"
            autoFocus
            placeholder={isTeam ? '计划名称，回车创建' : '清单名称，回车创建'}
            value={newName}
            onChange={(e) => setNewName(e.target.value)}
            onBlur={() => void submitNew()}
            onKeyDown={(e) => {
              if (isImeComposing(e)) return;
              if (e.key === 'Enter') void submitNew();
              if (e.key === 'Escape') {
                setCreating(false);
                setNewName('');
              }
            }}
          />
        )}
      </div>

      {/* #Tags cross-list filter */}
      <div>
        <div
          className="tg-side-section-hdr cursor-pointer"
          onClick={() => setTagsExpanded((v) => !v)}
          role="button"
        >
          <span className="inline-flex items-center gap-1">
            {tagsExpanded ? <ChevronDown size={12} /> : <ChevronRight size={12} />}
            <Hash size={11} /> 标签
          </span>
          {tags.length > 0 && <span>{tags.length}</span>}
        </div>
        {tagsExpanded &&
          (tags.length === 0 ? (
            <div className="px-2.5 py-0.5 text-xs text-fg-dim">在任务中添加 #标签 即可在此筛选</div>
          ) : (
            tags.map(({ tag, count }) => {
              const key: ViewKey = `tag:${tag}`;
              const isActive = module === 'tasks' && view === key;
              return (
                <button
                  key={tag}
                  type="button"
                  className={`tg-nav-item compact${isActive ? ' active' : ''}${dropOver === key ? ' drop-target' : ''}`}
                  onClick={() => pickView(key)}
                  {...dropProps(key)}
                >
                  <span className="tg-list-dot">
                    <Hash size={14} strokeWidth={1.85} />
                  </span>
                  <span className="tg-nav-label">{tag}</span>
                  <span className="tg-nav-count">{count || ''}</span>
                </button>
              );
            })
          ))}
      </div>

      {/* Completed & Abandoned archive */}
      <div>
        <div
          className="tg-side-section-hdr cursor-pointer"
          onClick={() => setArchiveExpanded((v) => !v)}
          role="button"
        >
          <span className="inline-flex items-center gap-1">
            {archiveExpanded || view === 'completed' || view === 'abandoned' ? (
              <ChevronDown size={12} />
            ) : (
              <ChevronRight size={12} />
            )}
            <Archive size={11} /> 已完成与放弃
          </span>
        </div>
        {(archiveExpanded || view === 'completed' || view === 'abandoned') &&
          ARCHIVE_VIEWS.map((k) => {
            const sv = SMART_VIEWS.find((s) => s.key === k)!;
            const isActive = module === 'tasks' && view === k;
            return (
              <button
                key={k}
                type="button"
                className={`tg-nav-item compact${isActive ? ' active' : ''}`}
                onClick={() => pickView(k)}
              >
                <span className="tg-list-dot">{SMART_ICONS[k]}</span>
                <span className="tg-nav-label">{sv.label}</span>
                <span className="tg-nav-count">{counts[k] || ''}</span>
              </button>
            );
          })}
      </div>

      <DropdownMenu
        align="start"
        items={newListMenuItems}
        trigger={
          <button type="button" className="tg-side-newlist mt-1">
            <Plus size={15} /> {isTeam ? '新建计划' : '新建清单'}
          </button>
        }
      />
    </div>
  );
};
