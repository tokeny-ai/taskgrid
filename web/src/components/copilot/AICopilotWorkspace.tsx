import React, { useEffect, useState } from 'react';
import { Sparkles } from 'lucide-react';
import { ErrorBoundary, useWindowSizeClass } from '@tokeny/ui';
import type { AIQuotaSnapshot, TaskItem } from '../../types';
import { CopilotPanel } from './CopilotPanel';

const DOCKED_STORAGE_KEY = 'tkg_ai_panel_docked_v1';
const DOCK_WIDTH_STORAGE_KEY = 'tkg_ai_dock_width_v1';
const DEFAULT_AI_DOCK_WIDTH = 380;
const MIN_AI_DOCK_WIDTH = 320;
const MAX_AI_DOCK_WIDTH = 600;

function clampDockWidth(w: number): number {
  return Math.max(MIN_AI_DOCK_WIDTH, Math.min(MAX_AI_DOCK_WIDTH, Math.round(w)));
}

function loadInitialDocked(): boolean {
  try {
    return window.localStorage.getItem(DOCKED_STORAGE_KEY) === '1';
  } catch {
    return false;
  }
}

function loadInitialDockWidth(): number {
  try {
    const raw = Number(window.localStorage.getItem(DOCK_WIDTH_STORAGE_KEY));
    if (Number.isFinite(raw) && raw >= MIN_AI_DOCK_WIDTH && raw <= MAX_AI_DOCK_WIDTH) {
      return Math.round(raw);
    }
  } catch {
    // ignore storage errors
  }
  return DEFAULT_AI_DOCK_WIDTH;
}

export interface AICopilotWorkspaceProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  workspaceId: string;
  workspaceName: string;
  userId: string;
  spaceKind: 'personal' | 'team';
  managed: boolean;
  currentView: string;
  selectedTask: TaskItem | null;
  quota: AIQuotaSnapshot | null;
  onRefreshQuota: () => void;
  onApplied: () => void;
  onStreamingChange?: (streaming: boolean) => void;
  onToast?: (msg: string, tone?: 'info' | 'success' | 'error') => void;
}

