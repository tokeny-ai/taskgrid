import React, { useEffect, useMemo, useRef, useState } from 'react';
import {
  AiBlockRenderer,
  AiThoughtChain,
  Badge,
  Button,
  Checkbox,
  IconButton,
  QuotaPromptCard,
  Select,
  Textarea,
  isImeComposing,
  useAiWorkspaceOptional,
  type AiBlockNode,
  type AiThoughtStep,
} from '@tokeny/ui';
import {
  Bot,
  CalendarClock,
  Check,
  CheckSquare,
  FileText,
  ImagePlus,
  ListChecks,
  Send,
  Sparkles,
  X,
} from 'lucide-react';
import { api, ApiError, isTokenyQuotaExhausted } from '../api';
import type { AIProposal, AIQuotaSnapshot, AIWorkflowKind, TaskItem, Visibility } from '../types';

interface ChatMessage {
  id: string;
  role: 'user' | 'assistant';
  text: string;
  proposal?: AIProposal;
  steps?: AiThoughtStep[];
  durationMs?: number;
}

interface Props {
  workspaceId: string;
  spaceKind?: 'personal' | 'team';
  selectedTask: TaskItem | null;
  quota: AIQuotaSnapshot | null;
  onRefreshQuota: () => void;
  onApplied: () => void;
  onClose: () => void;
  hideHeader?: boolean;
  onToast?: (msg: string, tone?: 'info' | 'success' | 'error') => void;
}

const WORKFLOW_STEP_LABELS: Record<AIWorkflowKind, [string, string, string]> = {
  chaos_extract: ['解析群聊纪要与截图上下文', '提取可执行行动项、优先级与预估时长', '生成可勾选审阅的干跑提案'],
  auto_timebox: ['读取今日未排期任务与容量上限', '计算 15 分钟时间块排期方案', '生成时间块预览变更单'],
  micro_breakdown: ['分析目标任务复杂度与子目标', '拆解为 15–30 分钟微步骤清单', '生成子步骤预览变更单'],
  eod_reconcile: ['汇总今日完成项与待跟进任务', '按空间权限过滤个人私密内容', '生成收官复盘与站会日报'],
};

function buildProposalBlocks(proposal: AIProposal, scope: Visibility): AiBlockNode[] {
  const items = proposal.proposalPayload?.items || [];
  if (items.length === 0) return [];
  const totalMin = items.reduce((sum, it) => sum + (it.estimateMin || 0), 0);
  const stepsCount = items.reduce((sum, it) => sum + (it.checklists?.length || 0), 0);
  return [
    {
      type: 'metrics',
      columns: 3,
      items: [
        { label: '待确认项', value: items.length, suffix: '条' },
        { label: '预估耗时', value: totalMin, suffix: 'm' },
        { label: stepsCount > 0 ? '微步骤' : '作用域', value: stepsCount > 0 ? `${stepsCount}步` : scope === 'team' ? '团队' : '个人' },
      ],
    },
  ];
}

