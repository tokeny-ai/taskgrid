// Dida365 Task Summary / Weekly Report Generator powered by @tokeny/ui
import React, { useEffect, useMemo, useState } from 'react';
import { Button, Segmented } from '@tokeny/ui';
import { Check, CheckCircle2, Clock, Copy, Download, FileText, Flame, ListTodo } from 'lucide-react';
import { api } from '../api';
import type { FocusOverview, ListItem, TaskItem } from '../types';
import { addDaysYmd, dateFromYmd, effectiveTaskYmd, isDone, PRIORITY_META, ymdOf, type SpaceKind } from './model';

interface Props {
  workspaceId: string;
  workspaceName: string;
  space: SpaceKind;
  tasks: TaskItem[];
  lists: ListItem[];
  todayYmd: number;
  onToast: (msg: string, tone?: 'info' | 'success' | 'error') => void;
}

export const SummaryView: React.FC<Props> = ({
  workspaceId,
  workspaceName,
  space,
  tasks,
  lists,
  todayYmd,
  onToast,
}) => {
  const [period, setPeriod] = useState<'today' | 'week'>('week');
  const [groupBy, setGroupBy] = useState<'list' | 'priority'>('list');
  const [copied, setCopied] = useState(false);
  const [focusOv, setFocusOv] = useState<FocusOverview | null>(null);

  useEffect(() => {
    let alive = true;
    api
      .getFocusLogs(workspaceId)
      .then((res) => alive && setFocusOv(res))
      .catch(() => {});
    return () => {
      alive = false;
    };
  }, [workspaceId, tasks.length]);

  const today = dateFromYmd(todayYmd);
  const monOffset = (today.getDay() + 6) % 7;
  const weekStartYmd = addDaysYmd(todayYmd, -monOffset);
  const weekEndYmd = addDaysYmd(weekStartYmd, 6);

  const { doneTasks, activeTasks, blockedTasks, focusMinutes } = useMemo(() => {
    const live = tasks.filter((t) => t.status !== 'cancelled');
    const inRangeDone = live.filter((t) => {
      if (t.status !== 'done') return false;
      if (!t.completedAtMs) return true;
      const cy = ymdOf(new Date(t.completedAtMs));
      return period === 'today' ? cy === todayYmd : cy >= weekStartYmd && cy <= weekEndYmd;
    });
    const inRangeOpen = live.filter((t) => {
      if (isDone(t)) return false;
      if (period === 'week') return true;
      const ey = effectiveTaskYmd(t);
      return ey === todayYmd || (ey > 0 && ey < todayYmd) || t.status === 'doing';
    });
    const blk = inRangeOpen.filter((t) => t.status === 'blocked');
    const fMin =
      period === 'today'
        ? focusOv?.todayFocusMin ?? live.reduce((s, t) => s + (t.actualFocusMin || 0), 0)
        : focusOv?.weekFocusMin ?? live.reduce((s, t) => s + (t.actualFocusMin || 0), 0);
    return { doneTasks: inRangeDone, activeTasks: inRangeOpen, blockedTasks: blk, focusMinutes: fMin };
  }, [tasks, period, todayYmd, weekStartYmd, weekEndYmd, focusOv]);

  const totalCount = doneTasks.length + activeTasks.length;
  const rate = totalCount > 0 ? Math.round((doneTasks.length / totalCount) * 100) : 0;

  const listNameOf = (id: string) => lists.find((l) => l.id === id)?.name || '默认清单';

  const groupItems = (arr: TaskItem[]) => {
    const map = new Map<string, TaskItem[]>();
    for (const t of arr) {
      const k = groupBy === 'list' ? listNameOf(t.listId) : PRIORITY_META[t.priority].quadrant;
      const list = map.get(k) || [];
      list.push(t);
      map.set(k, list);
    }
    return Array.from(map.entries());
  };

  const markdown = useMemo(() => {
    const wsStart = dateFromYmd(weekStartYmd);
    const wsEnd = dateFromYmd(weekEndYmd);
    const rangeStr =
      period === 'today'
        ? `${today.getFullYear()}-${String(today.getMonth() + 1).padStart(2, '0')}-${String(today.getDate()).padStart(2, '0')}`
        : `${wsStart.getMonth() + 1}月${wsStart.getDate()}日 – ${wsEnd.getMonth() + 1}月${wsEnd.getDate()}日`;
    const heading = `# ${workspaceName} · ${period === 'today' ? '今日工作摘要' : '本周工作周报'}（${rangeStr}）`;
    const lines: string[] = [
      heading,
      '',
      `> 完成 **${doneTasks.length}** 项 · 待推进 **${activeTasks.length}** 项 · 完成率 **${rate}%** · 专注投入 **${focusMinutes} 分钟**`,
      '',
      '## 一、已完成事项',
    ];
    if (doneTasks.length === 0) {
      lines.push('- （暂无已完成项）');
    } else {
      for (const [grp, items] of groupItems(doneTasks)) {
        lines.push(`### ${grp}`);
        for (const t of items) {
          const tags = (t.tags || []).map((x) => `#${x}`).join(' ');
          lines.push(`- [x] ${t.title}${tags ? ` ${tags}` : ''}`);
        }
      }
    }
    lines.push('', '## 二、进行中与下步计划');
    if (activeTasks.length === 0) {
      lines.push('- （当前待办已全部清空）');
    } else {
      for (const [grp, items] of groupItems(activeTasks)) {
        lines.push(`### ${grp}`);
        for (const t of items) {
          const steps = t.checklists || [];
          const stepNote = steps.length ? `（步骤 ${steps.filter((c) => c.isChecked).length}/${steps.length}）` : '';
          lines.push(`- [ ] ${t.title}${stepNote}`);
        }
      }
    }
    if (blockedTasks.length > 0) {
      lines.push('', '## 三、阻塞与需协调事项');
      for (const t of blockedTasks) {
        lines.push(`- ⚠️ ${t.title}${t.blockedReason ? `：${t.blockedReason}` : ''}`);
      }
    }
    return lines.join('\n');
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [workspaceName, period, groupBy, doneTasks, activeTasks, blockedTasks, rate, focusMinutes]);

  const copyMarkdown = async () => {
    try {
      await navigator.clipboard.writeText(markdown);
      setCopied(true);
      onToast('已复制 Markdown 摘要，可直接粘贴到飞书/企微/周报', 'success');
      window.setTimeout(() => setCopied(false), 2000);
    } catch {
      onToast('复制失败，请手动全选文本框复制', 'error');
    }
  };

  const pdfHref =
    period === 'today' && space === 'personal'
      ? `/api/v1/workspaces/${workspaceId}/export/pdf/daily-planner?dayYmd=${todayYmd}`
      : `/api/v1/workspaces/${workspaceId}/export/pdf/weekly-report`;

  return (
    <div className="tg-summary">
      <div className="tg-summary-bar">
        <div className="flex flex-wrap items-center gap-2">
          <Segmented
            size="sm"
            value={period}
            onValueChange={(v) => setPeriod(v as 'today' | 'week')}
            options={[
              { value: 'today', label: '今日摘要' },
              { value: 'week', label: '本周周报' },
            ]}
          />
          <Segmented
            size="sm"
            value={groupBy}
            onValueChange={(v) => setGroupBy(v as 'list' | 'priority')}
            options={[
              { value: 'list', label: space === 'team' ? '按计划分组' : '按清单分组' },
              { value: 'priority', label: '按四象限分组' },
            ]}
          />
        </div>

        <div className="flex items-center gap-2">
          <Button
            variant="secondary"
            size="sm"
            leadingIcon={<Download size={13} />}
            onClick={() => window.open(pdfHref, '_blank', 'noopener,noreferrer')}
          >
            导出 PDF
          </Button>
          <Button
            variant="primary"
            size="sm"
            leadingIcon={copied ? <Check size={13} /> : <Copy size={13} />}
            onClick={() => void copyMarkdown()}
          >
            {copied ? '已复制' : '一键复制周报'}
          </Button>
        </div>
      </div>

      {/* 4 KPI cards */}
      <div className="tg-stat-grid">
        <div className="tg-stat-card">
          <div className="tg-stat-icon success">
            <CheckCircle2 size={18} />
          </div>
          <div>
            <div className="tg-stat-val">{doneTasks.length}</div>
            <div className="tg-stat-lbl">已完成任务</div>
          </div>
        </div>
        <div className="tg-stat-card">
          <div className="tg-stat-icon brand">
            <ListTodo size={18} />
          </div>
          <div>
            <div className="tg-stat-val">{activeTasks.length}</div>
            <div className="tg-stat-lbl">进行中与待办</div>
          </div>
        </div>
        <div className="tg-stat-card">
          <div className="tg-stat-icon warning">
            <Flame size={18} />
          </div>
          <div>
            <div className="tg-stat-val">{rate}%</div>
            <div className="tg-stat-lbl">阶段完成率</div>
          </div>
        </div>
        <div className="tg-stat-card">
          <div className="tg-stat-icon info">
            <Clock size={18} />
          </div>
          <div>
            <div className="tg-stat-val">{focusMinutes}m</div>
            <div className="tg-stat-lbl">番茄专注投入</div>
          </div>
        </div>
      </div>

      <div className="tg-summary-columns">
        {/* Visual structured card */}
        <div className="tg-card-box p-[18px]">
          <h3 className="mb-3 flex items-center gap-1.5 text-[15px] font-bold text-fg">
            <FileText size={16} className="text-brand" /> 结构化复盘总览
          </h3>
          <div>
            <div className="tg-sum-sec-title text-emerald-600 dark:text-emerald-400">
              已完成（{doneTasks.length}）
            </div>
            {doneTasks.length === 0 ? (
              <div className="tg-sum-empty">本周期暂无已完成任务</div>
            ) : (
              groupItems(doneTasks).map(([grp, items]) => (
                <div key={grp} className="mb-2.5">
                  <div className="tg-sum-grp">{grp}</div>
                  {items.map((t) => (
                    <div key={t.id} className="tg-sum-line done">
                      ✓ {t.title}
                    </div>
                  ))}
                </div>
              ))
            )}
          </div>

          <div className="mt-3.5">
            <div className="tg-sum-sec-title text-brand">
              进行中与下步计划（{activeTasks.length}）
            </div>
            {activeTasks.length === 0 ? (
              <div className="tg-sum-empty">待办已全部完成 🎉</div>
            ) : (
              groupItems(activeTasks).map(([grp, items]) => (
                <div key={grp} className="mb-2.5">
                  <div className="tg-sum-grp">{grp}</div>
                  {items.map((t) => (
                    <div key={t.id} className="tg-sum-line">
                      • {t.title}
                    </div>
                  ))}
                </div>
              ))
            )}
          </div>
        </div>

        {/* Editable / Copyable Markdown text */}
        <div className="tg-card-box flex flex-col p-[18px]">
          <div className="mb-2.5 flex items-center justify-between">
            <span className="text-[14px] font-semibold text-fg">Markdown 文本（可直接复制发送）</span>
            <span className="text-xs text-fg-dim">{markdown.length} 字</span>
          </div>
          <textarea
            className="tk-input tk-scrollbar min-h-[320px] flex-1 resize-y bg-subtle p-3 font-mono text-[12.5px] leading-relaxed"
            readOnly
            aria-label="周报 Markdown 预览"
            value={markdown}
          />
        </div>
      </div>
    </div>
  );
};
