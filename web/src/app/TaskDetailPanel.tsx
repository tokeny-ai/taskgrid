// Dida365-style right task detail pane powered by @tokeny/ui v1.0.0 Top-Layer Select, Calendar & tokens
import React, { useEffect, useRef, useState } from 'react';
import {
  Button,
  Calendar,
  DropdownMenu,
  FloatingSurface,
  IconButton,
  Input,
  Select,
  formatIsoDate,
  isImeComposing,
} from '@tokeny/ui';
import {
  Ban,
  CalendarDays,
  Check,
  CircleDot,
  Clock,
  Flag,
  Hash,
  Link2,
  List as ListIcon,
  ListTodo,
  PanelRightClose,
  Plus,
  RotateCcw,
  Share2,
  Timer,
  Trash2,
  UserRound,
  X,
} from 'lucide-react';
import type { ListItem, TaskItem, TaskPriority, TaskStatus, WorkspaceMember } from '../types';
import { formatDue, inputDateValue, isAbandoned, isDone, parseInputDate, PRIORITY_META, STATUS_META } from './model';
import type { WorkspaceStore } from './useWorkspaceData';
import { CheckCircle } from './ui';

interface Props {
  task: TaskItem | null;
  lists: ListItem[];
  allTags: string[];
  members: WorkspaceMember[];
  todayYmd: number;
  store: WorkspaceStore;
  onClose: () => void;
  onToggleDone: (t: TaskItem) => void;
  onAbandon: (t: TaskItem) => void;
  onStartFocus: (t: TaskItem) => void;
  onPublish: (t: TaskItem, teamListId: string) => void;
  onDelete: (t: TaskItem) => void;
}

const ESTIMATES = [15, 25, 30, 45, 60, 90, 120, 180, 240, 360];
const STATUS_OPTIONS: TaskStatus[] = ['todo', 'doing', 'blocked', 'done', 'cancelled'];

function autoSize(el: HTMLTextAreaElement | null) {
  if (!el) return;
  el.style.height = 'auto';
  el.style.height = `${el.scrollHeight}px`;
}

