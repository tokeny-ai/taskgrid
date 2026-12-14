// Unified Dida365 Calendar: Chinese Lunar Month + 7-Day Week Time-Grid + Day 15m Timebox + Unscheduled Pool (powered by @tokeny/ui)
import React, { useEffect, useMemo, useRef, useState } from 'react';
import { Button, IconButton, Segmented } from '@tokeny/ui';
import {
  ChevronLeft,
  ChevronRight,
  GripVertical,
  Inbox,
  Minus,
  Plus,
  Sparkles,
  X,
} from 'lucide-react';
import { api } from '../api';
import type { TaskItem, TimeblockItem } from '../types';
import { dayInfo, lunarFullText, solarToLunar } from './lunar';
import {
  addDaysYmd,
  dateFromYmd,
  effectiveTaskYmd,
  isDone,
  isImportant,
  PRIORITY_META,
  tickToTime,
  WEEKDAYS,
  ymdOf,
  type CalendarSubMode,
} from './model';
import { useClickOutside } from './ui';

const WEEK_HEAD = ['周一', '周二', '周三', '周四', '周五', '周六', '周日'];
const WEEKDAY_FULL = ['星期日', '星期一', '星期二', '星期三', '星期四', '星期五', '星期六'];
const PX = 16;

type HolidaySets = { holidays: Set<number>; makeups: Set<number> };
const holidayCache = new Map<number, HolidaySets>();
const holidayInflight = new Map<number, Promise<HolidaySets>>();

function loadHolidays(year: number): Promise<HolidaySets> {
  const hit = holidayCache.get(year);
  if (hit) return Promise.resolve(hit);
  let p = holidayInflight.get(year);
  if (!p) {
    p = api
      .getCNCalendar(year)
      .then((r) => {
        const v = { holidays: new Set(r.holidays), makeups: new Set(r.makeups) };
        holidayCache.set(year, v);
        return v;
      })
      .catch(() => ({ holidays: new Set<number>(), makeups: new Set<number>() }))
      .finally(() => holidayInflight.delete(year));
    holidayInflight.set(year, p);
  }
  return p;
}

const durTicksOf = (t: TaskItem) => Math.max(1, Math.min(16, Math.round((t.estimateMin || 30) / 15)));

function computeLanes(dayBlocks: TimeblockItem[]): Map<string, { lane: number; lanes: number }> {
  const sorted = [...dayBlocks].sort((a, b) => a.startTick - b.startTick || b.endTick - a.endTick);
  const res = new Map<string, { lane: number; lanes: number }>();
  let cluster: TimeblockItem[] = [];
  let clusterEnd = -1;
  let laneEnds: number[] = [];
  const flush = () => {
    for (const b of cluster) res.get(b.id)!.lanes = laneEnds.length;
    cluster = [];
    laneEnds = [];
    clusterEnd = -1;
  };
  for (const b of sorted) {
    if (cluster.length && b.startTick >= clusterEnd) flush();
    let lane = laneEnds.findIndex((e) => e <= b.startTick);
    if (lane < 0) {
      lane = laneEnds.length;
      laneEnds.push(b.endTick);
    } else laneEnds[lane] = b.endTick;
    res.set(b.id, { lane, lanes: 1 });
    cluster.push(b);
    clusterEnd = Math.max(clusterEnd, b.endTick);
  }
  flush();
  return res;
}

interface Props {
  tasks: TaskItem[];
  timeblocks: TimeblockItem[];
  todayYmd: number;
  selectedId: string | null;
  onSelect: (t: TaskItem) => void;
  onMoveTask: (t: TaskItem, ymd: number) => void;
  onQuickAdd: (ymd: number, title: string) => Promise<boolean>;
  onCreateBlock: (t: TaskItem, startTick: number, durTicks: number, dayYmd: number) => void;
  onMoveBlock: (b: TimeblockItem, startTick: number, dayYmd: number) => void;
  onResizeBlock: (b: TimeblockItem, endTick: number) => void;
  onDeleteBlock: (id: string) => void;
  onAutoSchedule: () => void;
}

