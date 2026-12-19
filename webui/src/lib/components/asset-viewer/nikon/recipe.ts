// NP3 0310 的柔性颜色字段按 ssssota/nikon-flexible-color-picture-control 的样本核对，
// NCP 0100 参照 nikon-firmware-tools/nfiles/dumpncp.pl。数值转换为本编辑器的近似效果。
export type Color = { hue: number; saturation: number; brightness: number };

export type Recipe = Color & {
  id: string;
  name: string;
  format: 'builtin' | 'NP3' | 'NCP';
  contrast: number;
  highlights: number;
  shadows: number;
  whites: number;
  blacks: number;
  curve?: number[];
  channels?: Color[];
  grading?: Color[];
  gradingVersion?: 2;
  balance?: number;
  blending?: number;
};

const neutral = { contrast: 0, saturation: 0, brightness: 0, hue: 0, highlights: 0, shadows: 0, whites: 0, blacks: 0 };
const color = (hue: number, saturation: number, brightness = 0): Color => ({ hue, saturation, brightness });
export const maxRecipeBytes = 4096;

function preset(id: string, name: string, adjustments: Partial<Recipe>): Recipe {
  return { id, name, format: 'builtin', ...neutral, ...adjustments };
}

// 内置风格独立调制，不捆绑第三方配方。
export const recipes: Recipe[] = [
  preset('original', '原色', {}),
  preset('portrait', '柔光人像', {
    contrast: -0.12,
    saturation: -0.08,
    shadows: 0.21,
    highlights: -0.2,
    brightness: 0.08,
    grading: [color(214, 0.07), color(25, 0.13), color(44, 0.2)],
  }),
  preset('meadow', '春野', {
    contrast: 0.14,
    saturation: 0.22,
    shadows: 0.14,
    highlights: -0.1,
    grading: [color(157, 0.17), color(74, 0.11), color(55, 0.18)],
  }),
  preset('dusk', '日暮', {
    contrast: 0.22,
    blacks: 0.12,
    highlights: -0.18,
    grading: [color(317, 0.18), color(14, 0.24), color(39, 0.4)],
  }),
  preset('chrome', '晴蓝', {
    saturation: -0.1,
    brightness: 0.04,
    shadows: 0.25,
    blacks: 0.13,
    grading: [color(221, 0.32), color(202, 0.11), color(193, 0.18)],
  }),
  preset('cinema', '青橙', {
    contrast: 0.33,
    saturation: -0.15,
    whites: -0.2,
    blacks: 0.15,
    grading: [color(183, 0.42), color(26, 0.06), color(32, 0.31)],
  }),
  preset('mono', '黑白纪实', { saturation: -1, contrast: 0.38, blacks: -0.1, highlights: -0.22 }),
  preset('silver', '暖银', {
    saturation: -1,
    contrast: 0.15,
    whites: -0.18,
    blacks: 0.22,
    grading: [color(32, 0.11), color(38, 0.15), color(46, 0.1)],
  }),
];

function between(value: unknown, min = -1, max = 1): value is number {
  return typeof value === 'number' && value >= min && value <= max;
}

function validColor(value: unknown, grading = false) {
  if (!value || typeof value !== 'object') {
    return false;
  }
  const { hue, saturation, brightness } = value as Color;
  return (
    between(hue, grading ? 0 : -180, grading ? 360 : 180) &&
    between(saturation, grading ? 0 : -1) &&
    between(brightness)
  );
}

// 编辑历史来自本机存储，传入渲染器前校验范围和数组长度。
export function isRecipe(value: unknown): value is Recipe {
  if (!validColor(value)) {
    return false;
  }
  const r = value as Recipe;
  return (
    typeof r.id === 'string' &&
    (r.format === 'builtin'
      ? recipes.some(({ id }) => id === r.id)
      : (r.format === 'NP3' || r.format === 'NCP') && /^import-[a-f0-9]{8}$/.test(r.id)) &&
    typeof r.name === 'string' &&
    r.name.trim().length > 0 &&
    r.name.length <= 20 &&
    !/\p{C}/u.test(r.name) &&
    [r.contrast, r.highlights, r.shadows, r.whites, r.blacks].every((n) => between(n)) &&
    (r.gradingVersion === undefined || r.gradingVersion === 2) &&
    (r.balance === undefined || between(r.balance)) &&
    (r.blending === undefined || between(r.blending, 0)) &&
    (r.curve === undefined ||
      (Array.isArray(r.curve) && r.curve.length === 256 && r.curve.every((n) => between(n, 0)))) &&
    (r.channels === undefined ||
      (Array.isArray(r.channels) && r.channels.length === 8 && r.channels.every((v) => validColor(v)))) &&
    (r.grading === undefined ||
      (Array.isArray(r.grading) && r.grading.length === 3 && r.grading.every((v) => validColor(v, true))))
  );
}

function check(ok: boolean): asserts ok {
  if (!ok) {
    throw new Error('Invalid or unsupported Nikon Picture Control');
  }
}

