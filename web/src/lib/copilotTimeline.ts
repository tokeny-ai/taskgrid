import type { AIProposal } from '../types';
import type { SSEMessage } from './copilotSSE';

export type ToolKind = 'skill' | 'script' | 'read' | 'edit' | 'check' | 'data' | 'report' | 'propose' | 'tool';
export type ProcessKind = 'thinking' | 'tool' | 'verify' | 'compact' | 'notice';
export type ProcessStatus = 'running' | 'done' | 'warning' | 'error';

export interface ProcessItem {
  id: string;
  kind: ProcessKind;
  toolKind?: ToolKind;
  title: string;
  subtitle?: string;
  status: ProcessStatus;
  bodyText?: string;
  startedAt?: number;
  durationMs?: number;
}

export type ProposalStatus = 'pending' | 'applied' | 'rejected' | 'expired';

export type TimelineBlock =
  | { id: string; kind: 'text'; text: string }
  | { id: string; kind: 'process'; item: ProcessItem }
  | { id: string; kind: 'proposal'; proposal: AIProposal; status: ProposalStatus };

export interface UsageMeta {
  model?: string;
  promptTokens?: number;
  completionTokens?: number;
  totalTokens?: number;
  elapsedMs?: number;
}

export interface DonePayload {
  summary: string;
  changed?: boolean;
  proposalId?: string;
  usage?: UsageMeta;
  warnings?: string[];
}

export type RunEffect =
  | { type: 'proposal'; proposal: AIProposal }
  | { type: 'done'; payload: DonePayload }
  | { type: 'error'; code?: string; message: string; rechargeUrl?: string; status?: number };

interface ReasoningTrack {
  text: string;
  startedAt: number;
  done: boolean;
}

export interface RunState {
  blocks: TimelineBlock[];
  headline: string;
  currentTurn: number;
  reasoning: Record<number, ReasoningTrack>;
  streamedChars: number;
  textStartByTurn: Record<number, number>;
  seq: number;
}

export function initialRunState(headline = ''): RunState {
  return {
    blocks: [],
    headline,
    currentTurn: 1,
    reasoning: {},
    streamedChars: 0,
    textStartByTurn: {},
    seq: 0,
  };
}

function upsertItem(
  blocks: TimelineBlock[],
  id: string,
  build: (prev: ProcessItem | undefined) => ProcessItem,
): TimelineBlock[] {
  const idx = blocks.findIndex((b) => b.kind === 'process' && b.item.id === id);
  if (idx < 0) return [...blocks, { id: `proc_${id}`, kind: 'process', item: build(undefined) }];
  const next = blocks.slice();
  const prev = (blocks[idx] as Extract<TimelineBlock, { kind: 'process' }>).item;
  next[idx] = { id: blocks[idx].id, kind: 'process', item: build(prev) };
  return next;
}

function appendText(state: RunState, text: string): RunState {
  const blocks = state.blocks.slice();
  const last = blocks[blocks.length - 1];
  let seq = state.seq;
  if (last && last.kind === 'text') {
    blocks[blocks.length - 1] = { ...last, text: last.text + text };
  } else {
    seq += 1;
    blocks.push({ id: `txt_${seq}`, kind: 'text', text });
  }
  return { ...state, blocks, seq };
}

export function rewindText(blocks: TimelineBlock[], chars: number): TimelineBlock[] {
  const out = blocks.slice();
  let left = chars;
  for (let i = out.length - 1; i >= 0 && left > 0; i--) {
    const block = out[i];
    if (block.kind !== 'text') continue;
    if (block.text.length > left) {
      out[i] = { ...block, text: block.text.slice(0, block.text.length - left) };
      left = 0;
    } else {
      left -= block.text.length;
      out.splice(i, 1);
    }
  }
  return out;
}

export function blocksText(blocks: TimelineBlock[] | undefined): string {
  let text = '';
  for (const block of blocks ?? []) {
    if (block.kind !== 'text') continue;
    text = text.length > 0 && !text.endsWith('\n') ? `${text}\n\n${block.text}` : text + block.text;
  }
  return text;
}

function finishThinking(state: RunState, turn: number, now: number): RunState {
  const track = state.reasoning[turn];
  if (!track || track.done) return state;
  return {
    ...state,
    reasoning: { ...state.reasoning, [turn]: { ...track, done: true } },
    blocks: upsertItem(state.blocks, `think_${turn}`, (prev) => ({
      ...(prev ?? { id: `think_${turn}`, kind: 'thinking', title: '已思考' }),
      title: '已思考',
      status: 'done',
      startedAt: track.startedAt,
      durationMs: Math.max(200, now - track.startedAt),
      bodyText: track.text.trim(),
    })),
  };
}

