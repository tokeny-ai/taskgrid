import React, { useEffect, useRef, useState } from 'react';
import { AdaptiveSheet, Badge, Button, Input, Segmented } from '@tokeny/ui';
import { Check, Dices, Image as ImageIcon, Sparkles, Upload, Wand2 } from 'lucide-react';
import type { StickyNoteShape, StickyNoteStyle } from '../../types';
import {
  BG_ART_STYLES,
  compressUploadedStickerImage,
  generateStickerBackgroundDataUrl,
  type BgArtStyle,
} from './bgGenerator';
import { CURATED_STICKER_BGS, STICKY_SHAPES, STICKY_STYLES } from './stickerPresets';

type StudioTab = 'curated' | 'generate' | 'upload';

interface Props {
  open: boolean;
  targetNoteTitle?: string;
  initialShape?: StickyNoteShape;
  initialStyle?: StickyNoteStyle;
  onClose: () => void;
  onApply: (opts: {
    bgImageUrl: string;
    styleKind: StickyNoteStyle;
    shapeKind: StickyNoteShape;
    colorKey?: string;
  }) => void;
  onToast?: (msg: string, tone?: 'info' | 'success' | 'error') => void;
}

export const BgStudioModal: React.FC<Props> = ({
  open,
  targetNoteTitle,
  initialShape = 'square',
  initialStyle = 'illustrated',
  onClose,
  onApply,
  onToast,
}) => {
  const [tab, setTab] = useState<StudioTab>('curated');
  const [selectedUrl, setSelectedUrl] = useState(CURATED_STICKER_BGS[0].url);
  const [suggestedColor, setSuggestedColor] = useState(CURATED_STICKER_BGS[0].suggestedColor);
  const [shape, setShape] = useState<StickyNoteShape>(initialShape);
  const [style, setStyle] = useState<StickyNoteStyle>(initialStyle);

  // Live generator state
  const [prompt, setPrompt] = useState(BG_ART_STYLES[0].samplePrompt);
  const [artStyle, setArtStyle] = useState<BgArtStyle>('watercolor');
  const [seed, setSeed] = useState(1);
  const [generatedUrl, setGeneratedUrl] = useState('');

  // Upload state
  const fileRef = useRef<HTMLInputElement>(null);
  const [uploadedUrl, setUploadedUrl] = useState('');
  const [uploading, setUploading] = useState(false);

  useEffect(() => {
    if (open) {
      setShape(initialShape);
      setStyle(initialStyle === 'glass' ? 'illustrated' : initialStyle);
      if (!generatedUrl) {
        const url = generateStickerBackgroundDataUrl(prompt, artStyle, seed);
        setGeneratedUrl(url);
      }
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open]);

  const handleGenerate = (nextPrompt = prompt, nextStyle = artStyle, nextSeed = seed + 1) => {
    setSeed(nextSeed);
    const url = generateStickerBackgroundDataUrl(nextPrompt || '温柔手账水彩纸', nextStyle, nextSeed);
    setGeneratedUrl(url);
    setSelectedUrl(url);
  };

  const handleUploadFile = async (e: React.ChangeEvent<HTMLInputElement>) => {
    const file = e.target.files?.[0];
    if (!file) return;
    setUploading(true);
    try {
      const dataUrl = await compressUploadedStickerImage(file);
      setUploadedUrl(dataUrl);
      setSelectedUrl(dataUrl);
      onToast?.('图片已自动裁切优化为贴纸背景', 'success');
    } catch (err) {
      onToast?.(err instanceof Error ? err.message : '图片读取失败', 'error');
    } finally {
      setUploading(false);
      e.target.value = '';
    }
  };

  const activePreviewUrl =
    tab === 'curated' ? selectedUrl : tab === 'generate' ? generatedUrl : uploadedUrl;

  const isEditingExisting = targetNoteTitle !== undefined;

  return (
    <AdaptiveSheet
      open={open}
      onOpenChange={(v) => !v && onClose()}
      title={isEditingExisting ? `更换贴纸背景 · ${targetNoteTitle || '随手贴'}` : '贴纸背景工坊'}
      description="挑选精选 AI 手绘插画，或输入灵感词实时生成专属贴纸背景图，也支持上传本地图片。"
      size="lg"
      height="full"
      testId="bg-studio-modal"
      footer={
        <>
          <Button variant="secondary" size="sm" onClick={onClose}>
            取消
          </Button>
          <Button
            variant="primary"
            size="sm"
            data-testid="bg-studio-apply"
            disabled={!activePreviewUrl}
            leadingIcon={<Sparkles size={14} />}
            onClick={() => {
              if (!activePreviewUrl) return;
              onApply({
                bgImageUrl: activePreviewUrl,
                styleKind: style,
                shapeKind: shape,
                colorKey: suggestedColor,
              });
              onClose();
            }}
          >
            {isEditingExisting ? '应用到当前贴纸' : '用此背景贴一张'}
          </Button>
        </>
      }
    >
      <div className="flex flex-col gap-4">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <Segmented
            size="sm"
            value={tab}
            onValueChange={(v) => {
              const next = v as StudioTab;
              setTab(next);
              if (next === 'generate' && !generatedUrl) {
                handleGenerate(prompt, artStyle, seed + 1);
              }
            }}
            options={[
              {
                value: 'curated',
                label: (
                  <span data-testid="bg-tab-curated" className="inline-flex items-center gap-1.5">
                    <ImageIcon size={13} /> 精选插画库
                  </span>
                ),
              },
              {
                value: 'generate',
                label: (
                  <span data-testid="bg-tab-generate" className="inline-flex items-center gap-1.5">
                    <Wand2 size={13} /> 灵感实时生成
                  </span>
                ),
              },
              {
                value: 'upload',
                label: (
                  <span data-testid="bg-tab-upload" className="inline-flex items-center gap-1.5">
                    <Upload size={13} /> 上传本地图片
                  </span>
                ),
              },
            ]}
          />
        </div>

        <div className="grid grid-cols-1 gap-4 md:grid-cols-[minmax(0,1fr)_220px]">
          {/* Left picker / generator controls */}
          <div className="min-w-0">
            {tab === 'curated' && (
              <div className="grid grid-cols-3 gap-2.5">
                {CURATED_STICKER_BGS.map((bg) => {
                  const active = selectedUrl === bg.url;
                  return (
                    <button
                      key={bg.id}
                      type="button"
                      data-testid={`curated-bg-${bg.id}`}
                      onClick={() => {
                        setSelectedUrl(bg.url);
                        setSuggestedColor(bg.suggestedColor);
                      }}
                      className={`group relative cursor-pointer overflow-hidden rounded-xl border text-left transition-all ${
                        active
                          ? 'border-brand ring-2 ring-brand/25'
                          : 'border-line hover:border-line-strong'
                      }`}
                    >
                      <div className="aspect-square w-full overflow-hidden bg-subtle">
                        <img
                          src={bg.url}
                          alt={bg.label}
                          className="h-full w-full object-cover transition-transform duration-200 group-hover:scale-105"
                        />
                      </div>
                      <div className="flex items-center justify-between gap-1 bg-surface px-2.5 py-1.5">
                        <span className="truncate text-xs font-semibold text-fg">{bg.label}</span>
                        <span className="text-[10px] text-fg-muted">{bg.tag}</span>
                      </div>
                      {active && (
                        <span className="absolute top-2 right-2 inline-flex h-5 w-5 items-center justify-center rounded-full bg-brand text-white shadow-sm">
                          <Check size={12} />
                        </span>
                      )}
                    </button>
                  );
                })}
              </div>
            )}

            {tab === 'generate' && (
              <div className="flex flex-col gap-3 rounded-xl border border-line bg-subtle/60 p-3.5">
                <Input
                  size="sm"
                  label="画面灵感描述（支持中英文意象词）"
                  data-testid="bg-gen-prompt"
                  value={prompt}
                  onChange={(e) => setPrompt(e.target.value)}
                  placeholder="例如：海边日落晚霞云朵、初春樱花水彩、抹茶森林绿叶、紫色星空弯月…"
                />

                <div>
                  <div className="mb-1.5 text-xs font-medium text-fg-secondary">画面风格</div>
                  <div className="flex flex-wrap gap-1.5">
                    {BG_ART_STYLES.map((st) => (
                      <button
                        key={st.key}
                        type="button"
                        data-testid={`bg-art-style-${st.key}`}
                        onClick={() => {
                          setArtStyle(st.key);
                          handleGenerate(prompt, st.key, seed + 1);
                        }}
                        className={`cursor-pointer rounded-lg border px-2.5 py-1 text-xs transition-all ${
                          artStyle === st.key
                            ? 'border-brand bg-brand-soft font-semibold text-brand'
                            : 'border-line bg-surface text-fg-secondary hover:border-line-strong'
                        }`}
                      >
                        {st.label}
                      </button>
                    ))}
                  </div>
                </div>

                <div className="flex flex-wrap items-center gap-2 pt-1">
                  <Button
                    variant="primary"
                    size="sm"
                    data-testid="bg-gen-submit"
                    leadingIcon={<Wand2 size={13} />}
                    onClick={() => handleGenerate(prompt, artStyle, seed + 1)}
                  >
                    生成背景图
                  </Button>
                  <Button
                    variant="secondary"
                    size="sm"
                    data-testid="bg-gen-reroll"
                    leadingIcon={<Dices size={13} />}
                    onClick={() => handleGenerate(prompt, artStyle, seed + 7)}
                  >
                    换一张变体
                  </Button>
                  <span className="text-[11px] text-fg-muted">
                    自动保留中央柔光书写区，写字清晰不遮挡
                  </span>
                </div>
              </div>
            )}

            {tab === 'upload' && (
              <div className="flex flex-col items-center justify-center gap-3 rounded-xl border border-dashed border-line-strong bg-subtle/60 px-6 py-10 text-center">
                <input
                  ref={fileRef}
                  type="file"
                  accept="image/png,image/jpeg,image/webp"
                  className="hidden"
                  onChange={(e) => void handleUploadFile(e)}
                />
                <div className="inline-flex h-11 w-11 items-center justify-center rounded-2xl bg-brand-soft text-brand">
                  <Upload size={20} />
                </div>
                <div>
                  <div className="text-sm font-semibold text-fg">上传自己喜欢的图片做贴纸背景</div>
                  <div className="mt-1 text-xs text-fg-muted">
                    支持 PNG / JPG / WebP，自动居中裁切为高清方图并添加柔光可写蒙层
                  </div>
                </div>
                <Button
                  variant="primary"
                  size="sm"
                  loading={uploading}
                  onClick={() => fileRef.current?.click()}
                >
                  选择本地图片
                </Button>
              </div>
            )}

            {/* Shape & Style chooser */}
            <div className="mt-3.5 grid grid-cols-1 gap-3 rounded-xl border border-line bg-surface p-3 sm:grid-cols-2">
              <div>
                <div className="mb-1.5 text-[11px] font-semibold text-fg-muted">搭配贴纸造型</div>
                <div className="flex flex-wrap gap-1">
                  {STICKY_SHAPES.map((sh) => (
                    <button
                      key={sh.key}
                      type="button"
                      onClick={() => setShape(sh.key)}
                      className={`sn-mini-chip${shape === sh.key ? ' active' : ''}`}
                    >
                      {sh.label}
                    </button>
                  ))}
                </div>
              </div>
              <div>
                <div className="mb-1.5 text-[11px] font-semibold text-fg-muted">搭配装订方式</div>
                <div className="flex flex-wrap gap-1">
                  {STICKY_STYLES.filter((s) => s.key !== 'glass').map((st) => (
                    <button
                      key={st.key}
                      type="button"
                      onClick={() => setStyle(st.key)}
                      className={`sn-mini-chip${style === st.key ? ' active' : ''}`}
                    >
                      {st.label}
                    </button>
                  ))}
                </div>
              </div>
            </div>
          </div>

          {/* Right Live Sticker Preview */}
          <div className="flex flex-col items-center justify-center rounded-xl border border-line bg-subtle/50 p-4">
            <div className="mb-2.5 flex items-center gap-1.5">
              <Badge size="sm" tone="brand">
                实时贴纸效果预览
              </Badge>
            </div>
            <div
              className="relative"
              style={{
                width: 184,
                height: 192,
                filter: 'drop-shadow(0 10px 18px rgba(15,23,42,0.16))',
                transform: 'rotate(-1.5deg)',
              }}
            >
              {style === 'washi' && <div className="sn-washi-tape" />}
              {style === 'pushpin' && <div className="sn-pushpin" />}
              <div
                className={`sn-paper style-${style} shape-${shape} sn-font-hand${activePreviewUrl && style !== 'polaroid' ? ' has-bg' : ''}`}
                style={
                  {
                    '--sn-bg': activePreviewUrl ? `url("${activePreviewUrl}")` : '#fff9d6',
                    '--sn-border': 'rgba(148,163,184,0.35)',
                    '--sn-ink': '#2a221d',
                    '--sn-muted': '#6b5e54',
                    '--sn-curl': '#f1e6d2',
                    '--sn-accent': '#ec4899',
                  } as React.CSSProperties
                }
              >
                {style === 'polaroid' ? (
                  <>
                    <div
                      className="sn-polaroid-inner has-bg"
                      style={{
                        backgroundImage: activePreviewUrl ? `url("${activePreviewUrl}")` : undefined,
                      }}
                    >
                      <div className="relative z-10 p-3 text-xs font-bold">随手记下小灵感</div>
                      <div className="relative z-10 px-3 text-[11px] leading-relaxed opacity-85">
                        今天也要把喜欢的事情安顿好 ✨
                      </div>
                    </div>
                    <div className="sn-polaroid-caption">今天 · 随手贴</div>
                  </>
                ) : (
                  <div className="relative z-10 flex flex-col gap-1 p-3.5">
                    <div className="text-xs font-bold">随手记下小灵感</div>
                    <div className="text-[11px] leading-relaxed opacity-85">
                      背景自动留白，文字清晰可读 ✨
                    </div>
                  </div>
                )}
              </div>
            </div>
          </div>
        </div>
      </div>
    </AdaptiveSheet>
  );
};
