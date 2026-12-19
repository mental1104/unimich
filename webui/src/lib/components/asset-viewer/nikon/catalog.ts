import { maxRecipeBytes, parseRecipe, type Recipe } from './recipe.ts';

const repository = 'shouryan01/Nikon-Recipes';
const revision = 'e3b71fb9f34437fdf7a4ac7a080303003217f9f2';
const limit = 400;

// 即使响应没有 Content-Length，也不能把任意大小的内容载入浏览器内存。
async function download(url: string, maximum: number, signal: AbortSignal) {
  const response = await fetch(url, {
    credentials: 'omit',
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

// 仅读取固定版本的两个公开目录，不跟随树中提供的 URL。
async function githubCatalog(signal: AbortSignal) {
  const index = await download(
    `https://api.github.com/repos/${repository}/git/trees/${revision}?recursive=1`,
    256 * 1024,
    signal,
  );
  const data = JSON.parse(new TextDecoder().decode(index));
  if (data?.sha !== revision || data.truncated !== false || !Array.isArray(data.tree)) {
    throw new Error('Invalid Nikon recipe catalog');
  }
  const urls: string[] = [];
  for (const item of data.tree) {
    if (
      item?.type !== 'blob' ||
      typeof item.path !== 'string' ||
      !/^(Nikon Creators|Color Grading)\/[\w .&-]+\.NP3$/.test(item.path)
    ) {
      continue;
    }
    const path = (item.path as string)
      .split('/')
      .map((segment) => encodeURIComponent(segment))
      .join('/');
    urls.push(`https://raw.githubusercontent.com/${repository}/${revision}/${path}`);
  }
  if (urls.length === 0 || urls.length > limit) {
    throw new Error('Invalid Nikon recipe count');
  }
  return urls;
}

async function readFile(file: File) {
  if (file.size > maxRecipeBytes) {
    throw new Error('Nikon recipe exceeds size limit');
  }
  return file.arrayBuffer();
}

export async function importRecipes(
  source: FileList | 'github',
  signal: AbortSignal,
  progress: (done: number, total: number) => void,
): Promise<{ recipes: Recipe[]; failed: number }> {
  signal.throwIfAborted();
  const entries: (File | string)[] = [];
  let failed = 0;
  if (source === 'github') {
    entries.push(...(await githubCatalog(signal)));
  } else {
    for (const file of source) {
      if (/\.(np3|ncp)$/i.test(file.name)) {
        if (entries.length < limit) {
          entries.push(file);
        } else {
          failed++;
        }
      }
    }
  }

  // 按原始顺序返回，避免下载完成次序影响默认选中的配方。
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
        const bytes = typeof entry === 'string' ? await download(entry, maxRecipeBytes, signal) : await readFile(entry);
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
