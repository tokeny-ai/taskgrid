import React, { useEffect, useRef, useState } from 'react';
import {
  CheckSquare,
  GripHorizontal,
  ImagePlus,
  Palette,
  RotateCcw,
  Scissors,
  X,
} from 'lucide-react';
import type {
  StickyNoteFont,
  StickyNoteItem,
  StickyNoteShape,
  StickyNoteStyle,
} from '../../types';
import {
  CURATED_STICKER_BGS,
  STICKY_COLORS,
  STICKY_FONTS,
  STICKY_SHAPES,
  STICKY_STYLES,
  getStickyColor,
} from './stickerPresets';

interface Props {
  note: StickyNoteItem;
  isEntering: boolean;
  isTearing: boolean;
  boardWidth: number;
  onBringToFront: (note: StickyNoteItem) => void;
  onUpdate: (id: string, patch: Partial<StickyNoteItem>, persist?: boolean) => void;
  onTear: (note: StickyNoteItem) => void;
  onOpenBgStudio: (note: StickyNoteItem) => void;
  onConvertToTask: (note: StickyNoteItem) => void;
}

export const StickyCard: React.FC<Props> = ({
  note,
  isEntering,
  isTearing,
  boardWidth,
  onBringToFront,
  onUpdate,
  onTear,
  onOpenBgStudio,
  onConvertToTask,
}) => {
  const color = getStickyColor(note.colorKey);
  const [dragging, setDragging] = useState(false);
  const [peelProgress, setPeelProgress] = useState(0);
  const [peelTipVisible, setPeelTipVisible] = useState(false);
  const [styleOpen, setStyleOpen] = useState(false);

  const [title, setTitle] = useState(note.title);
  const [content, setContent] = useState(note.content);
  const saveTimerRef = useRef<number | null>(null);
  const tipTimerRef = useRef<number | null>(null);
  const dragOriginRef = useRef<{
    pointerId: number;
    startX: number;
    startY: number;
    origX: number;
    origY: number;
    curX: number;
    curY: number;
  } | null>(null);
  const peelOriginRef = useRef<{
    pointerId: number;
    startX: number;
    startY: number;
    dragged: boolean;
    maxProg: number;
  } | null>(null);

  useEffect(() => {
    setTitle(note.title);
    setContent(note.content);
  }, [note.id, note.title, note.content]);

  useEffect(
    () => () => {
      if (saveTimerRef.current) window.clearTimeout(saveTimerRef.current);
      if (tipTimerRef.current) window.clearTimeout(tipTimerRef.current);
    },
    [],
  );

  const scheduleTextSave = (nextTitle: string, nextContent: string) => {
    if (saveTimerRef.current) window.clearTimeout(saveTimerRef.current);
    saveTimerRef.current = window.setTimeout(() => {
      onUpdate(note.id, { title: nextTitle, content: nextContent }, true);
    }, 450);
  };

  /* ---------- Smooth 60fps Pointer Dragging ---------- */
  const onHeadPointerDown = (e: React.PointerEvent<HTMLDivElement>) => {
    const tag = (e.target as HTMLElement).tagName;
    if (tag === 'INPUT' || tag === 'TEXTAREA' || tag === 'BUTTON') return;
    if (e.button !== 0 || isTearing) return;
    e.stopPropagation();
    onBringToFront(note);
    (e.currentTarget as HTMLElement).setPointerCapture(e.pointerId);
    dragOriginRef.current = {
      pointerId: e.pointerId,
      startX: e.clientX,
      startY: e.clientY,
      origX: note.posX,
      origY: note.posY,
      curX: note.posX,
      curY: note.posY,
    };
    setDragging(true);
  };

  const onHeadPointerMove = (e: React.PointerEvent<HTMLDivElement>) => {
    const d = dragOriginRef.current;
    if (!d || d.pointerId !== e.pointerId) return;
    const nextX = Math.max(8, Math.round(d.origX + (e.clientX - d.startX)));
    const nextY = Math.max(8, Math.round(d.origY + (e.clientY - d.startY)));
    d.curX = nextX;
    d.curY = nextY;
    onUpdate(note.id, { posX: nextX, posY: nextY }, false);
  };

  const onHeadPointerUp = (e: React.PointerEvent<HTMLDivElement>) => {
    const d = dragOriginRef.current;
    if (!d || d.pointerId !== e.pointerId) return;
    dragOriginRef.current = null;
    setDragging(false);
    if (d.curX !== d.origX || d.curY !== d.origY) {
      onUpdate(note.id, { posX: d.curX, posY: d.curY }, true);
    }
  };

  /* ---------- Tactile Corner-Curl Peel Gesture (MUST genuinely drag toward top-left to tear!) ---------- */
  const onPeelPointerDown = (e: React.PointerEvent<HTMLButtonElement>) => {
    if (e.button !== 0 || isTearing) return;
    e.stopPropagation();
    onBringToFront(note);
    e.currentTarget.setPointerCapture(e.pointerId);
    setPeelTipVisible(false);
    peelOriginRef.current = {
      pointerId: e.pointerId,
      startX: e.clientX,
      startY: e.clientY,
      dragged: false,
      maxProg: 0,
    };
  };

  const onPeelPointerMove = (e: React.PointerEvent<HTMLButtonElement>) => {
    const p = peelOriginRef.current;
    if (!p || p.pointerId !== e.pointerId) return;
    const dx = Math.max(0, p.startX - e.clientX);
    const dy = Math.max(0, p.startY - e.clientY);
    // Diagonal pull toward upper-left feels like peeling real adhesive paper off a board
    const pullDist = Math.hypot(dx, dy);
    if (pullDist > 12) {
      p.dragged = true;
    }
    const prog = pullDist <= 12 ? 0 : Math.min(1, (pullDist - 12) / 155);
    p.maxProg = Math.max(p.maxProg, prog);
    setPeelProgress(prog);
  };

  const onPeelPointerUp = (e: React.PointerEvent<HTMLButtonElement>) => {
    const p = peelOriginRef.current;
    if (!p || p.pointerId !== e.pointerId) return;
    peelOriginRef.current = null;

    if (p.dragged && peelProgress >= 0.46) {
      // Trigger dramatic big-angle peel-away animation right from the lifted state!
      setPeelProgress(0);
      onTear(note);
    } else {
      // Click without drag or released too early -> snap corner back flat & hint user to drag!
      setPeelProgress(0);
      if (!p.dragged) {
        setPeelTipVisible(true);
        if (tipTimerRef.current) window.clearTimeout(tipTimerRef.current);
        tipTimerRef.current = window.setTimeout(() => setPeelTipVisible(false), 1800);
      }
    }
  };

  const hasBg = Boolean(note.bgImageUrl);
  const isPolaroid = note.styleKind === 'polaroid';
  const isGlass = note.styleKind === 'glass';
  const isClippedShape =
    note.shapeKind === 'torn' ||
    note.shapeKind === 'ticket' ||
    note.shapeKind === 'speech' ||
    note.shapeKind === 'heart';
  const flipPopoverLeft = note.posX + note.width + 265 > Math.max(boardWidth, 860);

  const paperBg = hasBg
    ? `url("${note.bgImageUrl}")`
    : isGlass
      ? undefined
      : color.bgGradient;

  const peelCutPx = Math.round(24 + peelProgress * 152);

  const noteStyleVars = {
    left: `${Math.round(note.posX)}px`,
    top: `${Math.round(note.posY)}px`,
    width: `${note.width}px`,
    height: `${note.height}px`,
    zIndex: dragging || styleOpen || peelProgress > 0 ? 999 : note.zIndex,
    '--sn-rot': `${note.rotation}deg`,
    '--sn-bg': paperBg || color.bgGradient,
    '--sn-border': color.border,
    '--sn-ink': hasBg ? '#181411' : color.ink,
    '--sn-muted': hasBg ? '#574c43' : color.muted,
    '--sn-curl': color.curlBack,
    '--sn-accent': color.accent,
    '--peel': peelProgress,
    '--peel-cut': `${peelCutPx}px`,
  } as React.CSSProperties;

  const fontClass = `sn-font-${note.fontStyle || 'sans'}`;
  const paperClass = [
    'sn-paper',
    `style-${note.styleKind}`,
    `shape-${note.shapeKind}`,
    fontClass,
    hasBg && !isPolaroid ? 'has-bg' : '',
    peelProgress > 0 && !isClippedShape && note.shapeKind !== 'cloud' ? 'peeling-cut' : '',
  ]
    .filter(Boolean)
    .join(' ');

  const outerClass = [
    'sn-note-outer',
    isClippedShape ? 'use-drop-shadow' : 'use-box-shadow',
    dragging ? 'dragging' : '',
    peelProgress > 0 ? 'peeling-drag' : '',
    isEntering ? 'entering' : '',
    isTearing ? 'tearing' : '',
    styleOpen ? 'menu-open' : '',
  ]
    .filter(Boolean)
    .join(' ');

  const dateLabel = new Date(note.createdAtMs).toLocaleDateString('zh-CN', {
    month: 'numeric',
    day: 'numeric',
  });

  const editableFields = (
    <>
      <div
        className="sn-head"
        onPointerDown={onHeadPointerDown}
        onPointerMove={onHeadPointerMove}
        onPointerUp={onHeadPointerUp}
        onPointerCancel={onHeadPointerUp}
      >
        <input
          className="sn-title-input"
          value={title}
          placeholder="写个小标题…"
          maxLength={60}
          onFocus={() => onBringToFront(note)}
          onChange={(e) => {
            setTitle(e.target.value);
            scheduleTextSave(e.target.value, content);
          }}
        />
        <GripHorizontal size={13} className="shrink-0 opacity-35" aria-hidden="true" />
      </div>

      {note.shapeKind === 'ticket' && <div className="sn-ticket-perf" />}

      <textarea
        className="sn-body-input tk-scrollbar"
        value={content}
        placeholder="随手记点灵感、备忘或待办…"
        onFocus={() => onBringToFront(note)}
        onChange={(e) => {
          setContent(e.target.value);
          scheduleTextSave(title, e.target.value);
        }}
      />
    </>
  );

  return (
    <article
      data-testid={`sticky-note-${note.id}`}
      data-style={note.styleKind}
      data-shape={note.shapeKind}
      className={outerClass}
      style={noteStyleVars}
      onMouseDown={() => onBringToFront(note)}
      onDoubleClick={(e) => e.stopPropagation()}
    >
      {/* Subtle stick-on landing shockwave ripple */}
      <div className="sn-stick-ripple" aria-hidden="true" />

      {/* Top hardware decor */}
      {note.styleKind === 'washi' && <div className="sn-washi-tape" aria-hidden="true" />}
      {note.styleKind === 'pushpin' && <div className="sn-pushpin" aria-hidden="true" />}

      {/* Floating hover action strip */}
      <div className="sn-actions" onMouseDown={(e) => e.stopPropagation()}>
        <button
          type="button"
          className="sn-act-btn"
          title="切换风格、造型与颜色"
          aria-label="切换风格与造型"
          data-testid={`sticky-style-btn-${note.id}`}
          onClick={() => setStyleOpen((v) => !v)}
        >
          <Palette size={13} />
        </button>
        <button
          type="button"
          className="sn-act-btn"
          title="生成或更换贴纸背景图"
          aria-label="更换背景图"
          data-testid={`sticky-bg-btn-${note.id}`}
          onClick={() => {
            setStyleOpen(false);
            onOpenBgStudio(note);
          }}
        >
          <ImagePlus size={13} />
        </button>
        <button
          type="button"
          className="sn-act-btn"
          title="一键转为正式任务"
          aria-label="转为任务"
          data-testid={`sticky-convert-btn-${note.id}`}
          onClick={() => onConvertToTask(note)}
        >
          <CheckSquare size={13} />
        </button>
        <button
          type="button"
          className="sn-act-btn danger"
          title="撕掉这张贴纸"
          aria-label="撕掉贴纸"
          data-testid={`sticky-tear-btn-${note.id}`}
          onClick={() => {
            setStyleOpen(false);
            onTear(note);
          }}
        >
          <Scissors size={13} />
        </button>
      </div>

      {/* Main Paper Body */}
      <div className={paperClass}>
        {isPolaroid ? (
          <>
            <div className={`sn-polaroid-inner${hasBg ? ' has-bg' : ''}`}>{editableFields}</div>
            <div className="sn-polaroid-caption">
              {dateLabel} · {title || '随手记'}
            </div>
          </>
        ) : (
          editableFields
        )}
      </div>

      {/* Interactive peelable paper corner (drag toward top-left to genuinely peel & tear!) */}
      <button
        type="button"
        className={`sn-peel-handle peel-shape-${note.shapeKind}${peelTipVisible ? ' nudged' : ''}`}
        title="按住向左上拖动，撕掉这张贴纸"
        aria-label="按住向左上拖动撕掉贴纸"
        data-testid={`sticky-peel-corner-${note.id}`}
        onPointerDown={onPeelPointerDown}
        onPointerMove={onPeelPointerMove}
        onPointerUp={onPeelPointerUp}
        onPointerCancel={() => {
          peelOriginRef.current = null;
          setPeelProgress(0);
        }}
      />

      {peelProgress >= 0.46 && (
        <div className="sn-peel-hint" data-testid="sticky-peel-ready-hint">
          松手撕掉 ✨
        </div>
      )}
      {peelTipVisible && peelProgress === 0 && (
        <div className="sn-peel-guide" data-testid="sticky-peel-drag-guide">
          按住向左上拖动撕掉 ↖
        </div>
      )}

      {/* Inline Style / Shape / Color / Font Customizer Popover */}
      {styleOpen && (
        <div
          className={`sn-style-pop${flipPopoverLeft ? ' flip-left' : ''}`}
          data-testid="sticky-style-popover"
          onMouseDown={(e) => e.stopPropagation()}
        >
          <div className="flex items-center justify-between">
            <span className="text-xs font-bold text-fg">贴纸外观</span>
            <button
              type="button"
              className="sn-act-btn"
              aria-label="关闭外观面板"
              onClick={() => setStyleOpen(false)}
            >
              <X size={13} />
            </button>
          </div>

          <div>
            <div className="sn-pop-lbl">纸品风格</div>
            <div className="sn-chip-grid">
              {STICKY_STYLES.map((st) => (
                <button
                  key={st.key}
                  type="button"
                  className={`sn-mini-chip${note.styleKind === st.key ? ' active' : ''}`}
                  onClick={() => {
                    const patch: Partial<StickyNoteItem> = { styleKind: st.key as StickyNoteStyle };
                    if (st.key === 'illustrated' && !note.bgImageUrl) {
                      patch.bgImageUrl = CURATED_STICKER_BGS[0].url;
                    }
                    onUpdate(note.id, patch, true);
                  }}
                >
                  {st.label}
                </button>
              ))}
            </div>
          </div>

          <div>
            <div className="sn-pop-lbl">贴纸造型</div>
            <div className="sn-chip-grid">
              {STICKY_SHAPES.map((sh) => (
                <button
                  key={sh.key}
                  type="button"
                  className={`sn-mini-chip${note.shapeKind === sh.key ? ' active' : ''}`}
                  onClick={() => onUpdate(note.id, { shapeKind: sh.key as StickyNoteShape }, true)}
                >
                  {sh.label}
                </button>
              ))}
            </div>
          </div>

          <div>
            <div className="sn-pop-lbl">色卡与背景</div>
            <div className="sn-swatch-row">
              {STICKY_COLORS.map((c) => (
                <button
                  key={c.key}
                  type="button"
                  title={c.label}
                  aria-label={c.label}
                  className={`sn-swatch${note.colorKey === c.key && !note.bgImageUrl ? ' active' : ''}`}
                  style={{ background: c.swatch }}
                  onClick={() =>
                    onUpdate(
                      note.id,
                      {
                        colorKey: c.key,
                        bgImageUrl: '',
                        ...(note.styleKind === 'illustrated' ? { styleKind: 'classic' } : {}),
                      },
                      true,
                    )
                  }
                />
              ))}
              {note.bgImageUrl && (
                <button
                  type="button"
                  className="sn-mini-chip"
                  title="清除背景图片"
                  onClick={() => onUpdate(note.id, { bgImageUrl: '' }, true)}
                >
                  <RotateCcw size={10} className="inline mr-0.5" />
                  纯色
                </button>
              )}
            </div>
          </div>

          <div className="flex items-center justify-between gap-2">
            <div>
              <div className="sn-pop-lbl">字体</div>
              <div className="sn-chip-grid">
                {STICKY_FONTS.map((f) => (
                  <button
                    key={f.key}
                    type="button"
                    className={`sn-mini-chip${note.fontStyle === f.key ? ' active' : ''}`}
                    onClick={() => onUpdate(note.id, { fontStyle: f.key as StickyNoteFont }, true)}
                  >
                    {f.label}
                  </button>
                ))}
              </div>
            </div>
          </div>

          <div className="flex items-center justify-between border-t border-line pt-2">
            <span className="text-[11px] text-fg-muted">倾角 ({note.rotation}°)</span>
            <input
              type="range"
              min={-10}
              max={10}
              value={note.rotation}
              onChange={(e) => onUpdate(note.id, { rotation: Number(e.target.value) }, true)}
              className="w-28 accent-[rgb(var(--tkui-brand))]"
            />
          </div>
        </div>
      )}
    </article>
  );
};
