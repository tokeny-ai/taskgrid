import React, { useCallback, useEffect, useRef, useState } from 'react';
import { Badge, Button, Dialog, Segmented } from '@tokeny/ui';
import {
  ArchiveRestore,
  LayoutGrid,
  Loader2,
  Plus,
  RotateCcw,
  Sparkles,
  Trash2,
  Wand2,
} from 'lucide-react';
import { api, ApiError } from '../../api';
import type {
  StickyNoteItem,
  StickyNoteShape,
  StickyNoteStyle,
} from '../../types';
import { BgStudioModal } from './BgStudioModal';
import { StickyCard } from './StickyCard';
import {
  BOARD_SURFACES,
  CURATED_STICKER_BGS,
  STICKY_COLORS,
  STICKY_SHAPES,
  STICKY_STYLES,
  type BoardSurface,
} from './stickerPresets';
import './sticky.css';

interface Props {
  workspaceId: string;
  isTeamSpace: boolean;
  onConvertToTask: (title: string, notes: string) => Promise<void>;
  onToast: (msg: string, tone?: 'info' | 'success' | 'error') => void;
}

const SURFACE_KEY = 'tkg.sticky.surface';

function readBoardSurface(): BoardSurface {
  try {
    const s = window.localStorage.getItem(SURFACE_KEY) as BoardSurface | null;
    if (s && BOARD_SURFACES.some((b) => b.key === s)) return s;
  } catch {
    /* ignore */
  }
  return 'dot';
}

