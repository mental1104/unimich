import Hls from 'hls.js';

/** 查看器独占的媒体和释放入口，不把 HLS 会话或视频元素跨查看器共享。 */
export interface PanoramaVideoSource {
  readonly video: HTMLVideoElement;
  /** @returns 等待真实视频尺寸；音频占位、加载失败、关闭或十五秒未就绪时拒绝。 */
  waitForDimensions(): Promise<void>;
  dispose(): void;
}

/**
创建普通视频或自适应 HLS 媒体；生成请求仍由外层点击门禁负责。
@param source 已鉴权的播放 URL，不接受命令或本地文件路径。
@param maximumHeight 可选解码档位上限，软件视口使用较小档位以限制客户端开销。
@param onProgress 可选媒体进度回调，参数为播放秒数及是否正在播放；仅供点击后的窗口请求使用。
@returns 归调用者独占的视频与释放入口；无可用 HLS 解码器时抛错。
*/
export function createPanoramaVideoSource(
  source: string,
  maximumHeight?: number,
  onProgress?: (seconds: number, playing: boolean) => void,
): PanoramaVideoSource {
  const video = document.createElement('video');
  video.crossOrigin = 'anonymous';
  video.setAttribute('playsinline', '');
  video.preload = 'auto';
  video.muted = true;
  // iPhone 的媒体生命周期与 DOM 关联；保留一个不接收交互的内联元素供纹理读取。
  video.className = 'panorama-video-source';
  video.setAttribute('aria-hidden', 'true');
  video.tabIndex = -1;
  video.style.cssText = 'position:fixed;left:0;bottom:0;width:1px;height:1px;opacity:0;pointer-events:none';
  document.body.append(video);
  let stream: Hls | undefined;
  let disposed = false;
  const events = new AbortController();
  if (onProgress) {
    /** @returns 上报本媒体的真实时钟，不模拟播放位置，不发出网络请求。 */
    const update = () => onProgress(video.currentTime, !video.paused && !video.ended);
    for (const name of ['play', 'pause', 'timeupdate', 'ended'])
      video.addEventListener(name, update, { signal: events.signal });
  }
  /** @returns 终止分片请求并释放媒体；不修改原片或服务端缓存。 */
  const dispose = () => {
    if (disposed) return;
    disposed = true;
    events.abort();
    stream?.destroy();
    video.pause();
    video.removeAttribute('src');
    for (const source of video.querySelectorAll('source')) source.remove();
    video.load();
    video.remove();
  };
  /** @returns 只等待浏览器真正公布尺寸，不模拟元数据或帧；释放媒体时同步取消等待。 */
  const waitForDimensions = (): Promise<void> =>
    new Promise((resolve, reject) => {
      let settled = false;
      /** @param error 可选失败原因。@returns 每次等待只完成一次并移除临时事件。 */
      const finish = (error?: Error) => {
        if (settled) return;
        settled = true;
        clearTimeout(timeout);
        for (const name of ['loadeddata', 'canplay', 'resize']) video.removeEventListener(name, check);
        video.removeEventListener('error', failure);
        events.signal.removeEventListener('abort', aborted);
        if (error) reject(error);
        else resolve();
      };
      /** @returns 尺寸有效即可继续；已解码仍没有画面轨道时拒绝音频占位。 */
      const check = () => {
        if (video.videoWidth > 0 && video.videoHeight > 0) finish();
        else if (video.readyState >= video.HAVE_CURRENT_DATA) finish(new Error('Video stream has no picture'));
      };
      /** @returns 转交实际媒体加载失败，不回退原始鱼眼。 */
      const failure = () => finish(new Error('Video stream cannot be decoded'));
      /** @returns 关闭查看器后立即终止这次就绪等待。 */
      const aborted = () => finish(new Error('Video loading aborted'));
      const timeout = setTimeout(() => finish(new Error('Video dimensions timed out')), 15_000);
      for (const name of ['loadeddata', 'canplay', 'resize']) video.addEventListener(name, check);
      video.addEventListener('error', failure);
      events.signal.addEventListener('abort', aborted, { once: true });
      if (disposed) aborted();
      else if (video.error) failure();
      else {
        check();
        if (!settled && video.readyState === video.HAVE_METADATA && video.paused) {
          // iPhone 原生 HLS 可能等到播放才公布画面尺寸；静音请求真实解码，暂停状态由查看器恢复。
          video.muted = true;
          void video.play().catch(() => {
            /* 系统仍拒绝时保留有界等待，不产生未处理的 Promise。 */
          });
        }
      }
    });
  if (/\.m3u8(?:[?#]|$)/i.test(source)) {
    const nativeHls = video.canPlayType('application/vnd.apple.mpegurl');
    // Safari 使用系统 HLS；Chromium 的原生 EVENT 曾跳片，继续保留 hls.js 路径。
    if (nativeHls && navigator.vendor === 'Apple Computer, Inc.') {
      video.src = source;
    } else if (Hls.isSupported()) {
      stream = new Hls({
        startLevel: 0,
        startPosition: 0,
        lowLatencyMode: false,
        maxBufferLength: 12,
        maxMaxBufferLength: 24,
        backBufferLength: 20,
        maxBufferSize: 20 * 1024 * 1024,
        abrEwmaDefaultEstimate: 400_000,
        abrEwmaFastLive: 1,
        abrEwmaSlowLive: 3,
        abrEwmaFastVoD: 1,
        abrEwmaSlowVoD: 3,
        abrBandWidthFactor: 0.8,
        abrBandWidthUpFactor: 0.7,
        maxStarvationDelay: 2,
        maxLoadingDelay: 2,
        liveDurationInfinity: false,
      });
      const owned = stream;
      if (maximumHeight !== undefined) {
        owned.on(Hls.Events.MANIFEST_PARSED, () => {
          const allowed = owned.levels.findLastIndex((level) => level.height <= maximumHeight);
          owned.autoLevelCapping = Math.max(0, allowed);
        });
      }
      owned.on(Hls.Events.ERROR, (_event, data) => {
        if (data.fatal) video.dispatchEvent(new Event('error'));
      });
      owned.loadSource(source);
      owned.attachMedia(video);
    } else if (video.canPlayType('application/vnd.apple.mpegurl')) {
      video.src = source;
    } else {
      dispose();
      throw new Error('HLS playback is unavailable');
    }
  } else video.src = source;
  return { video, waitForDimensions, dispose };
}
