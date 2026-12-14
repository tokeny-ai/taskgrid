// Generative Sticker Background Studio:
// Synthesizes 512x512 crisp stationery-grade sticker background illustrations from prompts + style + seed,
// always preserving a clean, bright central writing area so dark ink notes stay effortlessly legible.

export type BgArtStyle =
  | 'watercolor'
  | 'botanical'
  | 'starry'
  | 'clouds'
  | 'plaid'
  | 'kawaii'
  | 'vintage'
  | 'memphis';

export const BG_ART_STYLES: { key: BgArtStyle; label: string; samplePrompt: string }[] = [
  { key: 'watercolor', label: '水彩晕染', samplePrompt: '初春樱花粉与奶油橘水彩花瓣' },
  { key: 'clouds', label: '晴空云朵', samplePrompt: '海边日落晚霞与软绵绵白云' },
  { key: 'botanical', label: '森系植物', samplePrompt: '抹茶绿尤加利叶与清晨露珠' },
  { key: 'starry', label: '梦境星月', samplePrompt: '薰衣草紫星空与金色弯月星尘' },
  { key: 'plaid', label: '日系格纹', samplePrompt: '温柔奶茶色苏格兰格纹手账纸' },
  { key: 'kawaii', label: '甜心萌趣', samplePrompt: '草莓奶油糖果小爱心与闪星' },
  { key: 'vintage', label: '复古信笺', samplePrompt: '法式旧信纸焦糖描边与邮戳' },
  { key: 'memphis', label: '轻潮几何', samplePrompt: '马卡龙蓝粉波点与手绘波浪线' },
];

interface Palette {
  base: string;
  washA: string;
  washB: string;
  accent: string;
  accent2: string;
  inkSoft: string;
}

function hashSeed(input: string): number {
  let h = 2166136261 >>> 0;
  for (let i = 0; i < input.length; i++) {
    h ^= input.charCodeAt(i);
    h = Math.imul(h, 16777619);
  }
  return h >>> 0;
}

function mulberry32(seed: number) {
  let a = seed >>> 0;
  return () => {
    a |= 0;
    a = (a + 0x6d2b79f5) | 0;
    let t = Math.imul(a ^ (a >>> 15), 1 | a);
    t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t;
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
  };
}

function resolvePalette(prompt: string, style: BgArtStyle): Palette {
  const p = prompt.toLowerCase();
  if (/(樱|粉|桃|草莓|玫|pink|sakura|peach|rose)/.test(p)) {
    return { base: '#fff9fb', washA: '#fbcfe8', washB: '#fde68a', accent: '#f472b6', accent2: '#fb7185', inkSoft: '#d89ab4' };
  }
  if (/(海|蓝|海浪|晴|天|云|ocean|sky|blue|cloud)/.test(p)) {
    return { base: '#f7fbff', washA: '#bae6fd', washB: '#fed7aa', accent: '#38bdf8', accent2: '#fb923c', inkSoft: '#8bb8db' };
  }
  if (/(森|绿|叶|抹茶|草|竹|forest|leaf|mint|matcha|green)/.test(p)) {
    return { base: '#f8fbf7', washA: '#bbf7d0', washB: '#d9f99d', accent: '#34d399', accent2: '#65a30d', inkSoft: '#88b391' };
  }
  if (/(星|夜|月|紫|极光|银河|薰衣草|star|moon|purple|aurora|galaxy)/.test(p)) {
    return { base: '#faf8ff', washA: '#ddd6fe', washB: '#bfdbfe', accent: '#8b5cf6', accent2: '#eab308', inkSoft: '#a795d8' };
  }
  if (/(日落|晚霞|夕阳|橙|向日葵|暖|sunset|orange|sun|warm|lemon)/.test(p)) {
    return { base: '#fffcf5', washA: '#fed7aa', washB: '#fecdd3', accent: '#f97316', accent2: '#f59e0b', inkSoft: '#d6a377' };
  }
  if (/(咖啡|复古|牛皮|奶茶|秋|枫|coffee|vintage|kraft|retro|autumn)/.test(p)) {
    return { base: '#fbf6ee', washA: '#e7d0b3', washB: '#f3dfc1', accent: '#b45309', accent2: '#92400e', inkSoft: '#b79772' };
  }

  switch (style) {
    case 'clouds':
      return { base: '#f8fbff', washA: '#bae6fd', washB: '#fde2cf', accent: '#60a5fa', accent2: '#fb923c', inkSoft: '#93b7d6' };
    case 'botanical':
      return { base: '#f9fbf6', washA: '#cdebd5', washB: '#e6f2c7', accent: '#4d9a6d', accent2: '#84cc16', inkSoft: '#8fb297' };
    case 'starry':
      return { base: '#faf8ff', washA: '#d8cffc', washB: '#c7dafe', accent: '#7c3aed', accent2: '#f59e0b', inkSoft: '#a698d4' };
    case 'plaid':
      return { base: '#fffdf7', washA: '#f5dec2', washB: '#fbe4e6', accent: '#c08457', accent2: '#e17a8c', inkSoft: '#c5a485' };
    case 'kawaii':
      return { base: '#fffbf7', washA: '#ffd6e7', washB: '#fef08a', accent: '#f472b6', accent2: '#facc15', inkSoft: '#dba0b8' };
    case 'vintage':
      return { base: '#faf4e8', washA: '#e7d7bc', washB: '#efe3cd', accent: '#9c734b', accent2: '#7a593a', inkSoft: '#b09677' };
    case 'memphis':
      return { base: '#fbfcff', washA: '#c7d2fe', washB: '#fbcfe8', accent: '#6366f1', accent2: '#ec4899', inkSoft: '#9ca8d8' };
    default:
      return { base: '#fffaf8', washA: '#fbcfe8', washB: '#fde68a', accent: '#f472b6', accent2: '#f59e0b', inkSoft: '#d89cb4' };
  }
}

