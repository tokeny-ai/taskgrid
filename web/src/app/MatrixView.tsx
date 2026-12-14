// Dida365 Eisenhower Matrix (四象限视图) aligned with @tokeny/ui dual-theme tokens
import React, { useState } from 'react';
import { Checkbox, IconButton } from '@tokeny/ui';
import { CalendarDays, Check, Plus, Timer } from 'lucide-react';
import type { ListItem, TaskItem, TaskPriority, WorkspaceMember } from '../types';
import { formatDue, isDone, memberName, PRIORITY_META } from './model';
import { Avatar } from './ui';

const QUADRANTS: { prio: TaskPriority; badge: string }[] = [
  { prio: 'p0', badge: 'I' },
  { prio: 'p1', badge: 'II' },
  { prio: 'p2', badge: 'III' },
  { prio: 'p3', badge: 'IV' },
];

interface Props {
  tasks: TaskItem[];
  lists: ListItem[];
  members: WorkspaceMember[];
  todayYmd: number;
  selectedId: string | null;
  onSelect: (t: TaskItem) => void;
  onToggleDone: (t: TaskItem) => void;
  onChangePriority: (t: TaskItem, prio: TaskPriority) => void;
  onQuickAdd: (prio: TaskPriority, title: string) => Promise<boolean>;
  onStartFocus?: (t: TaskItem) => void;
}

export const MatrixView: React.FC<Props> = ({
  tasks,
  lists,
  members,
  todayYmd,
  selectedId,
  onSelect,
  onToggleDone,
  onChangePriority,
  onQuickAdd,
  onStartFocus,
}) => {
  const [overQ, setOverQ] = useState<TaskPriority | null>(null);
  const [addingQ, setAddingQ] = useState<TaskPriority | null>(null);
  const [addText, setAddText] = useState('');
  const [showCompleted, setShowCompleted] = useState(false);

  const visible = tasks.filter((t) => t.status !== 'cancelled' && (showCompleted || !isDone(t)));

  const submitAdd = async (prio: TaskPriority) => {
    const t = addText.trim();
    if (!t) {
      setAddingQ(null);
      return;
    }
    const ok = await onQuickAdd(prio, t);
    if (ok) setAddText('');
  };

  return (
    <div className="tg-matrix-wrap">
      <div className="tg-matrix-bar">
        <span className="text-[13px] text-fg-muted">
          拖动任务卡片到不同象限即可立即调整重要与紧急程度
        </span>
        <Checkbox
          size="sm"
          checked={showCompleted}
          onChange={setShowCompleted}
          label="显示已完成"
        />
      </div>

      <div className="tg-matrix-grid">
        {QUADRANTS.map((q) => {
          const meta = PRIORITY_META[q.prio];
          const qTasks = visible.filter((t) => t.priority === q.prio);
          return (
            <section
              key={q.prio}
              className={`tg-quad q-${q.prio}${overQ === q.prio ? ' drop' : ''}`}
              style={overQ === q.prio ? { borderColor: meta.color } : undefined}
              onDragOver={(e) => {
                if (!e.dataTransfer.types.includes('text/tg-task')) return;
                e.preventDefault();
                if (overQ !== q.prio) setOverQ(q.prio);
              }}
              onDragLeave={(e) => {
                if (!(e.currentTarget as HTMLElement).contains(e.relatedTarget as Node)) setOverQ(null);
              }}
              onDrop={(e) => {
                e.preventDefault();
                setOverQ(null);
                const id = e.dataTransfer.getData('text/tg-task');
                const t = tasks.find((x) => x.id === id);
                if (t && t.priority !== q.prio) onChangePriority(t, q.prio);
              }}
            >
              <header className="tg-quad-hdr">
                <span className="tg-quad-roman" style={{ background: meta.color }}>
                  {q.badge}
                </span>
                <div className="min-w-0 flex-1">
                  <div className="tg-quad-title" style={{ color: meta.color }}>
                    {meta.quadrant.replace(/^[IV]+\s*·\s*/, '')}
                  </div>
                  <div className="tg-quad-sub">{meta.sub}</div>
                </div>
                <span className="tg-quad-cnt">{qTasks.length}</span>
                <IconButton
                  size="sm"
                  className="h-7 w-7"
                  label={`在「${meta.quadrant}」中添加任务`}
                  onClick={() => {
                    setAddText('');
                    setAddingQ(q.prio);
                  }}
                >
                  <Plus size={15} />
                </IconButton>
              </header>

              <div className="tg-quad-body tk-scrollbar">
                {addingQ === q.prio && (
                  <input
                    className="tg-inline-input mb-1.5"
                    autoFocus
                    placeholder="输入任务标题，回车添加"
                    value={addText}
                    onChange={(e) => setAddText(e.target.value)}
                    onBlur={() => {
                      if (!addText.trim()) setAddingQ(null);
                    }}
                    onKeyDown={(e) => {
                      if (e.key === 'Enter' && !e.nativeEvent.isComposing) void submitAdd(q.prio);
                      if (e.key === 'Escape') {
                        setAddingQ(null);
                        setAddText('');
                      }
                    }}
                  />
                )}

                {qTasks.map((t) => {
                  const done = isDone(t);
                  const due = formatDue(t, todayYmd);
                  const listName = lists.find((l) => l.id === t.listId)?.name;
                  const assignee = t.assigneeUserId ? memberName(members, t.assigneeUserId) : '';
                  return (
                    <div
                      key={t.id}
                      className={`tg-quad-item${selectedId === t.id ? ' selected' : ''}${done ? ' done' : ''}`}
                      draggable
                      onDragStart={(e) => {
                        e.dataTransfer.setData('text/tg-task', t.id);
                        e.dataTransfer.effectAllowed = 'move';
                      }}
                      onClick={() => onSelect(t)}
                    >
                      <button
                        type="button"
                        className={`tg-check${done ? ' on' : ''}`}
                        style={!done ? { borderColor: meta.color } : undefined}
                        aria-label={done ? '标记未完成' : '标记已完成'}
                        onClick={(e) => {
                          e.stopPropagation();
                          onToggleDone(t);
                        }}
                      >
                        <Check size={11} strokeWidth={3} />
                      </button>
                      <span className="tg-quad-item-title">{t.title}</span>
                      {(t.tags || []).slice(0, 1).map((tg) => (
                        <span key={tg} className="tg-tag-chip">
                          #{tg}
                        </span>
                      ))}
                      {listName && <span className="tg-quad-list">{listName}</span>}
                      {due && (
                        <span className={`tg-due-pill${due.overdue ? ' overdue' : due.today ? ' today' : ''}`}>
                          <CalendarDays size={11} /> {due.text}
                        </span>
                      )}
                      {assignee && <Avatar name={assignee} seed={t.assigneeUserId || ''} size="sm" />}
                      {!done && onStartFocus && (
                        <button
                          type="button"
                          className="tg-row-focus-btn"
                          title="开启番茄专注"
                          onClick={(e) => {
                            e.stopPropagation();
                            onStartFocus(t);
                          }}
                        >
                          <Timer size={13} />
                        </button>
                      )}
                    </div>
                  );
                })}

                {qTasks.length === 0 && addingQ !== q.prio && (
                  <div className="tg-quad-empty">暂无此象限任务，点击右上角 + 或拖入任务</div>
                )}
              </div>
            </section>
          );
        })}
      </div>
    </div>
  );
};