function finishAllThinking(state: RunState, now: number): RunState {
  let next = state;
  for (const key of Object.keys(state.reasoning)) next = finishThinking(next, Number(key), now);
  return next;
}

const TOOL_KINDS: Record<ToolKind, true> = {
  skill: true,
  script: true,
  read: true,
  edit: true,
  check: true,
  data: true,
  report: true,
  propose: true,
  tool: true,
};

function toolKindOf(v: unknown): ToolKind {
  return typeof v === 'string' && Object.prototype.hasOwnProperty.call(TOOL_KINDS, v) ? (v as ToolKind) : 'tool';
}

function str(v: unknown): string {
  return typeof v === 'string' ? v : '';
}

function num(v: unknown): number | undefined {
  return typeof v === 'number' && Number.isFinite(v) ? v : undefined;
}

function obj(v: unknown): Record<string, unknown> | undefined {
  return v && typeof v === 'object' && !Array.isArray(v) ? (v as Record<string, unknown>) : undefined;
}

export function reduceRunEvent(
  state: RunState,
  msg: SSEMessage,
  now = Date.now(),
): { state: RunState; effect?: RunEffect } {
  let data: Record<string, unknown> | undefined;
  try {
    data = obj(JSON.parse(msg.data));
  } catch {
    return { state };
  }
  if (!data) return { state };

  const rawTurn = num(data.turn);
  const turn = rawTurn && rawTurn > 0 ? rawTurn : state.currentTurn;
  let next: RunState = rawTurn && rawTurn > 0 ? { ...state, currentTurn: turn } : state;

  switch (msg.event) {
    case 'ai.step': {
      const stage = str(data.stage);
      const message = str(data.message);
      if (stage === 'react_compact' || stage === 'react_compacted') {
        const running = stage === 'react_compact';
        next = {
          ...next,
          headline: message || '正在压缩上下文...',
          blocks: upsertItem(next.blocks, `compact_${turn}`, (prev) => ({
            ...(prev ?? { id: `compact_${turn}`, kind: 'compact', title: '压缩上下文' }),
            subtitle: running ? '' : message,
            status: running ? 'running' : 'done',
          })),
        };
      } else if (stage === 'react_interrupted') {
        next = {
          ...next,
          headline: message || '连接中断',
          blocks: upsertItem(next.blocks, `interrupt_${turn}`, () => ({
            id: `interrupt_${turn}`,
            kind: 'notice',
            title: '模型中断',
            subtitle: message,
            status: 'warning',
          })),
        };
      } else if (message) {
        next = { ...next, headline: message };
      }
      return { state: next };
    }

    case 'ai.reasoning': {
      const chunk = str(data.text);
      if (!chunk) return { state: next };
      const prev = next.reasoning[turn];
      const startedAt = prev?.startedAt ?? now;
      const text = (prev?.text ?? '') + chunk;
      next = {
        ...next,
        headline: '深度思考中...',
        reasoning: { ...next.reasoning, [turn]: { text, startedAt, done: false } },
        blocks: upsertItem(next.blocks, `think_${turn}`, () => ({
          id: `think_${turn}`,
          kind: 'thinking',
          title: '思考中',
          status: 'running',
          startedAt,
          bodyText: text,
        })),
      };
      return { state: next };
    }

    case 'ai.delta': {
      const chunk = str(data.text);
      if (!chunk) return { state: next };
      next = finishThinking(next, turn, now);
      const textStartByTurn =
        next.textStartByTurn[turn] === undefined
          ? { ...next.textStartByTurn, [turn]: next.streamedChars }
          : next.textStartByTurn;
      next = appendText({ ...next, textStartByTurn, streamedChars: next.streamedChars + chunk.length, headline: '生成回复中...' }, chunk);
      return { state: next };
    }

    case 'ai.tool_start':
    case 'ai.tool_delta': {
      next = finishThinking(next, turn, now);
      const callId = str(data.toolCallId) || `tool_${turn}_${next.seq + 1}`;
      const title = str(data.title) || '执行工具';
      const detail = str(data.detail);
      const toolKind = toolKindOf(data.kind);
      next = {
        ...next,
        headline: detail ? `${title} · ${detail}` : `${title}...`,
        blocks: upsertItem(next.blocks, `call_${callId}`, (prev) => ({
          id: `call_${callId}`,
          kind: 'tool',
          toolKind,
          title,
          subtitle: detail || prev?.subtitle,
          status: 'running',
          startedAt: prev?.startedAt ?? now,
        })),
      };
      return { state: next };
    }

    case 'ai.tool_end': {
      const callId = str(data.toolCallId);
      if (!callId) return { state: next };
      const title = str(data.title) || '执行工具';
      const detail = str(data.detail);
      const isErr = Boolean(data.isError);
      const durationMs = num(data.durationMs);
      const toolKind = toolKindOf(data.kind);
      next = {
        ...next,
        blocks: upsertItem(next.blocks, `call_${callId}`, (prev) => ({
          id: `call_${callId}`,
          kind: 'tool',
          toolKind: prev?.toolKind ?? toolKind,
          title: prev?.title ?? title,
          subtitle: detail || prev?.subtitle,
          status: isErr ? 'error' : 'done',
          startedAt: prev?.startedAt,
          durationMs: durationMs ?? (prev?.startedAt ? Math.max(10, now - prev.startedAt) : undefined),
        })),
      };
      return { state: next };
    }

    case 'ai.retry': {
      const start = next.textStartByTurn[turn];
      let blocks = next.blocks;
      let streamedChars = next.streamedChars;
      const textStartByTurn = { ...next.textStartByTurn };
      if (start !== undefined) {
        blocks = rewindText(blocks, streamedChars - start);
        streamedChars = start;
        delete textStartByTurn[turn];
      }
      const reasoning = { ...next.reasoning };
      if (reasoning[turn]) {
        reasoning[turn] = { text: '', startedAt: now, done: false };
        blocks = upsertItem(blocks, `think_${turn}`, () => ({
          id: `think_${turn}`,
          kind: 'thinking',
          title: '思考中',
          status: 'running',
          startedAt: now,
          bodyText: '',
        }));
      }
      next = {
        ...next,
        blocks,
        streamedChars,
        textStartByTurn,
        reasoning,
        headline: str(data.message) || '模型连接中断，正在重试...',
      };
      return { state: next };
    }

    case 'ai.proposal': {
      next = finishAllThinking(next, now);
      const prop = data as unknown as AIProposal;
      if (!prop || !prop.id) return { state: next };
      const blocks: TimelineBlock[] = next.blocks.filter((b) => b.kind !== 'proposal');
      blocks.push({
        id: `prop_${prop.id}`,
        kind: 'proposal',
        proposal: prop,
        status: (prop.status as ProposalStatus) || 'pending',
      });
      next = { ...next, blocks, headline: '已生成待确认行动方案' };
      return { state: next, effect: { type: 'proposal', proposal: prop } };
    }

    case 'ai.done': {
      next = finishAllThinking(next, now);
      const usageObj = obj(data.usage);
      const payload: DonePayload = {
        summary: str(data.summary),
        changed: Boolean(data.changed),
        proposalId: str(data.proposalId) || undefined,
        warnings: Array.isArray(data.warnings) ? data.warnings.map(String) : undefined,
        usage: usageObj
          ? {
              model: str(usageObj.model) || undefined,
              promptTokens: num(usageObj.promptTokens),
              completionTokens: num(usageObj.completionTokens),
              totalTokens: num(usageObj.totalTokens),
              elapsedMs: num(usageObj.elapsedMs),
            }
          : undefined,
      };
      // If model did not stream text deltas (e.g. non-streaming wrap-up), ensure summary appears.
      if (payload.summary && !blocksText(next.blocks).trim()) {
        next = appendText(next, payload.summary);
      }
      next = { ...next, headline: '' };
      return { state: next, effect: { type: 'done', payload } };
    }

    case 'ai.error':
    case 'error': {
      next = finishAllThinking(next, now);
      return {
        state: { ...next, headline: '' },
        effect: {
          type: 'error',
          code: str(data.code) || undefined,
          message: str(data.message) || 'AI 助手执行失败',
          rechargeUrl: str(data.rechargeUrl) || undefined,
          status: num(data.status),
        },
      };
    }

    default:
      return { state: next };
  }
}

export function finalizeBlocks(
  blocks: TimelineBlock[] | undefined,
  endStatus: 'done' | 'error' = 'done',
  now = Date.now(),
): TimelineBlock[] | undefined {
  if (!blocks) return undefined;
  return blocks.map((b) => {
    if (b.kind !== 'process' || b.item.status !== 'running') return b;
    return {
      ...b,
      item: {
        ...b.item,
        title: b.item.kind === 'thinking' ? '深度思考' : b.item.title,
        status: endStatus,
        durationMs: b.item.durationMs ?? (b.item.startedAt ? Math.max(150, now - b.item.startedAt) : undefined),
      },
    };
  });
}

export function setProposalStatus(
  blocks: TimelineBlock[] | undefined,
  proposalId: string,
  status: ProposalStatus,
): TimelineBlock[] | undefined {
  if (!blocks) return undefined;
  return blocks.map((b) =>
    b.kind === 'proposal' && b.proposal.id === proposalId
      ? { ...b, status, proposal: { ...b.proposal, status } }
      : b,
  );
}
