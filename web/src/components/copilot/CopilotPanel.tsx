import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  AiCopilotHeader,
  isImeComposing,
  type AiCopilotSession,
} from '@tokeny/ui';
import {
  ArrowUp,
  CalendarClock,
  CheckSquare,
  Coins,
  ExternalLink,
  FileText,
  ImagePlus,
  ListChecks,
  Lock,
  MousePointerClick,
  ShieldAlert,
  Sparkles,
  Square,
  Users,
  X,
} from 'lucide-react';
import { api, ApiError, isTokenyQuotaExhausted } from '../../api';
import {
  ACCEPTED_IMAGE_TYPES,
  MAX_MESSAGE_IMAGES,
  encodeImageAttachment,
  type ComposerImage,
} from '../../lib/copilotImages';
import {
  activeSession,
  appendTurn,
  branchSession,
  clearSession,
  copilotScopeKey,
  createSession,
  deleteSession,
  formatRelativeTime,
  loadBucket,
  makeId,
  patchTurn,
  renameSession,
  saveBucket,
  switchSession,
  type SessionBucket,
} from '../../lib/copilotSessions';
import { readSSEStream } from '../../lib/copilotSSE';
import {
  blocksText,
  finalizeBlocks,
  initialRunState,
  reduceRunEvent,
  setProposalStatus,
  type DonePayload,
  type RunState,
} from '../../lib/copilotTimeline';
import type { AIModelInfo, AIProposal, AIQuotaSnapshot, TaskItem, Visibility } from '../../types';
import { CopilotModelSelect } from './CopilotModelSelect';
import { CopilotSettings, type ByokDraft } from './CopilotSettings';
import { CopilotTurnList, INSUFFICIENT_CREDITS } from './CopilotTimeline';

export interface CopilotPanelProps {
  open: boolean;
  docked?: boolean;
  onToggleDock?: () => void;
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
  onClose: () => void;
  onStreamingChange: (streaming: boolean) => void;
  onToast?: (msg: string, tone?: 'info' | 'success' | 'error') => void;
}

interface ActiveRun {
  id: string;
  controller: AbortController;
  sessionId: string;
  turnId: string;
  scopeKey: string;
  state: RunState;
  frame: number | null;
  done?: DonePayload;
  error?: { code?: string; message: string; rechargeUrl?: string; status?: number };
}

interface QueuedMessage {
  id: string;
  prompt: string;
  images: ComposerImage[];
}

const IMAGE_ONLY_PROMPT = '请识别图片中的待办事项、截止时间与优先级，整理成待确认行动方案。';
const NO_VISION_HINT = '当前模型不支持识图，请切换到支持识图的多模态模型';
const MANAGED_MODEL_STORAGE_KEY = 'tkg_copilot_model_v2';

const STARTER_PROMPTS: ReadonlyArray<{
  label: string;
  prompt: string;
  icon: React.ComponentType<{ className?: string }>;
  needsImage?: boolean;
}> = [
  {
    label: '一键排今日时间块',
    icon: CalendarClock,
    prompt: '查看我今天未排期的待办和已有日程，运行时间块智能求解并生成可确认的今日 15 分钟时间块排程方案。',
  },
  {
    label: '拆解核心任务微步骤',
    icon: ListChecks,
    prompt: '查看我当前最高优先级或正在进行的任务，挑出最复杂的一项拆解成 4~5 个 15~30 分钟可立即上手的微步骤并生成确认方案。',
  },
  {
    label: '梳理风险与高优清单',
    icon: ShieldAlert,
    prompt: '全面检查当前空间的待办任务，找出高优先级、逾期或阻塞项，给出今天最应该先做的 3 件事及优先级调整建议。',
  },
  {
    label: '生成今日站会日报',
    icon: FileText,
    prompt: '汇总当前空间今天已完成、进行中、阻塞中的任务与专注时长，输出一份结构清晰、可直接发送到群里的收官站会日报。',
  },
  {
    label: '群聊纪要提炼待办',
    icon: CheckSquare,
    prompt: '接下来我会粘贴一段群聊讨论或会议纪要，请帮我提炼可执行行动项、优先级、预估时长与子步骤。',
  },
  {
    label: '截图识别待办',
    icon: ImagePlus,
    needsImage: true,
    prompt: '识别我上传的群聊或白板截图中的待办事项、截止时间与优先级，整理为待确认行动方案。',
  },
];

const TASK_QUICK_ACTIONS: ReadonlyArray<{ label: string; prompt: string }> = [
  { label: '微步拆解', prompt: '读取我当前选中的任务详情，将其拆解为 4~5 个 15~30 分钟防拖延微步骤，生成确认方案。' },
  { label: '排入今日时间块', prompt: '查看今天的空闲时间块，把当前选中任务安排进最合适的无冲突时段，生成时间块确认方案。' },
  { label: '分析推进策略', prompt: '分析当前选中任务的复杂度与可能阻塞点，给出高效推进建议。' },
];

