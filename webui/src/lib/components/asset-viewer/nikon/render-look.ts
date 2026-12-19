import type { Recipe } from './recipe.ts';

// 浏览器使用解码后的 sRGB 做近似调色。GPU 和 CPU 都插值同一份表，避免导出重算另一套色彩。
export const EDGE = 33;
const centers = [0, 30, 60, 120, 180, 240, 270, 300, 360];

const clamp = (x: number) => Math.max(0, Math.min(1, x));
const ramp = (x: number) => {
  const t = clamp(x);
  return t * t * (3 - 2 * t);
};

function hue(r: number, g: number, b: number, max: number, chroma: number) {
  const h = r === max ? g - b : g === max ? b - r + 2 * chroma : r - g + 4 * chroma;
  return ((60 * h) / chroma + 360) % 360;
}

// HSV 色相环上的单位纯色。中性轴周围旋转时保留原来的加权亮度。
const primary = (angle: number) => clamp(Math.abs((((angle % 360) + 360) % 360) / 60 - 3) - 1);
const luma = (r: number, g: number, b: number) => 0.2126 * r + 0.7152 * g + 0.0722 * b;

function tint({ hue, saturation, brightness }: NonNullable<Recipe['grading']>[number]) {
  const r = primary(hue);
  const g = primary(hue - 120);
  const b = primary(hue + 120);
  const offset = brightness * 0.24 - luma(r, g, b) * saturation * 0.25;
  return [offset + 0.25 * saturation * r, offset + 0.25 * saturation * g, offset + 0.25 * saturation * b];
}

function shoulder(value: number) {
  const knee = 0.12;
  if (value < knee) return knee * Math.exp((value - knee) / knee);
  if (value > 1 - knee) return 1 - knee * Math.exp((1 - knee - value) / knee);
  return value;
}

function sampleCurve(curve: number[] | undefined, x: number) {
  if (!curve) {
    return x;
  }
  const t = clamp(x) * 255;
  const i = Math.min(254, Math.floor(t));
  return curve[i] + (curve[i + 1] - curve[i]) * (t - i);
}

