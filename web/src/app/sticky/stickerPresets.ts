import type { StickyNoteFont, StickyNoteShape, StickyNoteStyle } from '../../types';

export interface StickyColorTheme {
  key: string;
  label: string;
  bg: string;
  bgGradient: string;
  border: string;
  ink: string;
  muted: string;
  curlBack: string;
  accent: string;
  swatch: string;
}

export const STICKY_COLORS: StickyColorTheme[] = [
  {
    key: 'butter',
    label: '奶油黄',
    bg: '#fff9d6',
    bgGradient: 'linear-gradient(155deg, #fffce6 0%, #fff4b8 100%)',
    border: '#f3df8a',
    ink: '#42350e',
    muted: '#877232',
    curlBack: '#f0dc82',
    accent: '#eab308',
    swatch: '#fde68a',
  },
  {
    key: 'sakura',
    label: '樱花粉',
    bg: '#ffe9f0',
    bgGradient: 'linear-gradient(155deg, #fff5f8 0%, #ffdde8 100%)',
    border: '#f7bdd0',
    ink: '#4e1d30',
    muted: '#9b526d',
    curlBack: '#f5bfd1',
    accent: '#ec4899',
    swatch: '#fbcfe8',
  },
  {
    key: 'mint',
    label: '薄荷青',
    bg: '#e3f9f0',
    bgGradient: 'linear-gradient(155deg, #f2fdf8 0%, #d1f4e5 100%)',
    border: '#a5e4cb',
    ink: '#134232',
    muted: '#3e7a65',
    curlBack: '#a9e3cb',
    accent: '#10b981',
    swatch: '#a7f3d0',
  },
  {
    key: 'lavender',
    label: '薰衣草',
    bg: '#efeaff',
    bgGradient: 'linear-gradient(155deg, #f7f4ff 0%, #e4dcff 100%)',
    border: '#cbbdfc',
    ink: '#2d1e5c',
    muted: '#69569e',
    curlBack: '#cabbf8',
    accent: '#7c3aed',
    swatch: '#ddd6fe',
  },
  {
    key: 'sky',
    label: '晴空蓝',
    bg: '#e5f3ff',
    bgGradient: 'linear-gradient(155deg, #f3f9ff 0%, #d3ebff 100%)',
    border: '#add4f8',
    ink: '#15385c',
    muted: '#49739c',
    curlBack: '#b0d5f6',
    accent: '#3b82f6',
    swatch: '#bfdbfe',
  },
  {
    key: 'peach',
    label: '蜜桃橘',
    bg: '#ffeedd',
    bgGradient: 'linear-gradient(155deg, #fff7ef 0%, #ffe0c4 100%)',
    border: '#f6c397',
    ink: '#542a10',
    muted: '#995f3a',
    curlBack: '#f3c194',
    accent: '#f97316',
    swatch: '#fed7aa',
  },
  {
    key: 'kraft',
    label: '复古牛皮',
    bg: '#ebd8bd',
    bgGradient: 'linear-gradient(155deg, #f3e4cd 0%, #dfc5a0 100%)',
    border: '#caa97c',
    ink: '#3f2c17',
    muted: '#7a5d3d',
    curlBack: '#cca97b',
    accent: '#b45309',
    swatch: '#d6b48a',
  },
  {
    key: 'snow',
    label: '雪白手账',
    bg: '#ffffff',
    bgGradient: 'linear-gradient(155deg, #ffffff 0%, #f8fafc 100%)',
    border: '#e2e8f0',
    ink: '#1e293b',
    muted: '#64748b',
    curlBack: '#e2e8f0',
    accent: '#4f46e5',
    swatch: '#f8fafc',
  },
];

export function getStickyColor(key: string): StickyColorTheme {
  return STICKY_COLORS.find((c) => c.key === key) || STICKY_COLORS[0];
}

export const STICKY_STYLES: { key: StickyNoteStyle; label: string; desc: string }[] = [
  { key: 'classic', label: '经典折角', desc: '拟真微卷纸角与柔和阴影' },
  { key: 'washi', label: '和纸胶带', desc: '顶部半透明斜纹胶带贴纸' },
  { key: 'pushpin', label: '立体图钉', desc: '3D 糖果色图钉钉住软木板' },
  { key: 'polaroid', label: '拍立得框', desc: '相纸画框搭配底部手写签条' },
  { key: 'kraft', label: '复古牛皮', desc: '纤维纹牛皮纸与手工缝线' },
  { key: 'glass', label: '磨砂玻璃', desc: '现代极简半透明毛玻璃质感' },
  { key: 'illustrated', label: '插画背景', desc: '搭配 AI 插画或自绘贴纸背景' },
];

export const STICKY_SHAPES: { key: StickyNoteShape; label: string; badge: string }[] = [
  { key: 'square', label: '经典方贴', badge: '□' },
  { key: 'torn', label: '手撕锯齿', badge: '⏚' },
  { key: 'ticket', label: '复古票据', badge: '🎫' },
  { key: 'arch', label: '拱门手账', badge: '⌓' },
  { key: 'cloud', label: '云朵泡泡', badge: '☁' },
  { key: 'speech', label: '对话气泡', badge: '💬' },
  { key: 'heart', label: '萌趣心形', badge: '♡' },
];

export const STICKY_FONTS: { key: StickyNoteFont; label: string }[] = [
  { key: 'hand', label: '手写温润' },
  { key: 'sans', label: '现代清晰' },
  { key: 'serif', label: '杂志衬线' },
  { key: 'mono', label: '打字机风' },
];

export interface CuratedStickerBg {
  id: string;
  label: string;
  url: string;
  suggestedColor: string;
  tag: string;
}

export const CURATED_STICKER_BGS: CuratedStickerBg[] = [
  { id: 'sakura', label: '樱花水彩', url: '/stickers/sakura.jpg', suggestedColor: 'sakura', tag: '日系水彩' },
  { id: 'clouds', label: '暖阳云朵', url: '/stickers/clouds.jpg', suggestedColor: 'sky', tag: '晴空插画' },
  { id: 'botanical', label: '抹茶森系', url: '/stickers/botanical.jpg', suggestedColor: 'mint', tag: '手绘植物' },
  { id: 'starry', label: '星月极光', url: '/stickers/starry.jpg', suggestedColor: 'lavender', tag: '梦幻星空' },
  { id: 'kitten', label: '小橘萌宠', url: '/stickers/kitten.jpg', suggestedColor: 'butter', tag: '治愈萌趣' },
  { id: 'vintage', label: '法式复古', url: '/stickers/vintage.jpg', suggestedColor: 'kraft', tag: '雕版花纹' },
];

export type BoardSurface = 'dot' | 'cork' | 'grid' | 'clean';

export const BOARD_SURFACES: { key: BoardSurface; label: string }[] = [
  { key: 'dot', label: '手账点阵' },
  { key: 'cork', label: '软木板' },
  { key: 'grid', label: '方格纸' },
  { key: 'clean', label: '极简纯净' },
];
