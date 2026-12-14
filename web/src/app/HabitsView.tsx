// Dida365 Daily Habit Tracker powered by @tokeny/ui
import React, { useCallback, useEffect, useMemo, useState } from 'react';
import { AdaptiveSheet, Button, ConfirmDialog, IconButton, Input } from '@tokeny/ui';
import { BookOpen, Check, Droplets, Flame, Heart, Plus, Sparkles, Sun, Trash2 } from 'lucide-react';
import { api, ApiError } from '../api';
import type { HabitItem } from '../types';
import { addDaysYmd, dateFromYmd, WEEKDAYS, ymdOf } from './model';

interface Props {
  workspaceId: string;
  onToast: (msg: string, tone?: 'info' | 'success' | 'error') => void;
}

const HABIT_PRESETS: { title: string; icon: string; colorHex: string; goalPerDay: number; unitLabel: string }[] = [
  { title: '每日喝水 8 杯', icon: 'droplets', colorHex: '#0ea5e9', goalPerDay: 8, unitLabel: '杯' },
  { title: '深度阅读 30 分钟', icon: 'book', colorHex: '#4f46e5', goalPerDay: 1, unitLabel: '次' },
  { title: '拉伸与有氧运动', icon: 'flame', colorHex: '#16a34a', goalPerDay: 1, unitLabel: '次' },
  { title: '23:30 前早睡不熬夜', icon: 'sun', colorHex: '#d97706', goalPerDay: 1, unitLabel: '次' },
  { title: '正念冥想 10 分钟', icon: 'heart', colorHex: '#db2777', goalPerDay: 1, unitLabel: '次' },
  { title: '英语听力 / 背单词', icon: 'sparkles', colorHex: '#7c3aed', goalPerDay: 1, unitLabel: '次' },
];

const COLORS = ['#4f46e5', '#0ea5e9', '#16a34a', '#d97706', '#db2777', '#7c3aed', '#0d9488'];

function renderHabitIcon(icon: string) {
  switch (icon) {
    case 'droplets':
      return <Droplets size={18} />;
    case 'book':
      return <BookOpen size={18} />;
    case 'flame':
      return <Flame size={18} />;
    case 'sun':
      return <Sun size={18} />;
    case 'heart':
      return <Heart size={18} />;
    default:
      return <Sparkles size={18} />;
  }
}