export const StickyNotesView: React.FC<Props> = ({
  workspaceId,
  isTeamSpace,
  onConvertToTask,
  onToast,
}) => {
  const [notes, setNotes] = useState<StickyNoteItem[]>([]);
  const [tornNotes, setTornNotes] = useState<StickyNoteItem[]>([]);
  const [loading, setLoading] = useState(true);
  const [surface, setSurface] = useState<BoardSurface>(readBoardSurface);

  // Quick-add preset state
  const [quickPickerOpen, setQuickPickerOpen] = useState(false);
  const [draftStyle, setDraftStyle] = useState<StickyNoteStyle>('washi');
  const [draftShape, setDraftShape] = useState<StickyNoteShape>('square');
  const [draftColor, setDraftColor] = useState('butter');

  // Animation states (stick-on entering IDs, peel-off tearing IDs)
  const [enteringIds, setEnteringIds] = useState<Set<string>>(new Set());
  const [tearingIds, setTearingIds] = useState<Set<string>>(new Set());

  // Undo last torn sticker bar
  const [lastTorn, setLastTorn] = useState<StickyNoteItem | null>(null);
  const undoTimerRef = useRef<number | null>(null);

  // Modals: Background Studio & Torn Trash Drawer
  const [bgStudioOpen, setBgStudioOpen] = useState(false);
  const [bgTargetNote, setBgTargetNote] = useState<StickyNoteItem | null>(null);
  const [trashOpen, setTrashOpen] = useState(false);

  const boardWrapRef = useRef<HTMLDivElement>(null);
  const [boardWidth, setBoardWidth] = useState(1000);

  useEffect(() => {
    const el = boardWrapRef.current;
    if (!el) return;
    const ro = new ResizeObserver((entries) => {
      for (const ent of entries) setBoardWidth(ent.contentRect.width);
    });
    ro.observe(el);
    return () => ro.disconnect();
  }, []);

  const load = useCallback(async () => {
    setLoading(true);
    try {
      const res = await api.listStickyNotes(workspaceId);
      setNotes(res.notes || []);
      setTornNotes(res.tornNotes || []);
    } catch (e) {
      onToast(e instanceof ApiError ? e.message : '加载随手贴失败', 'error');
    } finally {
      setLoading(false);
    }
  }, [workspaceId, onToast]);

  useEffect(() => {
    void load();
  }, [load]);

  const changeSurface = (next: BoardSurface) => {
    setSurface(next);
    try {
      window.localStorage.setItem(SURFACE_KEY, next);
    } catch {
      /* ignore */
    }
  };

  const markEntering = useCallback((id: string) => {
    setEnteringIds((prev) => new Set(prev).add(id));
    window.setTimeout(() => {
      setEnteringIds((prev) => {
        const next = new Set(prev);
        next.delete(id);
        return next;
      });
    }, 620);
  }, []);

  const computeNextPosition = (customPos?: { x: number; y: number }) => {
    if (customPos) return customPos;
    const cols = Math.max(2, Math.floor((boardWidth - 48) / 282));
    for (let slot = 0; slot < 48; slot++) {
      const col = slot % cols;
      const row = Math.floor(slot / cols);
      const cx = 36 + col * 282;
      const cy = 34 + row * 276;
      const occupied = notes.some((n) => Math.abs(n.posX - cx) < 165 && Math.abs(n.posY - cy) < 155);
      if (!occupied) {
        const jitterX = ((slot * 13) % 14) - 6;
        const jitterY = ((slot * 19) % 12) - 5;
        return { x: Math.max(24, cx + jitterX), y: Math.max(24, cy + jitterY) };
      }
    }
    const idx = notes.length;
    return { x: 48 + (idx % 4) * 32, y: 48 + (idx % 4) * 32 };
  };

  const slapNewNote = async (opts?: {
    styleKind?: StickyNoteStyle;
    shapeKind?: StickyNoteShape;
    colorKey?: string;
    bgImageUrl?: string;
    pos?: { x: number; y: number };
    title?: string;
    content?: string;
  }) => {
    const pos = computeNextPosition(opts?.pos);
    const rot = [-1, 0, 1, -1, 1, 0][notes.length % 6];
    const styleKind = opts?.styleKind || draftStyle;
    const shapeKind = opts?.shapeKind || draftShape;
    const colorKey = opts?.colorKey || draftColor;
    const bgImageUrl =
      opts?.bgImageUrl !== undefined
        ? opts.bgImageUrl
        : styleKind === 'illustrated'
          ? CURATED_STICKER_BGS[notes.length % CURATED_STICKER_BGS.length].url
          : '';
    try {
      const res = await api.createStickyNote(workspaceId, {
        title: opts?.title ?? '',
        content: opts?.content ?? '',
        styleKind,
        shapeKind,
        colorKey,
        bgImageUrl,
        fontStyle: 'sans',
        posX: Math.round(pos.x),
        posY: Math.round(pos.y),
        width: shapeKind === 'heart' ? 256 : 248,
        height: styleKind === 'polaroid' ? 266 : shapeKind === 'heart' ? 244 : 230,
        rotation: rot,
      });
      setNotes((prev) => [...prev, res.note]);
      markEntering(res.note.id);
      setQuickPickerOpen(false);
    } catch (e) {
      onToast(e instanceof ApiError ? e.message : '粘贴失败', 'error');
    }
  };

  const handleBringToFront = useCallback(
    (note: StickyNoteItem) => {
      setNotes((prev) => {
        const maxZ = prev.reduce((acc, n) => Math.max(acc, n.zIndex), 0);
        if (note.zIndex >= maxZ && prev.length > 0) return prev;
        const nextZ = maxZ + 1;
        void api.patchStickyNote(workspaceId, note.id, { zIndex: nextZ }).catch(() => {});
        return prev.map((n) => (n.id === note.id ? { ...n, zIndex: nextZ } : n));
      });
    },
    [workspaceId],
  );

  const handleUpdateNote = useCallback(
    (id: string, patch: Partial<StickyNoteItem>, persist = false) => {
      setNotes((prev) => prev.map((n) => (n.id === id ? { ...n, ...patch } : n)));
      if (persist) {
        void api.patchStickyNote(workspaceId, id, patch).catch((e) => {
          onToast(e instanceof ApiError ? e.message : '保存贴纸失败', 'error');
        });
      }
    },
    [workspaceId, onToast],
  );

  const handleTearNote = useCallback(
    (note: StickyNoteItem) => {
      if (tearingIds.has(note.id)) return;
      setTearingIds((prev) => new Set(prev).add(note.id));

      const reduced = window.matchMedia?.('(prefers-reduced-motion: reduce)').matches;
      const delayMs = reduced ? 160 : 590;

      // Persist soft-tear immediately; remove from board right as peel-off animation completes
      const apiPromise = api.tearStickyNote(workspaceId, note.id);

      window.setTimeout(() => {
        setTearingIds((prev) => {
          const next = new Set(prev);
          next.delete(note.id);
          return next;
        });
        setNotes((prev) => prev.filter((n) => n.id !== note.id));
        const tornItem = { ...note, tornAtMs: Date.now() };
        setTornNotes((prev) => [tornItem, ...prev.filter((n) => n.id !== note.id)]);
        setLastTorn(tornItem);
        if (undoTimerRef.current) window.clearTimeout(undoTimerRef.current);
        undoTimerRef.current = window.setTimeout(() => setLastTorn(null), 6500);
      }, delayMs);

      apiPromise.catch((e) => {
        onToast(e instanceof ApiError ? e.message : '撕掉贴纸失败', 'error');
        void load();
      });
    },
    [tearingIds, workspaceId, onToast, load],
  );

  const handleRestoreNote = async (note: StickyNoteItem) => {
    try {
      const res = await api.restoreStickyNote(workspaceId, note.id);
      setTornNotes((prev) => prev.filter((n) => n.id !== note.id));
      setNotes((prev) => [...prev.filter((n) => n.id !== res.note.id), res.note]);
      markEntering(res.note.id);
      if (lastTorn?.id === note.id) setLastTorn(null);
      onToast('已将贴纸重新贴回画板', 'success');
    } catch (e) {
      onToast(e instanceof ApiError ? e.message : '贴回失败', 'error');
    }
  };

  const handlePermanentDelete = async (note: StickyNoteItem) => {
    try {
      await api.deleteStickyNotePermanent(workspaceId, note.id);
      setTornNotes((prev) => prev.filter((n) => n.id !== note.id));
      onToast('已彻底清除该贴纸', 'info');
    } catch (e) {
      onToast(e instanceof ApiError ? e.message : '清除失败', 'error');
    }
  };

  const handleTidyGrid = () => {
    const cols = Math.max(2, Math.floor((boardWidth - 48) / 278));
    const updates: { id: string; posX: number; posY: number; rotation: number }[] = [];
    setNotes((prev) =>
      prev.map((n, idx) => {
        const col = idx % cols;
        const row = Math.floor(idx / cols);
        const posX = 32 + col * 276;
        const posY = 30 + row * 268;
        const rotation = idx % 2 === 0 ? -1 : 1;
        updates.push({ id: n.id, posX, posY, rotation });
        return { ...n, posX, posY, rotation };
      }),
    );
    updates.forEach((u) => {
      void api.patchStickyNote(workspaceId, u.id, { posX: u.posX, posY: u.posY, rotation: u.rotation }).catch(() => {});
    });
    onToast('已帮你整齐排好所有贴纸', 'success');
  };

  const handleCanvasDoubleClick = (e: React.MouseEvent<HTMLDivElement>) => {
    if (e.target !== e.currentTarget) return;
    const rect = e.currentTarget.getBoundingClientRect();
    const x = Math.max(16, e.clientX - rect.left - 124);
    const y = Math.max(16, e.clientY - rect.top - 40);
    void slapNewNote({ pos: { x, y } });
  };

  const handleConvert = async (note: StickyNoteItem) => {
    const taskTitle =
      note.title.trim() ||
      note.content
        .split('\n')[0]
        ?.replace(/^[•\-*\d.\s]+/, '')
        .trim()
        .slice(0, 60) ||
      '来自随手贴的待办';
    await onConvertToTask(taskTitle, note.content);
  };

  const canvasMinHeight = Math.max(
    540,
    notes.reduce((acc, n) => Math.max(acc, n.posY + n.height + 90), 540),
  );
  const canvasMinWidth = Math.max(
    820,
    notes.reduce((acc, n) => Math.max(acc, n.posX + n.width + 60), 820),
  );

  return (
    <div className="sn-root" data-testid="sticky-notes-view">
      {/* Top Studio Toolbar */}
      <div className="sn-toolbar">
        <div className="sn-toolbar-left">
          <Button
            variant="primary"
            size="sm"
            data-testid="sticky-add-btn"
            leadingIcon={<Plus size={14} />}
            onClick={() => void slapNewNote()}
          >
            贴一张
          </Button>
          <Button
            variant="secondary"
            size="sm"
            data-testid="sticky-preset-toggle"
            leadingIcon={<Sparkles size={13} />}
            onClick={() => setQuickPickerOpen((v) => !v)}
          >
            选风格与造型
          </Button>
          <Button
            variant="secondary"
            size="sm"
            data-testid="sticky-bg-studio-btn"
            leadingIcon={<Wand2 size={13} />}
            onClick={() => {
              setBgTargetNote(null);
              setBgStudioOpen(true);
            }}
          >
            生成背景图
          </Button>
          <Button
            variant="ghost"
            size="sm"
            data-testid="sticky-tidy-btn"
            leadingIcon={<LayoutGrid size={13} />}
            disabled={notes.length < 2}
            onClick={handleTidyGrid}
          >
            整齐排列
          </Button>
        </div>

        <div className="sn-toolbar-right">
          <Segmented
            size="sm"
            value={surface}
            onValueChange={(v) => changeSurface(v as BoardSurface)}
            options={BOARD_SURFACES.map((b) => ({
              value: b.key,
              label: <span data-testid={`board-surface-${b.key}`}>{b.label}</span>,
            }))}
          />
          <Button
            variant="ghost"
            size="sm"
            data-testid="sticky-trash-btn"
            leadingIcon={<Trash2 size={13} />}
            onClick={() => setTrashOpen(true)}
          >
            已撕便签{tornNotes.length > 0 ? ` (${tornNotes.length})` : ''}
          </Button>
        </div>
      </div>

      {/* Collapsible Quick Style / Shape / Color Tray */}
      {quickPickerOpen && (
        <div
          data-testid="sticky-quick-tray"
          className="flex flex-wrap items-center gap-4 rounded-xl border border-line bg-surface px-4 py-3 shadow-tk-xs"
        >
          <div className="flex items-center gap-1.5">
            <span className="text-[11px] font-semibold text-fg-muted">风格</span>
            <div className="flex flex-wrap gap-1">
              {STICKY_STYLES.map((st) => (
                <button
                  key={st.key}
                  type="button"
                  onClick={() => setDraftStyle(st.key)}
                  className={`sn-mini-chip${draftStyle === st.key ? ' active' : ''}`}
                >
                  {st.label}
                </button>
              ))}
            </div>
          </div>

          <div className="flex items-center gap-1.5">
            <span className="text-[11px] font-semibold text-fg-muted">造型</span>
            <div className="flex flex-wrap gap-1">
              {STICKY_SHAPES.map((sh) => (
                <button
                  key={sh.key}
                  type="button"
                  onClick={() => setDraftShape(sh.key)}
                  className={`sn-mini-chip${draftShape === sh.key ? ' active' : ''}`}
                >
                  {sh.label}
                </button>
              ))}
            </div>
          </div>

          <div className="flex items-center gap-1.5">
            <span className="text-[11px] font-semibold text-fg-muted">色卡</span>
            <div className="sn-swatch-row">
              {STICKY_COLORS.map((c) => (
                <button
                  key={c.key}
                  type="button"
                  title={c.label}
                  className={`sn-swatch${draftColor === c.key ? ' active' : ''}`}
                  style={{ background: c.swatch }}
                  onClick={() => setDraftColor(c.key)}
                />
              ))}
            </div>
          </div>

          <Button
            variant="primary"
            size="sm"
            data-testid="sticky-quick-slap"
            onClick={() => void slapNewNote()}
          >
            啪！贴上墙
          </Button>
        </div>
      )}

      {/* Interactive Freeform Cork/Dot Board */}
      <div
        ref={boardWrapRef}
        className={`sn-board-wrap tk-scrollbar surface-${surface}`}
        data-testid="sticky-board-wrap"
      >
        {loading ? (
          <div className="flex h-full min-h-[420px] items-center justify-center gap-2 text-xs text-fg-muted">
            <Loader2 size={16} className="animate-spin text-brand" />
            正在铺开随手贴画板…
          </div>
        ) : (
          <div
            className="sn-canvas"
            data-testid="sticky-canvas"
            style={{ minHeight: canvasMinHeight, minWidth: canvasMinWidth }}
            onDoubleClick={handleCanvasDoubleClick}
          >
            {notes.map((n) => (
              <StickyCard
                key={n.id}
                note={n}
                isEntering={enteringIds.has(n.id)}
                isTearing={tearingIds.has(n.id)}
                boardWidth={boardWidth}
                onBringToFront={handleBringToFront}
                onUpdate={handleUpdateNote}
                onTear={handleTearNote}
                onOpenBgStudio={(target) => {
                  setBgTargetNote(target);
                  setBgStudioOpen(true);
                }}
                onConvertToTask={(target) => void handleConvert(target)}
              />
            ))}

            {notes.length === 0 && (
              <div className="flex min-h-[380px] flex-col items-center justify-center gap-3 text-center">
                <div className="text-sm font-semibold text-fg">画板空空如也，贴上你的第一张随手贴吧</div>
                <div className="text-xs text-fg-muted">
                  双击画板空白处，或点击上方「贴一张 / 生成背景图」即可随手记录
                </div>
                <div className="flex items-center gap-2">
                  <Button variant="primary" size="sm" leadingIcon={<Plus size={14} />} onClick={() => void slapNewNote()}>
                    贴一张便利贴
                  </Button>
                  <Button
                    variant="secondary"
                    size="sm"
                    leadingIcon={<Wand2 size={14} />}
                    onClick={() => {
                      setBgTargetNote(null);
                      setBgStudioOpen(true);
                    }}
                  >
                    打开背景工坊
                  </Button>
                </div>
              </div>
            )}
          </div>
        )}

        <div className="sn-board-hint">
          <span>{isTeamSpace ? '团队共享贴纸墙' : '个人私密贴纸墙'}</span>
          <span>·</span>
          <span>双击空白处贴一张 · 拖动顶部自由排布 · 拖住右下折角撕掉</span>
        </div>
      </div>

      {/* Floating Undo Tear Bar */}
      {lastTorn && (
        <div className="sn-undo-bar" data-testid="sticky-undo-tear">
          <span>已撕掉「{lastTorn.title || '随手贴'}」</span>
          <Button
            variant="primary"
            size="sm"
            data-testid="sticky-undo-restore-btn"
            leadingIcon={<RotateCcw size={12} />}
            onClick={() => void handleRestoreNote(lastTorn)}
          >
            撤销贴回
          </Button>
        </div>
      )}

      {/* Background Studio Modal (Curated Nano Banana Art + Live Generator + Upload) */}
      <BgStudioModal
        open={bgStudioOpen}
        targetNoteTitle={bgTargetNote ? bgTargetNote.title || '随手贴' : undefined}
        initialShape={bgTargetNote?.shapeKind || draftShape}
        initialStyle={bgTargetNote?.styleKind || 'illustrated'}
        onClose={() => setBgStudioOpen(false)}
        onToast={onToast}
        onApply={({ bgImageUrl, styleKind, shapeKind, colorKey }) => {
          if (bgTargetNote) {
            handleUpdateNote(
              bgTargetNote.id,
              {
                bgImageUrl,
                styleKind,
                shapeKind,
                ...(colorKey ? { colorKey } : {}),
              },
              true,
            );
            onToast('已更换贴纸背景', 'success');
          } else {
            void slapNewNote({
              bgImageUrl,
              styleKind,
              shapeKind,
              colorKey: colorKey || draftColor,
              title: '灵感便签 ✨',
            });
          }
        }}
      />

      {/* Torn Notes Recycle Bin Dialog */}
      <Dialog
        open={trashOpen}
        onOpenChange={setTrashOpen}
        title="已撕掉的随手贴"
        description="最近撕掉的便签会暂存在这里，你可以随时把它们重新贴回画板。"
        size="md"
        testId="sticky-trash-dialog"
      >
        {tornNotes.length === 0 ? (
          <div className="py-10 text-center text-xs text-fg-muted">暂无已撕掉的贴纸</div>
        ) : (
          <div className="tk-scrollbar flex max-h-[360px] flex-col gap-2 overflow-y-auto">
            {tornNotes.map((n) => (
              <div
                key={n.id}
                className="flex items-center justify-between gap-3 rounded-xl border border-line bg-subtle/60 px-3.5 py-2.5"
              >
                <div className="min-w-0 flex-1">
                  <div className="flex items-center gap-2">
                    <span className="truncate text-xs font-semibold text-fg">{n.title || '无标题便签'}</span>
                    <Badge size="sm" tone="neutral">
                      {STICKY_STYLES.find((s) => s.key === n.styleKind)?.label || '经典'}
                    </Badge>
                  </div>
                  <div className="mt-0.5 truncate text-[11.5px] text-fg-muted">
                    {n.content || '（无正文）'}
                  </div>
                </div>
                <div className="flex shrink-0 items-center gap-1.5">
                  <Button
                    variant="secondary"
                    size="sm"
                    leadingIcon={<ArchiveRestore size={12} />}
                    onClick={() => void handleRestoreNote(n)}
                  >
                    贴回
                  </Button>
                  <Button
                    variant="ghost"
                    size="sm"
                    onClick={() => void handlePermanentDelete(n)}
                  >
                    清除
                  </Button>
                </div>
              </div>
            ))}
          </div>
        )}
      </Dialog>
    </div>
  );
};
