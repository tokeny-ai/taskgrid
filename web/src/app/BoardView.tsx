// Board view: Planner-style buckets with drag & drop
import React, { useState } from 'react';
import { CalendarDays, ListChecks, Plus, Star } from 'lucide-react';
import type { ListItem, TaskItem, WorkspaceMember } from '../types';
import {
  BOARD_STATUS_COLUMNS,
  formatDue,
  isDone,
  isImportant,
  memberName,
  PRIORITY_META,
  type BoardGroupBy,
} from './model';
import { Avatar, CheckCircle, PriorityPill } from './ui';

export interface BoardColumn {
  key: string;
  label: string;
  color: string;
  tasks: TaskItem[];
  canAdd: boolean;
}

export function buildColumns(
  groupBy: BoardGroupBy,
  tasks: TaskItem[],
  lists: ListItem[],
  members: WorkspaceMember[],
): BoardColumn[] {
  switch (groupBy) {
    case 'priority':
      return (['p0', 'p1', 'p2', 'p3'] as const).map((p) => ({
        key: p,
        label: PRIORITY_META[p].label,
        color: PRIORITY_META[p].color,
        tasks: tasks.filter((t) => t.priority === p),
        canAdd: true,
      }));
    case 'assignee': {
      const cols: BoardColumn[] = [
        { key: '', label: '未分配', color: '#94a3b8', tasks: tasks.filter((t) => !t.assigneeUserId), canAdd: true },
      ];
      for (const m of members) {
        cols.push({
          key: m.userId,
          label: m.displayName,
          color: '#4f46e5',
          tasks: tasks.filter((t) => t.assigneeUserId === m.userId),
          canAdd: true,
        });
      }
      // assignees no longer in member list
      const known = new Set(members.map((m) => m.userId));
      const orphan = tasks.filter((t) => t.assigneeUserId && !known.has(t.assigneeUserId));
      if (orphan.length) cols.push({ key: '__other', label: '其他成员', color: '#94a3b8', tasks: orphan, canAdd: false });
      return cols;
    }
    case 'list': {
      const ids = new Set(tasks.map((t) => t.listId));
      return lists
        .filter((l) => ids.has(l.id) || (l.kind !== 'triage' && l.kind !== 'inbox'))
        .map((l) => ({
          key: l.id,
          label: l.name,
          color: l.colorHex || '#4f46e5',
          tasks: tasks.filter((t) => t.listId === l.id),
          canAdd: true,
        }));
    }
    default:
      return BOARD_STATUS_COLUMNS.map((c) => ({
        key: c.dropStatus,
        label: c.label,
        color: c.key === 'doing' ? '#2563eb' : c.key === 'blocked' ? '#dc2626' : c.key === 'done' ? '#16a34a' : '#94a3b8',
        tasks: tasks.filter((t) => c.statuses.includes(t.status)),
        canAdd: c.key !== 'done',
      }));
  }
}

interface Props {
  columns: BoardColumn[];
  lists: ListItem[];
  members: WorkspaceMember[];
  showListName: boolean;
  selectedId: string | null;
  onSelect: (t: TaskItem) => void;
  onToggleDone: (t: TaskItem) => void;
  onToggleImportant: (t: TaskItem) => void;
  onMove: (t: TaskItem, columnKey: string) => void;
  onQuickAdd: (columnKey: string, title: string) => Promise<boolean>;
}