function drawFourPointStar(ctx: CanvasRenderingContext2D, x: number, y: number, r: number, color: string, alpha = 0.75) {
  ctx.save();
  ctx.globalAlpha = alpha;
  ctx.fillStyle = color;
  ctx.beginPath();
  ctx.moveTo(x, y - r);
  ctx.quadraticCurveTo(x + r * 0.16, y - r * 0.16, x + r, y);
  ctx.quadraticCurveTo(x + r * 0.16, y + r * 0.16, x, y + r);
  ctx.quadraticCurveTo(x - r * 0.16, y + r * 0.16, x - r, y);
  ctx.quadraticCurveTo(x - r * 0.16, y - r * 0.16, x, y - r);
  ctx.closePath();
  ctx.fill();
  ctx.restore();
}

function drawPetal(ctx: CanvasRenderingContext2D, x: number, y: number, r: number, angle: number, color: string) {
  ctx.save();
  ctx.translate(x, y);
  ctx.rotate(angle);
  ctx.fillStyle = color;
  ctx.globalAlpha = 0.48;
  ctx.beginPath();
  ctx.moveTo(0, 0);
  ctx.bezierCurveTo(-r * 0.65, -r * 0.55, -r * 0.45, -r * 1.45, 0, -r * 1.25);
  ctx.bezierCurveTo(r * 0.45, -r * 1.45, r * 0.65, -r * 0.55, 0, 0);
  ctx.fill();
  ctx.restore();
}

function drawLeafSprig(ctx: CanvasRenderingContext2D, x: number, y: number, angle: number, scale: number, color: string) {
  ctx.save();
  ctx.translate(x, y);
  ctx.rotate(angle);
  ctx.scale(scale, scale);
  ctx.strokeStyle = color;
  ctx.fillStyle = color;
  ctx.lineWidth = 1.6;
  ctx.globalAlpha = 0.42;
  ctx.beginPath();
  ctx.moveTo(0, 0);
  ctx.quadraticCurveTo(18, -32, 6, -92);
  ctx.stroke();

  const leaves = [
    { lx: 6, ly: -20, a: -0.75, rx: 14, ry: 7 },
    { lx: 11, ly: -34, a: 0.65, rx: 15, ry: 7 },
    { lx: 12, ly: -52, a: -0.7, rx: 14, ry: 6.5 },
    { lx: 11, ly: -68, a: 0.6, rx: 13, ry: 6 },
    { lx: 7, ly: -88, a: -0.15, rx: 12, ry: 5.5 },
  ];
  for (const lf of leaves) {
    ctx.save();
    ctx.translate(lf.lx, lf.ly);
    ctx.rotate(lf.a);
    ctx.beginPath();
    ctx.ellipse(lf.rx * 0.65, 0, lf.rx * 0.65, lf.ry, 0, 0, Math.PI * 2);
    ctx.fill();
    ctx.restore();
  }
  ctx.restore();
}

