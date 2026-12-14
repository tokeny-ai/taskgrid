import React, { useEffect, useState } from 'react';
import { createPortal } from 'react-dom';
import {
  AlertTriangle,
  BarChart3,
  BookOpen,
  Brain,
  CalendarClock,
  Check,
  CheckSquare,
  ChevronRight,
  Coins,
  Copy,
  ExternalLink,
  FileSearch,
  FileText,
  GitBranch,
  GitPullRequestArrow,
  KeyRound,
  ListPlus,
  Loader2,
  Minimize2,
  PencilLine,
  RefreshCw,
  ShieldCheck,
  StickyNote,
  Terminal,
  Wrench,
  X,
  XCircle,
} from 'lucide-react';
import { Badge, Button, Checkbox } from '@tokeny/ui';
import type { AIProposal, AIProposalItem } from '../../types';
import type { ChatTurn } from '../../lib/copilotSessions';
import type { ProcessItem, ProposalStatus, TimelineBlock, ToolKind, UsageMeta } from '../../lib/copilotTimeline';

export const INSUFFICIENT_CREDITS = 'INSUFFICIENT_CREDITS';

// ---------------------------------------------------------------------------------------------
// Zero-HTML Safe Markdown Renderer (full light/dark semantic tokens)
// ---------------------------------------------------------------------------------------------

type InlineToken =
  | { type: 'text'; text: string }
  | { type: 'bold'; text: string }
  | { type: 'code'; text: string }
  | { type: 'link'; label: string; href: string };

