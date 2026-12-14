// Dual-density task list: Classic airy two-line cards × Compact aligned single-line sheet
import React, { useState } from 'react';
import {
  Ban,
  Check,
  ChevronDown,
  ChevronRight,
  FileText,
  Link2,
  ListChecks,
  Repeat,
  RotateCcw,
  Timer,
} from 'lucide-react';
import type { ListItem, TaskItem, TaskPriority, WorkspaceMember } from '../types';
import {
  didaDayBucket,
  formatDue,
  isAbandoned,
  isDone,
  memberName,
  PRIORITY_META,
  STATUS_META,
  type ListDensity,
} from './model';
import { Avatar } from './ui';

const PRIO_RING: Partial<Record<TaskPriority, string>> = {
  p0: '#ef4444',
  p1: '#f59e0b',
};

interface RowProps {
  task: TaskItem;
  list?: ListItem;
  members: WorkspaceMember[];
  todayYmd: number;
  selected: boolean;
  density: ListDensity;
  showListCol?: boolean;
  onSelect: (t: TaskItem) => void;
  onToggleDone: (t: TaskItem) => void;
  onStartFocus?: (t: TaskItem) => void;
  onSelectTag?: (tag: string) => void;
}

export const TaskRow: React.FC<RowProps> = ({
  task,
  list,
  members,
  todayYmd,
  selected,
  density,
  showListCol,
  onSelect,
  onToggleDone,
  onStartFocus,
  onSelectTag,
}) => {
  const [dragging, setDragging] = useState(false);
  const done = isDone(task);
  const abandoned = isAbandoned(task);
  const due = formatDue(task, todayYmd);
  const steps = task.checklists || [];
  const stepsDone = steps.filter((c) => c.isChecked).length;
  const assignee = task.assigneeUserId ? memberName(members, task.assigneeUserId) : '';
  const tags = task.tags || [];
  const borderColor = done ? undefined : PRIO_RING[task.priority];
  const isCompact = density === 'compact';

  const hasSubRow =
    Boolean(list) ||
    task.status === 'doing' ||
    task.status === 'blocked' ||
    task.status === 'triage' ||
    abandoned ||
    steps.length > 0 ||
    task.actualFocusMin > 0 ||
    Boolean(task.recurrenceExpr) ||
    Boolean(task.notesMd.trim()) ||
    Boolean(task.phasegridBadge) ||
    tags.length > 0;

  return (
    <div
      className={`tg-row${isCompact ? ' compact' : ''}${selected ? ' selected' : ''}${done ? ' done' : ''}${abandoned ? ' abandoned' : ''}${dragging ? ' dragging' : ''}`}
      onClick={() => onSelect(task)}
      draggable
      onDragStart={(e) => {
        e.dataTransfer.setData('text/tg-task', task.id);
        e.dataTransfer.effectAllowed = 'move';
        setDragging(true);
      }}
      onDragEnd={() => setDragging(false)}
      role="button"
      tabIndex={0}
      onKeyDown={(e) => {
        if (e.key === 'Enter') onSelect(task);
      }}
    >
      {/* Left Checkbox */}
      <button
        type="button"
        className={`tg-check${task.status === 'done' ? ' on' : ''}${abandoned ? ' abandoned' : ''}`}
        style={borderColor ? { borderColor } : undefined}
        aria-label={done ? '恢复为待办' : '标记为已完成'}
        title={
          abandoned
            ? '已放弃（点击恢复为待办）'
            : done
              ? '已完成（点击恢复为待办）'
              : `${PRIORITY_META[task.priority].label} · 点击完成`
        }
        onClick={(e) => {
          e.stopPropagation();
          onToggleDone(task);
        }}
      >
        {abandoned ? <RotateCcw size={isCompact ? 9 : 10} /> : <Check size={isCompact ? 10 : 11} strokeWidth={3} />}
      </button>

      {isCompact ? (
        /* ---------- Compact Single-Line Aligned Layout ---------- */
        <div className="tg-row-main compact">
          <span className="tg-row-title" title={task.title}>
            {task.title}
          </span>

          <div className="tg-compact-meta">
            {(task.status === 'doing' || task.status === 'blocked') && (
              <span className="tg-status-dot-pill" style={{ color: STATUS_META[task.status].color }}>
                <span className="tg-status-dot" style={{ background: STATUS_META[task.status].color }} />
                {STATUS_META[task.status].label}
              </span>
            )}

            {task.status === 'triage' && <span className="tg-badge">待认领</span>}

            {abandoned && (
              <span className="tg-badge muted">
                <Ban size={10} /> 已放弃
              </span>
            )}

            {steps.length > 0 && (
              <span className="tg-meta-item" title={`子步骤已完成 ${stepsDone}/${steps.length}`}>
                <ListChecks size={12} />
                {stepsDone}/{steps.length}
              </span>
            )}

            {task.actualFocusMin > 0 && (
              <span className="tg-meta-item text-sky-600 dark:text-sky-400" title={`已专注 ${task.actualFocusMin} 分钟`}>
                <Timer size={11.5} />
                {task.actualFocusMin}m
              </span>
            )}

            {task.recurrenceExpr && (
              <span className="tg-meta-icon" title="重复任务">
                <Repeat size={12} />
              </span>
            )}

            {task.notesMd.trim() && (
              <span className="tg-meta-icon" title="包含备注">
                <FileText size={12} />
              </span>
            )}

            {task.phasegridBadge && (
              <span className="tg-meta-icon text-teal-600 dark:text-teal-400" title="已与序格项目联通">
                <Link2 size={12} />
              </span>
            )}

            {tags.length > 0 && (
              <span className="tg-meta-tags" title={tags.length > 2 ? tags.map((x) => `#${x}`).join(' ') : undefined}>
                {tags.slice(0, 2).map((tg) => (
                  <span
                    key={tg}
                    className="tg-tag-chip"
                    onClick={(e) => {
                      if (onSelectTag) {
                        e.stopPropagation();
                        onSelectTag(tg);
                      }
                    }}
                  >
                    #{tg}
                  </span>
                ))}
                {tags.length > 2 && <span className="tg-tag-more">+{tags.length - 2}</span>}
              </span>
            )}

            {showListCol && (
              <span className="tg-compact-list" title={list?.name}>
                {list && (
                  <>
                    <span className="tg-row-list-dot" style={{ background: list.colorHex || 'var(--tg-accent)' }} />
                    <span className="tg-compact-list-name">{list.name}</span>
                  </>
                )}
              </span>
            )}
          </div>
        </div>
      ) : (
        /* ---------- Classic Two-Line Airy Card Layout ---------- */
        <div className="tg-row-main">
          <div className="tg-row-title-line">
            <span className="tg-row-title">{task.title}</span>
          </div>

          {hasSubRow && (
            <div className="tg-row-meta">
              {list && (
                <span className="tg-meta-list">
                  <span className="tg-row-list-dot" style={{ background: list.colorHex || 'var(--tg-accent)' }} />
                  <span>{list.name}</span>
                </span>
              )}

              {(task.status === 'doing' || task.status === 'blocked') && (
                <span className="tg-status-dot-pill" style={{ color: STATUS_META[task.status].color }}>
                  <span className="tg-status-dot" style={{ background: STATUS_META[task.status].color }} />
                  {STATUS_META[task.status].label}
                </span>
              )}

              {task.status === 'triage' && <span className="tg-badge">待认领</span>}

              {abandoned && (
                <span className="tg-badge muted">
                  <Ban size={10} /> 已放弃
                </span>
              )}

              {steps.length > 0 && (
                <span className="tg-meta-steps" title={`子步骤已完成 ${stepsDone}/${steps.length}`}>
                  <ListChecks size={11.5} />
                  <span className="tg-mini-bar" aria-hidden="true">
                    <span style={{ width: `${Math.round((stepsDone / steps.length) * 100)}%` }} />
                  </span>
                  <span>
                    {stepsDone}/{steps.length}
                  </span>
                </span>
              )}

              {task.actualFocusMin > 0 && (
                <span className="tg-meta-item text-sky-600 dark:text-sky-400" title={`已专注 ${task.actualFocusMin} 分钟`}>
                  <Timer size={11.5} /> {task.actualFocusMin}m
                </span>
              )}

              {task.recurrenceExpr && (
                <span className="tg-meta-item" title="重复任务">
                  <Repeat size={11} /> 重复
                </span>
              )}

              {task.notesMd.trim() && (
                <span className="tg-meta-item" title="包含备注">
                  <FileText size={11} /> 备注
                </span>
              )}

              {task.phasegridBadge && (
                <span className="tg-meta-item text-teal-600 dark:text-teal-400" title="已与序格项目联通">
                  <Link2 size={11} /> 序格
                </span>
              )}

              {tags.length > 0 && (
                <span className="tg-meta-tags">
                  {tags.slice(0, 3).map((tg) => (
                    <span
                      key={tg}
                      className="tg-tag-chip"
                      onClick={(e) => {
                        if (onSelectTag) {
                          e.stopPropagation();
                          onSelectTag(tg);
                        }
                      }}
                    >
                      #{tg}
                    </span>
                  ))}
                  {tags.length > 3 && <span className="tg-tag-more">+{tags.length - 3}</span>}
                </span>
              )}
            </div>
          )}
        </div>
      )}

      {/* Right clean action & date anchor */}
      <div className="tg-row-right">
        {!done && onStartFocus ? (
          <button
            type="button"
            className="tg-row-focus-btn"
            title="对此任务开启番茄专注"
            aria-label="开启番茄专注"
            onClick={(e) => {
              e.stopPropagation();
              onStartFocus(task);
            }}
          >
            <Timer size={isCompact ? 13 : 14} />
          </button>
        ) : (
          isCompact && onStartFocus && <span className="tg-focus-spacer" aria-hidden="true" />
        )}
        {assignee && <Avatar name={assignee} seed={task.assigneeUserId || ''} size="sm" title={`负责人：${assignee}`} />}
        {due ? (
          <span className={`tg-due-pill${due.overdue ? ' overdue' : due.today ? ' today' : ''}`}>
            {due.text}
          </span>
        ) : (
          isCompact && <span className="tg-due-spacer" aria-hidden="true" />
        )}
      </div>
    </div>
  );
};