function drawFluffyCloud(ctx: CanvasRenderingContext2D, x: number, y: number, scale: number, fill: string, tint: string) {
  ctx.save();
  ctx.translate(x, y);
  ctx.scale(scale, scale);
  const g = ctx.createLinearGradient(0, -34, 0, 26);
  g.addColorStop(0, fill);
  g.addColorStop(1, tint);
  ctx.fillStyle = g;
  ctx.globalAlpha = 0.84;
  ctx.beginPath();
  ctx.arc(-42, 8, 26, 0, Math.PI * 2);
  ctx.arc(-14, -8, 34, 0, Math.PI * 2);
  ctx.arc(24, -2, 30, 0, Math.PI * 2);
  ctx.arc(52, 10, 22, 0, Math.PI * 2);
  ctx.fill();
  ctx.restore();
}

function drawTinyHeart(ctx: CanvasRenderingContext2D, x: number, y: number, r: number, color: string, rot: number) {
  ctx.save();
  ctx.translate(x, y);
  ctx.rotate(rot);
  ctx.fillStyle = color;
  ctx.globalAlpha = 0.55;
  ctx.beginPath();
  ctx.moveTo(0, r * 0.45);
  ctx.bezierCurveTo(-r * 1.2, -r * 0.4, -r * 0.7, -r * 1.35, 0, -r * 0.55);
  ctx.bezierCurveTo(r * 0.7, -r * 1.35, r * 1.2, -r * 0.4, 0, r * 0.45);
  ctx.fill();
  ctx.restore();
}

