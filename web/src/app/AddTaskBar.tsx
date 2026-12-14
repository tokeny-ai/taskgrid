// "+ 添加任务" bar with natural-language hints & @tokeny/ui Top-Layer Calendar picker
import React, { useMemo, useRef, useState } from 'react';
import { Button, Calendar, FloatingSurface, formatIsoDate, isImeComposing } from '@tokeny/ui';
import { CalendarDays, Plus, Star, Sun, X } from 'lucide-react';
import { parseQuickInputPreview } from '../interaction/quickLexer';
import { formatDue, inputDateValue, parseInputDate } from './model';
import type { TaskItem } from '../types';

export interface AddOptions {
  dueAtMs: number | null;
  important: boolean;
  myDay: boolean;
}

interface Props {
  placeholder?: string;
  defaultMyDay?: boolean;
  defaultImportant?: boolean;
  hideMyDay?: boolean;
  onAdd: (text: string, opts: AddOptions) => Promise<boolean>;
}

export const AddTaskBar: React.FC<Props> = ({ placeholder = '添加任务', defaultMyDay, defaultImportant, hideMyDay, onAdd }) => {
  const [text, setText] = useState('');
  const [focused, setFocused] = useState(false);
  const [dueAtMs, setDueAtMs] = useState<number | null>(null);
  const [important, setImportant] = useState(Boolean(defaultImportant));
  const [myDay, setMyDay] = useState(Boolean(defaultMyDay));
  const [busy, setBusy] = useState(false);
  const [dateOpen, setDateOpen] = useState(false);
  const inputRef = useRef<HTMLInputElement>(null);
  const wrapRef = useRef<HTMLDivElement>(null);
  const dateBtnRef = useRef<HTMLButtonElement>(null);

  const preview = useMemo(() => (text.trim() ? parseQuickInputPreview(text) : null), [text]);
  const dueLabel = dueAtMs ? formatDue({ dueAtMs, dueTick: -1, status: 'todo' } as TaskItem)?.text : null;

  const reset = () => {
    setText('');
    setDueAtMs(null);
    setImportant(Boolean(defaultImportant));
    setMyDay(Boolean(defaultMyDay));
  };

  const submit = async () => {
    const t = text.trim();
    if (!t || busy) return;
    setBusy(true);
    const ok = await onAdd(t, { dueAtMs, important, myDay });
    setBusy(false);
    if (ok) {
      reset();
      inputRef.current?.focus();
    }
  };

  const open = focused || dateOpen || text.length > 0;

  return (
    <div
      ref={wrapRef}
      className={`tg-add${open ? ' focused' : ''}`}
      onBlur={(e) => {
        if (!dateOpen && !wrapRef.current?.contains(e.relatedTarget as Node)) setFocused(false);
      }}
    >
      <div className="tg-add-row" onClick={() => inputRef.current?.focus()}>
        <Plus size={19} className="tg-plus" />
        <input
          ref={inputRef}
          value={text}
          placeholder={placeholder}
          aria-label="添加任务"
          maxLength={500}
          onFocus={() => setFocused(true)}
          onChange={(e) => setText(e.target.value)}
          onKeyDown={(e) => {
            if (e.key === 'Enter' && !isImeComposing(e)) {
              e.preventDefault();
              void submit();
            }
            if (e.key === 'Escape') {
              setDateOpen(false);
              reset();
              inputRef.current?.blur();
            }
          }}
        />
      </div>
      {open && (
        <div className="tg-add-foot">
          <div className="tg-add-opts">
            <button
              ref={dateBtnRef}
              type="button"
              className={`tg-add-chip${dueAtMs ? ' on' : ''}`}
              title="设置截止日期"
              aria-haspopup="dialog"
              aria-expanded={dateOpen}
              onClick={() => setDateOpen((v) => !v)}
            >
              <CalendarDays size={14} />
              <span>{dueLabel || '截止日期'}</span>
              {dueAtMs && (
                <span
                  role="button"
                  tabIndex={0}
                  aria-label="清除截止日期"
                  onClick={(e) => {
                    e.stopPropagation();
                    setDueAtMs(null);
                    setDateOpen(false);
                  }}
                >
                  <X size={11} />
                </span>
              )}
            </button>
            <FloatingSurface
              open={dateOpen}
              onClose={() => setDateOpen(false)}
              triggerRef={dateBtnRef}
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
                  { label: '下周', offset: 7 },
                ].map((preset) => (
                  <Button
                    key={preset.label}
                    size="sm"
                    variant="soft"
                    className="h-6 flex-1 px-2 text-[11px]"
                    onClick={() => {
                      const d = new Date();
                      d.setDate(d.getDate() + preset.offset);
                      setDueAtMs(parseInputDate(formatIsoDate(d)));
                      setDateOpen(false);
                    }}
                  >
                    {preset.label}
                  </Button>
                ))}
              </div>
              <Calendar
                value={inputDateValue(dueAtMs) || null}
                weekStartsOn={1}
                onSelect={(iso) => {
                  setDueAtMs(parseInputDate(iso));
                  setDateOpen(false);
                }}
              />
            </FloatingSurface>
            <button
              type="button"
              className={`tg-add-chip${important ? ' on' : ''}`}
              onClick={() => setImportant((v) => !v)}
              title="标记为重要"
            >
              <Star size={14} fill={important ? 'currentColor' : 'none'} /> 重要
            </button>
            {!hideMyDay && (
              <button
                type="button"
                className={`tg-add-chip${myDay ? ' on' : ''}`}
                onClick={() => setMyDay((v) => !v)}
                title="添加到我的一天"
              >
                <Sun size={14} /> 我的一天
              </button>
            )}
            {preview && preview.spans.length > 0 && (
              <span className="tg-parse-chips ml-1.5">
                {preview.spans.map((s, i) => (
                  <span key={i} className="tg-parse-chip">
                    {s.label}
                  </span>
                ))}
              </span>
            )}
          </div>
          <Button variant="primary" size="sm" disabled={!text.trim()} loading={busy} onClick={() => void submit()}>
            添加
          </Button>
        </div>
      )}
    </div>
  );
};