export const HabitsView: React.FC<Props> = ({ workspaceId, onToast }) => {
  const [habits, setHabits] = useState<HabitItem[]>([]);
  const [todayYmd, setTodayYmd] = useState<number>(() => ymdOf(new Date()));
  const [loading, setLoading] = useState(true);
  const [createOpen, setCreateOpen] = useState(false);
  const [deleteTarget, setDeleteTarget] = useState<HabitItem | null>(null);

  const [newTitle, setNewTitle] = useState('');
  const [newIcon, setNewIcon] = useState('sparkles');
  const [newColor, setNewColor] = useState('#4f46e5');
  const [newGoal, setNewGoal] = useState(1);
  const [newUnit, setNewUnit] = useState('次');
  const [creating, setCreating] = useState(false);

  const load = useCallback(async () => {
    try {
      const res = await api.listHabits(workspaceId);
      setHabits(res.habits || []);
      if (res.todayYmd) setTodayYmd(res.todayYmd);
    } catch (e) {
      onToast(e instanceof ApiError ? e.message : '加载习惯失败', 'error');
    } finally {
      setLoading(false);
    }
  }, [workspaceId, onToast]);

  useEffect(() => {
    void load();
  }, [load]);

  const recent7Days = useMemo(() => Array.from({ length: 7 }, (_, i) => addDaysYmd(todayYmd, i - 6)), [todayYmd]);

  const handleCheckin = async (h: HabitItem, dayYmd: number) => {
    const curr = h.logs?.[dayYmd] || 0;
    const next = curr < h.goalPerDay ? curr + 1 : 0;
    setHabits((prev) =>
      prev.map((item) =>
        item.id === h.id
          ? {
              ...item,
              logs: { ...item.logs, [dayYmd]: next },
            }
          : item,
      ),
    );
    try {
      await api.checkinHabit(workspaceId, h.id, { dayYmd, count: next });
      await load();
    } catch (e) {
      onToast(e instanceof ApiError ? e.message : '打卡失败', 'error');
      await load();
    }
  };

  const handleCreate = async (e?: React.FormEvent) => {
    e?.preventDefault();
    if (!newTitle.trim() || creating) return;
    setCreating(true);
    try {
      await api.createHabit(workspaceId, {
        title: newTitle.trim(),
        icon: newIcon,
        colorHex: newColor,
        goalPerDay: newGoal,
        unitLabel: newUnit.trim() || '次',
      });
      setCreateOpen(false);
      setNewTitle('');
      setNewGoal(1);
      setNewUnit('次');
      onToast('新习惯已创建，今天就开始第一次打卡吧', 'success');
      await load();
    } catch (err) {
      onToast(err instanceof ApiError ? err.message : '创建习惯失败', 'error');
    } finally {
      setCreating(false);
    }
  };

  const confirmDelete = async (h: HabitItem) => {
    setHabits((prev) => prev.filter((x) => x.id !== h.id));
    try {
      await api.deleteHabit(workspaceId, h.id);
      onToast('习惯已移除', 'info');
    } catch (e) {
      onToast(e instanceof ApiError ? e.message : '移除失败', 'error');
      await load();
    }
  };

  const todayDoneCount = habits.filter((h) => (h.logs?.[todayYmd] || 0) >= h.goalPerDay).length;
  const bestStreakAll = habits.reduce((m, h) => Math.max(m, h.bestStreak || 0, h.currentStreak || 0), 0);

  return (
    <div className="tg-habits">
      <div className="tg-habits-bar">
        <div className="flex flex-wrap items-center gap-3">
          <span className="tg-habit-kpi">
            今日达标 <strong>{todayDoneCount}</strong> / {habits.length}
          </span>
          <span className="tg-habit-kpi">
            <Flame size={14} className="text-orange-500" /> 最高连续坚持 <strong>{bestStreakAll}</strong> 天
          </span>
        </div>
        <Button variant="primary" size="sm" leadingIcon={<Plus size={14} />} onClick={() => setCreateOpen(true)}>
          新建习惯
        </Button>
      </div>

      {/* 7-day header matrix */}
      <div className="tg-card-box overflow-hidden">
        <div className="tg-habit-table-hdr">
          <div className="flex-1">习惯与坚持进度</div>
          <div className="tg-habit-days-hdr">
            {recent7Days.map((ymd) => {
              const d = dateFromYmd(ymd);
              const isToday = ymd === todayYmd;
              return (
                <div key={ymd} className={`tg-habit-daycol${isToday ? ' today' : ''}`}>
                  <span>{isToday ? '今天' : WEEKDAYS[d.getDay()]}</span>
                  <strong>{d.getDate()}</strong>
                </div>
              );
            })}
          </div>
          <div className="w-[128px] text-right">今日快捷打卡</div>
        </div>

        {loading && habits.length === 0 ? (
          <div className="p-9 text-center text-[13px] text-fg-dim">正在加载习惯打卡…</div>
        ) : habits.length === 0 ? (
          <div className="tg-empty py-10">
            <h3>开启第一个日常微习惯</h3>
            <p>支持喝水、阅读、运动等每日定量打卡与连续天数激励</p>
          </div>
        ) : (
          habits.map((h) => {
            const todayCnt = h.logs?.[todayYmd] || 0;
            const todayMet = todayCnt >= h.goalPerDay;
            return (
              <div key={h.id} className="tg-habit-row">
                <div className="tg-habit-info">
                  <span className="tg-habit-icon" style={{ background: `${h.colorHex}20`, color: h.colorHex }}>
                    {renderHabitIcon(h.icon)}
                  </span>
                  <div className="min-w-0">
                    <div className="tg-habit-title">{h.title}</div>
                    <div className="tg-habit-meta">
                      <span className={h.currentStreak > 0 ? 'font-semibold text-orange-500' : ''}>
                        🔥 连续 {h.currentStreak} 天
                      </span>
                      <span>·</span>
                      <span>累计达标 {h.totalDays} 天</span>
                      {h.goalPerDay > 1 && (
                        <>
                          <span>·</span>
                          <span>
                            今日 {todayCnt}/{h.goalPerDay} {h.unitLabel}
                          </span>
                        </>
                      )}
                    </div>
                  </div>
                </div>

                {/* 7 clickable day cells */}
                <div className="tg-habit-days">
                  {recent7Days.map((ymd) => {
                    const cnt = h.logs?.[ymd] || 0;
                    const met = cnt >= h.goalPerDay;
                    const partial = cnt > 0 && !met;
                    return (
                      <button
                        key={ymd}
                        type="button"
                        className={`tg-habit-cell${met ? ' met' : partial ? ' partial' : ''}`}
                        style={
                          met
                            ? { background: h.colorHex, borderColor: h.colorHex, color: '#fff' }
                            : partial
                              ? { borderColor: h.colorHex, color: h.colorHex }
                              : undefined
                        }
                        title={`点击打卡（${cnt}/${h.goalPerDay} ${h.unitLabel}）`}
                        aria-label={`${h.title} ${ymd} 打卡`}
                        onClick={() => void handleCheckin(h, ymd)}
                      >
                        {met ? <Check size={14} strokeWidth={3} /> : partial ? cnt : ''}
                      </button>
                    );
                  })}
                </div>

                <div className="tg-habit-actions">
                  <Button
                    size="sm"
                    variant={todayMet ? 'secondary' : 'soft'}
                    className={
                      todayMet
                        ? 'border-emerald-500/35 bg-emerald-500/12 text-emerald-600 hover:bg-emerald-500/20 dark:text-emerald-400'
                        : undefined
                    }
                    leadingIcon={todayMet ? <Check size={13} /> : undefined}
                    onClick={() => void handleCheckin(h, todayYmd)}
                  >
                    {todayMet
                      ? '已达标'
                      : h.goalPerDay > 1
                        ? `+1 ${h.unitLabel} (${todayCnt}/${h.goalPerDay})`
                        : '今日打卡'}
                  </Button>
                  <IconButton size="sm" label={`移除习惯 ${h.title}`} onClick={() => setDeleteTarget(h)}>
                    <Trash2 size={14} />
                  </IconButton>
                </div>
              </div>
            );
          })
        )}
      </div>

      <AdaptiveSheet
        open={createOpen}
        onOpenChange={setCreateOpen}
        title="新建习惯打卡"
        size="md"
        height="auto"
        footer={
          <>
            <Button variant="secondary" size="sm" onClick={() => setCreateOpen(false)}>
              取消
            </Button>
            <Button
              variant="primary"
              size="sm"
              loading={creating}
              disabled={!newTitle.trim()}
              onClick={() => void handleCreate()}
            >
              保存习惯
            </Button>
          </>
        }
      >
        <div className="mb-4">
          <div className="mb-2 text-xs font-semibold text-fg-muted">热门习惯一键填入</div>
          <div className="flex flex-wrap gap-1.5">
            {HABIT_PRESETS.map((p) => (
              <button
                key={p.title}
                type="button"
                className="tg-preset-chip"
                onClick={() => {
                  setNewTitle(p.title);
                  setNewIcon(p.icon);
                  setNewColor(p.colorHex);
                  setNewGoal(p.goalPerDay);
                  setNewUnit(p.unitLabel);
                }}
              >
                {p.title}
              </button>
            ))}
          </div>
        </div>

        <form onSubmit={handleCreate} className="flex flex-col gap-3">
          <Input
            label="习惯名称"
            wrapperClassName="w-full"
            required
            autoFocus
            value={newTitle}
            maxLength={50}
            placeholder="例如：每日阅读 20 页"
            onChange={(e) => setNewTitle(e.target.value)}
          />
          <div className="grid grid-cols-2 gap-2.5">
            <Input
              label="每日目标数量"
              type="number"
              min={1}
              max={99}
              value={String(newGoal)}
              onChange={(e) => setNewGoal(Math.max(1, Number(e.target.value) || 1))}
            />
            <Input
              label="计量单位"
              value={newUnit}
              maxLength={8}
              placeholder="次 / 杯 / 页 / 分钟"
              onChange={(e) => setNewUnit(e.target.value)}
            />
          </div>
          <div className="tg-field mb-0">
            <span>主题颜色</span>
            <div className="flex gap-2">
              {COLORS.map((c) => (
                <button
                  key={c}
                  type="button"
                  aria-label={`颜色 ${c}`}
                  onClick={() => setNewColor(c)}
                  className="h-6 w-6 cursor-pointer rounded-full transition-transform hover:scale-110"
                  style={{
                    background: c,
                    boxShadow: newColor === c ? '0 0 0 2px var(--tg-surface), 0 0 0 4px var(--tg-text)' : undefined,
                  }}
                />
              ))}
            </div>
          </div>
        </form>
      </AdaptiveSheet>

      {deleteTarget && (
        <ConfirmDialog
          open
          danger
          title="移除习惯"
          message={`确定归档删除习惯「${deleteTarget.title}」吗？`}
          confirmLabel="移除"
          onClose={() => setDeleteTarget(null)}
          onConfirm={() => confirmDelete(deleteTarget)}
        />
      )}
    </div>
  );
};