export const BoardView: React.FC<Props> = ({
  columns,
  lists,
  members,
  showListName,
  selectedId,
  onSelect,
  onToggleDone,
  onToggleImportant,
  onMove,
  onQuickAdd,
}) => {
  const [dragId, setDragId] = useState<string | null>(null);
  const [overCol, setOverCol] = useState<string | null>(null);
  const [addingCol, setAddingCol] = useState<string | null>(null);
  const [addText, setAddText] = useState('');
  const all = columns.flatMap((c) => c.tasks);

  const submitAdd = async (col: string) => {
    const t = addText.trim();
    if (!t) {
      setAddingCol(null);
      return;
    }
    const ok = await onQuickAdd(col, t);
    if (ok) setAddText('');
  };

  return (
    <div className="tg-board">
      {columns.map((col) => (
        <section
          key={col.key || '_none'}
          className={`tg-col${overCol === col.key ? ' drop' : ''}`}
          onDragOver={(e) => {
            if (!e.dataTransfer.types.includes('text/tg-task')) return;
            e.preventDefault();
            if (overCol !== col.key) setOverCol(col.key);
          }}
          onDragLeave={(e) => {
            if (!(e.currentTarget as HTMLElement).contains(e.relatedTarget as Node)) setOverCol(null);
          }}
          onDrop={(e) => {
            e.preventDefault();
            setOverCol(null);
            const id = e.dataTransfer.getData('text/tg-task');
            const t = all.find((x) => x.id === id);
            if (t && !col.tasks.some((x) => x.id === id)) onMove(t, col.key);
          }}
        >
          <header className="tg-col-hdr">
            <span className="tg-col-dot" style={{ background: col.color }} />
            <span style={{ overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>{col.label}</span>
            <span className="count">{col.tasks.length}</span>
          </header>
          <div className="tg-col-body">
            {col.tasks.map((t) => {
              const done = isDone(t);
              const due = formatDue(t);
              const steps = t.checklists || [];
              const stepsDone = steps.filter((c) => c.isChecked).length;
              const assignee = t.assigneeUserId ? memberName(members, t.assigneeUserId) : '';
              const listName = showListName ? lists.find((l) => l.id === t.listId)?.name : '';
              return (
                <article
                  key={t.id}
                  className={`tg-card${selectedId === t.id ? ' selected' : ''}${done ? ' done' : ''}${dragId === t.id ? ' dragging' : ''}`}
                  draggable
                  onDragStart={(e) => {
                    e.dataTransfer.setData('text/tg-task', t.id);
                    e.dataTransfer.effectAllowed = 'move';
                    setDragId(t.id);
                  }}
                  onDragEnd={() => setDragId(null)}
                  onClick={() => onSelect(t)}
                >
                  {listName && <div className="tg-card-list">{listName}</div>}
                  <div className="tg-card-top">
                    <CheckCircle checked={done} onToggle={() => onToggleDone(t)} />
                    <div className="tg-card-title">{t.title}</div>
                    <button
                      type="button"
                      className={`tg-star${isImportant(t) ? ' on' : ''}`}
                      style={{ padding: 2 }}
                      aria-label={isImportant(t) ? '取消重要' : '标记为重要'}
                      onClick={(e) => {
                        e.stopPropagation();
                        onToggleImportant(t);
                      }}
                    >
                      <Star size={15} fill={isImportant(t) ? 'currentColor' : 'none'} />
                    </button>
                  </div>
                  {steps.length > 0 && (
                    <div className="tg-progress" title={`步骤 ${stepsDone}/${steps.length}`}>
                      <div style={{ width: `${Math.round((stepsDone / steps.length) * 100)}%` }} />
                    </div>
                  )}
                  {(due || steps.length > 0 || t.priority === 'p0' || t.status === 'triage' || assignee) && (
                    <div className="tg-card-foot">
                      {t.status === 'triage' && <span className="tg-badge">待认领</span>}
                      {t.priority === 'p0' && !done && <PriorityPill priority="p0" />}
                      {due && (
                        <span className={`tg-meta-item${due.overdue ? ' overdue' : due.today ? ' today' : ''}`}>
                          <CalendarDays size={12} /> {due.text}
                        </span>
                      )}
                      {steps.length > 0 && (
                        <span className="tg-meta-item">
                          <ListChecks size={12} /> {stepsDone}/{steps.length}
                        </span>
                      )}
                      <span className="spacer" />
                      {assignee && <Avatar name={assignee} seed={t.assigneeUserId || ''} size="sm" />}
                    </div>
                  )}
                </article>
              );
            })}
          </div>
          {col.canAdd &&
            (addingCol === col.key ? (
              <div className="tg-col-add-input">
                <input
                  className="tg-inline-input"
                  autoFocus
                  placeholder="输入任务名称，回车添加"
                  value={addText}
                  onChange={(e) => setAddText(e.target.value)}
                  onBlur={() => {
                    if (!addText.trim()) setAddingCol(null);
                  }}
                  onKeyDown={(e) => {
                    if (e.key === 'Enter' && !e.nativeEvent.isComposing) void submitAdd(col.key);
                    if (e.key === 'Escape') {
                      setAddingCol(null);
                      setAddText('');
                    }
                  }}
                />
              </div>
            ) : (
              <button
                type="button"
                className="tg-col-add"
                onClick={() => {
                  setAddText('');
                  setAddingCol(col.key);
                }}
              >
                <Plus size={15} /> 添加任务
              </button>
            ))}
        </section>
      ))}
      {columns.length === 0 && (
        <div className="tg-empty" style={{ width: '100%' }}>
          <h3>这里还没有任务</h3>
          <p>在上方添加任务后会出现在看板中</p>
        </div>
      )}
    </div>
  );
};
