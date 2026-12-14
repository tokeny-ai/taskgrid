import React, { useEffect, useRef, useState } from 'react';
import { Check, ChevronDown, ImageIcon, KeyRound, Search, Sparkles } from 'lucide-react';
import type { AIModelInfo } from '../../types';

export interface CopilotModelSelectProps {
  panelOpen?: boolean;
  managed: boolean;
  models: AIModelInfo[];
  model: string;
  onModelChange: (id: string) => void;
  byokModel: string;
  onOpenSettings: () => void;
}

export const CopilotModelSelect: React.FC<CopilotModelSelectProps> = ({
  panelOpen = true,
  managed,
  models,
  model,
  onModelChange,
  byokModel,
  onOpenSettings,
}) => {
  const [open, setOpen] = useState(false);
  const [query, setQuery] = useState('');
  const rootRef = useRef<HTMLDivElement>(null);

  useEffect(() => {
    if (!panelOpen) {
      setOpen(false);
      setQuery('');
    }
  }, [panelOpen]);

  useEffect(() => {
    if (!panelOpen || !open) return;
    const onDown = (e: MouseEvent) => {
      if (!rootRef.current?.contains(e.target as Node)) setOpen(false);
    };
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') setOpen(false);
    };
    window.addEventListener('mousedown', onDown);
    window.addEventListener('keydown', onKey);
    return () => {
      window.removeEventListener('mousedown', onDown);
      window.removeEventListener('keydown', onKey);
    };
  }, [panelOpen, open]);

  if (!managed) {
    return (
      <button
        type="button"
        data-testid="tokeny-model-select"
        title={byokModel ? '自带密钥 · 点击修改模型配置' : '配置 OpenAI 兼容模型密钥'}
        onClick={onOpenSettings}
        className={`inline-flex h-7 min-w-0 max-w-[176px] items-center gap-1.5 rounded-lg border px-2 text-[11px] font-medium transition-colors cursor-pointer ${
          byokModel
            ? 'border-line bg-surface text-fg hover:border-line-strong'
            : 'border-amber-500/40 bg-amber-500/12 text-amber-700 hover:bg-amber-500/20 dark:text-amber-300'
        }`}
      >
        {byokModel ? (
          <>
            <span className="h-1.5 w-1.5 shrink-0 rounded-full bg-emerald-500" />
            <span className="truncate">{byokModel}</span>
          </>
        ) : (
          <>
            <KeyRound className="h-3 w-3 shrink-0" />
            <span className="truncate">未接入模型 · 点击配置</span>
          </>
        )}
      </button>
    );
  }

  const q = query.trim().toLowerCase();
  const visible = q
    ? models.filter((m) => m.id.toLowerCase().includes(q) || (m.ownedBy ?? '').toLowerCase().includes(q))
    : models;

  return (
    <div ref={rootRef} className="relative min-w-0">
      <button
        type="button"
        data-testid="tokeny-model-select"
        title="选择 Tokeny 云端托管模型"
        onClick={() => {
          setOpen((v) => !v);
          setQuery('');
        }}
        className={`inline-flex h-7 min-w-0 max-w-[172px] items-center gap-1.5 rounded-lg border bg-surface px-2 text-[11px] font-medium text-fg transition-colors cursor-pointer ${
          open ? 'border-brand ring-2 ring-brand/15' : 'border-line hover:border-line-strong'
        }`}
      >
        <span className="h-1.5 w-1.5 shrink-0 rounded-full bg-emerald-500" />
        <span className="truncate">{model || '选择模型'}</span>
        <ChevronDown className={`h-3 w-3 shrink-0 text-fg-dim transition-transform ${open ? 'rotate-180' : ''}`} />
      </button>

      {panelOpen && open && (
        <div className="absolute bottom-9 left-0 z-50 w-[264px] overflow-hidden rounded-xl border border-line bg-elevated p-1 shadow-xl">
          <div className="px-2 pt-1 pb-1.5 text-[10.5px] font-semibold text-fg-muted">
            选择模型 · Tokeny 托管网关
          </div>
          {models.length > 6 && (
            <div className="relative mx-1 mb-1">
              <Search className="absolute left-2 top-1/2 h-3 w-3 -translate-y-1/2 text-fg-dim" />
              <input
                autoFocus
                value={query}
                onChange={(e) => setQuery(e.target.value)}
                placeholder="搜索模型名称"
                className="h-7 w-full rounded-md border border-line bg-subtle pl-6 pr-2 text-[11px] text-fg placeholder:text-fg-dim outline-none focus:border-brand focus:bg-surface"
              />
            </div>
          )}
          <div className="max-h-[260px] overflow-y-auto">
            {visible.map((m) => {
              const selected = m.id === model;
              return (
                <button
                  key={m.id}
                  type="button"
                  onClick={() => {
                    onModelChange(m.id);
                    setOpen(false);
                  }}
                  className={`flex w-full items-center gap-2 rounded-lg px-2 py-1.5 text-left transition-colors cursor-pointer ${
                    selected ? 'bg-brand-soft/80' : 'hover:bg-subtle'
                  }`}
                >
                  <span className="min-w-0 flex-1">
                    <span className={`block truncate text-[11.5px] ${selected ? 'font-semibold text-brand' : 'font-medium text-fg'}`}>
                      {m.id}
                    </span>
                    {m.ownedBy && <span className="block truncate text-[10px] text-fg-muted">{m.ownedBy}</span>}
                  </span>
                  {m.thinking && (
                    <span className="inline-flex shrink-0 items-center gap-0.5 rounded bg-violet-500/12 px-1 py-px text-[9.5px] font-semibold text-violet-600 dark:text-violet-300">
                      <Sparkles className="h-2.5 w-2.5" />
                      思考
                    </span>
                  )}
                  {m.vision === true && (
                    <span className="inline-flex shrink-0 items-center gap-0.5 rounded bg-sky-500/12 px-1 py-px text-[9.5px] font-semibold text-sky-600 dark:text-sky-300">
                      <ImageIcon className="h-2.5 w-2.5" />
                      识图
                    </span>
                  )}
                  {selected && <Check className="h-3.5 w-3.5 shrink-0 text-brand" />}
                </button>
              );
            })}
            {visible.length === 0 && (
              <div className="px-2 py-3 text-center text-[11px] text-fg-muted">没有匹配的模型</div>
            )}
          </div>
        </div>
      )}
    </div>
  );
};