export function generateStickerBackgroundDataUrl(
  prompt: string,
  style: BgArtStyle,
  seedOffset = 0,
): string {
  const size = 512;
  const canvas = document.createElement('canvas');
  canvas.width = size;
  canvas.height = size;
  const ctx = canvas.getContext('2d');
  if (!ctx) return '';

  const seed = hashSeed(`${prompt.trim()}|${style}|${seedOffset}`);
  const rand = mulberry32(seed);
  const pal = resolvePalette(prompt, style);

  // 1. Base warm paper fill
  ctx.fillStyle = pal.base;
  ctx.fillRect(0, 0, size, size);

  // 2. Soft outer edge watercolor blooms (keeping center bright for readability)
  const cornerBlobs = [
    { x: 42 + rand() * 55, y: 40 + rand() * 55, r: 170 + rand() * 55, c: pal.washA },
    { x: size - 48 - rand() * 55, y: 48 + rand() * 50, r: 155 + rand() * 50, c: pal.washB },
    { x: 52 + rand() * 50, y: size - 48 - rand() * 50, r: 155 + rand() * 50, c: pal.washB },
    { x: size - 44 - rand() * 55, y: size - 44 - rand() * 55, r: 185 + rand() * 55, c: pal.washA },
  ];
  for (const b of cornerBlobs) {
    const grad = ctx.createRadialGradient(b.x, b.y, 12, b.x, b.y, b.r);
    grad.addColorStop(0, b.c);
    grad.addColorStop(1, 'rgba(255,255,255,0)');
    ctx.save();
    ctx.globalAlpha = style === 'plaid' ? 0.35 : 0.72;
    ctx.fillStyle = grad;
    ctx.fillRect(0, 0, size, size);
    ctx.restore();
  }

  // 3. Style-specific decorative motifs strictly framing outer perimeter
  if (style === 'plaid') {
    ctx.save();
    ctx.globalAlpha = 0.22;
    const step = 42;
    ctx.fillStyle = pal.washA;
    for (let x = 18; x < size; x += step) {
      ctx.fillRect(x, 0, 12, size);
    }
    ctx.fillStyle = pal.washB;
    for (let y = 18; y < size; y += step) {
      ctx.fillRect(0, y, size, 12);
    }
    ctx.strokeStyle = pal.accent;
    ctx.globalAlpha = 0.16;
    ctx.lineWidth = 1;
    for (let i = 24; i < size; i += step) {
      ctx.beginPath();
      ctx.moveTo(i, 0);
      ctx.lineTo(i, size);
      ctx.stroke();
      ctx.beginPath();
      ctx.moveTo(0, i);
      ctx.lineTo(size, i);
      ctx.stroke();
    }
    ctx.restore();
  } else if (style === 'clouds') {
    drawFluffyCloud(ctx, 74, 48, 1.05, '#ffffff', pal.washB);
    drawFluffyCloud(ctx, 434, 60, 0.96, '#ffffff', pal.washA);
    drawFluffyCloud(ctx, 84, 476, 1.0, '#ffffff', pal.washB);
    drawFluffyCloud(ctx, 428, 472, 1.12, '#ffffff', pal.washB);
    for (let i = 0; i < 8; i++) {
      const top = i % 2 === 0;
      drawFourPointStar(
        ctx,
        36 + rand() * 440,
        top ? 20 + rand() * 58 : size - 24 - rand() * 56,
        5 + rand() * 5,
        pal.accent2,
        0.55,
      );
    }
  } else if (style === 'botanical') {
    drawLeafSprig(ctx, 22, 118, 0.65, 1.05, pal.accent);
    drawLeafSprig(ctx, 488, 116, -0.65, 1.05, pal.accent);
    drawLeafSprig(ctx, 32, 486, 0.55, 0.95, pal.accent2);
    drawLeafSprig(ctx, 478, 488, -0.58, 1.02, pal.accent);
    for (let i = 0; i < 12; i++) {
      const corner = i % 4;
      const cx = corner % 2 === 0 ? 22 + rand() * 96 : size - 22 - rand() * 96;
      const cy = corner < 2 ? 22 + rand() * 96 : size - 22 - rand() * 96;
      ctx.save();
      ctx.fillStyle = pal.accent;
      ctx.globalAlpha = 0.25;
      ctx.beginPath();
      ctx.arc(cx, cy, 3 + rand() * 4, 0, Math.PI * 2);
      ctx.fill();
      ctx.restore();
    }
  } else if (style === 'starry') {
    // Delicate crescent moon top-right
    ctx.save();
    ctx.translate(442, 68);
    ctx.fillStyle = pal.accent2;
    ctx.globalAlpha = 0.72;
    ctx.beginPath();
    ctx.arc(0, 0, 22, 0.35, Math.PI * 1.65);
    ctx.quadraticCurveTo(-4, 2, 0, -21);
    ctx.fill();
    ctx.restore();
    // Perimeter stars & stardust
    for (let i = 0; i < 24; i++) {
      const edge = i % 4;
      let sx = 24 + rand() * (size - 48);
      let sy = 24 + rand() * (size - 48);
      if (edge === 0) sy = 18 + rand() * 82;
      else if (edge === 1) sy = size - 18 - rand() * 82;
      else if (edge === 2) sx = 18 + rand() * 80;
      else sx = size - 18 - rand() * 80;
      drawFourPointStar(ctx, sx, sy, 5 + rand() * 9, i % 3 === 0 ? pal.accent : pal.accent2, 0.65);
    }
  } else if (style === 'kawaii') {
    for (let i = 0; i < 16; i++) {
      const corner = i % 4;
      const hx = corner % 2 === 0 ? 24 + rand() * 112 : size - 24 - rand() * 112;
      const hy = corner < 2 ? 24 + rand() * 92 : size - 24 - rand() * 92;
      if (i % 2 === 0) {
        drawTinyHeart(ctx, hx, hy, 8 + rand() * 7, pal.accent, (rand() - 0.5) * 0.7);
      } else {
        drawFourPointStar(ctx, hx, hy, 7 + rand() * 6, pal.accent2, 0.72);
      }
    }
  } else if (style === 'vintage') {
    ctx.save();
    ctx.strokeStyle = pal.inkSoft;
    ctx.lineWidth = 1.4;
    ctx.globalAlpha = 0.65;
    ctx.strokeRect(18, 18, size - 36, size - 36);
    ctx.setLineDash([4, 4]);
    ctx.strokeRect(26, 26, size - 52, size - 52);
    ctx.setLineDash([]);
    // Corner botanical flourishes
    drawLeafSprig(ctx, 28, 92, 0.72, 0.72, pal.accent);
    drawLeafSprig(ctx, size - 28, size - 28, -2.4, 0.72, pal.accent);
    ctx.restore();
  } else if (style === 'memphis') {
    for (let i = 0; i < 18; i++) {
      const corner = i % 4;
      const mx = corner % 2 === 0 ? 18 + rand() * 105 : size - 18 - rand() * 105;
      const my = corner < 2 ? 18 + rand() * 95 : size - 18 - rand() * 95;
      ctx.save();
      ctx.translate(mx, my);
      ctx.rotate(rand() * Math.PI);
      ctx.globalAlpha = 0.45;
      if (i % 3 === 0) {
        ctx.fillStyle = pal.accent;
        ctx.beginPath();
        ctx.arc(0, 0, 6 + rand() * 8, 0, Math.PI * 2);
        ctx.fill();
      } else if (i % 3 === 1) {
        ctx.strokeStyle = pal.accent2;
        ctx.lineWidth = 3;
        ctx.beginPath();
        ctx.moveTo(-12, 0);
        ctx.quadraticCurveTo(-6, -8, 0, 0);
        ctx.quadraticCurveTo(6, 8, 12, 0);
        ctx.stroke();
      } else {
        ctx.strokeStyle = pal.accent;
        ctx.lineWidth = 2.5;
        ctx.strokeRect(-7, -7, 14, 14);
      }
      ctx.restore();
    }
  } else {
    // Watercolor petals + speckles framing corners
    for (let i = 0; i < 18; i++) {
      const topLeft = i < 9;
      const px = topLeft ? 20 + rand() * 145 : size - 20 - rand() * 145;
      const py = topLeft ? 20 + rand() * 145 : size - 20 - rand() * 145;
      drawPetal(ctx, px, py, 12 + rand() * 12, rand() * Math.PI * 2, i % 2 === 0 ? pal.accent : pal.accent2);
    }
    for (let i = 0; i < 10; i++) {
      drawFourPointStar(
        ctx,
        i % 2 === 0 ? 28 + rand() * 120 : size - 28 - rand() * 120,
        i < 5 ? 28 + rand() * 110 : size - 28 - rand() * 110,
        5 + rand() * 5,
        pal.accent2,
        0.55,
      );
    }
  }

  // 4. Soft center writing glow veil so user notes remain ultra-clear
  const centerVeil = ctx.createRadialGradient(size / 2, size / 2, 48, size / 2, size / 2, size * 0.48);
  centerVeil.addColorStop(0, 'rgba(255,255,255,0.82)');
  centerVeil.addColorStop(0.68, 'rgba(255,255,255,0.42)');
  centerVeil.addColorStop(1, 'rgba(255,255,255,0)');
  ctx.fillStyle = centerVeil;
  ctx.fillRect(0, 0, size, size);

  // 5. Subtle tactile paper grain speckles
  ctx.save();
  ctx.fillStyle = pal.inkSoft;
  for (let i = 0; i < 240; i++) {
    ctx.globalAlpha = 0.04 + rand() * 0.06;
    ctx.fillRect(rand() * size, rand() * size, 1.5, 1.5);
  }
  ctx.restore();

  return canvas.toDataURL('image/jpeg', 0.82);
}

