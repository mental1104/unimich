import { projectPanoramaSphere } from '#lib/utils/panorama-thumbnail.ts';
import { untrack } from 'svelte';
import { SvelteMap } from 'svelte/reactivity';

const cache = new SvelteMap<string, string>();
const pending = new SvelteMap<string, Promise<string>>();
const queue: (() => void)[] = [];
let active = 0;
const MAX_CACHE = 32;
const MAX_PENDING = 64;
const CONCURRENCY = 2;

/** 启动至多两个解码任务；每个任务之间让出主线程，快速滚动不会创建无界队列。 */
function drain(): void {
  while (active < CONCURRENCY && queue.length > 0) {
    active++;
    queue.shift()!();
  }
}

/** @param url 已有、同源且经过正常鉴权的缩略图地址。@returns 解码后的图片；读取失败或5秒超时拒绝。 */
function loadImage(url: string): Promise<HTMLImageElement> {
  return new Promise((resolve, reject) => {
    const image = new Image();
    const controller = new AbortController();
    const timeout = setTimeout(() => {
      controller.abort();
      image.src = '';
      reject(new Error('Panorama thumbnail loading timed out'));
    }, 5000);
    image.decoding = 'async';
    image.addEventListener(
      'load',
      () => {
        clearTimeout(timeout);
        controller.abort();
        resolve(image);
      },
      { once: true, signal: controller.signal },
    );
    image.addEventListener(
      'error',
      () => {
        clearTimeout(timeout);
        controller.abort();
        reject(new Error('Panorama thumbnail loading failed'));
      },
      { once: true, signal: controller.signal },
    );
    image.src = url;
  });
}

/** @param url 完整等距柱状缩略图URL。@returns 256像素球面WebP数据URL；画布或图片格式不支持时拒绝。 */
async function render(url: string): Promise<string> {
  const image = await loadImage(url);
  if (Math.abs(image.naturalWidth / image.naturalHeight - 2) > 0.02) throw new Error('Incomplete panorama texture');
  const source = document.createElement('canvas');
  source.width = 512;
  source.height = 256;
  const context = source.getContext('2d', { willReadFrequently: true });
  if (!context) throw new Error('Canvas is unavailable');
  context.drawImage(image, 0, 0, source.width, source.height);
  const pixels = projectPanoramaSphere(context.getImageData(0, 0, source.width, source.height));
  source.width = source.height = pixels.width;
  source.getContext('2d')!.putImageData(pixels, 0, 0);
  return source.toDataURL('image/webp', 0.85);
}

/**
@param url 带thumbhash的原有缩略图地址，不下载原片。
@param scope 当前账号或分享链接作用域，防止会话之间复用私人像素。
@returns 球面数据URL；并发合并，成功结果LRU最多32个，失败不缓存并由组件回退。
*/
function getPanoramaSphereThumbnail(url: string, scope: string): Promise<string> {
  const key = scope + ':' + url;
  const hit = cache.get(key);
  if (hit) {
    cache.delete(key);
    cache.set(key, hit);
    return Promise.resolve(hit);
  }
  const existing = pending.get(key);
  if (existing) return existing;
  if (pending.size >= MAX_PENDING) return Promise.reject(new Error('Panorama thumbnail queue is full'));
  const result = new Promise<string>((resolve, reject) => {
    queue.push(() => {
      // setTimeout让滚动和点击事件先得到处理；不为每张缩略图创建持续工作的WebGL上下文。
      setTimeout(() => {
        void render(url)
          .then(resolve)
          .catch(reject)
          .finally(() => {
            active--;
            drain();
          });
      }, 0);
    });
  })
    .then((value) => {
      cache.set(key, value);
      if (cache.size > MAX_CACHE) cache.delete(cache.keys().next().value!);
      return value;
    })
    .finally(() => pending.delete(key));
  pending.set(key, result);
  drain();
  return result;
}

/** Web球形缩略图共享调度器；缓存、在途请求和并发上限仅在当前页面进程内存中保存。 */
export const panoramaThumbnailManager = {
  /** @param url 带版本的缩略图URL。@param scope 账号/分享范围。@returns 共享渲染结果；内部缓存变化不订阅调用组件。 */
  get(url: string, scope: string): Promise<string> {
    return untrack(() => getPanoramaSphereThumbnail(url, scope));
  },
};
