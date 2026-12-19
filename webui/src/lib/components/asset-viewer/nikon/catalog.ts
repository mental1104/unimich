import { maxRecipeBytes, parseRecipe, type Recipe } from './recipe.ts';

const revision = 'e3b71fb9f34437fdf7a4ac7a080303003217f9f2';
const limit = 400;

// 即使响应没有 Content-Length，也不能把任意大小的内容载入浏览器内存。
async function download(url: string, maximum: number, signal: AbortSignal) {
  const response = await fetch(url, {
    referrerPolicy: 'no-referrer',
    redirect: 'error',
    signal: AbortSignal.any([signal, AbortSignal.timeout(12_000)]),
  });
  if (!response.ok || !response.body || Number(response.headers.get('Content-Length')) > maximum) {
    await response.body?.cancel();
    throw new Error('Could not download Nikon Picture Control');
  }
  const reader = response.body.getReader();
  const buffer = new Uint8Array(maximum);
  let size = 0;
  while (true) {
    const { done, value } = await reader.read();
    if (done) {
      return buffer.slice(0, size).buffer;
    }
    if (value.byteLength > maximum - size) {
      await reader.cancel();
      throw new Error('Nikon download exceeds size limit');
    }
    buffer.set(value, size);
    size += value.byteLength;
  }
}

export type Collection = 'creators' | 'grading' | 'classic' | 'third';
export type CatalogItem = { recipe: Recipe; collection: Collection; path: string; author: string };
const groups = new Map<string, Collection>([
  ['Nikon Creators', 'creators'],
  ['Color Grading', 'grading'],
  ['NikonPC', 'classic'],
  ['Third Party Creators', 'third'],
]);

// 一次同源读取整个私有包。目录中的路径只用作检索和署名，绝不将其作为请求 URL。
export async function cloudCatalog(signal: AbortSignal): Promise<CatalogItem[]> {
  const buffer = await download('/api/fork/nikon/recipes-v1.json', 1024 * 1024, signal);
  const pack = JSON.parse(new TextDecoder().decode(buffer));
  if (pack?.revision !== revision || !Array.isArray(pack.items) || pack.items.length !== 282)
    throw new Error('Incomplete recipe catalog');
  const ids = new Set<string>();
  return pack.items.map((item: { path: string; data: string }) => {
    const { path, data } = item;
    if (typeof path !== 'string' || path.length > 512 || typeof data !== 'string' || data.length > 5500)
      throw new Error('Invalid catalog entry');
    const [folder, author] = path.split('/', 2);
    const collection = groups.get(folder);
    if (!collection) throw new Error('Unknown recipe group');
    const recipe = parseRecipe(Uint8Array.from(atob(data), (c) => c.codePointAt(0)!).buffer);
    if (ids.has(recipe.id)) throw new Error('Duplicate recipe');
    ids.add(recipe.id);
    return { recipe, collection, path, author: collection === 'third' ? author : '' };
  });
}
async function readFile(file: File) {
  if (file.size > maxRecipeBytes) {
    throw new Error('Nikon recipe exceeds size limit');
  }
  return file.arrayBuffer();
}

export async function importRecipes(
  source: FileList,
  signal: AbortSignal,
  progress: (done: number, total: number) => void,
): Promise<{ recipes: Recipe[]; failed: number }> {
  signal.throwIfAborted();
  const entries: File[] = [];
  let failed = 0;
  for (const file of source) {
    if (/\.(np3|ncp)$/i.test(file.name)) {
      if (entries.length < limit) {
        entries.push(file);
      } else {
        failed++;
      }
    }
  }

  // 按原始顺序返回，避免读取完成次序影响默认选中的配方。
  const parsed: Recipe[] = [];
  let next = 0;
  let done = 0;
  progress(0, entries.length);
  async function worker() {
    while (next < entries.length) {
      signal.throwIfAborted();
      const index = next++;
      const entry = entries[index];
      try {
        const bytes = await readFile(entry);
        signal.throwIfAborted();
        parsed[index] = parseRecipe(bytes);
      } catch {
        signal.throwIfAborted();
        failed++;
      }
      progress(++done, entries.length);
    }
  }
  await Promise.all(Array.from({ length: Math.min(entries.length, 4) }, worker));
  signal.throwIfAborted();
  return { recipes: parsed.filter(Boolean), failed };
}