interface Props {
  tasks: TaskItem[];
  lists: ListItem[];
  members: WorkspaceMember[];
  todayYmd: number;
  selectedId: string | null;
  density?: ListDensity;
  showListName: boolean;
  groupByDay: boolean;
  archiveMode?: boolean;
  empty: React.ReactNode;
  onSelect: (t: TaskItem) => void;
  onToggleDone: (t: TaskItem) => void;
  onStartFocus?: (t: TaskItem) => void;
  onSelectTag?: (tag: string) => void;
}

export const TaskListView: React.FC<Props> = ({
  tasks,
  lists,
  members,
  todayYmd,
  selectedId,
  density = 'classic',
  showListName,
  groupByDay,
  archiveMode,
  empty,
  onSelect,
  onToggleDone,
  onStartFocus,
  onSelectTag,
}) => {
  const [showDone, setShowDone] = useState(true);
  const [collapsedGroups, setCollapsedGroups] = useState<Record<string, boolean>>({});
  const listOf = (t: TaskItem) => (showListName ? lists.find((l) => l.id === t.listId) : undefined);
  const rowsClass = `tg-rows${density === 'compact' ? ' compact' : ''}`;

  const row = (t: TaskItem) => (
    <TaskRow
      key={t.id}
      task={t}
      list={listOf(t)}
      members={members}
      todayYmd={todayYmd}
      selected={selectedId === t.id}
      density={density}
      showListCol={showListName}
      onSelect={onSelect}
      onToggleDone={onToggleDone}
      onStartFocus={onStartFocus}
      onSelectTag={onSelectTag}
    />
  );

  if (tasks.length === 0) return <>{empty}</>;

  if (archiveMode) {
    return (
      <div className={rowsClass} data-density={density}>
        {tasks.map(row)}
      </div>
    );
  }

  const open = tasks.filter((t) => !isDone(t));
  const done = tasks.filter(isDone);

  const daySections = (() => {
    if (!groupByDay) return null;
    const map = new Map<string, { key: string; label: string; danger?: boolean; order: number; items: TaskItem[] }>();
    for (const t of open) {
      const b = didaDayBucket(t, todayYmd);
      const ex = map.get(b.key);
      if (ex) ex.items.push(t);
      else map.set(b.key, { ...b, items: [t] });
    }
    return Array.from(map.values()).sort((a, b) => a.order - b.order);
  })();

  return (
    <div data-density={density}>
      {daySections ? (
        daySections.map((sec) => {
          const isCollapsed = Boolean(collapsedGroups[sec.key]);
          return (
            <div key={sec.key} className="mb-3">
              <button
                type="button"
                className={`tg-group-hdr${sec.danger ? ' danger' : ''} mt-2`}
                onClick={() => setCollapsedGroups((p) => ({ ...p, [sec.key]: !p[sec.key] }))}
              >
                {isCollapsed ? <ChevronRight size={14} /> : <ChevronDown size={14} />}
                <span>{sec.label}</span>
                <span className="count">{sec.items.length}</span>
              </button>
              {!isCollapsed && <div className={rowsClass}>{sec.items.map(row)}</div>}
            </div>
          );
        })
      ) : (
        open.length > 0 && <div className={rowsClass}>{open.map(row)}</div>
      )}

      {open.length === 0 && done.length > 0 && (
        <div className="py-4 text-center text-[13px] text-fg-muted">当前任务已全部处理完毕 🎉</div>
      )}

      {done.length > 0 && (
        <>
          <button type="button" className="tg-group-hdr" onClick={() => setShowDone((v) => !v)}>
            {showDone ? <ChevronDown size={14} /> : <ChevronRight size={14} />}
            <span>已完成</span>
            <span className="count">{done.length}</span>
          </button>
          {showDone && <div className={rowsClass}>{done.map(row)}</div>}
        </>
      )}
    </div>
  );
};
