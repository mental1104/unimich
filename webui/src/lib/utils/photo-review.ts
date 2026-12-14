import { getWhiteBalanceSettings } from '#lib/utils/camera-utils.ts';
import type { AssetResponseDto, ExifResponseDto } from '@immich/sdk';
import type { MessageFormatter } from 'svelte-i18n';

type Region = {
  kind: 'af_box' | 'subject' | 'af_point';
  source?: string;
  pointCode?: string;
  referenceWidth?: number;
  referenceHeight?: number;
  centerX?: number;
  centerY?: number;
  width?: number;
  height?: number;
  diameter?: number;
};

export type Capture = {
  wbMode?: string;
  wbVariant?: string;
  temperatureK?: number;
  wbFineTuneRaw?: string;
  wbShiftLayout?: string;
  wbShift1?: number;
  wbShift2?: number;
  compensationEv?: number;
  meteringMode?: string;
  autoIso?: boolean;
  stabilizationMode?: string;
  pictureProfile?: string;
  focusMode?: string;
  afAreaMode?: string;
  focusDistanceM?: number;
  focusNearM?: number;
  focusFarM?: number;
  afConfidence?: number;
  focusAcquired?: boolean;
  afStable?: boolean;
  regions?: Region[];
};

export type Histogram = {
  pixelSource: 'preview' | 'original' | 'embedded';
  colorSpace: string;
  algorithmVersion: number;
  width: number;
  height: number;
  pixelCount: number;
  lumaBins: number[];
  redBins: number[];
  greenBins: number[];
  blueBins: number[];
};

export type PhotoExif = ExifResponseDto & {
  whiteBalance?: { mode?: string; temperature?: number; fineTune?: string };
  capture?: Capture;
  histogram?: Histogram;
};

// 详情扩展仅能在同一文件内回填。权限被收回、缺少原片摘要、替换原片时不能复用。
export function sameSource(asset: AssetResponseDto, detail?: AssetResponseDto) {
  return (
    asset.hasMetadata &&
    !!asset.checksum &&
    asset.id === detail?.id &&
    asset.ownerId === detail.ownerId &&
    detail.hasMetadata &&
    asset.checksum === detail.checksum
  );
}

export function photoSettings(exif: PhotoExif, t: MessageFormatter, locale: string) {
  const c = exif.capture;
  const tune = [c?.wbShift1, c?.wbShift2];
  const wb = {
    mode: c?.wbVariant ?? exif.whiteBalance?.mode ?? c?.wbMode?.replaceAll('_', ' '),
    temperature: c?.temperatureK ?? exif.whiteBalance?.temperature,
    fineTune:
      c?.wbFineTuneRaw ??
      exif.whiteBalance?.fineTune ??
      (tune.every((value) => Number.isFinite(value)) ? tune.join(' / ') : undefined),
  };
  const exposure: [string, string][] = [];
  if (exif.fNumber) exposure.push([t('f_number'), 'ƒ/' + exif.fNumber.toLocaleString(locale)]);
  if (exif.exposureTime) exposure.push([t('exposure_time'), exif.exposureTime + ' s']);
  if (exif.iso) exposure.push([t('iso'), String(exif.iso)]);
  if (exif.focalLength) exposure.push([t('focal_length'), exif.focalLength.toLocaleString(locale) + ' mm']);
  const whiteBalance = getWhiteBalanceSettings({ whiteBalance: wb }, t);
  const compensation = c?.compensationEv;
  if (compensation !== undefined && Number.isFinite(compensation)) {
    whiteBalance.push([
      t('photo_review.ev'),
      compensation.toLocaleString(locale, { signDisplay: 'exceptZero', maximumFractionDigits: 2 }) + ' EV',
    ]);
  }
  return { exposure, whiteBalance };
}

export function comparisonRows(current: [string, string][], previous?: [string, string][]) {
  const names = new Set([...current, ...(previous ?? [])].map(([name]) => name));
  return [...names].map((name) => ({
    name,
    value: current.find(([field]) => field === name)?.[1],
    old: previous?.find(([field]) => field === name)?.[1],
  }));
}

type Size = { width: number; height: number };
export type FocusRegion = Size & {
  x: number;
  y: number;
  subject: boolean;
  round: boolean;
};

export function matchesAspect(a: Size, b: Size) {
  return (
    a.width > 0 &&
    a.height > 0 &&
    b.width > 0 &&
    b.height > 0 &&
    Math.abs((a.width * b.height) / (b.width * a.height) - 1) < 0.01
  );
}

