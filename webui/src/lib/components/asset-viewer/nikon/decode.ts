// 输入缓冲区转移到一次性 Worker，关闭编辑器时可直接中止 WASM 并释放堆。
export async function decodeNef(bytes: ArrayBuffer, signal: AbortSignal, enhanced = true): Promise<ImageData> {
  signal.throwIfAborted();
  if (bytes.byteLength < 8 || bytes.byteLength > 160 * 1024 * 1024) {
    throw new Error('Invalid NEF size');
  }

  const stop = AbortSignal.any([signal, AbortSignal.timeout(90_000)]);
  const worker = new Worker(new URL('decode.worker.ts', import.meta.url), { type: 'module' });
  let abort: () => void;
  const result = new Promise<ImageData>((resolve, reject) => {
    abort = () => reject(stop.reason);
    stop.addEventListener('abort', abort, { once: true });
    worker.addEventListener('message', ({ data }: MessageEvent<ImageData | string>) => {
      if (typeof data === 'string') {
        reject(new Error(data));
      } else {
        resolve(data);
      }
    });
    worker.addEventListener('error', () => reject(new Error('NEF worker failed')));
    worker.addEventListener('messageerror', () => reject(new Error('Invalid NEF worker response')));
    worker.postMessage({ bytes, enhanced }, [bytes]);
  });
  try {
    return await result;
  } finally {
    worker.terminate();
    stop.removeEventListener('abort', abort!);
  }
}
