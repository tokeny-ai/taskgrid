// Dida365 Pomodoro & Stopwatch Focus Timer powered by @tokeny/ui
import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { Button, Input, Segmented, Select } from '@tokeny/ui';
import { CheckCircle2, Clock, Flame, Pause, Play, RotateCcw, SquareCheck, Timer } from 'lucide-react';
import { api, ApiError } from '../api';
import type { FocusOverview, TaskItem } from '../types';
import { isDone } from './model';

interface Props {
  workspaceId: string;
  tasks: TaskItem[];
  initialTaskId: string | null;
  onLogged: () => void;
  onToast: (msg: string, tone?: 'info' | 'success' | 'error') => void;
}

const PRESETS = [15, 25, 45, 60];

export const FocusView: React.FC<Props> = ({ workspaceId, tasks, initialTaskId, onLogged, onToast }) => {
  const [mode, setMode] = useState<'pomodoro' | 'stopwatch'>('pomodoro');
  const [plannedMin, setPlannedMin] = useState(25);
  const [taskId, setTaskId] = useState<string>(initialTaskId || '');
  const [running, setRunning] = useState(false);
  const [elapsedSec, setElapsedSec] = useState(0);
  const [note, setNote] = useState('');
  const [saving, setSaving] = useState(false);
  const [overview, setOverview] = useState<FocusOverview | null>(null);
  const completingRef = useRef(false);

  useEffect(() => {
    if (initialTaskId) setTaskId(initialTaskId);
  }, [initialTaskId]);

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
  const currentTask = useMemo(() => tasks.find((t) => t.id === taskId) || null, [tasks, taskId]);

  const finishSession = useCallback(
    async (minutesOverride?: number) => {
      if (completingRef.current || saving) return;
      completingRef.current = true;
      setRunning(false);
      const mins = minutesOverride ?? Math.max(1, Math.round(elapsedSec / 60));
      setSaving(true);
      try {
        await api.logFocusSession(workspaceId, {
          taskId: taskId || null,
          actualMin: mins,
          mode,
          noteText: note.trim(),
        });
        setElapsedSec(0);
        setNote('');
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
    [saving, elapsedSec, workspaceId, taskId, mode, note, onToast, loadOverview, onLogged],
  );

  useEffect(() => {
    if (!running) return;
    const timer = window.setInterval(() => {
      setElapsedSec((prev) => {
        const next = prev + 1;
        if (mode === 'pomodoro' && next >= plannedMin * 60) {
          window.setTimeout(() => void finishSession(plannedMin), 0);
          return plannedMin * 60;
        }
        return next;
      });
    }, 1000);
    return () => window.clearInterval(timer);
  }, [running, mode, plannedMin, finishSession]);

  const totalSec = mode === 'pomodoro' ? plannedMin * 60 : Math.max(1500, elapsedSec);
  const displaySec = mode === 'pomodoro' ? Math.max(0, plannedMin * 60 - elapsedSec) : elapsedSec;
  const mm = String(Math.floor(displaySec / 60)).padStart(2, '0');
  const ss = String(displaySec % 60).padStart(2, '0');
  const progress = mode === 'pomodoro' ? Math.min(1, elapsedSec / (plannedMin * 60)) : (elapsedSec % 1500) / 1500;

  const radius = 98;
  const circum = 2 * Math.PI * radius;
  const dashOffset = circum * (1 - progress);

  return (
    <div className="tg-focus-layout">
      {/* Left: Interactive Pomodoro / Stopwatch Dial */}
      <div className="tg-card-box tg-focus-dial-card">
        <Segmented
          size="sm"
          value={mode}
          onValueChange={(next) => {
            if (running || elapsedSec > 0) return;
            setMode(next as 'pomodoro' | 'stopwatch');
            setElapsedSec(0);
          }}
          options={[
            { value: 'pomodoro', label: '番茄倒计时', disabled: running || elapsedSec > 0 },
            { value: 'stopwatch', label: '正计时', disabled: running || elapsedSec > 0 },
          ]}
        />

        <div className="w-full max-w-[340px]">
          <Select
            size="sm"
            aria-label="选择专注任务"
            value={taskId}
            options={[
              { value: '', label: '自由专注（不绑定具体任务）' },
              ...openTasks.map((t) => ({ value: t.id, label: `🎯 ${t.title}` })),
            ]}
            onValueChange={(next) => setTaskId(next ?? '')}
          />
        </div>

        {/* Circular SVG Ring */}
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
            <div className="tg-focus-digits">
              {mm}:{ss}
            </div>
            <div className="tg-focus-sub">
              {running ? '专注心流中…' : elapsedSec > 0 ? '已暂停' : currentTask ? '准备投入当前任务' : '准备开始专注'}
            </div>
          </div>
        </div>

        {mode === 'pomodoro' && !running && elapsedSec === 0 && (
          <div className="flex flex-wrap justify-center gap-1.5">
            {PRESETS.map((m) => (
              <button
                key={m}
                type="button"
                className={`tg-preset-chip${plannedMin === m ? ' active' : ''}`}
                onClick={() => setPlannedMin(m)}
              >
                {m} 分钟
              </button>
            ))}
          </div>
        )}

        <Input
          wrapperClassName="w-full max-w-[340px]"
          placeholder="专注备注（可选，如：完成核心接口联调）"
          value={note}
          maxLength={200}
          onChange={(e) => setNote(e.target.value)}
        />

        <div className="flex flex-wrap items-center justify-center gap-2.5">
          {!running && elapsedSec === 0 ? (
            <>
              <Button
                variant="primary"
                size="lg"
                shape="pill"
                leadingIcon={<Play size={15} />}
                onClick={() => setRunning(true)}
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
                onClick={() => void finishSession(plannedMin)}
              >
                快速记 {plannedMin}m
              </Button>
            </>
          ) : (
            <>
              <Button
                variant="primary"
                size="md"
                shape="pill"
                leadingIcon={running ? <Pause size={15} /> : <Play size={15} />}
                onClick={() => setRunning((r) => !r)}
              >
                {running ? '暂停' : '继续'}
              </Button>
              <Button
                variant="soft"
                size="md"
                shape="pill"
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
                leadingIcon={<RotateCcw size={14} />}
                onClick={() => {
                  setRunning(false);
                  setElapsedSec(0);
                }}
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

      {/* Right: Focus Statistics & Recent Session Timeline */}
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