function orientedCenter(x: number, y: number, o: number) {
  return [
    [x, y],
    [1 - x, y],
    [1 - x, 1 - y],
    [x, 1 - y],
    [y, x],
    [1 - y, x],
    [1 - y, 1 - x],
    [y, 1 - x],
  ][o - 1];
}

function imageOrientation(orientation: string | null | undefined) {
  return orientation === '90' ? 6 : orientation === '-90' ? 8 : Number(orientation);
}

export type FocusPoint = { code: string; x: number; y: number };

// ExifTool Nikon.pm 的 afPoints299 以 G12 为中心。0402 也用于其他点阵，必须核对机型和画幅。
// 用同机型单点 AF 坐标的相邻峰间距估算位置。不同裁幅只显示编号，不生成像素框。
export function estimateFocusPoints(exif: PhotoExif, frame: Size): FocusPoint[] {
  const { model, capture, exifImageWidth: w, exifImageHeight: h } = exif;
  const regions = capture?.regions;
  const o = imageOrientation(exif.orientation);
  if (
    model !== 'NIKON Z5_2' ||
    (capture?.afAreaMode !== 'auto' && capture?.afAreaMode !== 'tracking_3d') ||
    !Array.isArray(regions) ||
    regions.length === 0 ||
    regions.length > 299 ||
    !((w === 6048 && h === 4032) || (w === 6064 && h === 4040)) ||
    !matchesAspect(o > 4 ? { width: h, height: w } : { width: w, height: h }, frame)
  )
    return [];
  const points: FocusPoint[] = [];
  const seen = new Set<string>();
  for (const { kind, source, pointCode: code } of regions) {
    if (
      kind !== 'af_point' ||
      source !== 'Nikon:AFInfo2/0402' ||
      !code ||
      !/^[A-M](?:[1-9]|1\d|2[0-3])$/.test(code) ||
      seen.has(code)
    )
      return [];
    seen.add(code);
    const column = Number(code.slice(1)) - 12;
    const row = 'ABCDEFGHIJKLM'.indexOf(code[0]) - 6;
    const center = orientedCenter((3023 + 261 * column) / 6048, (2016 + 284 * row) / 4032, o);
    if (!center) return [];
    points.push({ code, x: center[0], y: center[1] });
  }
  return points;
}

// 仅投影原始参考画面中的实测区域。主体区域还可能仅有中心或直径。
export function projectRegion(
  region: Region,
  orientation: string | null | undefined,
  frame: Size,
): FocusRegion | undefined {
  const { referenceWidth: w = 0, referenceHeight: h = 0, centerX: cx, centerY: cy, kind, diameter } = region;
  if (
    (kind !== 'af_box' && kind !== 'subject') ||
    !w ||
    !h ||
    cx === undefined ||
    cy === undefined ||
    !(cx >= 0 && cx < w && cy >= 0 && cy < h)
  )
    return;
  const x = cx / w;
  const y = cy / h;
  const width = (diameter ?? region.width ?? 0) / w;
  const height = (diameter ?? region.height ?? 0) / h;
  if (
    !(width >= 0 && height >= 0 && width <= 1 && height <= 1) ||
    Boolean(width) !== Boolean(height) ||
    (kind === 'af_box' && (!width || diameter !== undefined))
  )
    return;
  const o = imageOrientation(orientation);
  const center = orientedCenter(x, y, o);
  if (!center || !matchesAspect(o > 4 ? { width: h, height: w } : { width: w, height: h }, frame)) return;
  return {
    x: center[0],
    y: center[1],
    width: o > 4 ? height : width,
    height: o > 4 ? width : height,
    subject: kind === 'subject',
    round: !!diameter || !width,
  };
}

// 单个对焦框或估算点沿用两倍放大。多框按整组的可见边界居中，给四周留出余量。
// 缩放目标是完整容器，照片在其中居中显示，宽高比不同时须先扣掉留白。
export function focusZoom(container: Size, photo: Size, targets: FocusRegion[] | FocusPoint[]) {
  if (targets.length === 0) return;
  const scale = Math.min(container.width / photo.width, container.height / photo.height);
  let { x, y } = targets[0];
  let zoom = 2;
  if (targets.length > 1) {
    let left = 1;
    let right = 0;
    let top = 1;
    let bottom = 0;
    for (const box of targets) {
      if (!('width' in box)) return;
      left = Math.min(left, box.x - box.width / 2);
      right = Math.max(right, box.x + box.width / 2);
      top = Math.min(top, box.y - box.height / 2);
      bottom = Math.max(bottom, box.y + box.height / 2);
    }
    x = (left + right) / 2;
    y = (top + bottom) / 2;
    zoom = Math.min(
      zoom,
      (0.9 * container.width) / ((right - left) * photo.width * scale),
      (0.9 * container.height) / ((bottom - top) * photo.height * scale),
    );
    if (zoom <= 1) return;
  }
  const offset = (length: number, size: number, center: number) =>
    Math.min(0, Math.max((1 - zoom) * length, ((1 - zoom) * length) / 2 + (0.5 - center) * zoom * size * scale));
  return {
    currentZoom: zoom,
    currentPositionX: offset(container.width, photo.width, x),
    currentPositionY: offset(container.height, photo.height, y),
  };
}