export const AIPanel: React.FC<Props> = ({
  workspaceId,
  spaceKind = 'personal',
  selectedTask,
  quota,
  onRefreshQuota,
  onApplied,
  onClose,
  hideHeader = false,
  onToast,
}) => {
  const aiWs = useAiWorkspaceOptional();
  const [selectedModel, setSelectedModel] = useState(quota?.defaultModel || '默认行动引擎');
  const [visibilityScope, setVisibilityScope] = useState<Visibility>(spaceKind === 'team' ? 'team' : 'private');
  useEffect(() => {
    setVisibilityScope(spaceKind === 'team' ? 'team' : 'private');
  }, [spaceKind]);
  const [inputText, setInputText] = useState('');
  const [files, setFiles] = useState<File[]>([]);
  const [busyKind, setBusyKind] = useState<AIWorkflowKind | null>(null);
  const [applyingId, setApplyingId] = useState<string | null>(null);
  const [quotaBlocked, setQuotaBlocked] = useState(false);
  const [messages, setMessages] = useState<ChatMessage[]>([
    {
      id: 'welcome',
      role: 'assistant',
      text: '你好！粘贴群聊纪要、拖入截图，或点击下方快捷行动卡片，我会先为你生成可勾选预览的变更方案，确认后再安全落盘。',
    },
  ]);
  const [checkedMap, setCheckedMap] = useState<Record<string, Record<number, boolean>>>({});
  const fileInputRef = useRef<HTMLInputElement>(null);
  const scrollRef = useRef<HTMLDivElement>(null);
  const busy = busyKind !== null;

  useEffect(() => {
    if (quota?.defaultModel) setSelectedModel(quota.defaultModel);
    if (!isTokenyQuotaExhausted(quota)) setQuotaBlocked(false);
  }, [quota]);

  useEffect(() => {
    const onVisible = () => {
      if (document.visibilityState === 'visible') {
        onRefreshQuota();
      }
    };
    document.addEventListener('visibilitychange', onVisible);
    return () => document.removeEventListener('visibilitychange', onVisible);
  }, [onRefreshQuota]);

  useEffect(() => {
    api
      .listAIProposals(workspaceId)
      .then((res) => {
        const pending = res.proposals || [];
        if (pending.length > 0) {
          setMessages((prev) => {
            const existingIds = new Set(prev.map((m) => m.proposal?.id).filter(Boolean));
            const additions: ChatMessage[] = [];
            for (const p of pending) {
              if (!existingIds.has(p.id)) {
                additions.push({
                  id: `pending-${p.id}`,
                  role: 'assistant',
                  text: p.summaryTitle,
                  proposal: p,
                });
              }
            }
            return additions.length > 0 ? [...prev, ...additions] : prev;
          });
        }
      })
      .catch(() => {});
  }, [workspaceId]);

  useEffect(() => {
    scrollRef.current?.scrollTo({ top: scrollRef.current.scrollHeight, behavior: 'smooth' });
  }, [messages, busyKind]);

  const initChecksForProposal = (p: AIProposal) => {
    const map: Record<number, boolean> = {};
    (p.proposalPayload?.items || []).forEach((it) => {
      map[it.itemIndex] = it.defaultChecked !== false;
    });
    setCheckedMap((prev) => ({ ...prev, [p.id]: map }));
  };

  const runWorkflow = async (kind: AIWorkflowKind, customText?: string) => {
    const text = (customText ?? inputText).trim();
    if (kind === 'chaos_extract' && !text && files.length === 0) {
      onToast?.('请先输入群聊纪要或粘贴/上传待办截图', 'info');
      return;
    }
    if (kind === 'micro_breakdown' && !text && !selectedTask) {
      onToast?.('请先选中一条任务，或在输入框填写想拆解的大任务', 'info');
      return;
    }

    const userLabel =
      kind === 'chaos_extract'
        ? text || `上传 ${files.length} 张截图提炼行动项`
        : kind === 'auto_timebox'
          ? '一键为今日未排期任务规划 15 分钟时间块'
          : kind === 'micro_breakdown'
            ? `微步拆解：${selectedTask ? selectedTask.title : text}`
            : visibilityScope === 'team'
              ? '生成今日团队收官站会日报（自动过滤个人私密项）'
              : '生成今日个人与团队复盘总结';

    setMessages((prev) => [...prev, { id: `u-${Date.now()}`, role: 'user', text: userLabel }]);
    setBusyKind(kind);
    setQuotaBlocked(false);
    const startedAt = performance.now();

    try {
      const payload: Record<string, unknown> = {
        visibilityScope,
        model: selectedModel,
        text: text || selectedTask?.title || '',
        taskId: selectedTask?.id || '',
        dayYmd: Number(new Date().toISOString().slice(0, 10).replace(/-/g, '')),
      };
      const res = await api.runAIWorkflow(workspaceId, kind, payload, kind === 'chaos_extract' ? files : []);
      const elapsed = Math.max(120, Math.round(performance.now() - startedAt));
      const [s1, s2, s3] = WORKFLOW_STEP_LABELS[kind];
      initChecksForProposal(res.proposal);
      setMessages((prev) => [
        ...prev,
        {
          id: `a-${res.proposal.id}`,
          role: 'assistant',
          text: res.replyMarkdown || res.proposal.summaryTitle,
          proposal: res.proposal,
          durationMs: elapsed,
          steps: [
            { id: 'ctx', title: s1, kind: 'search', status: 'done' },
            { id: 'plan', title: s2, kind: 'thought', status: 'done' },
            {
              id: 'draft',
              title: s3,
              detail: `共生成 ${res.proposal.proposalPayload?.items?.length || 0} 项待审阅动作`,
              kind: 'write',
              status: 'done',
            },
          ],
        },
      ]);
      if (!customText) {
        setInputText('');
        setFiles([]);
      }
      onRefreshQuota();
    } catch (e) {
      if (
        e instanceof ApiError &&
        (e.status === 402 || e.code === 'TKG_AI_INSUFFICIENT_CREDITS' || e.code === 'TKG_AI_QUOTA_EXCEEDED')
      ) {
        setQuotaBlocked(true);
      } else {
        setMessages((prev) => [
          ...prev,
          {
            id: `err-${Date.now()}`,
            role: 'assistant',
            text: e instanceof ApiError ? e.message : '生成方案时出现异常，请稍后重试。',
          },
        ]);
      }
    } finally {
      setBusyKind(null);
    }
  };

  const handleApplyProposal = async (p: AIProposal) => {
    if (applyingId) return;
    setApplyingId(p.id);
    const sel = checkedMap[p.id] || {};
    const indices = (p.proposalPayload?.items || [])
      .filter((it) => sel[it.itemIndex] !== false)
      .map((it) => it.itemIndex);
    try {
      const res = await api.applyAIProposal(workspaceId, p.id, indices);
      setMessages((prev) =>
        prev.map((m) => (m.proposal?.id === p.id ? { ...m, proposal: { ...p, status: 'applied' } } : m)),
      );
      onToast?.(res.summary || '变更方案已安全落地', 'success');
      onApplied();
    } catch (e) {
      onToast?.(e instanceof ApiError ? e.message : '落地失败', 'error');
    } finally {
      setApplyingId(null);
    }
  };

  const handleRejectProposal = async (p: AIProposal) => {
    if (applyingId) return;
    setApplyingId(p.id);
    try {
      await api.rejectAIProposal(workspaceId, p.id);
      setMessages((prev) =>
        prev.map((m) => (m.proposal?.id === p.id ? { ...m, proposal: { ...p, status: 'rejected' } } : m)),
      );
      onToast?.('已放弃该预览方案', 'info');
    } catch (e) {
      onToast?.(e instanceof ApiError ? e.message : '操作失败', 'error');
    } finally {
      setApplyingId(null);
    }
  };

  const handlePaste = (e: React.ClipboardEvent<HTMLTextAreaElement>) => {
    const items = e.clipboardData?.items;
    if (!items) return;
    const pasted: File[] = [];
    for (let i = 0; i < items.length; i++) {
      if (items[i].type.startsWith('image/')) {
        const f = items[i].getAsFile();
        if (f) pasted.push(f);
      }
    }
    if (pasted.length > 0) {
      setFiles((prev) => [...prev, ...pasted].slice(0, 3));
      onToast?.(`已附加 ${pasted.length} 张剪贴板图片`, 'info');
    }
  };

  const isManagedMode = quota?.engineMode === 'managed';
  const rechargeUrl = quota?.rechargeUrl || 'https://tokeny-ai.com/membership';
  const models = quota?.models && quota.models.length > 0 ? quota.models : ['事格本地智能助手'];
  const modelOptions = useMemo(() => models.map((m) => ({ value: m, label: m })), [models]);
  const liveContexts = aiWs?.contexts ?? [];

  const contextActionBlocks = useMemo<AiBlockNode[]>(() => {
    if (!selectedTask || !aiWs) return [];
    return [
      {
        type: 'card',
        title: '快捷行动指令',
        description: selectedTask.title,
        badge: '支持审批与撤回',
        badgeTone: 'brand',
        actions: [
          { label: '排入今天', action: 'schedule_selected_today', variant: 'soft' },
          { label: '设为 P0', action: 'set_selected_priority', payload: { priority: 'p0' }, variant: 'secondary' },
          { label: '开启专注', action: 'start_focus_selected', variant: 'ghost' },
        ],
      },
    ];
  }, [selectedTask, aiWs]);

  const activeThinkingSteps = useMemo<AiThoughtStep[]>(() => {
    if (!busyKind) return [];
    const [s1, s2, s3] = WORKFLOW_STEP_LABELS[busyKind];
    return [
      { id: 't1', title: s1, kind: 'search', status: 'done' },
      { id: 't2', title: s2, kind: 'thought', status: 'running' },
      { id: 't3', title: s3, kind: 'write', status: 'pending' },
    ];
  }, [busyKind]);

  return (
    <aside className="tk-ai-panel" data-slot="taskgrid-ai-panel" aria-label={isManagedMode ? 'Tokeny AI 助手' : '事格 AI 助手'}>
      {/* 44px Flat Header (hidden when hosted inside Drawer / AdaptiveSheet with its own header) */}
      {!hideHeader && (
        <div className="tk-ai-hdr">
          <div className="tk-ai-hdr-left">
            <Sparkles size={15} className="text-brand" />
            <span className="tk-ai-hdr-title">{isManagedMode ? 'Tokeny AI 助手' : 'AI 行动助手'}</span>
            <Badge size="sm" tone={busy ? 'brand' : 'neutral'}>
              {busy ? '规划中' : '行动规划'}
            </Badge>
          </div>
          <IconButton size="sm" label="收起 AI 助手" onClick={onClose}>
            <X size={15} />
          </IconButton>
        </div>
      )}

      {/* Live AiWorkspace Context Strip */}
      {liveContexts.length > 0 && (
        <div
          data-slot="ai-context-strip"
          className="flex shrink-0 items-center gap-3 overflow-x-auto border-b border-line bg-subtle px-3 py-1.5 tk-scrollbar-none"
        >
          {liveContexts.map((c) => (
            <div key={c.id} className="min-w-0 shrink-0">
              <div className="text-[10px] font-semibold text-fg-dim">{c.label}</div>
              <div className="max-w-[120px] truncate text-[11.5px] font-medium text-fg-secondary" title={c.value}>
                {c.value}
              </div>
            </div>
          ))}
        </div>
      )}

      {/* 38px Model & Scope Bar powered by @tokeny/ui Select */}
      <div className="tk-ai-modelbar">
        <span className="shrink-0 text-[11.5px] text-fg-muted">引擎</span>
        <div className="min-w-0 flex-1">
          <Select
            size="xs"
            align="start"
            aria-label="选择 AI 模型引擎"
            value={selectedModel}
            options={modelOptions}
            onValueChange={(next) => {
              if (next) setSelectedModel(next);
            }}
          />
        </div>
        <Badge size="sm" tone={visibilityScope === 'team' ? 'success' : 'brand'}>
          {visibilityScope === 'team' ? '团队共享' : '个人空间'}
        </Badge>
      </div>

      {/* 4 Typed Quick Action Cards */}
      <div className="grid shrink-0 grid-cols-2 gap-1.5 border-b border-line bg-surface px-3 py-2">
        <button
          type="button"
          className="tk-ai-chip-btn"
          disabled={busy}
          onClick={() => runWorkflow('auto_timebox', '自动排今日时间块')}
        >
          <CalendarClock size={13} className="shrink-0 text-brand" />
          <span>一键排今日时间块</span>
        </button>
        <button
          type="button"
          className="tk-ai-chip-btn"
          disabled={busy}
          onClick={() => runWorkflow('micro_breakdown')}
        >
          <ListChecks size={13} className="shrink-0 text-sky-500" />
          <span>防拖延微步拆解</span>
        </button>
        <button
          type="button"
          className="tk-ai-chip-btn"
          disabled={busy}
          onClick={() => runWorkflow('eod_reconcile', '生成收官站会日报')}
        >
          <FileText size={13} className="shrink-0 text-emerald-500" />
          <span>收官站会日报</span>
        </button>
        <button
          type="button"
          className="tk-ai-chip-btn"
          disabled={busy}
          onClick={() => {
            setInputText('请从以下纪要提炼行动项：\n1. 周五前完成支付接口灰度验收 90m\n2. 明日上午与设计确认新版首页视觉 45m');
          }}
        >
          <Bot size={13} className="shrink-0 text-amber-500" />
          <span>群聊/截图提炼示例</span>
        </button>
      </div>

      {/* 402 Recharge Card powered by @tokeny/ui QuotaPromptCard (Managed SaaS only) */}
      {isManagedMode && (quotaBlocked || isTokenyQuotaExhausted(quota)) && (
        <div className="shrink-0 px-3 pt-2.5">
          <QuotaPromptCard
            open
            title="Tokeny 通用积分余额不足"
            message="您已输入的文字与截图已完整保留，前往充值后返回本页会自动刷新余额，可立即重试。"
            rechargeUrl={rechargeUrl}
            onClose={() => setQuotaBlocked(false)}
            className="w-full shadow-none"
          />
        </div>
      )}

      {/* Message & Interactive Dry-Run Proposal Stream + GenUI Blocks */}
      <div ref={scrollRef} className="tk-scrollbar flex flex-1 flex-col gap-2.5 overflow-y-auto bg-canvas p-3">
        {contextActionBlocks.length > 0 && (
          <AiBlockRenderer
            blocks={contextActionBlocks}
            autoDispatchWorkspaceActions={false}
            onAction={async (action, payload) => {
              if (!aiWs) return;
              const rec = await aiWs.invokeAction(action, payload);
              if (rec?.status === 'pending') {
                onToast?.(`已提交待确认操作「${rec.title}」，请在顶部审批条批准`, 'info');
              } else if (rec?.resultSummary) {
                onToast?.(rec.resultSummary, 'success');
              }
            }}
          />
        )}

        {messages.map((m) => {
          const proposalBlocks = m.proposal ? buildProposalBlocks(m.proposal, visibilityScope) : [];
          return (
            <div
              key={m.id}
              className={
                m.role === 'user'
                  ? 'max-w-[88%] self-end whitespace-pre-wrap break-words rounded-xl bg-brand px-3 py-2 text-[12.5px] leading-relaxed text-brand-foreground'
                  : `${m.proposal ? 'w-full' : 'max-w-full'} self-start whitespace-pre-wrap break-words rounded-xl border border-line bg-surface px-3 py-2 text-[12.5px] leading-relaxed text-fg`
              }
            >
              {m.steps && m.steps.length > 0 && (
                <div className="mb-2">
                  <AiThoughtChain status="done" steps={m.steps} durationMs={m.durationMs} />
                </div>
              )}

              <div>{m.text}</div>

              {m.proposal && (
                <div className="mt-2.5 flex flex-col gap-2 border-t border-line pt-2.5">
                  {proposalBlocks.length > 0 && <AiBlockRenderer blocks={proposalBlocks} />}

                  {m.proposal.proposalPayload?.items && m.proposal.proposalPayload.items.length > 0 && (
                    <div className="flex flex-col gap-1.5">
                      {m.proposal.proposalPayload.items.map((it) => {
                        const checked = checkedMap[m.proposal!.id]?.[it.itemIndex] !== false;
                        return (
                          <div
                            key={it.itemIndex}
                            className="flex items-start gap-2 rounded-lg border border-line bg-subtle px-2.5 py-2 text-xs"
                          >
                            <Checkbox
                              size="sm"
                              ariaLabel={`勾选 ${it.title}`}
                              disabled={m.proposal?.status !== 'pending'}
                              checked={checked}
                              onChange={(nextChecked) =>
                                setCheckedMap((prev) => ({
                                  ...prev,
                                  [m.proposal!.id]: {
                                    ...(prev[m.proposal!.id] || {}),
                                    [it.itemIndex]: nextChecked,
                                  },
                                }))
                              }
                            />
                            <div className="min-w-0 flex-1">
                              <div className="font-semibold text-fg">{it.title}</div>
                              <div className="mt-0.5 text-[11px] text-fg-muted">
                                优先级 {it.priority.toUpperCase()} · 预估 {it.estimateMin}m
                                {it.startTick !== undefined && it.endTick !== undefined
                                  ? ` · 时间块 ${Math.floor(it.startTick / 4)
                                      .toString()
                                      .padStart(2, '0')}:${((it.startTick % 4) * 15).toString().padStart(2, '0')}-${Math.floor(
                                      it.endTick / 4,
                                    )
                                      .toString()
                                      .padStart(2, '0')}:${((it.endTick % 4) * 15).toString().padStart(2, '0')}`
                                  : ''}
                              </div>
                              {it.checklists && it.checklists.length > 0 && (
                                <div className="mt-1 flex flex-col gap-0.5">
                                  {it.checklists.map((ck, cIdx) => (
                                    <div key={cIdx} className="text-[11px] text-fg-secondary">
                                      · {ck}
                                    </div>
                                  ))}
                                </div>
                              )}
                            </div>
                          </div>
                        );
                      })}
                    </div>
                  )}

                  {m.proposal.status === 'pending' &&
                  m.proposal.proposalPayload?.items &&
                  m.proposal.proposalPayload.items.length > 0 ? (
                    <div className="mt-1 flex gap-2">
                      <Button
                        variant="primary"
                        size="sm"
                        className="flex-1"
                        loading={applyingId === m.proposal.id}
                        leadingIcon={<CheckSquare size={13} />}
                        onClick={() => handleApplyProposal(m.proposal!)}
                      >
                        应用选中项
                      </Button>
                      <Button
                        variant="secondary"
                        size="sm"
                        disabled={applyingId === m.proposal.id}
                        onClick={() => handleRejectProposal(m.proposal!)}
                      >
                        放弃
                      </Button>
                    </div>
                  ) : m.proposal.status === 'applied' ? (
                    <div className="flex items-center gap-1 text-[11.5px] font-medium text-emerald-600 dark:text-emerald-400">
                      <Check size={13} />
                      <span>已应用到当前工作台</span>
                    </div>
                  ) : m.proposal.status === 'rejected' ? (
                    <div className="text-[11.5px] text-fg-dim">已放弃此变更预览</div>
                  ) : null}
                </div>
              )}
            </div>
          );
        })}

        {busy && activeThinkingSteps.length > 0 && (
          <AiThoughtChain status="thinking" steps={activeThinkingSteps} defaultOpen />
        )}
      </div>

      {/* Bottom Composer with Screenshot Attachment powered by @tokeny/ui Textarea */}
      <div className="flex shrink-0 flex-col gap-2 border-t border-line bg-surface p-2.5">
        {files.length > 0 && (
          <div className="flex flex-wrap gap-1.5">
            {files.map((f, idx) => (
              <Badge
                key={idx}
                size="sm"
                tone="brand"
                closable
                onClose={() => setFiles((prev) => prev.filter((_, i) => i !== idx))}
              >
                {f.name || `截图 ${idx + 1}`}
              </Badge>
            ))}
          </div>
        )}
        <Textarea
          size="sm"
          rows={3}
          wrapperClassName="w-full"
          value={inputText}
          onChange={(e) => setInputText(e.target.value)}
          onPaste={handlePaste}
          onKeyDown={(e) => {
            if (isImeComposing(e)) return;
            if (e.key === 'Enter' && (e.ctrlKey || e.metaKey)) {
              e.preventDefault();
              void runWorkflow('chaos_extract');
            }
          }}
          placeholder="粘贴群聊纪要、需求片段，或 Ctrl+V 贴入白板截图（Ctrl+Enter 提炼）..."
          className="resize-none leading-relaxed"
        />
        <div className="flex items-center justify-between">
          <div className="flex items-center gap-1.5">
            <input
              ref={fileInputRef}
              type="file"
              accept="image/png,image/jpeg,image/webp"
              multiple
              className="hidden"
              onChange={(e) => {
                const picked = Array.from(e.target.files || []);
                if (picked.length > 0) setFiles((prev) => [...prev, ...picked].slice(0, 3));
                e.target.value = '';
              }}
            />
            <Button
              variant="secondary"
              size="sm"
              leadingIcon={<ImagePlus size={13} />}
              onClick={() => fileInputRef.current?.click()}
            >
              上传截图 ({files.length}/3)
            </Button>
          </div>
          <Button
            variant="primary"
            size="sm"
            loading={busy}
            leadingIcon={<Send size={12} />}
            onClick={() => runWorkflow('chaos_extract')}
          >
            提炼预览方案
          </Button>
        </div>
      </div>
    </aside>
  );
};