export function lookTable(recipe: Recipe) {
  const table = new Uint8Array(4 * EDGE ** 3);
  const grading = recipe.grading?.map((color) => tint(color));
  const { channels, curve } = recipe;
  // 将黑白场和阴影、高光写成三次贝塞尔控制点，限制交叉，避免亮度折返。
  // 作者自带的曲线仍在其后单独应用。
  const protectedTone = recipe.gradingVersion === 3 && !curve;
  const slope = 1 + 0.8 * recipe.contrast;
  const black = protectedTone ? 0 : 0.18 * recipe.blacks;
  const white = protectedTone ? 1 : slope + 0.18 * recipe.whites;
  // 保持黑白端点，在中间调改变对比度，避免高光和暗部被推到可显示范围外。
  const shadow = protectedTone
    ? Math.max(0.035, Math.min(0.8, 1 / 3 - 0.42 * recipe.contrast + 0.31 * recipe.shadows + 0.14 * recipe.blacks))
    : Math.max(black, Math.min(white, (slope + 1.6 * recipe.shadows) / 3));
  const highlight = protectedTone
    ? Math.min(0.965, Math.max(0.2, 2 / 3 + 0.42 * recipe.contrast + 0.31 * recipe.highlights + 0.14 * recipe.whites))
    : Math.max(black, Math.min(white, (2 * slope + 1.6 * recipe.highlights) / 3));
  const lower = Math.min(shadow, (shadow + highlight) / 2);
  const upper = Math.max(highlight, (shadow + highlight) / 2);
  const scale = EDGE - 1;
  for (let index = 0; index < EDGE ** 3; index++) {
    const red = (index % EDGE) / scale;
    const green = (Math.floor(index / EDGE) % EDGE) / scale;
    const blue = Math.floor(index / (EDGE * EDGE)) / scale;
    const high = Math.max(red, green, blue);
    const chroma = high - Math.min(red, green, blue);
    const y = luma(red, green, blue);
    const range = 4 * y * (1 - y);
    let level = y + 0.25 * recipe.brightness + 0.8 * recipe.contrast * (y - 0.45);
    level += 0.4 * range * (recipe.shadows * (1 - y) + recipe.highlights * y);
    level += 0.18 * (recipe.blacks * (1 - y) ** 3 + recipe.whites * y ** 3);

    if (recipe.gradingVersion && !curve) {
      const x = 1 - y;
      const bias = protectedTone ? 0 : 0.25 * recipe.brightness - 0.36 * recipe.contrast;
      level = bias + black * x ** 3 + 3 * x * y * (x * lower + y * upper) + white * y ** 3;
    }
    let r = 0;
    let g = 0;
    let b = 0;
    if (chroma > 0 && recipe.saturation > -1) {
      const h = hue(red, green, blue, high, chroma);
      let adjusted = h + recipe.hue;
      let saturation = chroma * (1 + recipe.saturation);
      if (channels) {
        let k = 0;
        while (h >= centers[k + 1]) {
          k++;
        }
        const a = channels[k];
        const z = channels[(k + 1) % 8];
        const w = (h - centers[k]) / (centers[k + 1] - centers[k]);
        adjusted += a.hue * (1 - w) + z.hue * w;
        saturation *= 1 + a.saturation * (1 - w) + z.saturation * w;
        level += 0.3 * chroma * (a.brightness * (1 - w) + z.brightness * w);
      }
      r = primary(adjusted) * saturation;
      g = primary(adjusted - 120) * saturation;
      b = primary(adjusted + 120) * saturation;
      level -= luma(r, g, b);
    }
    r = sampleCurve(curve, r + level);
    g = sampleCurve(curve, g + level);
    b = sampleCurve(curve, b + level);
    if (grading && recipe.gradingVersion) {
      // 分级在曲线后的亮度域内平滑混合。靠近黑白端点时收敛，避免中间调
      // 的增亮超过高光。旧参数与内置配方保留原有映射。
      const light = clamp(luma(r, g, b));
      const pivot = clamp(light + 0.15 * (recipe.balance ?? 0));
      const spread = 0.45 + 0.4 * (recipe.blending ?? 0.5);
      const low = ramp((0.28 - pivot) / spread + 0.5);
      const high = ramp((pivot - 0.72) / spread + 0.5);
      const middle = 1 - low - high;
      const weight = 2.4 * light * (1 - light);
      r += weight * (grading[0][0] * low + grading[1][0] * middle + grading[2][0] * high);
      g += weight * (grading[0][1] * low + grading[1][1] * middle + grading[2][1] * high);
      b += weight * (grading[0][2] * low + grading[1][2] * middle + grading[2][2] * high);
    } else if (grading) {
      const pivot = y + 0.22 * (recipe.balance ?? 0);
      const width = 0.18 + 0.5 * (recipe.blending ?? 0.5);
      const low = ramp((0.25 - pivot) / width + 0.5);
      const high = ramp((pivot - 0.75) / width + 0.5);
      const middle = 1 - low - high;
      r += grading[0][0] * low + grading[1][0] * middle + grading[2][0] * high;
      g += grading[0][1] * low + grading[1][1] * middle + grading[2][1] * high;
      b += grading[0][2] * low + grading[1][2] * middle + grading[2][2] * high;
    }
    if (protectedTone) {
      // 在色域边缘连续压缩通道，避免高饱和色出现大块纯色。
      r = shoulder(r);
      g = shoulder(g);
      b = shoulder(b);
    }
    table[4 * index] = Math.round(255 * clamp(r));
    table[4 * index + 1] = Math.round(255 * clamp(g));
    table[4 * index + 2] = Math.round(255 * clamp(b));
    table[4 * index + 3] = 255;
  }
  return table;
}

// 曝光与色温在近似线性光下调节。调节量独立于配方强度，归零不改变输入。
export function gainTable(exposure: number, temperature: number, tone?: number[]) {
  const table = new Uint8Array(256 * 4);
  const t = temperature / 100;
  const gain = [2 ** (exposure + 0.45 * t), 2 ** exposure, 2 ** (exposure - 0.55 * t)];
  for (let i = 0; i < 256; i++) {
    const s = (tone?.[i] ?? i) / 255;
    const light = s <= 0.04045 ? s / 12.92 : ((s + 0.055) / 1.055) ** 2.4;
    for (let c = 0; c < 3; c++) {
      const value = clamp(light * gain[c]);
      table[4 * i + c] = Math.round(255 * (value <= 0.0031308 ? 12.92 * value : 1.055 * value ** (1 / 2.4) - 0.055));
    }
    table[4 * i + 3] = 255;
  }
  return table;
}
