// Shared small UI primitives aligned with @tokeny/ui
import React, { useEffect, useRef } from 'react';
import { Tag, type Tone } from '@tokeny/ui';
import { Check } from 'lucide-react';
import type { TaskPriority } from '../types';
import { avatarColor, initialOf, PRIORITY_META } from './model';

export function useClickOutside<T extends HTMLElement>(open: boolean, onClose: () => void) {
  const ref = useRef<T>(null);
  const cb = useRef(onClose);
  cb.current = onClose;
  useEffect(() => {
    if (!open) return;
    const onDown = (e: MouseEvent) => {
      if (ref.current && !ref.current.contains(e.target as Node)) cb.current();
    };
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') cb.current();
    };
    document.addEventListener('mousedown', onDown);
    document.addEventListener('keydown', onKey);
    return () => {
      document.removeEventListener('mousedown', onDown);
      document.removeEventListener('keydown', onKey);
    };
  }, [open]);
  return ref;
}

export const Avatar: React.FC<{ name: string; seed?: string; size?: 'sm' | 'md'; title?: string }> = ({
  name,
  seed,
  size = 'md',
  title,
}) => (
  <span
    className={`tg-avatar${size === 'sm' ? ' sm' : ''}`}
    style={{ background: avatarColor(seed || name) }}
    title={title || name}
  >
    {initialOf(name)}
  </span>
);

const PRIO_TONE: Record<TaskPriority, Tone> = {
  p0: 'danger',
  p1: 'warning',
  p2: 'info',
  p3: 'neutral',
};

export const PriorityPill: React.FC<{ priority: TaskPriority }> = ({ priority }) => {
  const m = PRIORITY_META[priority];
  return (
    <Tag size="sm" tone={PRIO_TONE[priority]}>
      {m.label}
    </Tag>
  );
};

export const CheckCircle: React.FC<{
  checked: boolean;
  onToggle: () => void;
  large?: boolean;
  label?: string;
}> = ({ checked, onToggle, large, label }) => (
  <button
    type="button"
    className={`tg-check${checked ? ' on' : ''}${large ? ' lg' : ''}`}
    aria-label={label || (checked ? '标记为未完成' : '标记为已完成')}
    title={checked ? '标记为未完成' : '标记为已完成'}
    onClick={(e) => {
      e.stopPropagation();
      onToggle();
    }}
  >
    <Check size={large ? 14 : 12} strokeWidth={3} />
  </button>
);
