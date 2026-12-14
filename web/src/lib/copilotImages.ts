export const ACCEPTED_IMAGE_TYPES = ['image/png', 'image/jpeg', 'image/webp', 'image/gif'];
export const MAX_MESSAGE_IMAGES = 4;

export interface ComposerImage {
  id: string;
  name: string;
  dataUrl: string;
  thumbUrl: string;
}

function readAsDataURL(file: Blob): Promise<string> {
  return new Promise((resolve, reject) => {
    const fr = new FileReader();
    fr.onload = () => resolve(String(fr.result || ''));
    fr.onerror = () => reject(new Error('读取图片失败'));
    fr.readAsDataURL(file);
  });
}

function loadImage(src: string): Promise<HTMLImageElement> {
  return new Promise((resolve, reject) => {
    const img = new Image();
    img.onload = () => resolve(img);
    img.onerror = () => reject(new Error('图片解码失败'));
    img.src = src;
  });
}

function resizeToDataURL(img: HTMLImageElement, maxSide: number, mime: string, quality: number): string {
  const scale = Math.min(1, maxSide / Math.max(img.naturalWidth || 1, img.naturalHeight || 1));
  const w = Math.max(1, Math.round((img.naturalWidth || 1) * scale));
  const h = Math.max(1, Math.round((img.naturalHeight || 1) * scale));
  const canvas = document.createElement('canvas');
  canvas.width = w;
  canvas.height = h;
  const ctx = canvas.getContext('2d');
  if (!ctx) return '';
  ctx.drawImage(img, 0, 0, w, h);
  return canvas.toDataURL(mime, quality);
}

export async function encodeImageAttachment(file: File): Promise<ComposerImage> {
  if (!ACCEPTED_IMAGE_TYPES.includes(file.type)) {
    throw new Error('仅支持 PNG、JPEG、WebP 或 GIF 图片');
  }
  if (file.size > 10 * 1024 * 1024) {
    throw new Error('单张图片请不超过 10 MB');
  }
  const raw = await readAsDataURL(file);
  try {
    const img = await loadImage(raw);
    const outMime = file.type === 'image/png' ? 'image/png' : 'image/jpeg';
    const dataUrl =
      file.size <= 1.5 * 1024 * 1024 && Math.max(img.naturalWidth, img.naturalHeight) <= 1600
        ? raw
        : resizeToDataURL(img, 1600, outMime, 0.86) || raw;
    const thumbUrl = resizeToDataURL(img, 180, 'image/jpeg', 0.75) || dataUrl;
    return {
      id: `img_${Date.now().toString(36)}_${Math.random().toString(36).slice(2, 6)}`,
      name: file.name || 'image.png',
      dataUrl,
      thumbUrl,
    };
  } catch {
    return {
      id: `img_${Date.now().toString(36)}_${Math.random().toString(36).slice(2, 6)}`,
      name: file.name || 'image.png',
      dataUrl: raw,
      thumbUrl: raw,
    };
  }
}