export const AICopilotWorkspace: React.FC<AICopilotWorkspaceProps> = ({
  open,
  onOpenChange,
  onStreamingChange,
  ...panelProps
}) => {
  const { isCompact } = useWindowSizeClass();
  const [streaming, setStreaming] = useState(false);
  const [docked, setDocked] = useState<boolean>(loadInitialDocked);
  const [dockWidth, setDockWidth] = useState<number>(loadInitialDockWidth);
  const [drag, setDrag] = useState<{ pointerId: number; startX: number; startWidth: number } | null>(null);

  const isDocked = open && !isCompact && docked;
  if (drag && !isDocked) setDrag(null);
  const resizing = drag !== null;

  useEffect(() => {
    if (!resizing) return;
    const prevUserSelect = document.body.style.userSelect;
    document.body.style.userSelect = 'none';
    return () => {
      document.body.style.userSelect = prevUserSelect;
    };
  }, [resizing]);

  const toggleDock = () => {
    setDocked((prev) => {
      const next = !prev;
      try {
        window.localStorage.setItem(DOCKED_STORAGE_KEY, next ? '1' : '0');
      } catch {
        // ignore storage errors
      }
      return next;
    });
  };

  const updateDockWidth = (nextWidth: number) => {
    const clamped = clampDockWidth(nextWidth);
    setDockWidth(clamped);
    try {
      window.localStorage.setItem(DOCK_WIDTH_STORAGE_KEY, String(clamped));
    } catch {
      // ignore storage errors
    }
  };

  const handleStreamingChange = (next: boolean) => {
    setStreaming(next);
    onStreamingChange?.(next);
  };

  return (
    <>
      {!open && (
        <div
          className={
            isCompact
              ? 'fixed right-4 bottom-[140px] z-40'
              : 'fixed right-5 bottom-5 z-40'
          }
        >
          <span className="pointer-events-none absolute -inset-1.5 animate-[pulse_2.8s_ease-in-out_infinite] rounded-full bg-indigo-500/30 blur-md" />
          <button
            type="button"
            data-testid="ai-copilot-fab"
            title="打开事格 AI 助手"
            aria-label="打开事格 AI 助手"
            onClick={() => onOpenChange(true)}
            className={
              isCompact
                ? 'group relative flex h-12 w-12 items-center justify-center rounded-full border border-white/25 bg-gradient-to-br from-[#4f46e5] via-[#5b52f0] to-[#7c3aed] text-white shadow-[0_12px_28px_-6px_rgba(79,70,229,0.68)] ring-4 ring-indigo-500/20 transition-all active:scale-95 cursor-pointer'
                : 'group relative flex h-13 items-center gap-2.5 rounded-full border border-white/25 bg-gradient-to-br from-[#4f46e5] via-[#5b52f0] to-[#7c3aed] pr-5 pl-3.5 text-white shadow-[0_14px_36px_-6px_rgba(79,70,229,0.65)] ring-4 ring-indigo-500/20 transition-all hover:-translate-y-0.5 hover:from-[#4338ca] hover:to-[#6d28d9] hover:shadow-[0_18px_42px_-6px_rgba(79,70,229,0.75)] hover:ring-indigo-500/30 active:translate-y-0 cursor-pointer'
            }
          >
            {isCompact ? (
              <Sparkles className="h-5 w-5 shrink-0 transition-transform group-hover:rotate-12" />
            ) : (
              <>
                <span className="flex h-8 w-8 shrink-0 items-center justify-center rounded-full bg-white/18">
                  <Sparkles className="h-4.5 w-4.5 shrink-0 transition-transform group-hover:rotate-12" />
                </span>
                <span className="flex flex-col items-start leading-tight">
                  <span className="text-[13px] font-semibold tracking-wide">AI 助手</span>
                  <span className="text-[10.5px] text-indigo-100/90">时间块 · 拆解 · 协同</span>
                </span>
              </>
            )}
            {streaming && (
              <span
                className={
                  isCompact
                    ? 'absolute -top-0.5 -right-0.5 flex h-3.5 w-3.5'
                    : 'absolute top-0 right-1 flex h-3.5 w-3.5'
                }
                title="AI 助手执行中"
              >
                <span className="absolute inline-flex h-full w-full animate-ping rounded-full bg-emerald-300 opacity-85" />
                <span className="relative inline-flex h-3.5 w-3.5 rounded-full border-2 border-white bg-emerald-400" />
              </span>
            )}
          </button>
        </div>
      )}

      {open && isCompact && (
        <div
          aria-hidden="true"
          onClick={() => onOpenChange(false)}
          className="fixed inset-0 z-40 bg-slate-950/35 backdrop-blur-[2px]"
        />
      )}

      <aside
        data-testid={
          isCompact
            ? 'ai-mobile-sheet'
            : isDocked
              ? 'ai-docked-panel'
              : 'ai-floating-panel'
        }
        aria-label={isDocked ? '事格 AI 助手侧边栏' : '事格 AI 助手浮窗'}
        className={
          !open
            ? 'hidden'
            : isCompact
              ? 'fixed inset-x-3 top-14 bottom-3 z-50 flex flex-col overflow-hidden rounded-2xl border border-line bg-surface shadow-2xl ring-1 ring-black/5 dark:ring-white/10'
              : isDocked
                ? 'relative z-20 flex h-full min-h-0 shrink-0 flex-col border-l border-line bg-surface'
                : 'fixed right-5 bottom-5 z-40 flex h-[min(660px,calc(100vh-112px))] w-[412px] max-w-[calc(100vw-32px)] flex-col overflow-hidden rounded-2xl border border-line bg-surface shadow-[0_20px_50px_-12px_rgba(15,23,42,0.28)] ring-1 ring-black/5 dark:ring-white/10'
        }
        style={isDocked ? { width: dockWidth } : undefined}
      >
        {isDocked && (
          <div
            role="separator"
            aria-orientation="vertical"
            aria-label="调整 AI 助手宽度"
            aria-valuenow={dockWidth}
            aria-valuemin={MIN_AI_DOCK_WIDTH}
            aria-valuemax={MAX_AI_DOCK_WIDTH}
            tabIndex={0}
            data-testid="ai-dock-resize-handle"
            title="拖动调整宽度，双击恢复默认"
            onPointerDown={(e) => {
              if (e.button !== 0) return;
              e.preventDefault();
              e.currentTarget.setPointerCapture(e.pointerId);
              setDrag({ pointerId: e.pointerId, startX: e.clientX, startWidth: dockWidth });
            }}
            onPointerMove={(e) => {
              if (!drag || drag.pointerId !== e.pointerId) return;
              updateDockWidth(drag.startWidth + (drag.startX - e.clientX));
            }}
            onPointerUp={(e) => {
              if (!drag || drag.pointerId !== e.pointerId) return;
              e.currentTarget.releasePointerCapture(e.pointerId);
              setDrag(null);
            }}
            onLostPointerCapture={(e) => {
              if (drag?.pointerId === e.pointerId) setDrag(null);
            }}
            onDoubleClick={() => updateDockWidth(DEFAULT_AI_DOCK_WIDTH)}
            onKeyDown={(e) => {
              if (e.key === 'ArrowLeft' || e.key === 'ArrowRight') {
                e.preventDefault();
                updateDockWidth(dockWidth + (e.key === 'ArrowLeft' ? 16 : -16));
              }
            }}
            className="group absolute inset-y-0 -left-[3px] z-30 w-1.5 cursor-col-resize touch-none outline-none"
          >
            <span
              className={`pointer-events-none absolute inset-y-0 left-1/2 -translate-x-1/2 transition-colors ${
                resizing
                  ? 'w-0.5 bg-brand'
                  : 'w-px bg-transparent group-hover:w-0.5 group-hover:bg-brand/70 group-focus-visible:w-0.5 group-focus-visible:bg-brand'
              }`}
            />
          </div>
        )}

        <div className="flex min-h-0 flex-1 flex-col overflow-hidden">
          <ErrorBoundary variant="panel" title="AI 助手面板出现异常">
            <CopilotPanel
              open={open}
              docked={isDocked}
              onToggleDock={isCompact ? undefined : toggleDock}
              onClose={() => onOpenChange(false)}
              onStreamingChange={handleStreamingChange}
              {...panelProps}
            />
          </ErrorBoundary>
        </div>
      </aside>
    </>
  );
};
