// Dida365 Pomodoro & Stopwatch Focus Timer powered by @tokeny/ui (wall-clock persisted across views & tabs)
import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { Button, Input, Segmented, Select } from '@tokeny/ui';
import { CheckCircle2, Clock, Flame, Pause, Play, RotateCcw, SquareCheck, Timer } from 'lucide-react';
import { api, ApiError } from '../api';
import type { FocusOverview, TaskItem } from '../types';
import {
  bindFocusTaskIfIdle,
  computeElapsedSec,
  focusTimerScopeKey,
  formatTimerClock,
  pauseFocusTimer,
  patchFocusTimer,
  resetFocusTimer,
  startFocusTimer,
  useFocusTimer,
} from './focusTimerStore';
import { isDone } from './model';

interface Props {
  workspaceId: string;
  userId?: string;
  tasks: TaskItem[];
  initialTaskId: string | null;
  onLogged: () => void;
  onToast: (msg: string, tone?: 'info' | 'success' | 'error') => void;
}

const PRESETS = [15, 25, 45, 60];

export const FocusView: React.FC<Props> = ({
  workspaceId,
  userId = 'local',
  tasks,
  initialTaskId,
  onLogged,
  onToast,
}) => {
  const scopeKey = focusTimerScopeKey(userId, workspaceId);
  const { state: timer, nowMs } = useFocusTimer(scopeKey);
  const [saving, setSaving] = useState(false);
  const [overview, setOverview] = useState<FocusOverview | null>(null);
  const completingRef = useRef(false);

  useEffect(() => {
    if (initialTaskId) {
      bindFocusTaskIfIdle(scopeKey, initialTaskId);
    }
  }, [initialTaskId, scopeKey]);

  const loadOverview = useCallback(() => {
    api
      .getFocusLogs(workspaceId)
      .then((res) => setOverview(res))
      .catch(() => {});
  }, [workspaceId]);

  useEffect(() => {
    loadOverview();
  }, [loadOverview]);

  const openTasks = useMemo(() => tasks.filter((t) => !isDone(t)), [tasks]);
  const currentTask = useMemo(() => tasks.find((t) => t.id === timer.taskId) || null, [tasks, timer.taskId]);

  const running = timer.status === 'running';
  const paused = timer.status === 'paused';
  const active = running || paused;
  const { mm, ss, elapsedSec } = formatTimerClock(timer, nowMs);

  const finishSession = useCallback(
    async (minutesOverride?: number) => {
      if (completingRef.current || saving) return;
      completingRef.current = true;
      const latestElapsed = computeElapsedSec(timer, Date.now());
      pauseFocusTimer(scopeKey);
      const mins = minutesOverride ?? Math.max(1, Math.round(latestElapsed / 60));
      setSaving(true);
      try {
        await api.logFocusSession(workspaceId, {
          taskId: timer.taskId || null,
          actualMin: mins,
          mode: timer.mode,
          noteText: timer.note.trim(),
        });
        resetFocusTimer(scopeKey, true);
        onToast(`已记录 ${mins} 分钟专注时长 🎉`, 'success');
        loadOverview();
        onLogged();
      } catch (e) {
        onToast(e instanceof ApiError ? e.message : '记录专注失败', 'error');
      } finally {
        setSaving(false);
        completingRef.current = false;
      }
    },
    [saving, timer, scopeKey, workspaceId, onToast, loadOverview, onLogged],
  );

  useEffect(() => {
    if (running && timer.mode === 'pomodoro' && elapsedSec >= timer.plannedMin * 60) {
      void finishSession(timer.plannedMin);
    }
  }, [running, timer.mode, timer.plannedMin, elapsedSec, finishSession]);

  const totalSec = timer.mode === 'pomodoro' ? timer.plannedMin * 60 : Math.max(1500, elapsedSec);
  const progress =
    timer.mode === 'pomodoro'
      ? Math.min(1, elapsedSec / Math.max(1, timer.plannedMin * 60))
      : (elapsedSec % 1500) / 1500;

  const radius = 98;
  const circum = 2 * Math.PI * radius;
  const dashOffset = circum * (1 - progress);

  return (
    <div className="tg-focus-layout">
      <div className="tg-card-box tg-focus-dial-card">
        <Segmented
          size="sm"
          value={timer.mode}
          onValueChange={(next) => {
            if (active) return;
            patchFocusTimer(scopeKey, { mode: next as 'pomodoro' | 'stopwatch' });
          }}
          options={[
            { value: 'pomodoro', label: '番茄倒计时', disabled: active },
            { value: 'stopwatch', label: '正计时', disabled: active },
          ]}
        />

        <div className="w-full max-w-[340px]">
          <Select
            size="sm"
            aria-label="选择专注任务"
            value={timer.taskId}
            options={[
              { value: '', label: '自由专注（不绑定具体任务）' },
              ...openTasks.map((t) => ({ value: t.id, label: `🎯 ${t.title}` })),
            ]}
            onValueChange={(next) => patchFocusTimer(scopeKey, { taskId: next ?? '' })}
          />
        </div>

        <div className="tg-focus-ring-wrap">
          <svg width={236} height={236} viewBox="0 0 236 236">
            <circle cx="118" cy="118" r={radius} fill="none" stroke="var(--tg-border)" strokeWidth="10" />
            <circle
              cx="118"
              cy="118"
              r={radius}
              fill="none"
              stroke="var(--tg-accent)"
              strokeWidth="10"
              strokeLinecap="round"
              strokeDasharray={circum}
              strokeDashoffset={dashOffset}
              transform="rotate(-90 118 118)"
              style={{ transition: 'stroke-dashoffset 0.35s linear', opacity: running ? 1 : 0.72 }}
            />
          </svg>
          <div className="tg-focus-ring-center">
            <div className="tg-focus-digits" data-testid="focus-timer-digits">
              {mm}:{ss}
            </div>
            <div className="tg-focus-sub" data-testid="focus-timer-status">
              {running ? '专注心流中…' : paused ? '已暂停' : currentTask ? '准备投入当前任务' : '准备开始专注'}
            </div>
          </div>
        </div>

        {timer.mode === 'pomodoro' && !active && (
          <div className="flex flex-wrap justify-center gap-1.5">
            {PRESETS.map((m) => (
              <button
                key={m}
                type="button"
                className={`tg-preset-chip${timer.plannedMin === m ? ' active' : ''}`}
                onClick={() => patchFocusTimer(scopeKey, { plannedMin: m })}
              >
                {m} 分钟
              </button>
            ))}
          </div>
        )}

        <Input
          wrapperClassName="w-full max-w-[340px]"
          placeholder="专注备注（可选，如：完成核心接口联调）"
          value={timer.note}
          maxLength={200}
          onChange={(e) => patchFocusTimer(scopeKey, { note: e.target.value })}
        />

        <div className="flex flex-wrap items-center justify-center gap-2.5">
          {!active ? (
            <>
              <Button
                variant="primary"
                size="lg"
                shape="pill"
                data-testid="focus-start-btn"
                leadingIcon={<Play size={15} />}
                onClick={() => startFocusTimer(scopeKey)}
              >
                开始专注
              </Button>
              <Button
                variant="secondary"
                size="lg"
                shape="pill"
                loading={saving}
                leadingIcon={<CheckCircle2 size={14} />}
                title="快速补记一个已完成的番茄钟"
                onClick={() => void finishSession(timer.plannedMin)}
              >
                快速记 {timer.plannedMin}m
              </Button>
            </>
          ) : (
            <>
              <Button
                variant="primary"
                size="md"
                shape="pill"
                data-testid="focus-toggle-btn"
                leadingIcon={running ? <Pause size={15} /> : <Play size={15} />}
                onClick={() => (running ? pauseFocusTimer(scopeKey) : startFocusTimer(scopeKey))}
              >
                {running ? '暂停' : '继续'}
              </Button>
              <Button
                variant="soft"
                size="md"
                shape="pill"
                data-testid="focus-finish-btn"
                loading={saving}
                leadingIcon={<SquareCheck size={15} />}
                onClick={() => void finishSession()}
              >
                完成并记录
              </Button>
              <Button
                variant="secondary"
                size="md"
                shape="pill"
                data-testid="focus-reset-btn"
                leadingIcon={<RotateCcw size={14} />}
                onClick={() => resetFocusTimer(scopeKey)}
              >
                放弃本次
              </Button>
            </>
          )}
        </div>
        {totalSec > 0 && currentTask && currentTask.actualFocusMin > 0 && (
          <div className="text-xs text-fg-muted">
            该任务已累计专注 <strong className="text-fg">{currentTask.actualFocusMin}</strong> 分钟
          </div>
        )}
      </div>

      <div className="flex min-w-0 flex-col gap-3.5">
        <div className="tg-stat-grid" style={{ gridTemplateColumns: 'repeat(2, minmax(0, 1fr))' }}>
          <div className="tg-stat-card">
            <div className="tg-stat-icon brand">
              <Timer size={18} />
            </div>
            <div>
              <div className="tg-stat-val">{overview?.todaySessions ?? 0}</div>
              <div className="tg-stat-lbl">今日番茄次数</div>
            </div>
          </div>
          <div className="tg-stat-card">
            <div className="tg-stat-icon info">
              <Clock size={18} />
            </div>
            <div>
              <div className="tg-stat-val">{overview?.todayFocusMin ?? 0}m</div>
              <div className="tg-stat-lbl">今日专注时长</div>
            </div>
          </div>
          <div className="tg-stat-card">
            <div className="tg-stat-icon success">
              <CheckCircle2 size={18} />
            </div>
            <div>
              <div className="tg-stat-val">{overview?.weekFocusMin ?? 0}m</div>
              <div className="tg-stat-lbl">本周累计专注</div>
            </div>
          </div>
          <div className="tg-stat-card">
            <div className="tg-stat-icon warning">
              <Flame size={18} />
            </div>
            <div>
              <div className="tg-stat-val">{overview?.totalFocusMin ?? 0}m</div>
              <div className="tg-stat-lbl">历史总专注</div>
            </div>
          </div>
        </div>

        <div className="tg-card-box flex-1 overflow-y-auto p-4 tk-scrollbar">
          <h3 className="mb-3 text-[14.5px] font-bold text-fg">专注记录明细</h3>
          {!overview || overview.logs.length === 0 ? (
            <div className="py-8 text-center text-[13px] text-fg-dim">
              还没有专注记录，点击左侧「开始专注」开启第一个番茄钟吧
            </div>
          ) : (
            <div className="flex flex-col gap-2">
              {overview.logs.map((log) => (
                <div key={log.id} className="tg-focus-log-row">
                  <div className="min-w-0 flex-1">
                    <div className="truncate text-[13.5px] font-semibold text-fg">
                      {log.taskTitle || '自由专注'}
                    </div>
                    <div className="mt-0.5 text-xs text-fg-muted">
                      {log.mode === 'pomodoro' ? '番茄钟' : '正计时'}
                      {log.noteText ? ` · ${log.noteText}` : ''} ·{' '}
                      {new Date(log.endedAtMs).toLocaleTimeString('zh-CN', { hour: '2-digit', minute: '2-digit' })}
                    </div>
                  </div>
                  <span className="tg-focus-min-badge">+{log.actualMin} 分钟</span>
                </div>
              ))}
            </div>
          )}
        </div>
      </div>
    </div>
  );
};
