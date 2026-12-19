import type { Recipe } from './recipe.ts';
import { EDGE, gainTable, lookTable } from './render-look.ts';
import { createGpu } from './render-webgl.ts';

export type Adjustments = { strength: number; exposure: number; temperature: number; tone?: number[] };

// 每次打开只缩一次，按实际覆盖的像素块求平均，避免为大 NEF 额外申请原尺寸 canvas。
function preview(image: ImageData, maxEdge?: number) {
  if (!maxEdge || maxEdge >= Math.max(image.width, image.height)) {
    return image;
  }
  const scale = maxEdge / Math.max(image.width, image.height);
  const width = Math.max(1, Math.round(image.width * scale));
  const height = Math.max(1, Math.round(image.height * scale));
  const result = new ImageData(width, height);
  const source = image.data;
  let offset = 0;
  let top = 0;
  for (let y = 0; y < height; y++) {
    const bottom = Math.round(((y + 1) * image.height) / height);
    let left = 0;
    for (let x = 0; x < width; x++) {
      const right = Math.round(((x + 1) * image.width) / width);
      let r = 0,
        g = 0,
        b = 0;
      for (let row = top; row < bottom; row++) {
        let from = (row * image.width + left) * 4;
        for (let column = left; column < right; column++, from += 4) {
          r += source[from];
          g += source[from + 1];
          b += source[from + 2];
        }
      }
      const count = (bottom - top) * (right - left);
      result.data[offset++] = r / count;
      result.data[offset++] = g / count;
      result.data[offset++] = b / count;
      result.data[offset++] = 255;
      left = right;
    }
    top = bottom;
  }
  return result;
}

const row = EDGE * 4;
const layer = EDGE * row;
const point = Uint8Array.from({ length: 256 }, (_, i) => Math.min(EDGE - 2, Math.floor((i * (EDGE - 1)) / 255)));
const fraction = Float32Array.from(point, (x, i) => (i * (EDGE - 1)) / 255 - x);

function bilinear(cube: Uint8Array, i: number, r: number, g: number) {
  return (cube[i] * (1 - r) + cube[i + 4] * r) * (1 - g) + (cube[i + row] * (1 - r) + cube[i + row + 4] * r) * g;
}

function drawCpu(
  context: CanvasRenderingContext2D,
  image: ImageData,
  gain: Uint8Array,
  cube: Uint8Array,
  amount: number,
) {
  // 分条写入，避免全尺寸导出时再分配一份完整 RGBA 缓冲区。
  const block = context.createImageData(image.width, Math.min(128, image.height));
  const source = image.data;
  const dest = block.data;
  for (let y = 0; y < image.height; y += block.height) {
    let at = y * image.width * 4;
    const length = Math.min(dest.length, source.length - at);
    for (let i = 0; i < length; i += 4, at += 4) {
      const red = gain[source[at] * 4];
      const green = gain[source[at + 1] * 4 + 1];
      const blue = gain[source[at + 2] * 4 + 2];
      const base = 4 * point[red] + row * point[green] + layer * point[blue];
      const r = fraction[red],
        g = fraction[green],
        b = fraction[blue];
      for (let c = 0; c < 3; c++) {
        const index = base + c;
        const value = bilinear(cube, index, r, g) * (1 - b) + bilinear(cube, index + layer, r, g) * b;
        dest[i + c] = gain[source[at + c] * 4 + c] * (1 - amount) + value * amount;
      }
      dest[i + 3] = source[at + 3];
    }
    context.putImageData(block, 0, y);
  }
}

export function createRenderer(
  canvas: HTMLCanvasElement,
  image: ImageData,
  options: { maxEdge?: number; cpu?: boolean } = {},
) {
  let input: ImageData | undefined = preview(image, options.maxEdge);
  canvas.width = input.width;
  canvas.height = input.height;
  const context = canvas.getContext('2d');
  if (!context) {
    throw new Error('NEF canvas unavailable');
  }
  // 全尺寸导出超过 16 MP 时避开 WebGL 纹理上限和 GPU 双份帧缓冲。
  let gpu = options.cpu || input.width * input.height > 16_777_216 ? undefined : createGpu(input);
  let current: Recipe | undefined;
  let table: Uint8Array;
  return {
    get backend(): 'webgl2' | 'cpu' {
      return gpu ? 'webgl2' : 'cpu';
    },
    render(recipe: Recipe, { strength, exposure, temperature, tone }: Adjustments) {
      if (!input) {
        throw new Error('NEF renderer disposed');
      }
      const amount = recipe.format === 'builtin' && recipe.id === 'original' ? 0 : strength;
      if (!amount && !exposure && !temperature && !tone) {
        context.putImageData(input, 0, 0);
        return;
      }
      if (current !== recipe) {
        table = lookTable(recipe);
        current = recipe;
      }
      const gain = gainTable(exposure, temperature, tone);
      if (gpu) {
        try {
          gpu.draw(context, gain, table, amount);
          return;
        } catch {
          gpu.dispose();
          gpu = undefined;
        }
      }
      drawCpu(context, input, gain, table, amount);
    },
    dispose() {
      gpu?.dispose();
      gpu = undefined;
      input = undefined;
      current = undefined;
    },
  };
}