function safeHref(raw: string): string {
  const s = raw.trim();
  if (/^https?:\/\//i.test(s)) return s;
  return '';
}

function parseInline(src: string): InlineToken[] {
  const out: InlineToken[] = [];
  const re = /(\*\*[^*]+\*\*|`[^`]+`|\[[^\]]+\]\([^)]+\))/g;
  let last = 0;
  let m: RegExpExecArray | null;
  while ((m = re.exec(src)) !== null) {
    if (m.index > last) out.push({ type: 'text', text: src.slice(last, m.index) });
    const tok = m[0];
    if (tok.startsWith('**') && tok.endsWith('**')) {
      out.push({ type: 'bold', text: tok.slice(2, -2) });
    } else if (tok.startsWith('`') && tok.endsWith('`')) {
      out.push({ type: 'code', text: tok.slice(1, -1) });
    } else {
      const lm = tok.match(/^\[([^\]]+)\]\(([^)]+)\)$/);
      const href = lm ? safeHref(lm[2]) : '';
      if (lm && href) out.push({ type: 'link', label: lm[1], href });
      else out.push({ type: 'text', text: tok });
    }
    last = m.index + tok.length;
  }
  if (last < src.length) out.push({ type: 'text', text: src.slice(last) });
  return out;
}

type MdBlock =
  | { type: 'h1' | 'h2' | 'h3'; tokens: InlineToken[] }
  | { type: 'ul'; items: InlineToken[][] }
  | { type: 'p'; tokens: InlineToken[] }
  | { type: 'table'; headers: string[]; rows: string[][] };

function parseMarkdown(raw: string): MdBlock[] {
  const lines = raw.replace(/\r\n/g, '\n').split('\n');
  const blocks: MdBlock[] = [];
  let i = 0;
  while (i < lines.length) {
    const line = lines[i].trimEnd();
    if (!line.trim()) {
      i++;
      continue;
    }
    if (line.startsWith('### ')) {
      blocks.push({ type: 'h3', tokens: parseInline(line.slice(4).trim()) });
      i++;
      continue;
    }
    if (line.startsWith('## ')) {
      blocks.push({ type: 'h2', tokens: parseInline(line.slice(3).trim()) });
      i++;
      continue;
    }
    if (line.startsWith('# ')) {
      blocks.push({ type: 'h1', tokens: parseInline(line.slice(2).trim()) });
      i++;
      continue;
    }
    if (line.includes('|') && i + 1 < lines.length && /^\s*\|?[\s:-]+\|[\s|:-]*$/.test(lines[i + 1])) {
      const splitRow = (r: string) =>
        r
          .trim()
          .replace(/^\|/, '')
          .replace(/\|$/, '')
          .split('|')
          .map((c) => c.trim());
      const headers = splitRow(line);
      i += 2;
      const rows: string[][] = [];
      while (i < lines.length && lines[i].includes('|') && lines[i].trim()) {
        rows.push(splitRow(lines[i]));
        i++;
      }
      blocks.push({ type: 'table', headers, rows });
      continue;
    }
    if (/^\s*(?:[-*•]|\d+[.)])\s+/.test(line)) {
      const items: InlineToken[][] = [];
      while (i < lines.length && /^\s*(?:[-*•]|\d+[.)])\s+/.test(lines[i])) {
        items.push(parseInline(lines[i].replace(/^\s*(?:[-*•]|\d+[.)])\s+/, '')));
        i++;
      }
      blocks.push({ type: 'ul', items });
      continue;
    }
    const para: string[] = [];
    while (
      i < lines.length &&
      lines[i].trim() &&
      !lines[i].startsWith('#') &&
      !/^\s*(?:[-*•]|\d+[.)])\s+/.test(lines[i])
    ) {
      para.push(lines[i].trim());
      i++;
    }
    blocks.push({ type: 'p', tokens: parseInline(para.join(' ')) });
  }
  return blocks;
}

const SafeInline: React.FC<{ tokens: InlineToken[] }> = ({ tokens }) => (
  <>
    {tokens.map((tk, idx) => {
      if (tk.type === 'bold') {
        return (
          <strong key={idx} className="font-semibold text-fg">
            {tk.text}
          </strong>
        );
      }
      if (tk.type === 'code') {
        return (
          <code key={idx} className="rounded bg-subtle px-1 py-px font-mono text-[11.5px] text-fg">
            {tk.text}
          </code>
        );
      }
      if (tk.type === 'link') {
        return (
          <a
            key={idx}
            href={tk.href}
            target="_blank"
            rel="noopener noreferrer nofollow"
            className="font-medium text-brand underline"
          >
            {tk.label}
          </a>
        );
      }
      return <React.Fragment key={idx}>{tk.text}</React.Fragment>;
    })}
  </>
);

export const SafeMarkdown: React.FC<{ text: string; caret?: boolean }> = ({ text, caret }) => {
  const blocks = parseMarkdown(text);
  const caretEl = caret ? (
    <span className="ml-0.5 inline-block h-[13px] w-[2px] translate-y-[2px] animate-pulse rounded-full bg-brand" />
  ) : null;
  return (
    <div className="space-y-1.5 break-words text-[12.5px] leading-[1.68] text-fg-secondary">
      {blocks.map((b, bi) => {
        const last = bi === blocks.length - 1;
        if (b.type === 'h1' || b.type === 'h2' || b.type === 'h3') {
          return (
            <div key={bi} className={`font-semibold text-fg ${b.type === 'h1' ? 'text-[13.5px]' : 'text-[13px]'}`}>
              <SafeInline tokens={b.tokens} />
              {last && caretEl}
            </div>
          );
        }
        if (b.type === 'ul') {
          return (
            <ul key={bi} className="list-disc space-y-0.5 pl-4 marker:text-fg-dim">
              {b.items.map((it, ii) => (
                <li key={ii}>
                  <SafeInline tokens={it} />
                  {last && ii === b.items.length - 1 && caretEl}
                </li>
              ))}
            </ul>
          );
        }
        if (b.type === 'table') {
          return (
            <div key={bi} className="overflow-x-auto rounded-lg border border-line">
              <table className="w-full border-collapse text-[11px]">
                <thead>
                  <tr className="bg-subtle text-left text-fg-muted">
                    {b.headers.map((h, hi) => (
                      <th key={hi} className="px-2 py-1 font-semibold">
                        {h}
                      </th>
                    ))}
                  </tr>
                </thead>
                <tbody>
                  {b.rows.map((r, ri) => (
                    <tr key={ri} className="border-t border-line">
                      {r.map((c, ci) => (
                        <td key={ci} className="px-2 py-1 tabular-nums text-fg-secondary">
                          {c}
                        </td>
                      ))}
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          );
        }
        return (
          <p key={bi}>
            <SafeInline tokens={b.tokens} />
            {last && caretEl}
          </p>
        );
      })}
      {blocks.length === 0 && caretEl}
    </div>
  );
};

// ---------------------------------------------------------------------------------------------
// Helpers & Process Rows
// ---------------------------------------------------------------------------------------------

function formatDuration(ms?: number): string {
  if (typeof ms !== 'number' || !Number.isFinite(ms) || ms <= 0) return '';
  return ms >= 1000 ? `${(ms / 1000).toFixed(1)}s` : `${Math.round(ms)}ms`;
}

function formatUsage(usage?: UsageMeta): string {
  if (!usage) return '';
  const parts: string[] = [];
  if (usage.model) parts.push(usage.model);
  if (typeof usage.totalTokens === 'number' && usage.totalTokens > 0) parts.push(`${usage.totalTokens.toLocaleString()} tok`);
  const dur = formatDuration(usage.elapsedMs);
  if (dur) parts.push(dur);
  return parts.join(' · ');
}

function tickToHHMM(tick?: number): string {
  if (typeof tick !== 'number' || tick < 0) return '';
  const mins = tick * 15;
  return `${String(Math.floor(mins / 60)).padStart(2, '0')}:${String(mins % 60).padStart(2, '0')}`;
}

const LiveClock: React.FC<{ startedAt?: number }> = ({ startedAt }) => {
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    const id = window.setInterval(() => setNow(Date.now()), 500);
    return () => window.clearInterval(id);
  }, []);
  return <span className="tabular-nums">{Math.max(0, Math.floor((now - (startedAt ?? now)) / 1000))}s</span>;
};

const TOOL_ICONS: Record<ToolKind, React.ComponentType<{ className?: string }>> = {
  skill: BookOpen,
  script: Terminal,
  read: FileSearch,
  edit: PencilLine,
  check: ShieldCheck,
  data: BarChart3,
  report: FileText,
  propose: GitPullRequestArrow,
  tool: Wrench,
};

const ProcessRow: React.FC<{ item: ProcessItem }> = ({ item }) => {
  const isThinking = item.kind === 'thinking';
  const hasBody = Boolean(item.bodyText && item.bodyText.trim()) || (isThinking && item.status === 'running');
  const [open, setOpen] = useState(false);

  let icon: React.ReactNode;
  if (item.status === 'running') {
    icon = <Loader2 className={`h-3 w-3 shrink-0 animate-spin ${isThinking ? 'text-violet-500' : 'text-brand'}`} />;
  } else if (isThinking) {
    icon = <Brain className="h-3 w-3 shrink-0 text-violet-500" />;
  } else if (item.kind === 'notice' || item.status === 'warning' || item.status === 'error') {
    icon = <AlertTriangle className="h-3 w-3 shrink-0 text-amber-500" />;
  } else if (item.kind === 'compact') {
    icon = <Minimize2 className="h-3 w-3 shrink-0 text-fg-dim" />;
  } else {
    const Icon = TOOL_ICONS[item.toolKind ?? 'tool'];
    icon = <Icon className="h-3 w-3 shrink-0 text-fg-dim" />;
  }

  return (
    <div className="text-[11.5px]">
      <div
        onClick={hasBody ? () => setOpen((v) => !v) : undefined}
        className={`-mx-1.5 flex min-h-[24px] items-center gap-1.5 rounded-md px-1.5 py-0.5 transition-colors ${
          hasBody ? 'cursor-pointer hover:bg-subtle' : ''
        }`}
      >
        {icon}
        <span className={`font-medium ${item.status === 'error' ? 'text-rose-500' : 'text-fg-secondary'}`}>
          {item.title}
        </span>
        {item.subtitle && (
          <span className="min-w-0 flex-1 truncate text-[11px] text-fg-muted">{item.subtitle}</span>
        )}
        {!item.subtitle && <span className="flex-1" />}
        {item.status === 'running' && isThinking && (
          <span className="text-[10.5px] text-fg-dim">
            <LiveClock startedAt={item.startedAt} />
          </span>
        )}
        {item.status !== 'running' && typeof item.durationMs === 'number' && item.durationMs > 0 && (
          <span className="tabular-nums text-[10.5px] text-fg-dim">{formatDuration(item.durationMs)}</span>
        )}
        {hasBody && (
          <ChevronRight
            className={`h-3 w-3 shrink-0 text-fg-dim transition-transform ${open ? 'rotate-90' : ''}`}
          />
        )}
      </div>
      {open && hasBody && (
        <div className="mt-1 ml-2 border-l-2 border-line pl-2.5">
          <pre className="max-h-44 overflow-y-auto whitespace-pre-wrap break-words font-sans text-[11px] leading-relaxed text-fg-muted">
            {item.bodyText || '正在推理...'}
          </pre>
        </div>
      )}
    </div>
  );
};

// ---------------------------------------------------------------------------------------------
// Inline Human-in-the-Loop Action Proposal Card
// ---------------------------------------------------------------------------------------------

const ACTION_BADGE: Record<string, { label: string; tone: 'brand' | 'info' | 'success' | 'warning'; icon: React.ComponentType<{ className?: string }> }> = {
  create_task: { label: '新建任务', tone: 'brand', icon: CheckSquare },
  update_task: { label: '更新任务', tone: 'info', icon: PencilLine },
  add_checklists: { label: '微步骤', tone: 'success', icon: Check },
  create_timeblock: { label: '时间块', tone: 'warning', icon: CalendarClock },
  create_list: { label: '新建清单', tone: 'info', icon: ListPlus },
  create_sticky_note: { label: '新建便签', tone: 'warning', icon: StickyNote },
};

export interface ProposalCardProps {
  proposal: AIProposal;
  status: ProposalStatus;
  busy: 'apply' | 'reject' | null;
  onApply: (selectedIndices: number[]) => void;
  onReject: () => void;
}

export const CopilotProposalCard: React.FC<ProposalCardProps> = ({
  proposal,
  status,
  busy,
  onApply,
  onReject,
}) => {
  const items: AIProposalItem[] = proposal.proposalPayload?.items || [];
  const [checked, setChecked] = useState<Record<number, boolean>>(() => {
    const init: Record<number, boolean> = {};
    items.forEach((it) => {
      init[it.itemIndex] = it.defaultChecked !== false;
    });
    return init;
  });

  const selectedIndices = items.filter((it) => checked[it.itemIndex] !== false).map((it) => it.itemIndex);
  const isPending = status === 'pending';

  return (
    <div
      data-testid="ai-proposal-card"
      className="rounded-xl border border-line-strong bg-subtle/75 p-3 shadow-xs"
    >
      <div className="flex items-start justify-between gap-2">
        <div className="flex min-w-0 items-center gap-1.5">
          <GitPullRequestArrow className="h-3.5 w-3.5 shrink-0 text-brand" />
          <span className="truncate text-[12px] font-semibold text-fg">
            {proposal.summaryTitle || '行动变更提案'}
          </span>
        </div>
        {status === 'applied' && (
          <Badge size="sm" tone="success">
            已应用
          </Badge>
        )}
        {status === 'rejected' && (
          <Badge size="sm" tone="neutral">
            已放弃
          </Badge>
        )}
        {status === 'expired' && (
          <Badge size="sm" tone="warning">
            已过期
          </Badge>
        )}
        {status === 'pending' && (
          <Badge size="sm" tone="brand">
            待确认 · {selectedIndices.length}/{items.length}
          </Badge>
        )}
      </div>

      {items.length > 0 && (
        <div className="mt-2.5 max-h-56 space-y-1.5 overflow-y-auto pr-0.5">
          {items.map((it) => {
            const meta = ACTION_BADGE[it.actionType || 'create_task'] || ACTION_BADGE.create_task;
            const isChecked = checked[it.itemIndex] !== false;
            const timeSlot =
              it.actionType === 'create_timeblock' && it.endTick && it.endTick > (it.startTick ?? 0)
                ? `${tickToHHMM(it.startTick)}–${tickToHHMM(it.endTick)}`
                : '';
            return (
              <div
                key={it.itemIndex}
                className={`flex items-start gap-2 rounded-lg border px-2.5 py-2 transition-colors ${
                  isChecked && isPending
                    ? 'border-line bg-surface'
                    : 'border-transparent bg-surface/55 opacity-75'
                }`}
              >
                {isPending && (
                  <div className="pt-0.5">
                    <Checkbox
                      size="sm"
                      checked={isChecked}
                      aria-label={`选择 ${it.title}`}
                      onChange={(next) =>
                        setChecked((prev) => ({ ...prev, [it.itemIndex]: Boolean(next) }))
                      }
                    />
                  </div>
                )}
                <div className="min-w-0 flex-1">
                  <div className="flex flex-wrap items-center gap-1.5">
                    <Badge size="sm" tone={meta.tone}>
                      {meta.label}
                    </Badge>
                    <span className="text-[12px] font-medium text-fg">{it.title}</span>
                  </div>
                  <div className="mt-0.5 flex flex-wrap items-center gap-2 text-[10.5px] text-fg-muted">
                    {it.priority && <span className="uppercase">{it.priority}</span>}
                    {it.estimateMin > 0 && <span>{it.estimateMin} 分钟</span>}
                    {timeSlot && <span className="font-mono text-brand">{timeSlot}</span>}
                    {it.status && <span>状态 → {it.status}</span>}
                  </div>
                  {it.checklists && it.checklists.length > 0 && (
                    <ul className="mt-1 space-y-0.5 pl-3.5 text-[11px] text-fg-secondary list-disc">
                      {it.checklists.map((ck, ci) => (
                        <li key={ci}>{ck}</li>
                      ))}
                    </ul>
                  )}
                </div>
              </div>
            );
          })}
        </div>
      )}

      {isPending && (
        <div className="mt-2.5 flex items-center justify-end gap-1.5 border-t border-line pt-2.5">
          <Button
            size="sm"
            variant="ghost"
            disabled={busy !== null}
            loading={busy === 'reject'}
            onClick={onReject}
          >
            放弃
          </Button>
          <Button
            size="sm"
            variant="primary"
            data-testid="ai-proposal-apply-btn"
            disabled={busy !== null || (items.length > 0 && selectedIndices.length === 0)}
            loading={busy === 'apply'}
            leadingIcon={<Check className="h-3 w-3" />}
            onClick={() => onApply(selectedIndices)}
          >
            确认应用{items.length > 0 ? ` (${selectedIndices.length})` : ''}
          </Button>
        </div>
      )}
    </div>
  );
};

// ---------------------------------------------------------------------------------------------
// Turn List
// ---------------------------------------------------------------------------------------------

export interface CopilotTurnListProps {
  turns: ChatTurn[];
  liveHeadline: string;
  managed: boolean;
  rechargeUrl: string;
  proposalBusy: Record<string, 'apply' | 'reject'>;
  onRetry: (turnId: string) => void;
  onBranch: (turnId: string) => void;
  onOpenSettings: () => void;
  onRefreshQuota?: () => void;
  onApplyProposal: (turnId: string, proposal: AIProposal, selectedIndices: number[]) => void;
  onRejectProposal: (turnId: string, proposal: AIProposal) => void;
}

export const CopilotTurnList: React.FC<CopilotTurnListProps> = ({
  turns,
  liveHeadline,
  managed,
  rechargeUrl,
  proposalBusy,
  onRetry,
  onBranch,
  onOpenSettings,
  onRefreshQuota,
  onApplyProposal,
  onRejectProposal,
}) => {
  const [copiedId, setCopiedId] = useState<string | null>(null);
  const [lightboxSrc, setLightboxSrc] = useState<string | null>(null);

  const copyText = (id: string, text: string) => {
    void navigator.clipboard?.writeText(text);
    setCopiedId(id);
    window.setTimeout(() => setCopiedId((cur) => (cur === id ? null : cur)), 1500);
  };

  return (
    <>
      <div className="space-y-4">
        {turns.map((turn) => {
          if (turn.role === 'user') {
            return (
              <div key={turn.id} className="group flex flex-col items-end gap-1">
                <div className="max-w-[88%] rounded-2xl rounded-tr-md bg-brand px-3 py-2 text-[12.5px] leading-relaxed text-white shadow-xs">
                  {turn.images && turn.images.length > 0 && (
                    <div className="mb-1.5 flex flex-wrap gap-1.5">
                      {turn.images.map((im, idx) => (
                        <button
                          key={idx}
                          type="button"
                          onClick={() => setLightboxSrc(im.dataUrl || im.thumbUrl)}
                          className="h-14 w-14 overflow-hidden rounded-lg border border-white/25 cursor-pointer"
                        >
                          <img src={im.thumbUrl} alt="附件" className="h-full w-full object-cover" />
                        </button>
                      ))}
                    </div>
                  )}
                  <div className="whitespace-pre-wrap break-words">{turn.text}</div>
                </div>
                <div className="flex items-center gap-1 opacity-0 transition-opacity group-hover:opacity-100">
                  <button
                    type="button"
                    title="重试此指令"
                    onClick={() => onRetry(turn.id)}
                    className="inline-flex h-5 w-5 items-center justify-center rounded text-fg-dim hover:bg-subtle hover:text-fg cursor-pointer"
                  >
                    <RefreshCw className="h-3 w-3" />
                  </button>
                  <button
                    type="button"
                    title="从此处分支新对话"
                    onClick={() => onBranch(turn.id)}
                    className="inline-flex h-5 w-5 items-center justify-center rounded text-fg-dim hover:bg-subtle hover:text-fg cursor-pointer"
                  >
                    <GitBranch className="h-3 w-3" />
                  </button>
                </div>
              </div>
            );
          }

          const blocks = turn.blocks ?? [];
          const isStreaming = turn.status === 'streaming';
          const isCreditErr = turn.errorCode === INSUFFICIENT_CREDITS;
          const isConfigErr = turn.errorCode === 'TKG_AI_MODEL_NOT_CONFIGURED' && !managed;
          const usageText = formatUsage(turn.usage);

          return (
            <div key={turn.id} className="group space-y-2">
              {blocks.length > 0 && (
                <div className="space-y-1.5">
                  {blocks.map((block, bi) => {
                    if (block.kind === 'process') {
                      return <ProcessRow key={block.id} item={block.item} />;
                    }
                    if (block.kind === 'proposal') {
                      return (
                        <CopilotProposalCard
                          key={block.id}
                          proposal={block.proposal}
                          status={block.status}
                          busy={proposalBusy[block.proposal.id] ?? null}
                          onApply={(indices) => onApplyProposal(turn.id, block.proposal, indices)}
                          onReject={() => onRejectProposal(turn.id, block.proposal)}
                        />
                      );
                    }
                    const isLastText = isStreaming && bi === blocks.length - 1;
                    return <SafeMarkdown key={block.id} text={block.text} caret={isLastText} />;
                  })}
                </div>
              )}

              {isStreaming && blocks.length === 0 && (
                <div className="flex items-center gap-2 text-[12px] text-fg-muted">
                  <Loader2 className="h-3.5 w-3.5 animate-spin text-brand" />
                  <span>{liveHeadline || 'AI 助手思考中...'}</span>
                </div>
              )}

              {isStreaming && blocks.length > 0 && liveHeadline && (
                <div className="flex items-center gap-1.5 text-[11px] text-fg-dim">
                  <Loader2 className="h-3 w-3 animate-spin text-brand" />
                  <span className="truncate">{liveHeadline}</span>
                </div>
              )}

              {turn.status === 'error' && isCreditErr && (
                <div
                  data-testid="ai-insufficient-credits-card"
                  className="space-y-2 rounded-xl border border-amber-500/35 bg-amber-500/10 p-3 text-[12px] text-amber-800 dark:text-amber-200"
                >
                  <div className="flex items-start gap-2">
                    <Coins className="mt-0.5 h-4 w-4 shrink-0 text-amber-500" />
                    <div className="min-w-0 flex-1">
                      <div className="font-semibold">Tokeny 积分余额不足</div>
                      <p className="mt-0.5 text-[11.5px] opacity-90">
                        {turn.text || '当前账户积分已用完，充值或领取每日免费积分后即可继续使用 AI 助手。'}
                      </p>
                    </div>
                  </div>
                  <div className="flex flex-wrap items-center gap-2 pt-0.5">
                    <a
                      href={rechargeUrl}
                      target="_blank"
                      rel="noopener noreferrer"
                      className="inline-flex items-center gap-1 rounded-lg bg-brand px-2.5 py-1 text-[11px] font-semibold text-white no-underline hover:bg-brand-hover"
                    >
                      前往充值
                      <ExternalLink className="h-3 w-3" />
                    </a>
                    {onRefreshQuota && (
                      <button
                        type="button"
                        onClick={onRefreshQuota}
                        className="inline-flex items-center gap-1 rounded-lg border border-amber-500/40 bg-surface px-2.5 py-1 text-[11px] font-medium text-fg hover:bg-subtle cursor-pointer"
                      >
                        <RefreshCw className="h-3 w-3" />
                        刷新余额
                      </button>
                    )}
                  </div>
                </div>
              )}

              {turn.status === 'error' && !isCreditErr && (
                <div className="rounded-xl border border-rose-500/30 bg-rose-500/8 p-2.5 text-[12px] text-rose-600 dark:text-rose-400">
                  <div className="flex items-start gap-1.5">
                    <XCircle className="mt-0.5 h-3.5 w-3.5 shrink-0" />
                    <span className="flex-1 break-words">{turn.text || '执行失败，请重试。'}</span>
                  </div>
                  {isConfigErr && (
                    <button
                      type="button"
                      onClick={onOpenSettings}
                      className="mt-2 inline-flex items-center gap-1 rounded-lg bg-brand px-2.5 py-1 text-[11px] font-semibold text-white hover:bg-brand-hover cursor-pointer"
                    >
                      <KeyRound className="h-3 w-3" />
                      立即配置大模型密钥
                    </button>
                  )}
                </div>
              )}

              {!isStreaming && turn.status !== 'error' && blocks.length === 0 && turn.text && (
                <SafeMarkdown text={turn.text} />
              )}

              {!isStreaming && (
                <div className="flex items-center justify-between gap-2 pt-0.5 text-[10.5px] text-fg-dim">
                  <span className="truncate tabular-nums">
                    {turn.status === 'aborted' ? '已停止' : usageText}
                  </span>
                  <div className="flex items-center gap-1 opacity-0 transition-opacity group-hover:opacity-100">
                    {turn.text && (
                      <button
                        type="button"
                        title="复制回复"
                        onClick={() => copyText(turn.id, turn.text)}
                        className="inline-flex h-5 w-5 items-center justify-center rounded hover:bg-subtle hover:text-fg cursor-pointer"
                      >
                        {copiedId === turn.id ? <Check className="h-3 w-3 text-emerald-500" /> : <Copy className="h-3 w-3" />}
                      </button>
                    )}
                    <button
                      type="button"
                      title="重新生成"
                      onClick={() => onRetry(turn.id)}
                      className="inline-flex h-5 w-5 items-center justify-center rounded hover:bg-subtle hover:text-fg cursor-pointer"
                    >
                      <RefreshCw className="h-3 w-3" />
                    </button>
                    <button
                      type="button"
                      title="从此处分支"
                      onClick={() => onBranch(turn.id)}
                      className="inline-flex h-5 w-5 items-center justify-center rounded hover:bg-subtle hover:text-fg cursor-pointer"
                    >
                      <GitBranch className="h-3 w-3" />
                    </button>
                  </div>
                </div>
              )}
            </div>
          );
        })}
      </div>

      {lightboxSrc &&
        typeof document !== 'undefined' &&
        createPortal(
          <div
            onClick={() => setLightboxSrc(null)}
            className="fixed inset-0 z-[120] flex items-center justify-center bg-black/75 p-6 backdrop-blur-xs"
          >
            <button
              type="button"
              aria-label="关闭预览"
              onClick={() => setLightboxSrc(null)}
              className="absolute right-5 top-5 flex h-9 w-9 items-center justify-center rounded-full bg-white/15 text-white hover:bg-white/25 cursor-pointer"
            >
              <X className="h-5 w-5" />
            </button>
            <img
              src={lightboxSrc}
              alt="附件预览"
              onClick={(e) => e.stopPropagation()}
              className="max-h-[85vh] max-w-[90vw] rounded-xl object-contain shadow-2xl"
            />
          </div>,
          document.body,
        )}
    </>
  );
};