// NCP 与 NP3 共用大端 TLV。注释可插在曲线前，不能按固定文件偏移读取曲线。
function records(data: DataView) {
  check(data.byteLength >= 8 && data.byteLength <= maxRecipeBytes && data.getUint32(0) === 0x4e_43_50_00);
  const result = new Map<number, DataView>();
  let offset = 4;
  while (offset + 8 <= data.byteLength) {
    const key = data.getUint32(offset);
    const length = data.getUint32(offset + 4);
    offset += 8;
    check(key !== 0 && !result.has(key) && length > 0 && offset + length <= data.byteLength - 4);
    result.set(key, new DataView(data.buffer, offset, length));
    offset += length;
  }
  check(offset + 4 === data.byteLength && data.getUint32(offset) === 0);
  return result;
}

function readCurve(data: DataView) {
  check(data.byteLength === 578 && data.getUint16(0) === 0x49_30);
  // 15 位 LUT 的两个端点都要保留，重新采样 257 个节点至 256 档。
  const nodes = Array.from({ length: 257 }, (_, i) => data.getUint16(64 + i * 2) / 32_767);
  check(nodes.every((n) => n <= 1));
  return Array.from({ length: 256 }, (_, i) => nodes[i] + ((nodes[i + 1] - nodes[i]) * i) / 255);
}

function nameOf(data: DataView, offset = 0) {
  const bytes = new Uint8Array(data.buffer, data.byteOffset + offset, 20);
  const name = new TextDecoder('utf-8', { fatal: true }).decode(bytes).split('\0', 1)[0].trim();
  return name;
}

export function parseRecipe(bytes: ArrayBuffer): Recipe {
  const fields = records(new DataView(bytes));
  function field(key: number, length: number) {
    const v = fields.get(key);
    check(v?.byteLength === length);
    return v;
  }
  let hash = 0x81_1c_9d_c5;
  for (const byte of new Uint8Array(bytes)) {
    hash = Math.imul(hash ^ byte, 16_777_619);
  }
  const id = 'import-' + (hash >>> 0).toString(16).padStart(8, '0');
  const legacy = fields.has(1);
  const version = legacy ? field(1, 36) : field(0x1_00, 4);
  const code = String.fromCodePoint(...new Uint8Array(bytes, version.byteOffset, 4));
  check(legacy ? code === '0100' && !fields.has(0x1_00) : ['0300', '0310'].includes(code));
  const recipe: Recipe = {
    ...neutral,
    id,
    format: legacy ? 'NCP' : 'NP3',
    name: legacy ? nameOf(version, 4) : nameOf(field(0x2_00, 20)),
  };
  const curve = fields.get(2);
  if (curve) {
    recipe.curve = readCurve(curve);
  }

  const base = legacy ? version.getUint16(24) : field(0x3_00, 2).getUint16(0);
  check(base !== 0 && base !== 65_535);
  if (base === 0x20 && !legacy) {
    check(code === '0310');
    const tone = [0x19_00, 0x1a_00, 0x1b_00, 0x1c_00, 0x1d_00].map((key) => field(key, 2).getUint8(0));
    if (curve) {
      check(tone.every((v) => v === 1));
    } else {
      const [contrast, highlights, shadows, whites, blacks] = tone.map((n) => (n - 128) / 100);
      Object.assign(recipe, { contrast, highlights, shadows, whites, blacks });
    }
    recipe.saturation = (field(0x1e_00, 2).getUint8(0) - 128) / 100;

    const mix = field(0x1f_00, 28);
    check(new Uint8Array(bytes, mix.byteOffset, 24).every((v) => v >= 28 && v <= 228));
    // 色相调节 ±100 近似为 ±30°，其余分量归一化至 ±1。
    recipe.channels = Array.from({ length: 8 }, (_, i) =>
      color(
        (mix.getUint8(i * 3) - 128) * 0.3,
        (mix.getUint8(i * 3 + 1) - 128) / 100,
        (mix.getUint8(i * 3 + 2) - 128) / 100,
      ),
    );
    const zones = field(0x20_00, 20);
    recipe.gradingVersion = 2;
    recipe.grading = [8, 4, 0].map((i) =>
      color(zones.getUint16(i) - 0x80_00, (zones.getUint8(i + 2) - 128) / 100, (zones.getUint8(i + 3) - 128) / 100),
    );
    recipe.blending = (zones.getUint8(16) - 128) / 100;
    recipe.balance = (zones.getUint8(18) - 128) / 100;
  } else {
    // 经典模式的 NCP 步长是整数，NP3 步长是 1/4。0、1、255 表示自动、曲线、不可用。
    const step = (i: number) => {
      const n = legacy ? version.getUint8(29 + i) : field((8 + i) * 256, 2).getUint8(0);
      check(n !== 1 || !!curve);
      return [0, 1, 255].includes(n) ? 0 : (n - 128) / (legacy ? 1 : 4);
    };
    const monochrome = [0x06_4d, 0x06_54, 0x06_55, 0x08_0f].includes(base);
    recipe.contrast = step(0) / 5;
    recipe.brightness = step(1) / 3;
    recipe.saturation = monochrome ? -1 : step(2) / 5;
    recipe.hue = step(3) * 5;
  }
  check(isRecipe(recipe));
  return recipe;
}