export const TaskDetailPanel: React.FC<Props> = ({
  task,
  lists,
  allTags,
  members,
  todayYmd,
  store,
  onClose,
  onToggleDone,
  onAbandon,
  onStartFocus,
  onPublish,
  onDelete,
}) => {
  const [title, setTitle] = useState(task?.title || '');
  const [notes, setNotes] = useState(task?.notesMd || '');
  const [blockedReason, setBlockedReason] = useState(task?.blockedReason || '');
  const [stepText, setStepText] = useState('');
  const [tagInput, setTagInput] = useState('');
  const [datePopOpen, setDatePopOpen] = useState(false);
  const titleRef = useRef<HTMLTextAreaElement>(null);
  const dateTriggerRef = useRef<HTMLButtonElement>(null);

  useEffect(() => setTitle(task?.title || ''), [task?.id, task?.title]);
  useEffect(() => setNotes(task?.notesMd || ''), [task?.id, task?.notesMd]);
  useEffect(() => setBlockedReason(task?.blockedReason || ''), [task?.id, task?.blockedReason]);
  useEffect(() => setDatePopOpen(false), [task?.id]);
  useEffect(() => autoSize(titleRef.current), [title]);

  /* ---------- Empty state when permanently docked on wide screens ---------- */
  if (!task) {
    return (
      <aside className="tg-detail empty" aria-label="任务详情">
        <div className="tg-detail-empty">
          <div className="tg-empty-icon h-14 w-14 bg-brand-soft">
            <ListTodo size={26} className="text-brand" />
          </div>
          <div className="text-[14px] font-semibold text-fg">点击任意任务查看详情</div>
          <div className="max-w-[220px] text-[12.5px] leading-relaxed text-fg-muted">
            可在此拆解子步骤、编写备注、添加 #标签 或直接开启番茄专注
          </div>
        </div>
        <div className="tg-detail-foot">
          <IconButton size="sm" label="收起详情栏" onClick={onClose}>
            <PanelRightClose size={16} />
          </IconButton>
          <span>详情面板</span>
          <span className="w-8" />
        </div>
      </aside>
    );
  }

  const readonlyRemote = task.remoteReadonlyState && task.remoteReadonlyState !== 'none';
  const done = isDone(task);
  const abandoned = isAbandoned(task);
  const due = formatDue(task, todayYmd);
  const steps = task.checklists || [];
  const tags = task.tags || [];
  const sameVisLists = lists.filter((l) => l.visibility === task.visibility);
  const teamLists = lists.filter((l) => l.visibility === 'team' && l.kind !== 'triage');
  const list = lists.find((l) => l.id === task.listId);

  const saveTitle = () => {
    const t = title.trim();
    if (!t) {
      setTitle(task.title);
      return;
    }
    if (t !== task.title) void store.patchTask(task.id, { title: t }, { title: t });
  };

  const saveNotes = () => {
    if (notes !== task.notesMd) void store.patchTask(task.id, { notesMd: notes }, { notesMd: notes });
  };

  const addStep = () => {
    const t = stepText.trim();
    if (!t) return;
    setStepText('');
    void store.addStep(task.id, t);
  };

  const updateTags = (next: string[]) => {
    void store.patchTask(task.id, { tags: next }, { tags: next });
  };

  const commitTagInput = () => {
    const clean = tagInput.replace(/^[/#＃]+/, '').trim();
    setTagInput('');
    if (!clean || tags.includes(clean)) return;
    updateTags([...tags, clean].slice(0, 12));
  };

  const unusedSuggestedTags = allTags.filter((tg) => !tags.includes(tg)).slice(0, 5);

  return (
    <aside className="tg-detail" aria-label="任务详情">
      {/* Top Dida365 quick bar */}
      <div className="tg-detail-topbar">
        <button
          type="button"
          className={`tg-check lg${task.status === 'done' ? ' on' : ''}${abandoned ? ' abandoned' : ''}`}
          style={!done ? { borderColor: PRIORITY_META[task.priority].color } : undefined}
          title={done ? '恢复为待办' : '标记为已完成'}
          aria-label={done ? '恢复为待办' : '标记为已完成'}
          onClick={() => onToggleDone(task)}
        >
          {abandoned ? <RotateCcw size={12} /> : <Check size={13} strokeWidth={3} />}
        </button>

        <div className="inline-flex items-center">
          <button
            ref={dateTriggerRef}
            type="button"
            className={`tg-detail-date-pill${due?.overdue ? ' overdue' : due ? ' on' : ''}`}
            title="设置截止日期"
            aria-haspopup="dialog"
            aria-expanded={datePopOpen}
            onClick={() => setDatePopOpen((v) => !v)}
          >
            <CalendarDays size={13} />
            <span>{due ? (due.overdue ? `过期 · ${due.text}` : due.text) : '设置日期'}</span>
            {(task.dueAtMs || task.planDayYmd > 0) && (
              <span
                role="button"
                tabIndex={0}
                className="clear"
                aria-label="清除日期"
                onClick={(e) => {
                  e.preventDefault();
                  e.stopPropagation();
                  setDatePopOpen(false);
                  void store.patchTask(
                    task.id,
                    { dueAtMs: null, planDayYmd: 0 },
                    { dueAtMs: null, dueTick: -1, planDayYmd: 0 },
                  );
                }}
                onKeyDown={(e) => {
                  if (e.key === 'Enter' || e.key === ' ') {
                    e.preventDefault();
                    e.stopPropagation();
                    setDatePopOpen(false);
                    void store.patchTask(
                      task.id,
                      { dueAtMs: null, planDayYmd: 0 },
                      { dueAtMs: null, dueTick: -1, planDayYmd: 0 },
                    );
                  }
                }}
              >
                <X size={12} />
              </span>
            )}
          </button>

          <FloatingSurface
            open={datePopOpen}
            onClose={() => setDatePopOpen(false)}
            triggerRef={dateTriggerRef}
            placement="bottom"
            align="start"
            offset={6}
            minWidth={286}
            estimatedHeight={340}
            popoverMode="auto"
            className="w-[286px] rounded-2xl border border-line bg-elevated p-3 text-fg shadow-tk-md"
          >
            <div className="mb-2 flex items-center gap-1.5">
              {[
                { label: '今天', offset: 0 },
                { label: '明天', offset: 1 },
                { label: '3 天后', offset: 3 },
              ].map((preset) => (
                <Button
                  key={preset.label}
                  size="sm"
                  variant="soft"
                  className="h-6 flex-1 px-2 text-[11px]"
                  onClick={() => {
                    const d = new Date();
                    d.setDate(d.getDate() + preset.offset);
                    const iso = formatIsoDate(d);
                    const ms = parseInputDate(iso);
                    const ymd = Number(iso.replace(/-/g, ''));
                    setDatePopOpen(false);
                    void store.patchTask(task.id, { dueAtMs: ms, planDayYmd: ymd }, { dueAtMs: ms, dueTick: -1, planDayYmd: ymd });
                  }}
                >
                  {preset.label}
                </Button>
              ))}
            </div>
            <Calendar
              value={inputDateValue(task.dueAtMs, task.planDayYmd) || null}
              weekStartsOn={1}
              onSelect={(iso) => {
                const ms = parseInputDate(iso);
                const ymd = Number(iso.replace(/-/g, ''));
                setDatePopOpen(false);
                void store.patchTask(task.id, { dueAtMs: ms, planDayYmd: ymd }, { dueAtMs: ms, dueTick: -1, planDayYmd: ymd });
              }}
            />
          </FloatingSurface>
        </div>

        <div className="flex-1" />

        {!done && (
          <button
            type="button"
            className="tg-detail-focus-pill"
            title="对此任务开启番茄专注"
            onClick={() => onStartFocus(task)}
          >
            <Timer size={13} /> 专注
          </button>
        )}

        <Select
          size="xs"
          variant="ghost"
          align="end"
          aria-label="优先级"
          minMenuWidth={172}
          wrapperClassName="w-[126px] shrink-0 self-center"
          value={task.priority}
          options={(['p0', 'p1', 'p2', 'p3'] as TaskPriority[]).map((p) => ({
            value: p,
            label: PRIORITY_META[p].quadrant,
            description: PRIORITY_META[p].sub,
          }))}
          onValueChange={(next) => {
            if (!next) return;
            const p = next as TaskPriority;
            void store.patchTask(task.id, { priority: p }, { priority: p });
          }}
        />
      </div>

      <div className="tg-detail-scroll tk-scrollbar">
        {/* Integrated Title + Notes + Subtasks card */}
        <div className="tg-card-box">
          <div className="tg-detail-head">
            <textarea
              ref={titleRef}
              className="tg-detail-title"
              rows={1}
              value={title}
              aria-label="任务标题"
              maxLength={300}
              style={{ textDecoration: done ? 'line-through' : 'none', opacity: done ? 0.6 : 1 }}
              onChange={(e) => setTitle(e.target.value)}
              onBlur={saveTitle}
              onKeyDown={(e) => {
                if (e.key === 'Enter' && !isImeComposing(e)) {
                  e.preventDefault();
                  (e.target as HTMLTextAreaElement).blur();
                }
              }}
            />
          </div>

          <textarea
            className="tg-notes"
            placeholder="添加描述、要点或备注…"
            aria-label="备注"
            value={notes}
            maxLength={20000}
            onChange={(e) => setNotes(e.target.value)}
            onBlur={saveNotes}
          />

          <div className="px-3 pb-2 pt-1.5">
            {steps.map((s) => (
              <div key={s.id} className={`tg-step${s.isChecked ? ' done' : ''}`}>
                <CheckCircle
                  checked={s.isChecked}
                  label={s.isChecked ? '标记步骤为未完成' : '完成此步骤'}
                  onToggle={() => void store.toggleStep(task.id, s.id, !s.isChecked)}
                />
                <span className="tg-step-title">{s.title}</span>
                <button
                  type="button"
                  className="tg-icon-btn sm tg-step-del"
                  aria-label="删除步骤"
                  title="删除步骤"
                  onClick={() => void store.deleteStep(task.id, s.id)}
                >
                  <X size={14} />
                </button>
              </div>
            ))}
            <div className="tg-step-add">
              <Plus size={15} />
              <input
                value={stepText}
                placeholder={steps.length ? '添加下一步子任务' : '添加子任务步骤'}
                aria-label="添加步骤"
                maxLength={200}
                onChange={(e) => setStepText(e.target.value)}
                onKeyDown={(e) => {
                  if (e.key === 'Enter' && !isImeComposing(e)) addStep();
                }}
                onBlur={addStep}
              />
            </div>
          </div>
        </div>

        {/* #Tags card */}
        <div className="tg-card-box px-3 py-2.5">
          <div className="flex flex-wrap items-center gap-1.5">
            <Hash size={14} className="text-brand" />
            {tags.map((tg) => (
              <span key={tg} className="tg-tag-edit-chip">
                #{tg}
                <button
                  type="button"
                  aria-label={`移除标签 ${tg}`}
                  onClick={() => updateTags(tags.filter((x) => x !== tg))}
                >
                  <X size={11} />
                </button>
              </span>
            ))}
            <input
              className="tg-tag-inline-input"
              value={tagInput}
              placeholder={tags.length ? '+ 标签' : '输入标签回车添加'}
              aria-label="添加标签"
              maxLength={32}
              onChange={(e) => setTagInput(e.target.value)}
              onBlur={commitTagInput}
              onKeyDown={(e) => {
                if ((e.key === 'Enter' || e.key === ',') && !isImeComposing(e)) {
                  e.preventDefault();
                  commitTagInput();
                }
              }}
            />
          </div>
          {unusedSuggestedTags.length > 0 && (
            <div className="mt-2 flex flex-wrap items-center gap-1.5">
              <span className="text-[11px] text-fg-dim">常用：</span>
              {unusedSuggestedTags.map((tg) => (
                <button
                  key={tg}
                  type="button"
                  className="tg-tag-suggest"
                  onClick={() => updateTags([...tags, tg].slice(0, 12))}
                >
                  +{tg}
                </button>
              ))}
            </div>
          )}
        </div>

        {/* Metadata rows powered by @tokeny/ui Top-Layer Select */}
        <div className="tg-card-box">
          <div className="tg-prop">
            <ListIcon size={15} />
            <span className="tg-prop-label">{task.visibility === 'team' ? '所属计划' : '所属清单'}</span>
            <Select
              size="xs"
              variant="ghost"
              align="end"
              minMenuWidth={160}
              wrapperClassName="w-[144px] shrink-0 self-center"
              aria-label={task.visibility === 'team' ? '所属计划' : '所属清单'}
              value={task.listId}
              disabled={sameVisLists.length < 2}
              options={sameVisLists.map((l) => ({ value: l.id, label: l.name }))}
              onValueChange={(next) => {
                if (next) void store.patchTask(task.id, { listId: next }, { listId: next });
              }}
            />
          </div>

          <div className="tg-prop">
            <Flag size={15} />
            <span className="tg-prop-label">四象限 / 优先级</span>
            <Select
              size="xs"
              variant="ghost"
              align="end"
              minMenuWidth={184}
              wrapperClassName="w-[152px] shrink-0 self-center"
              aria-label="四象限优先级"
              value={task.priority}
              options={(['p0', 'p1', 'p2', 'p3'] as TaskPriority[]).map((p) => ({
                value: p,
                label: PRIORITY_META[p].quadrant,
                description: PRIORITY_META[p].sub,
              }))}
              onValueChange={(next) => {
                if (!next) return;
                const p = next as TaskPriority;
                void store.patchTask(task.id, { priority: p }, { priority: p });
              }}
            />
          </div>

          <div className="tg-prop">
            <CircleDot size={15} />
            <span className="tg-prop-label">状态</span>
            <Select
              size="xs"
              variant="ghost"
              align="end"
              minMenuWidth={136}
              wrapperClassName="w-[116px] shrink-0 self-center"
              aria-label="状态"
              value={task.status === 'triage' ? 'todo' : task.status}
              options={STATUS_OPTIONS.map((s) => ({ value: s, label: STATUS_META[s].label }))}
              onValueChange={(next) => {
                if (!next) return;
                const s = next as TaskStatus;
                void store.patchTask(task.id, { status: s }, { status: s });
              }}
            />
          </div>

          {task.status === 'blocked' && (
            <div className="tg-prop">
              <Ban size={15} />
              <Input
                size="sm"
                wrapperClassName="flex-1"
                placeholder="阻塞原因（可选）"
                value={blockedReason}
                maxLength={200}
                onChange={(e) => setBlockedReason(e.target.value)}
                onBlur={() => {
                  if (blockedReason !== task.blockedReason)
                    void store.patchTask(task.id, { blockedReason }, { blockedReason });
                }}
              />
            </div>
          )}

          {task.visibility === 'team' && (
            <div className="tg-prop">
              <UserRound size={15} />
              <span className="tg-prop-label">负责人</span>
              <Select
                size="xs"
                variant="ghost"
                align="end"
                minMenuWidth={160}
                wrapperClassName="w-[144px] shrink-0 self-center"
                aria-label="负责人"
                value={task.assigneeUserId || '__unassigned'}
                options={[
                  { value: '__unassigned', label: '未分配' },
                  ...members.map((m) => ({ value: m.userId, label: m.displayName })),
                ]}
                onValueChange={(next) => {
                  const v = !next || next === '__unassigned' ? null : next;
                  const claim = v && task.status === 'triage';
                  void store.patchTask(
                    task.id,
                    { assigneeUserId: v ?? '', ...(claim ? { status: 'todo' } : {}) },
                    { assigneeUserId: v, ...(claim ? { status: 'todo' as TaskStatus } : {}) },
                  );
                }}
              />
            </div>
          )}

          <div className="tg-prop">
            <Clock size={15} />
            <span className="tg-prop-label">
              预估时长
              {task.actualFocusMin > 0 && <small>已累计专注 {task.actualFocusMin} 分钟</small>}
            </span>
            <Select
              size="xs"
              variant="ghost"
              align="end"
              minMenuWidth={136}
              wrapperClassName="w-[116px] shrink-0 self-center"
              aria-label="预估时长"
              value={String(task.estimateMin)}
              options={[
                ...(!ESTIMATES.includes(task.estimateMin)
                  ? [{ value: String(task.estimateMin), label: `${task.estimateMin} 分钟` }]
                  : []),
                ...ESTIMATES.map((m) => ({
                  value: String(m),
                  label: m < 60 ? `${m} 分钟` : `${m / 60} 小时`,
                })),
              ]}
              onValueChange={(next) => {
                if (!next) return;
                const v = Number(next);
                void store.patchTask(task.id, { estimateMin: v }, { estimateMin: v });
              }}
            />
          </div>
        </div>

        {task.phasegridBadge && (
          <div className="tg-card-box tg-pg-badge">
            <span className="inline-flex items-center gap-1.5 font-semibold text-teal-600 dark:text-teal-400">
              <Link2 size={14} /> 已与序格项目联通
            </span>
            <strong>
              {task.phasegridBadge.remoteProjectName}
              {task.phasegridBadge.remoteBreadcrumb ? ` / ${task.phasegridBadge.remoteBreadcrumb}` : ''}
            </strong>
            <span>
              序格进度 {task.phasegridBadge.remoteProgressPct}%
              {task.phasegridBadge.remoteIsCritical ? ' · 关键路径' : ''}
            </span>
            {readonlyRemote && <span className="text-fg-dim">部分字段以序格为准，在此只读</span>}
          </div>
        )}

        {task.visibility === 'private' && teamLists.length > 0 && (
          <DropdownMenu
            align="start"
            items={teamLists.map((l) => ({
              id: l.id,
              label: l.name,
              description: '共享后团队成员可见',
              onSelect: () => onPublish(task, l.id),
            }))}
            trigger={
              <Button variant="outline" size="md" block leadingIcon={<Share2 size={14} />} className="border-dashed">
                共享到团队计划
              </Button>
            }
          />
        )}
      </div>

      <div className="tg-detail-foot">
        <IconButton size="sm" label="收起详情" onClick={onClose}>
          <PanelRightClose size={16} />
        </IconButton>
        <span className="truncate">{list ? list.name : ''}</span>
        <div className="flex items-center gap-1">
          <IconButton
            size="sm"
            label={abandoned ? '恢复为待办任务' : '放弃任务（归入已放弃，不直接删除）'}
            onClick={() => onAbandon(task)}
          >
            {abandoned ? <RotateCcw size={15} /> : <Ban size={15} />}
          </IconButton>
          <IconButton size="sm" label="彻底删除任务" onClick={() => onDelete(task)}>
            <Trash2 size={15} />
          </IconButton>
        </div>
      </div>
    </aside>
  );
};