export function validHistogram(h?: Histogram): h is Histogram {
  return (
    !!h &&
    ['preview', 'embedded', 'original'].includes(h.pixelSource) &&
    h.width > 0 &&
    h.height > 0 &&
    h.pixelCount > 0 &&
    h.pixelCount <= h.width * h.height &&
    !!h.colorSpace &&
    [h.lumaBins, h.redBins, h.greenBins, h.blueBins].every(
      (bins) =>
        Array.isArray(bins) &&
        bins.length === 256 &&
        bins.every((n) => Number.isSafeInteger(n) && n >= 0) &&
        bins.reduce((a, b) => a + b, 0) === h.pixelCount,
    )
  );
}

export const bands = Array.from({ length: 6 }, (_, i) => ({
  lo: Math.round((i * 256) / 6),
  hi: Math.round(((i + 1) * 256) / 6) - 1,
}));

export function histogramPath(bins: number[], max: number) {
  return 'M0,80 ' + bins.map((n, i) => i + 0.5 + ',' + (80 - (n / max) * 77).toFixed(2)).join(' ') + ' 256,80 Z';
}

// 占比只用服务端统计；缩小后的预览仅用于近似定位，不能替代原始统计。
export function bandRatio(histogram: Histogram, { lo, hi }: (typeof bands)[number]) {
  return histogram.lumaBins.slice(lo, hi + 1).reduce((sum, n) => sum + n, 0) / histogram.pixelCount;
}

export function sampleLuma(image: ImageData, colorSpace = 'sRGB') {
  const { width, height, data } = image;
  const luma = new Int16Array(width * height);
  let hasPixels = false;
  for (let i = 0; i < luma.length; i++) {
    const p = 4 * i;
    if (data[p + 3] === 0) {
      luma[i] = -1;
      continue;
    }
    luma[i] = Math.round((2126 * data[p] + 7152 * data[p + 1] + 722 * data[p + 2]) / 10_000);
    hasPixels = true;
  }
  if (!hasPixels) return;
  return { width, height, luma, colorSpace };
}

export function samplePreview(image: HTMLImageElement, frame: Size, space = 'srgb') {
  const { naturalWidth: width, naturalHeight: height } = image;
  if (!matchesAspect({ width, height }, frame)) return;
  const scale = Math.min(1, 768 / Math.max(width, height));
  const read = (colorSpace: PredefinedColorSpace) => {
    const canvas = document.createElement('canvas');
    canvas.width = Math.max(1, Math.round(width * scale));
    canvas.height = Math.max(1, Math.round(height * scale));
    const context = canvas.getContext('2d', { colorSpace });
    if (!context) return;
    context.drawImage(image, 0, 0, canvas.width, canvas.height);
    return context.getImageData(0, 0, canvas.width, canvas.height, { colorSpace });
  };
  if (space === 'p3') {
    try {
      const pixels = read('display-p3');
      if (pixels?.colorSpace === 'display-p3') return sampleLuma(pixels, 'Display P3');
    } catch {
      // 旧浏览器不支持 P3，降级时必须显示实际取样色彩空间。
    }
  }
  const pixels = read('srgb');
  return pixels && sampleLuma(pixels);
}

export function lumaMask(sample: NonNullable<ReturnType<typeof sampleLuma>>, band: (typeof bands)[number]) {
  const { width, height, luma } = sample;
  const mask = new ImageData(width, height);
  for (let i = 0; i < luma.length; i++) {
    if (luma[i] < band.lo || luma[i] > band.hi) continue;
    const p = i * 4;
    mask.data[p] = 246;
    mask.data[p + 1] = 79;
    mask.data[p + 2] = 189;
    mask.data[p + 3] = 185;
  }
  return mask;
}