export const CalendarView: React.FC<Props> = ({
  tasks,
  timeblocks,
  todayYmd,
  selectedId,
  onSelect,
  onMoveTask,
  onQuickAdd,
  onCreateBlock,
  onMoveBlock,
  onResizeBlock,
  onDeleteBlock,
  onAutoSchedule,
}) => {
  const today = dateFromYmd(todayYmd);
  const [subMode, setSubMode] = useState<CalendarSubMode>('month');
  const [cursor, setCursor] = useState(() => ({ y: today.getFullYear(), m: today.getMonth() + 1 }));
  const [focusYmd, setFocusYmd] = useState(todayYmd);
  const [poolOpen, setPoolOpen] = useState(true);
  const [hol, setHol] = useState<Record<number, HolidaySets>>({});
  const [overYmd, setOverYmd] = useState<number | null>(null);
  const [addingYmd, setAddingYmd] = useState<number | null>(null);
  const [addText, setAddText] = useState('');
  const [moreYmd, setMoreYmd] = useState<number | null>(null);
  const moreRef = useClickOutside<HTMLDivElement>(moreYmd !== null, () => setMoreYmd(null));

  const [ghost, setGhost] = useState<{ dayYmd: number; start: number; dur: number } | null>(null);
  const [resizing, setResizing] = useState<{ id: string; end: number } | null>(null);
  const grabOffset = useRef(0);
  const dragDur = useRef(2);
  const scrollWrapRef = useRef<HTMLDivElement>(null);

  const cells = useMemo(() => {
    const first = new Date(cursor.y, cursor.m - 1, 1);
    const lead = (first.getDay() + 6) % 7;
    const start = new Date(cursor.y, cursor.m - 1, 1 - lead);
    const daysInMonth = new Date(cursor.y, cursor.m, 0).getDate();
    const weeks = Math.ceil((lead + daysInMonth) / 7);
    const out: Date[] = [];
    for (let i = 0; i < weeks * 7; i++) out.push(new Date(start.getFullYear(), start.getMonth(), start.getDate() + i));
    return out;
  }, [cursor]);

  const weekDays = useMemo(() => {
    const fd = dateFromYmd(focusYmd);
    const monOffset = (fd.getDay() + 6) % 7;
    const monYmd = addDaysYmd(focusYmd, -monOffset);
    return Array.from({ length: 7 }, (_, i) => addDaysYmd(monYmd, i));
  }, [focusYmd]);

  const years = useMemo(() => {
    const ys = new Set<number>(cells.map((d) => d.getFullYear()));
    weekDays.forEach((ymd) => ys.add(Math.floor(ymd / 10000)));
    return Array.from(ys);
  }, [cells, weekDays]);

  useEffect(() => {
    let alive = true;
    for (const y of years) {
      if (hol[y]) continue;
      void loadHolidays(y).then((v) => alive && setHol((p) => ({ ...p, [y]: v })));
    }
    return () => {
      alive = false;
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [years.join()]);

  const activeTasks = useMemo(() => tasks.filter((t) => t.status !== 'cancelled'), [tasks]);
  const taskById = useMemo(() => new Map(tasks.map((t) => [t.id, t])), [tasks]);

  const byDay = useMemo(() => {
    const map = new Map<number, TaskItem[]>();
    for (const t of activeTasks) {
      const ymd = effectiveTaskYmd(t);
      if (!ymd) continue;
      const arr = map.get(ymd) || [];
      arr.push(t);
      map.set(ymd, arr);
    }
    for (const arr of map.values())
      arr.sort((a, b) => Number(isDone(a)) - Number(isDone(b)) || (a.dueAtMs || 0) - (b.dueAtMs || 0));
    return map;
  }, [activeTasks]);

  const scheduledTaskIds = useMemo(() => new Set(timeblocks.map((b) => b.taskId).filter(Boolean) as string[]), [timeblocks]);
  const unscheduledPool = useMemo(() => {
    if (subMode === 'month') {
      return activeTasks.filter((t) => !isDone(t) && effectiveTaskYmd(t) === 0);
    }
    return activeTasks.filter((t) => !isDone(t) && !scheduledTaskIds.has(t.id));
  }, [activeTasks, subMode, scheduledTaskIds]);

  const shift = (delta: number) => {
    if (subMode === 'month') {
      setCursor((c) => {
        const d = new Date(c.y, c.m - 1 + delta, 1);
        return { y: d.getFullYear(), m: d.getMonth() + 1 };
      });
    } else if (subMode === 'week') {
      const next = addDaysYmd(focusYmd, delta * 7);
      const nd = dateFromYmd(next);
      setFocusYmd(next);
      setCursor({ y: nd.getFullYear(), m: nd.getMonth() + 1 });
    } else {
      const next = addDaysYmd(focusYmd, delta);
      const nd = dateFromYmd(next);
      setFocusYmd(next);
      setCursor({ y: nd.getFullYear(), m: nd.getMonth() + 1 });
    }
  };

  const goToday = () => {
    setCursor({ y: today.getFullYear(), m: today.getMonth() + 1 });
    setFocusYmd(todayYmd);
  };

  useEffect(() => {
    if ((subMode === 'week' || subMode === 'day') && scrollWrapRef.current) {
      scrollWrapRef.current.scrollTop = 4 * PX;
    }
  }, [subMode]);

  const focusDate = dateFromYmd(focusYmd);
  const focusInfo = dayInfo(focusDate.getFullYear(), focusDate.getMonth() + 1, focusDate.getDate());
  const focusLunar = solarToLunar(focusDate.getFullYear(), focusDate.getMonth() + 1, focusDate.getDate());
  const focusHol = hol[focusDate.getFullYear()];
  const focusTag = focusHol?.holidays.has(focusYmd) ? '法定节假日' : focusHol?.makeups.has(focusYmd) ? '调休上班' : '';

  const navTitle = (() => {
    if (subMode === 'month') return `${cursor.y}年${cursor.m}月`;
    if (subMode === 'week') {
      const s = dateFromYmd(weekDays[0]);
      const e = dateFromYmd(weekDays[6]);
      return `${s.getMonth() + 1}月${s.getDate()}日 – ${e.getMonth() + 1}月${e.getDate()}日`;
    }
    return `${focusDate.getFullYear()}年${focusDate.getMonth() + 1}月${focusDate.getDate()}日`;
  })();

  const submitAdd = async (ymd: number) => {
    const t = addText.trim();
    if (!t) {
      setAddingYmd(null);
      return;
    }
    const ok = await onQuickAdd(ymd, t);
    if (ok) {
      setAddText('');
      setAddingYmd(null);
    }
  };

  const chip = (t: TaskItem) => {
    const done = isDone(t);
    const color = t.priority === 'p0' ? '#dc2626' : isImportant(t) ? '#d97706' : t.visibility === 'team' ? '#6366f1' : '#0ea5e9';
    return (
      <div
        key={t.id}
        className={`tg-cal-chip${done ? ' done' : ''}${selectedId === t.id ? ' selected' : ''}`}
        draggable
        onDragStart={(e) => {
          e.dataTransfer.setData('text/tg-task', t.id);
          e.dataTransfer.effectAllowed = 'copyMove';
          dragDur.current = durTicksOf(t);
          grabOffset.current = 0;
        }}
        onClick={(e) => {
          e.stopPropagation();
          setMoreYmd(null);
          onSelect(t);
        }}
        title={t.title}
      >
        <span className="dot" style={{ background: done ? 'var(--tg-text-dim)' : color }} />
        <span className="txt">{t.title}</span>
      </div>
    );
  };

  const startTick = 28;
  const endTick = 92;
  const timelineHeight = (endTick - startTick) * PX;
  const hours: number[] = [];
  for (let t = startTick; t <= endTick; t += 4) hours.push(t);
  const now = new Date();
  const nowTick = now.getHours() * 4 + now.getMinutes() / 15;

  const startResize = (e: React.PointerEvent, b: TimeblockItem) => {
    e.preventDefault();
    e.stopPropagation();
    const startY = e.clientY;
    let end = b.endTick;
    setResizing({ id: b.id, end });
    const move = (ev: PointerEvent) => {
      end = Math.max(b.startTick + 1, Math.min(96, b.endTick + Math.round((ev.clientY - startY) / PX)));
      setResizing({ id: b.id, end });
    };
    const up = () => {
      window.removeEventListener('pointermove', move);
      window.removeEventListener('pointerup', up);
      setResizing(null);
      if (end !== b.endTick) onResizeBlock(b, end);
    };
    window.addEventListener('pointermove', move);
    window.addEventListener('pointerup', up);
  };

  const renderTimelineColumns = (dayYmds: number[]) => (
    <div className="tg-wk-wrap">
      <div className="tg-wk-hdr" style={{ gridTemplateColumns: `54px repeat(${dayYmds.length}, minmax(0, 1fr))` }}>
        <div className="tg-wk-gutter-lbl">全天</div>
        {dayYmds.map((ymd) => {
          const d = dateFromYmd(ymd);
          const info = dayInfo(d.getFullYear(), d.getMonth() + 1, d.getDate());
          const hs = hol[d.getFullYear()];
          const isRest = hs?.holidays.has(ymd);
          const isWork = hs?.makeups.has(ymd);
          const dayTasks = byDay.get(ymd) || [];
          return (
            <div
              key={ymd}
              className={`tg-wk-dayhdr${ymd === todayYmd ? ' today' : ''}${overYmd === ymd ? ' drop' : ''}`}
              onClick={() => setFocusYmd(ymd)}
              onDragOver={(e) => {
                if (!e.dataTransfer.types.includes('text/tg-task')) return;
                e.preventDefault();
                setOverYmd(ymd);
              }}
              onDragLeave={() => setOverYmd((v) => (v === ymd ? null : v))}
              onDrop={(e) => {
                const id = e.dataTransfer.getData('text/tg-task');
                setOverYmd(null);
                const t = taskById.get(id);
                if (t) {
                  e.preventDefault();
                  onMoveTask(t, ymd);
                }
              }}
            >
              <div className="tg-wk-dayhdr-top">
                <span className="wk-name">{WEEKDAYS[d.getDay()]}</span>
                <span className={`wk-num${ymd === todayYmd ? ' today' : ''}`}>{d.getDate()}</span>
                <span className="wk-lunar">{info.label}</span>
                {isRest && <span className="badge rest">休</span>}
                {isWork && <span className="badge work">班</span>}
              </div>
              <div className="tg-wk-allday">
                {dayTasks.slice(0, 3).map(chip)}
                {dayTasks.length > 3 && <span className="text-[11px] text-fg-dim">+{dayTasks.length - 3} 项</span>}
              </div>
            </div>
          );
        })}
      </div>

      <div className="tg-wk-scroll tk-scrollbar" ref={scrollWrapRef}>
        <div
          className="tg-wk-body"
          style={{
            gridTemplateColumns: `54px repeat(${dayYmds.length}, minmax(0, 1fr))`,
            height: timelineHeight + 16,
          }}
        >
          <div className="tg-wk-axis" style={{ height: timelineHeight }}>
            {hours.map((t) => (
              <span key={t} style={{ top: (t - startTick) * PX - 7 }}>
                {tickToTime(t)}
              </span>
            ))}
          </div>

          {dayYmds.map((ymd) => {
            const dayBlocks = timeblocks.filter((b) => b.dayYmd === ymd);
            const lanes = computeLanes(dayBlocks);
            return (
              <div
                key={ymd}
                className="tg-wk-col"
                style={{ height: timelineHeight }}
                onDragOver={(e) => {
                  const isTask = e.dataTransfer.types.includes('text/tg-task');
                  const isBlock = e.dataTransfer.types.includes('text/tg-block');
                  if (!isTask && !isBlock) return;
                  e.preventDefault();
                  const rect = (e.currentTarget as HTMLElement).getBoundingClientRect();
                  const rawTick = startTick + Math.floor((e.clientY - rect.top) / PX);
                  const dur = dragDur.current;
                  const st = Math.max(0, Math.min(96 - dur, rawTick - (isBlock ? grabOffset.current : 0)));
                  if (!ghost || ghost.dayYmd !== ymd || ghost.start !== st || ghost.dur !== dur) {
                    setGhost({ dayYmd: ymd, start: st, dur });
                  }
                }}
                onDragLeave={(e) => {
                  if (!(e.currentTarget as HTMLElement).contains(e.relatedTarget as Node)) {
                    setGhost((g) => (g?.dayYmd === ymd ? null : g));
                  }
                }}
                onDrop={(e) => {
                  e.preventDefault();
                  const g = ghost;
                  setGhost(null);
                  if (!g) return;
                  const blockId = e.dataTransfer.getData('text/tg-block');
                  if (blockId) {
                    const b = timeblocks.find((x) => x.id === blockId);
                    if (b && (b.startTick !== g.start || b.dayYmd !== ymd)) onMoveBlock(b, g.start, ymd);
                    return;
                  }
                  const taskId = e.dataTransfer.getData('text/tg-task');
                  const t = taskById.get(taskId);
                  if (t) onCreateBlock(t, g.start, g.dur, ymd);
                }}
              >
                {hours.map((t) => (
                  <div key={t} className="tg-wk-line" style={{ top: (t - startTick) * PX }} />
                ))}
                {ymd === todayYmd && nowTick >= startTick && nowTick <= endTick && (
                  <div className="tg-now" style={{ top: (nowTick - startTick) * PX }} />
                )}
                {ghost && ghost.dayYmd === ymd && (
                  <div
                    className="tg-drop-ghost"
                    style={{ top: (ghost.start - startTick) * PX, height: ghost.dur * PX - 2 }}
                  >
                    <span className="block px-1.5 py-0.5 text-[11px] font-medium text-brand">
                      {tickToTime(ghost.start)} – {tickToTime(ghost.start + ghost.dur)}
                    </span>
                  </div>
                )}
                {dayBlocks.map((b) => {
                  const task = b.taskId ? taskById.get(b.taskId) : undefined;
                  const end = resizing?.id === b.id ? resizing.end : b.endTick;
                  const fixed = b.blockKind !== 'task_exec' || b.isLocked;
                  const done = task ? isDone(task) : false;
                  const kindCls = fixed ? 'kind-fixed' : b.visibility === 'team' ? 'kind-team' : 'kind-personal';
                  const h = Math.max(14, (end - b.startTick) * PX - 2);
                  const ln = lanes.get(b.id) || { lane: 0, lanes: 1 };
                  return (
                    <div
                      key={b.id}
                      className={`tg-block ${kindCls}${h < 48 ? ' short' : ''}${task && selectedId === task.id ? ' selected' : ''}`}
                      style={{
                        top: (b.startTick - startTick) * PX,
                        height: h,
                        left: `calc(${(ln.lane / ln.lanes) * 100}% + 2px)`,
                        width: `calc(${100 / ln.lanes}% - 4px)`,
                        right: 'auto',
                        opacity: done ? 0.6 : 1,
                      }}
                      draggable={!fixed && !resizing}
                      onDragStart={(e) => {
                        e.dataTransfer.setData('text/tg-block', b.id);
                        e.dataTransfer.effectAllowed = 'move';
                        dragDur.current = b.endTick - b.startTick;
                        const rect = (e.currentTarget.parentElement as HTMLElement).getBoundingClientRect();
                        const clickTick = startTick + Math.floor((e.clientY - rect.top) / PX);
                        grabOffset.current = Math.max(0, clickTick - b.startTick);
                      }}
                      onDragEnd={() => setGhost(null)}
                      onClick={() => task && onSelect(task)}
                    >
                      <div className="tg-block-title" style={{ textDecoration: done ? 'line-through' : 'none' }}>
                        {task?.title || b.title}
                      </div>
                      {h >= 48 && (
                        <div className="tg-block-time">
                          {tickToTime(b.startTick)} – {tickToTime(end)}
                        </div>
                      )}
                      {!fixed && (
                        <>
                          <div className="tg-block-actions">
                            <button
                              type="button"
                              title="缩短 15 分钟"
                              onClick={(e) => {
                                e.stopPropagation();
                                onResizeBlock(b, b.endTick - 1);
                              }}
                            >
                              <Minus size={11} />
                            </button>
                            <button
                              type="button"
                              title="延长 15 分钟"
                              onClick={(e) => {
                                e.stopPropagation();
                                onResizeBlock(b, b.endTick + 1);
                              }}
                            >
                              <Plus size={11} />
                            </button>
                            <button
                              type="button"
                              title="移出日程"
                              onClick={(e) => {
                                e.stopPropagation();
                                onDeleteBlock(b.id);
                              }}
                            >
                              <X size={11} />
                            </button>
                          </div>
                          <div className="tg-block-resize" onPointerDown={(e) => startResize(e, b)} />
                        </>
                      )}
                    </div>
                  );
                })}
              </div>
            );
          })}
        </div>
      </div>
    </div>
  );

  return (
    <div className="tg-cal">
      <div className="tg-cal-bar">
        <div className="tg-cal-nav">
          <IconButton size="sm" label="上一周期" onClick={() => shift(-1)}>
            <ChevronLeft size={16} />
          </IconButton>
          <span className="tg-cal-month">{navTitle}</span>
          <IconButton size="sm" label="下一周期" onClick={() => shift(1)}>
            <ChevronRight size={16} />
          </IconButton>
          <Button variant="secondary" size="sm" onClick={goToday}>
            今天
          </Button>
        </div>

        <div className="tg-cal-dayinfo">
          <strong>
            {focusDate.getMonth() + 1}月{focusDate.getDate()}日 {WEEKDAY_FULL[focusDate.getDay()]}
          </strong>
          {focusLunar && <span>农历{lunarFullText(focusLunar)}</span>}
          {(focusInfo.festival || focusInfo.term) && (
            <span className="tag">{[focusInfo.festival, focusInfo.term].filter(Boolean).join(' · ')}</span>
          )}
          {focusTag && <span className={`tag ${focusTag === '调休上班' ? 'work' : 'rest'}`}>{focusTag}</span>}
        </div>

        <div className="flex items-center gap-2">
          {(subMode === 'day' || subMode === 'week') && (
            <Button variant="primary" size="sm" leadingIcon={<Sparkles size={13} />} onClick={onAutoSchedule}>
              自动排今日
            </Button>
          )}
          <Segmented
            size="sm"
            value={subMode}
            onValueChange={(v) => setSubMode(v as CalendarSubMode)}
            options={[
              { value: 'month', label: '月' },
              { value: 'week', label: '周' },
              { value: 'day', label: '日' },
            ]}
          />
          <Button
            variant={poolOpen ? 'soft' : 'secondary'}
            size="sm"
            leadingIcon={<Inbox size={13} />}
            onClick={() => setPoolOpen((v) => !v)}
          >
            待排期 {unscheduledPool.length}
          </Button>
        </div>
      </div>

      <div className="tg-cal-stage">
        <div className="tg-cal-main">
          {subMode === 'month' ? (
            <>
              <div className="tg-cal-head">
                {WEEK_HEAD.map((w, i) => (
                  <div key={w} className={i >= 5 ? 'weekend' : ''}>
                    {w}
                  </div>
                ))}
              </div>
              <div className="tg-cal-grid" style={{ gridTemplateRows: `repeat(${cells.length / 7}, minmax(88px, 1fr))` }}>
                {cells.map((d) => {
                  const y = d.getFullYear();
                  const m = d.getMonth() + 1;
                  const ymd = ymdOf(d);
                  const info = dayInfo(y, m, d.getDate());
                  const hs = hol[y];
                  const isRest = hs?.holidays.has(ymd);
                  const isWork = hs?.makeups.has(ymd);
                  const outside = m !== cursor.m;
                  const dow = d.getDay();
                  const list = byDay.get(ymd) || [];
                  const shown = list.slice(0, 3);
                  const labelCls =
                    info.labelKind === 'festival'
                      ? info.isMajor
                        ? 'fest major'
                        : 'fest'
                      : info.labelKind === 'term'
                        ? 'term'
                        : info.labelKind === 'month'
                          ? 'month'
                          : '';
                  return (
                    <div
                      key={ymd}
                      className={[
                        'tg-cal-cell',
                        outside ? 'outside' : '',
                        ymd === todayYmd ? 'today' : '',
                        ymd === focusYmd ? 'focus' : '',
                        isRest ? 'rest' : '',
                        (dow === 0 || dow === 6) && !isWork ? 'weekend' : '',
                        overYmd === ymd ? 'drop' : '',
                      ]
                        .filter(Boolean)
                        .join(' ')}
                      onClick={() => setFocusYmd(ymd)}
                      onDoubleClick={() => {
                        setFocusYmd(ymd);
                        setAddText('');
                        setAddingYmd(ymd);
                      }}
                      onDragOver={(e) => {
                        if (!e.dataTransfer.types.includes('text/tg-task')) return;
                        e.preventDefault();
                        if (overYmd !== ymd) setOverYmd(ymd);
                      }}
                      onDragLeave={(e) => {
                        if (!(e.currentTarget as HTMLElement).contains(e.relatedTarget as Node))
                          setOverYmd((v) => (v === ymd ? null : v));
                      }}
                      onDrop={(e) => {
                        e.preventDefault();
                        setOverYmd(null);
                        const id = e.dataTransfer.getData('text/tg-task');
                        const t = taskById.get(id);
                        if (t && effectiveTaskYmd(t) !== ymd) onMoveTask(t, ymd);
                      }}
                    >
                      <div className="tg-cal-cell-top">
                        <span
                          className="num cursor-pointer"
                          title="点击查看当日时间轴"
                          onClick={(e) => {
                            e.stopPropagation();
                            setFocusYmd(ymd);
                            setSubMode('day');
                          }}
                        >
                          {d.getDate()}
                        </span>
                        <span className={`lunar ${labelCls}`}>{info.label}</span>
                        {isRest && <span className="badge rest">休</span>}
                        {isWork && <span className="badge work">班</span>}
                        <button
                          type="button"
                          className="add"
                          aria-label={`在${m}月${d.getDate()}日添加任务`}
                          title="添加任务"
                          onClick={(e) => {
                            e.stopPropagation();
                            setFocusYmd(ymd);
                            setAddText('');
                            setAddingYmd(ymd);
                          }}
                        >
                          <Plus size={13} />
                        </button>
                      </div>
                      <div className="tg-cal-cell-body">
                        {shown.map(chip)}
                        {list.length > shown.length && (
                          <button
                            type="button"
                            className="tg-cal-more"
                            onClick={(e) => {
                              e.stopPropagation();
                              setMoreYmd(ymd);
                            }}
                          >
                            还有 {list.length - shown.length} 项
                          </button>
                        )}
                        {addingYmd === ymd && (
                          <input
                            className="tg-cal-input"
                            autoFocus
                            placeholder="任务名称，回车添加"
                            value={addText}
                            onClick={(e) => e.stopPropagation()}
                            onChange={(e) => setAddText(e.target.value)}
                            onBlur={() => {
                              if (!addText.trim()) setAddingYmd(null);
                            }}
                            onKeyDown={(e) => {
                              if (e.key === 'Enter' && !e.nativeEvent.isComposing) void submitAdd(ymd);
                              if (e.key === 'Escape') {
                                e.stopPropagation();
                                setAddingYmd(null);
                              }
                            }}
                          />
                        )}
                      </div>
                      {moreYmd === ymd && (
                        <div ref={moreRef} className="tg-cal-pop tk-scrollbar" onClick={(e) => e.stopPropagation()}>
                          <div className="hdr">
                            {m}月{d.getDate()}日 · {info.label}
                          </div>
                          {list.map(chip)}
                        </div>
                      )}
                    </div>
                  );
                })}
              </div>
            </>
          ) : subMode === 'week' ? (
            renderTimelineColumns(weekDays)
          ) : (
            renderTimelineColumns([focusYmd])
          )}
        </div>

        {poolOpen && (
          <aside className="tg-cal-pool" aria-label="待排期任务">
            <div className="tg-cal-pool-hdr">
              <span>{subMode === 'month' ? '未设日期任务' : '未排时间块任务'}</span>
              <span className="cnt">{unscheduledPool.length}</span>
            </div>
            <div className="tg-cal-pool-hint">
              {subMode === 'month' ? '拖动任务到左侧任意日期格子即可排期' : '拖到上方「全天」设截止日，或拖到时间轴排具体时段'}
            </div>
            <div className="tg-cal-pool-list tk-scrollbar">
              {unscheduledPool.map((t) => (
                <div
                  key={t.id}
                  className={`tg-pool-item${selectedId === t.id ? ' selected' : ''}`}
                  draggable
                  onDragStart={(e) => {
                    e.dataTransfer.setData('text/tg-task', t.id);
                    e.dataTransfer.effectAllowed = 'copyMove';
                    dragDur.current = durTicksOf(t);
                    grabOffset.current = 0;
                  }}
                  onDragEnd={() => setGhost(null)}
                  onClick={() => onSelect(t)}
                >
                  <GripVertical size={13} className="shrink-0 text-fg-dim" />
                  <span
                    className="h-[7px] w-[7px] shrink-0 rounded-full"
                    style={{ background: PRIORITY_META[t.priority].color }}
                  />
                  <span className="flex-1 truncate">{t.title}</span>
                  <span className="est">{t.estimateMin || 30}m</span>
                </div>
              ))}
              {unscheduledPool.length === 0 && (
                <div className="px-1.5 py-5 text-center text-xs text-fg-dim">所有待办都已排好日程 🎉</div>
              )}
            </div>
          </aside>
        )}
      </div>
    </div>
  );
};
