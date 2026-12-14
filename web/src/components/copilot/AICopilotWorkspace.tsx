import React, { useState } from 'react';
import { Sparkles } from 'lucide-react';
import { ErrorBoundary, useWindowSizeClass } from '@tokeny/ui';
import type { AIQuotaSnapshot, TaskItem } from '../../types';
import { CopilotPanel } from './CopilotPanel';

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

/**
 * Unified Tokeny AI Assistant Floating Workspace (1:1 aligned with DiagramForge, PhaseGrid & LumaGrid):
 * - Closed:
 *   - Desktop/Tablet: elevated brand-gradient launcher pill at bottom-right with breathing halo & live dot
 *   - Mobile (<600px): compact 48x48 circular FAB above bottom navigation bar
 * - Open (never docks to right edge):
 *   - Desktop/Tablet: elevated floating sheet (`right: 20px, bottom: 20px`, `w-[412px]`, `h-[min(660px,calc(100vh-112px))]`)
 *   - Mobile (<600px): symmetric floating sheet (`left: 12px, right: 12px, top: 56px, bottom: 12px`) with scrim
 * - Stays mounted while closed so an active ReAct Agent stream keeps running uninterrupted.
 */
export const AICopilotWorkspace: React.FC<AICopilotWorkspaceProps> = ({
  open,
  onOpenChange,
  onStreamingChange,
  ...panelProps
}) => {
  const { isCompact } = useWindowSizeClass();
  const [streaming, setStreaming] = useState(false);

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
        data-testid={isCompact ? 'ai-mobile-sheet' : 'ai-floating-panel'}
        aria-label="事格 AI 助手浮窗"
        className={
          !open
            ? 'hidden'
            : isCompact
              ? 'fixed inset-x-3 top-14 bottom-3 z-50 flex flex-col overflow-hidden rounded-2xl border border-line bg-surface shadow-2xl ring-1 ring-black/5 dark:ring-white/10'
              : 'fixed right-5 bottom-5 z-40 flex h-[min(660px,calc(100vh-112px))] w-[412px] max-w-[calc(100vw-32px)] flex-col overflow-hidden rounded-2xl border border-line bg-surface shadow-[0_20px_50px_-12px_rgba(15,23,42,0.28)] ring-1 ring-black/5 dark:ring-white/10'
        }
      >
        <ErrorBoundary variant="panel" title="AI 助手面板出现异常">
          <CopilotPanel
            open={open}
            onClose={() => onOpenChange(false)}
            onStreamingChange={handleStreamingChange}
            {...panelProps}
          />
        </ErrorBoundary>
      </aside>
    </>
  );
};