export async function compressUploadedStickerImage(file: File): Promise<string> {
  const bitmapUrl = URL.createObjectURL(file);
  try {
    const img = await new Promise<HTMLImageElement>((resolve, reject) => {
      const el = new Image();
      el.onload = () => resolve(el);
      el.onerror = () => reject(new Error('无法读取该图片文件'));
      el.src = bitmapUrl;
    });
    const size = 512;
    const canvas = document.createElement('canvas');
    canvas.width = size;
    canvas.height = size;
    const ctx = canvas.getContext('2d');
    if (!ctx) throw new Error('浏览器画布初始化失败');

    // Center-crop square cover
    const side = Math.min(img.width, img.height);
    const sx = (img.width - side) / 2;
    const sy = (img.height - side) / 2;
    ctx.drawImage(img, sx, sy, side, side, 0, 0, size, size);

    // Subtle soft bright veil so text written on top stays readable
    const veil = ctx.createRadialGradient(size / 2, size / 2, 30, size / 2, size / 2, size * 0.56);
    veil.addColorStop(0, 'rgba(255,255,255,0.72)');
    veil.addColorStop(0.75, 'rgba(255,255,255,0.35)');
    veil.addColorStop(1, 'rgba(255,255,255,0.12)');
    ctx.fillStyle = veil;
    ctx.fillRect(0, 0, size, size);

    return canvas.toDataURL('image/jpeg', 0.78);
  } finally {
    URL.revokeObjectURL(bitmapUrl);
  }
}