function isCreditError(code?: string, status?: number, msg?: string): boolean {
  if (status === 402 || code === INSUFFICIENT_CREDITS || code === 'TKG_AI_INSUFFICIENT_CREDITS' || code === 'TKG_AI_QUOTA_EXCEEDED') {
    return true;
  }
  return Boolean(msg && /INSUFFICIENT_CREDITS|INSUFFICIENT_BALANCE|积分不足|余额不足/.test(msg));
}

export const CopilotPanel: React.FC<CopilotPanelProps> = ({
  open,
  docked = false,
  onToggleDock,
  workspaceId,
  workspaceName,
  userId,
  spaceKind,
  managed,
  currentView,
  selectedTask,
  quota,
  onRefreshQuota,
  onApplied,
  onClose,
  onStreamingChange,
  onToast,
}) => {
  const scopeKey = copilotScopeKey(userId, workspaceId);
  const [bucket, setBucket] = useState<SessionBucket>(() => loadBucket(scopeKey));
  const bucketScopeRef = useRef(scopeKey);
  const [visibilityScope, setVisibilityScope] = useState<Visibility>(spaceKind === 'team' ? 'team' : 'private');
  const [prompt, setPrompt] = useState('');
  const [attachments, setAttachments] = useState<ComposerImage[]>([]);
  const [dragActive, setDragActive] = useState(false);
  const [busy, setBusy] = useState(false);
  const [headline, setHeadline] = useState('');
  const [notice, setNotice] = useState<string | null>(null);
  const [settingsOpen, setSettingsOpen] = useState(false);
  const [byok, setByok] = useState<{ baseUrl: string; modelName: string; keyLast4: string; isEnabled: boolean } | null>(null);
  const [byokSaving, setByokSaving] = useState(false);
  const [pendingAfterSetup, setPendingAfterSetup] = useState<{ prompt: string; images: ComposerImage[] } | null>(null);
  const [selectedModel, setSelectedModel] = useState<string>(() => {
    try {
      return window.localStorage.getItem(MANAGED_MODEL_STORAGE_KEY) || '';
    } catch {
      return '';
    }
  });
  const [followUps, setFollowUps] = useState<QueuedMessage[]>([]);
  const [excludedTaskId, setExcludedTaskId] = useState('');
  const [proposalBusy, setProposalBusy] = useState<Record<string, 'apply' | 'reject'>>({});

  const runRef = useRef<ActiveRun | null>(null);
  const followUpsRef = useRef<QueuedMessage[]>([]);
  const imageInputRef = useRef<HTMLInputElement>(null);
  const scrollRef = useRef<HTMLDivElement>(null);
  const stickToBottomRef = useRef(true);

  useEffect(() => {
    setVisibilityScope(spaceKind === 'team' ? 'team' : 'private');
  }, [spaceKind]);

  // Switch conversation bucket when workspace / user changes
  useEffect(() => {
    if (bucketScopeRef.current === scopeKey) return;
    bucketScopeRef.current = scopeKey;
    setBucket(loadBucket(scopeKey));
    setFollowUps([]);
    followUpsRef.current = [];
  }, [scopeKey]);

  const updateBucket = useCallback(
    (fn: (prev: SessionBucket) => SessionBucket) => {
      setBucket((prev) => {
        const next = fn(prev);
        saveBucket(bucketScopeRef.current, next);
        return next;
      });
    },
    [],
  );

  // Load BYOK settings when in non-managed mode
  useEffect(() => {
    if (managed || !workspaceId) return;
    api
      .getAISettings(workspaceId)
      .then((res) => setByok(res))
      .catch(() => setByok(null));
  }, [managed, workspaceId]);

  // Refresh quota when user returns from recharge page
  useEffect(() => {
    if (!managed) return;
    const onVisible = () => {
      if (document.visibilityState === 'visible') onRefreshQuota();
    };
    document.addEventListener('visibilitychange', onVisible);
    return () => document.removeEventListener('visibilitychange', onVisible);
  }, [managed, onRefreshQuota]);

  const catalogModels: AIModelInfo[] = useMemo(() => {
    if (quota?.modelCatalog && quota.modelCatalog.length > 0) return quota.modelCatalog;
    return (quota?.models || []).map((id) => ({ id }));
  }, [quota]);

  const activeModel = useMemo(() => {
    if (!managed) return byok?.isEnabled ? byok.modelName : '';
    if (selectedModel && catalogModels.some((m) => m.id === selectedModel)) return selectedModel;
    return quota?.defaultModel || catalogModels[0]?.id || 'deepseek-chat';
  }, [managed, byok, selectedModel, catalogModels, quota?.defaultModel]);

  const activeModelInfo = useMemo(
    () => catalogModels.find((m) => m.id === activeModel),
    [catalogModels, activeModel],
  );
  const modelRejectsImages = managed && activeModelInfo?.vision === false;
  const rechargeUrl = quota?.rechargeUrl || 'https://tokeny-ai.com/membership';
  const zeroQuota = managed && isTokenyQuotaExhausted(quota);

  const session = activeSession(bucket);
  const headerSessions: AiCopilotSession[] = useMemo(
    () =>
      bucket.sessions.map((s) => ({
        id: s.id,
        title: s.title,
        updatedAt: formatRelativeTime(s.updatedAt),
        messageCount: s.turns.length,
      })),
    [bucket.sessions],
  );

  // Auto-scroll when streaming or turns grow
  useEffect(() => {
    if (!stickToBottomRef.current) return;
    const el = scrollRef.current;
    if (el) el.scrollTop = el.scrollHeight;
  }, [session.turns, headline, open]);

  // Escape stops an active run while panel is open
  useEffect(() => {
    if (!open || !busy) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.preventDefault();
        abortRun();
      }
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [open, busy]);

  // Abort on unmount
  useEffect(() => {
    return () => {
      if (runRef.current) {
        if (runRef.current.frame !== null) window.cancelAnimationFrame(runRef.current.frame);
        runRef.current.controller.abort();
        runRef.current = null;
      }
    };
  }, []);

  const setFollowUpQueue = (next: QueuedMessage[]) => {
    followUpsRef.current = next;
    setFollowUps(next);
  };

  const addImageFiles = async (files: File[]) => {
    const imgs = files.filter((f) => f.type.startsWith('image/'));
    if (imgs.length === 0) return;
    if (modelRejectsImages) {
      setNotice(NO_VISION_HINT);
      return;
    }
    const remain = MAX_MESSAGE_IMAGES - attachments.length;
    if (remain <= 0) {
      setNotice(`每次最多附带 ${MAX_MESSAGE_IMAGES} 张图片`);
      return;
    }
    const added: ComposerImage[] = [];
    for (const f of imgs.slice(0, remain)) {
      try {
        added.push(await encodeImageAttachment(f));
      } catch (e) {
        setNotice(e instanceof Error ? e.message : '图片处理失败');
      }
    }
    if (added.length > 0) setAttachments((prev) => [...prev, ...added]);
  };

  const flushRunToBucket = useCallback(
    (run: ActiveRun) => {
      run.frame = null;
      if (bucketScopeRef.current !== run.scopeKey) return;
      setHeadline(run.state.headline);
      updateBucket((b) =>
        patchTurn(b, run.sessionId, run.turnId, (t) => ({
          ...t,
          blocks: run.state.blocks,
          text: blocksText(run.state.blocks) || t.text,
        })),
      );
    },
    [updateBucket],
  );

  const scheduleFlush = useCallback(
    (run: ActiveRun) => {
      if (run.frame !== null) return;
      run.frame = window.requestAnimationFrame(() => flushRunToBucket(run));
    },
    [flushRunToBucket],
  );

  const abortRun = () => {
    const run = runRef.current;
    if (!run) return;
    setFollowUpQueue([]);
    run.controller.abort();
  };

  const activeSelection = selectedTask && selectedTask.id !== excludedTaskId ? selectedTask : null;

  const send = useCallback(
    async (rawPrompt: string, rawImages: ComposerImage[], targetSessionId?: string) => {
      const cleanPrompt = rawPrompt.trim();
      const finalPrompt = cleanPrompt || (rawImages.length > 0 ? IMAGE_ONLY_PROMPT : '');
      if (!finalPrompt) return;

      // Non-managed BYOK check: guide inline setup cleanly
      if (!managed && !(byok?.isEnabled && byok.modelName)) {
        setPendingAfterSetup({ prompt: finalPrompt, images: rawImages });
        setSettingsOpen(true);
        return;
      }

      if (rawImages.length > 0 && modelRejectsImages) {
        setNotice(NO_VISION_HINT);
        return;
      }

      // Queue follow-up if a run is already streaming
      if (runRef.current) {
        setFollowUpQueue([
          ...followUpsRef.current,
          { id: makeId('q'), prompt: finalPrompt, images: rawImages },
        ]);
        return;
      }

      const sid = targetSessionId || activeSession(bucket).id;
      const currentSess = bucket.sessions.find((s) => s.id === sid) ?? activeSession(bucket);
      const history = currentSess.turns
        .filter((t) => t.status === 'done' && t.text.trim())
        .slice(-24)
        .map((t) => ({ role: t.role, content: t.text }));

      const userTurnId = makeId('u');
      const assistantTurnId = makeId('a');
      const now = Date.now();

      updateBucket((b) => {
        let next = appendTurn(b, sid, {
          id: userTurnId,
          role: 'user',
          text: finalPrompt,
          images: rawImages.length > 0 ? rawImages.map((i) => ({ thumbUrl: i.thumbUrl, dataUrl: i.dataUrl })) : undefined,
          timestamp: now,
          status: 'done',
        });
        next = appendTurn(next, sid, {
          id: assistantTurnId,
          role: 'assistant',
          text: '',
          blocks: [],
          timestamp: now + 1,
          status: 'streaming',
        });
        return next;
      });

      const controller = new AbortController();
      const run: ActiveRun = {
        id: makeId('run'),
        controller,
        sessionId: sid,
        turnId: assistantTurnId,
        scopeKey: bucketScopeRef.current,
        state: initialRunState(`${activeModel || 'AI'} 连接中...`),
        frame: null,
      };
      runRef.current = run;
      stickToBottomRef.current = true;
      setBusy(true);
      onStreamingChange(true);
      setHeadline(run.state.headline);
      setNotice(null);

      try {
        const resp = await api.streamAgent(
          workspaceId,
          {
            prompt: finalPrompt,
            history,
            images: rawImages.map((i) => i.dataUrl),
            model: activeModel || undefined,
            modelVision: activeModelInfo?.vision,
            contextWindow: activeModelInfo?.contextWindow,
            visibilityScope,
            selectedTaskId: activeSelection?.id || undefined,
            currentView,
          },
          controller.signal,
        );

        if (!resp.body) {
          throw new Error('服务端未返回流式响应');
        }

        await readSSEStream(resp.body, (msg) => {
          const reduced = reduceRunEvent(run.state, msg);
          run.state = reduced.state;
          if (reduced.effect?.type === 'done') {
            run.done = reduced.effect.payload;
          } else if (reduced.effect?.type === 'error') {
            run.error = {
              code: reduced.effect.code,
              message: reduced.effect.message,
              rechargeUrl: reduced.effect.rechargeUrl,
              status: reduced.effect.status,
            };
          }
          scheduleFlush(run);
        });

        if (run.frame !== null) {
          window.cancelAnimationFrame(run.frame);
          run.frame = null;
        }

        if (run.error) {
          const isCred = isCreditError(run.error.code, run.error.status, run.error.message);
          updateBucket((b) =>
            patchTurn(b, sid, assistantTurnId, (t) => ({
              ...t,
              blocks: finalizeBlocks(run.state.blocks, 'error'),
              text: run.error!.message,
              errorCode: isCred ? INSUFFICIENT_CREDITS : run.error!.code,
              status: 'error',
            })),
          );
        } else {
          const finalText = blocksText(run.state.blocks) || run.done?.summary || '';
          updateBucket((b) =>
            patchTurn(b, sid, assistantTurnId, (t) => ({
              ...t,
              blocks: finalizeBlocks(run.state.blocks, 'done'),
              text: finalText,
              usage: run.done?.usage,
              warnings: run.done?.warnings,
              status: 'done',
            })),
          );
        }
        onRefreshQuota();
      } catch (err) {
        if (run.frame !== null) {
          window.cancelAnimationFrame(run.frame);
          run.frame = null;
        }
        const aborted = controller.signal.aborted || (err instanceof DOMException && err.name === 'AbortError');
        if (aborted) {
          const partial = blocksText(run.state.blocks);
          updateBucket((b) =>
            patchTurn(b, sid, assistantTurnId, (t) => ({
              ...t,
              blocks: finalizeBlocks(run.state.blocks, 'done'),
              text: partial || '已停止生成',
              status: 'aborted',
            })),
          );
        } else {
          const apiErr = err instanceof ApiError ? err : undefined;
          const code = run.error?.code ?? apiErr?.code;
          const msg = run.error?.message ?? (err instanceof Error ? err.message : 'AI 助手执行失败，请稍后重试');
          const isCred = isCreditError(code, apiErr?.status, msg);
          updateBucket((b) =>
            patchTurn(b, sid, assistantTurnId, (t) => ({
              ...t,
              blocks: finalizeBlocks(run.state.blocks, 'error'),
              text: isCred ? '当前 Tokeny 账户可用积分不足，充值后即可继续使用 AI 助手。' : msg,
              errorCode: isCred ? INSUFFICIENT_CREDITS : code,
              status: 'error',
            })),
          );
          if (code === 'TKG_AI_MODEL_NOT_CONFIGURED' && !managed) {
            setSettingsOpen(true);
          }
        }
      } finally {
        if (runRef.current?.id === run.id) {
          runRef.current = null;
          setBusy(false);
          onStreamingChange(false);
          setHeadline('');
          // Drain queued follow-up message automatically
          if (!controller.signal.aborted && followUpsRef.current.length > 0) {
            const [nextMsg, ...rest] = followUpsRef.current;
            setFollowUpQueue(rest);
            window.setTimeout(() => {
              void send(nextMsg.prompt, nextMsg.images, sid);
            }, 60);
          }
        }
      }
    },
    [
      activeModel,
      activeModelInfo,
      activeSelection,
      bucket,
      byok,
      currentView,
      managed,
      modelRejectsImages,
      onRefreshQuota,
      onStreamingChange,
      scheduleFlush,
      updateBucket,
      visibilityScope,
      workspaceId,
    ],
  );

  const sendFromComposer = () => {
    const p = prompt.trim();
    const imgs = attachments;
    if (!p && imgs.length === 0) return;
    setPrompt('');
    setAttachments([]);
    void send(p, imgs);
  };

  const handleSaveByok = async (draft: ByokDraft) => {
    setByokSaving(true);
    try {
      await api.saveAISettings(workspaceId, draft);
      const latest = await api.getAISettings(workspaceId);
      setByok(latest);
      setSettingsOpen(false);
      onRefreshQuota();
      onToast?.('大模型配置已保存并启用', 'success');
      if (pendingAfterSetup) {
        const queued = pendingAfterSetup;
        setPendingAfterSetup(null);
        window.setTimeout(() => void send(queued.prompt, queued.images), 80);
      }
    } catch (e) {
      onToast?.(e instanceof ApiError ? e.message : '保存模型配置失败', 'error');
    } finally {
      setByokSaving(false);
    }
  };

  const handleApplyProposal = async (turnId: string, proposal: AIProposal, selectedIndices: number[]) => {
    if (proposalBusy[proposal.id]) return;
    setProposalBusy((p) => ({ ...p, [proposal.id]: 'apply' }));
    try {
      const res = await api.applyAIProposal(workspaceId, proposal.id, selectedIndices);
      updateBucket((b) =>
        patchTurn(b, session.id, turnId, (t) => ({
          ...t,
          blocks: setProposalStatus(t.blocks, proposal.id, 'applied'),
        })),
      );
      onToast?.(res.summary || '行动方案已安全应用', 'success');
      onApplied();
    } catch (e) {
      onToast?.(e instanceof ApiError ? e.message : '应用方案失败', 'error');
    } finally {
      setProposalBusy((p) => {
        const next = { ...p };
        delete next[proposal.id];
        return next;
      });
    }
  };

  const handleRejectProposal = async (turnId: string, proposal: AIProposal) => {
    if (proposalBusy[proposal.id]) return;
    setProposalBusy((p) => ({ ...p, [proposal.id]: 'reject' }));
    try {
      await api.rejectAIProposal(workspaceId, proposal.id);
      updateBucket((b) =>
        patchTurn(b, session.id, turnId, (t) => ({
          ...t,
          blocks: setProposalStatus(t.blocks, proposal.id, 'rejected'),
        })),
      );
      onToast?.('已放弃该行动方案', 'info');
    } catch (e) {
      onToast?.(e instanceof ApiError ? e.message : '放弃方案失败', 'error');
    } finally {
      setProposalBusy((p) => {
        const next = { ...p };
        delete next[proposal.id];
        return next;
      });
    }
  };

  const handleRetryTurn = (turnId: string) => {
    if (busy) return;
    const idx = session.turns.findIndex((t) => t.id === turnId);
    if (idx < 0) return;
    const target = session.turns[idx];
    const userTurn =
      target.role === 'user'
        ? target
        : [...session.turns.slice(0, idx)].reverse().find((t) => t.role === 'user');
    if (!userTurn) return;
    const retryImgs: ComposerImage[] = (userTurn.images || [])
      .filter((i): i is { thumbUrl: string; dataUrl: string } => Boolean(i.dataUrl))
      .map((i, k) => ({ id: `r_${k}`, name: `img_${k}.jpg`, thumbUrl: i.thumbUrl, dataUrl: i.dataUrl }));
    void send(userTurn.text, retryImgs);
  };

  return (
    <div data-testid="ai-copilot-panel" className="flex h-full min-h-0 flex-col bg-surface text-fg">
      {/* 1. Unified @tokeny/ui Multi-Session Header (aligned with DiagramForge & PhaseGrid) */}
      <AiCopilotHeader
        title="事格 AI 助手"
        sessions={headerSessions}
        activeSessionId={session.id}
        streaming={busy}
        docked={docked}
        hideDockToggle={!onToggleDock}
        showSettings={!managed}
        settingsOpen={settingsOpen}
        needsSetup={!managed && !(byok?.isEnabled && byok.modelName)}
        onSwitchSession={(id) => updateBucket((b) => switchSession(b, id))}
        onCreateSession={() => updateBucket((b) => createSession(b))}
        onRenameSession={(id, title) => updateBucket((b) => renameSession(b, id, title))}
        onDeleteSession={(id) => updateBucket((b) => deleteSession(b, id))}
        onClearMessages={() => updateBucket((b) => clearSession(b, session.id))}
        onToggleDock={onToggleDock}
        onToggleSettings={() => setSettingsOpen((v) => !v)}
        onClose={onClose}
      />

      {/* Zero-Quota Banner in Managed Mode */}
      {zeroQuota && (
        <div className="flex shrink-0 items-center justify-between gap-2 border-b border-amber-500/30 bg-amber-500/10 px-3 py-2 text-[11.5px] text-amber-700 dark:text-amber-300">
          <span className="inline-flex min-w-0 items-center gap-1.5">
            <Coins className="h-3.5 w-3.5 shrink-0" />
            <span className="truncate">可用积分不足，充值后可继续对话</span>
          </span>
          <a
            href={rechargeUrl}
            target="_blank"
            rel="noopener noreferrer"
            className="inline-flex shrink-0 items-center gap-1 rounded-lg bg-brand px-2.5 py-1 text-[11px] font-semibold text-white no-underline hover:bg-brand-hover"
          >
            去充值
            <ExternalLink className="h-3 w-3" />
          </a>
        </div>
      )}

      {/* 2. Scrollable Timeline Body */}
      <div
        ref={scrollRef}
        onScroll={(e) => {
          const el = e.currentTarget;
          stickToBottomRef.current = el.scrollHeight - el.scrollTop - el.clientHeight < 80;
        }}
        className="min-h-0 flex-1 space-y-4 overflow-y-auto px-3.5 py-3.5"
      >
        {!managed && settingsOpen && (
          <CopilotSettings
            baseUrl={byok?.baseUrl || 'https://api.deepseek.com/v1'}
            modelName={byok?.modelName || 'deepseek-chat'}
            keyLast4={byok?.keyLast4 || ''}
            saving={byokSaving}
            pendingPrompt={pendingAfterSetup?.prompt}
            onSave={(cfg) => void handleSaveByok(cfg)}
            onClose={() => setSettingsOpen(false)}
          />
        )}

        {session.turns.length === 0 && (
          <div className="space-y-3.5 pt-1">
            <div className="space-y-1.5">
              <div className="inline-flex items-center gap-1.5 text-[13.5px] font-semibold text-fg">
                <Sparkles className="h-4 w-4 text-brand" />
                <span>事格 AI 行动助手</span>
              </div>
              <p className="text-[12px] leading-relaxed text-fg-muted">
                直接描述目标或粘贴群聊截图，我会自主查询「{workspaceName}」的任务、时间块与专注记录，规划执行步骤；涉及写入时先生成可勾选方案，你确认后才安全落盘。
              </p>
            </div>
            <div className="grid grid-cols-2 gap-1.5">
              {STARTER_PROMPTS.map((item) => (
                <button
                  key={item.label}
                  type="button"
                  disabled={busy}
                  title={item.prompt}
                  onClick={() => {
                    if (item.needsImage) {
                      setPrompt(item.prompt);
                      imageInputRef.current?.click();
                    } else {
                      void send(item.prompt, []);
                    }
                  }}
                  className="flex items-center gap-1.5 rounded-xl border border-line bg-subtle px-2.5 py-2 text-left text-[11.5px] font-medium text-fg-secondary transition-colors hover:border-brand/50 hover:bg-brand-soft/40 hover:text-brand disabled:opacity-50 cursor-pointer"
                >
                  <item.icon className="h-3.5 w-3.5 shrink-0 text-brand" />
                  <span className="truncate">{item.label}</span>
                </button>
              ))}
            </div>
          </div>
        )}

        <CopilotTurnList
          turns={session.turns}
          liveHeadline={headline}
          managed={managed}
          rechargeUrl={rechargeUrl}
          proposalBusy={proposalBusy}
          onRetry={handleRetryTurn}
          onBranch={(turnId) => updateBucket((b) => branchSession(b, session.id, turnId))}
          onOpenSettings={() => setSettingsOpen(true)}
          onRefreshQuota={managed ? onRefreshQuota : undefined}
          onApplyProposal={(tid, prop, indices) => void handleApplyProposal(tid, prop, indices)}
          onRejectProposal={(tid, prop) => void handleRejectProposal(tid, prop)}
        />
      </div>

      {/* 3. Sleek Tokeny Bottom Composer (1:1 aligned with DiagramForge & PhaseGrid) */}
      <form
        onSubmit={(e) => {
          e.preventDefault();
          sendFromComposer();
        }}
        className="shrink-0 border-t border-line bg-surface p-2.5"
      >
        {notice && (
          <div className="mb-2 flex items-center justify-between gap-2 rounded-lg bg-fg px-2.5 py-1.5 text-[11px] text-surface">
            <span>{notice}</span>
            <button type="button" onClick={() => setNotice(null)} className="shrink-0 opacity-75 hover:opacity-100 cursor-pointer">
              <X className="h-3 w-3" />
            </button>
          </div>
        )}

        <div
          onDragOver={(e) => {
            if (!e.dataTransfer.types.includes('Files')) return;
            e.preventDefault();
            setDragActive(true);
          }}
          onDragLeave={(e) => {
            if (!e.currentTarget.contains(e.relatedTarget as Node | null)) setDragActive(false);
          }}
          onDrop={(e) => {
            if (!e.dataTransfer.types.includes('Files')) return;
            e.preventDefault();
            setDragActive(false);
            void addImageFiles(Array.from(e.dataTransfer.files));
          }}
          className={`rounded-2xl border p-2.5 transition-all focus-within:border-brand focus-within:bg-surface focus-within:ring-[3px] focus-within:ring-brand/15 ${
            dragActive ? 'border-brand bg-brand-soft/40' : 'border-line-strong bg-subtle'
          }`}
        >
          {/* Selected Task Context Strip */}
          {activeSelection && (
            <div className="mb-2 space-y-1.5 border-b border-line pb-2">
              <div className="flex items-center justify-between gap-2 text-[11px]">
                <span className="inline-flex min-w-0 items-center gap-1 font-semibold text-brand">
                  <MousePointerClick className="h-3 w-3 shrink-0" />
                  <span className="truncate">已选任务「{activeSelection.title}」</span>
                </span>
                <button
                  type="button"
                  onClick={() => setExcludedTaskId(activeSelection.id)}
                  className="shrink-0 text-[10.5px] text-fg-muted hover:text-fg cursor-pointer"
                >
                  不附带
                </button>
              </div>
              <div className="flex items-center gap-1 overflow-x-auto">
                {TASK_QUICK_ACTIONS.map((act) => (
                  <button
                    key={act.label}
                    type="button"
                    disabled={busy}
                    onClick={() => void send(act.prompt, [])}
                    className="shrink-0 rounded-lg border border-line bg-surface px-2 py-0.5 text-[10.5px] font-medium text-fg-secondary hover:border-brand/50 hover:text-brand disabled:opacity-45 cursor-pointer"
                  >
                    {act.label}
                  </button>
                ))}
              </div>
            </div>
          )}

          {/* Queued Follow-ups */}
          {followUps.length > 0 && (
            <div className="mb-2 space-y-1 border-b border-line pb-2">
              {followUps.map((item) => (
                <div
                  key={item.id}
                  className="flex items-center gap-1.5 rounded-lg border border-line bg-surface px-2 py-1 text-[11px] text-fg-secondary"
                >
                  <span className="shrink-0 font-semibold text-brand">排队中</span>
                  <span className="min-w-0 flex-1 truncate">{item.prompt}</span>
                  <button
                    type="button"
                    aria-label="移除排队消息"
                    onClick={() => setFollowUpQueue(followUpsRef.current.filter((f) => f.id !== item.id))}
                    className="flex h-4 w-4 shrink-0 items-center justify-center rounded text-fg-dim hover:bg-subtle hover:text-fg cursor-pointer"
                  >
                    <X className="h-3 w-3" />
                  </button>
                </div>
              ))}
            </div>
          )}

          {/* Image Attachment Previews */}
          {attachments.length > 0 && (
            <div className="mb-2 flex flex-wrap gap-1.5">
              {attachments.map((img) => (
                <div key={img.id} className="relative h-12 w-12 overflow-hidden rounded-lg border border-line bg-surface">
                  <img src={img.thumbUrl} alt="待发送图片" className="h-full w-full object-cover" />
                  <button
                    type="button"
                    aria-label="移除图片"
                    onClick={() => setAttachments((cur) => cur.filter((a) => a.id !== img.id))}
                    className="absolute right-0.5 top-0.5 flex h-4 w-4 items-center justify-center rounded bg-surface/90 text-fg-muted hover:text-fg cursor-pointer"
                  >
                    <X className="h-3 w-3" />
                  </button>
                </div>
              ))}
            </div>
          )}

          <textarea
            rows={2}
            data-testid="ai-composer-input"
            value={prompt}
            onChange={(e) => setPrompt(e.target.value)}
            onPaste={(e) => {
              const files = Array.from(e.clipboardData.files).filter((f) => f.type.startsWith('image/'));
              if (files.length === 0) return;
              e.preventDefault();
              void addImageFiles(files);
            }}
            onKeyDown={(e) => {
              if (e.key === 'Enter' && !e.shiftKey && !isImeComposing(e)) {
                e.preventDefault();
                sendFromComposer();
              }
            }}
            placeholder={
              busy
                ? '思考与执行中…继续输入会在本轮完成后自动发送（Esc 停止）'
                : '描述待办目标、粘贴群聊/截图，或让我帮你规划今日时间块…'
            }
            className="w-full max-h-36 resize-none border-none bg-transparent text-[12.5px] leading-relaxed text-fg placeholder:text-fg-dim outline-none"
          />

          <div className="mt-1.5 flex items-center justify-between gap-1.5">
            <div className="flex min-w-0 items-center gap-1">
              <CopilotModelSelect
                panelOpen={open}
                managed={managed}
                models={catalogModels}
                model={activeModel}
                onModelChange={(id) => {
                  setSelectedModel(id);
                  try {
                    window.localStorage.setItem(MANAGED_MODEL_STORAGE_KEY, id);
                  } catch {
                    // ignore
                  }
                }}
                byokModel={byok?.isEnabled ? byok.modelName : ''}
                onOpenSettings={() => setSettingsOpen(true)}
              />

              <span title={modelRejectsImages ? NO_VISION_HINT : '添加图片：群聊截图、白板照片（最多 4 张）'}>
                <button
                  type="button"
                  data-testid="ai-attach-image-btn"
                  aria-label="添加图片"
                  disabled={modelRejectsImages || attachments.length >= MAX_MESSAGE_IMAGES}
                  onClick={() => imageInputRef.current?.click()}
                  className="inline-flex h-7 items-center gap-1 rounded-lg px-1.5 text-[11px] font-medium text-fg-muted transition-colors hover:bg-muted hover:text-fg disabled:cursor-not-allowed disabled:opacity-45 cursor-pointer"
                >
                  <ImagePlus className="h-3.5 w-3.5" />
                  <span className="hidden sm:inline">识图</span>
                </button>
              </span>
              <input
                ref={imageInputRef}
                type="file"
                accept={ACCEPTED_IMAGE_TYPES.join(',')}
                multiple
                className="hidden"
                onChange={(e) => {
                  const files = Array.from(e.target.files ?? []);
                  e.target.value = '';
                  void addImageFiles(files);
                }}
              />

              {spaceKind === 'personal' ? (
                <span
                  title="仅限个人私密空间视角"
                  className="inline-flex h-6 items-center gap-1 rounded-md bg-surface px-1.5 text-[10.5px] font-medium text-fg-muted border border-line"
                >
                  <Lock className="h-2.5 w-2.5" />
                  <span>私密</span>
                </span>
              ) : (
                <button
                  type="button"
                  title={visibilityScope === 'team' ? '当前仅团队可见（已隔离个人私密任务），点击切换' : '包含个人私密视角，点击切换'}
                  onClick={() => setVisibilityScope((v) => (v === 'team' ? 'private' : 'team'))}
                  className={`inline-flex h-6 items-center gap-1 rounded-md border px-1.5 text-[10.5px] font-medium transition-colors cursor-pointer ${
                    visibilityScope === 'team'
                      ? 'border-emerald-500/30 bg-emerald-500/10 text-emerald-700 dark:text-emerald-300'
                      : 'border-line bg-surface text-fg-muted hover:text-fg'
                  }`}
                >
                  {visibilityScope === 'team' ? <Users className="h-2.5 w-2.5" /> : <Lock className="h-2.5 w-2.5" />}
                  <span>{visibilityScope === 'team' ? '团队' : '私密'}</span>
                </button>
              )}
            </div>

            {busy ? (
              <button
                type="button"
                data-testid="ai-stop-btn"
                onClick={abortRun}
                title="停止生成 (Esc)"
                aria-label="停止生成"
                className="inline-flex h-7 w-7 shrink-0 items-center justify-center rounded-full bg-rose-600 text-white transition-colors hover:bg-rose-500 cursor-pointer"
              >
                <Square className="h-2.5 w-2.5 fill-current" />
              </button>
            ) : (
              <button
                type="submit"
                data-testid="ai-send-btn"
                disabled={!prompt.trim() && attachments.length === 0}
                title="发送 (Enter)"
                aria-label="发送"
                className="inline-flex h-7 w-7 shrink-0 items-center justify-center rounded-full bg-brand text-white transition-all hover:bg-brand-hover disabled:cursor-not-allowed disabled:bg-muted disabled:text-fg-dim cursor-pointer"
              >
                <ArrowUp className="h-3.5 w-3.5 stroke-[2.5]" />
              </button>
            )}
          </div>
        </div>
      </form>
    </div>
  );
};
