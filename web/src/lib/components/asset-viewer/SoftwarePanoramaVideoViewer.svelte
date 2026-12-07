<script lang="ts">
  import AssetViewerEvents from '#lib/components/AssetViewerEvents.svelte';
  import { SoftwarePanoramaRenderer } from '#lib/components/asset-viewer/panorama-software-renderer.ts';
  import {
    createPanoramaVideoSource,
    type PanoramaVideoSource,
  } from '#lib/components/asset-viewer/panorama-video-source.ts';
  import { onMount } from 'svelte';
  import { t } from 'svelte-i18n';

  /** 无图形上下文时仍以内部透视视口播放；不启动生成任务，不显示外部球体。 */
  interface Props {
    sourceUrl: string;
    fallbackSource: string;
    autoPlay?: boolean;
    onProgress?: (seconds: number, playing: boolean) => void;
  }
  const { sourceUrl, fallbackSource, autoPlay = false, onProgress }: Props = $props();
  let canvas: HTMLCanvasElement;
  let media: PanoramaVideoSource | undefined;
  let renderer: SoftwarePanoramaRenderer | undefined;
  let release: (() => void) | undefined;
  let stopped = false;
  let loading = $state(true);
  let failed = $state(false);
  let playing = $state(false);
  let muted = $state(true);
  let current = $state(0);
  let duration = $state(0);
  const view = $state({ yaw: 0, pitch: 0, fov: 90 });
  let pointer: { id: number; x: number; y: number } | undefined;

  /** @param seconds 非负播放秒数，未知时按零显示。@returns 紧凑的分秒时间。 */
  function time(seconds: number): string {
    const value = Number.isFinite(seconds) ? Math.max(0, Math.floor(seconds)) : 0;
    return `${Math.floor(value / 60)}:${String(value % 60).padStart(2, '0')}`;
  }

  /** @returns 明确点击时播放或暂停；异步自动播放被拒绝时保留可再次点击的控件。 */
  function togglePlay(): void {
    const video = media?.video;
    if (!video) return;
    if (video.paused)
      void video.play().catch(() => {
        playing = false;
      });
    else video.pause();
  }

  /** @returns 只改变当前媒体的静音状态，不更新账号偏好。 */
  function toggleMute(): void {
    if (media) media.video.muted = !media.video.muted;
  }

  /** @param change 水平视场角的变化度数，负数放大。@returns 限制在照片查看器同样的 15–90 度范围。 */
  function zoom(change: number): void {
    view.fov = Math.max(15, Math.min(90, view.fov + change));
  }

  /** @returns 兼容外部查看器的缩放按钮，只切换当前相机视场角。 */
  function onZoom(): void {
    view.fov = view.fov === 90 ? 45 : 90;
  }

  /** @param event 用户选择的已可用时间。@returns 只跳转媒体当前公布的范围，不请求尚未生成的分片。 */
  function seek(event: Event): void {
    const video = media?.video;
    if (video && Number.isFinite(duration))
      video.currentTime = Math.max(0, Math.min(duration, Number((event.target as HTMLInputElement).value)));
  }

  /** @param event 当前触点。@returns 单指或鼠标拖拽开始，后续事件只属于该触点。 */
  function pointerDown(event: PointerEvent): void {
    pointer = { id: event.pointerId, x: event.clientX, y: event.clientY };
    canvas.setPointerCapture(event.pointerId);
    canvas.focus();
  }

  /** @param event 当前触点位移。@returns 移动内部相机，角度始终有界。 */
  function pointerMove(event: PointerEvent): void {
    if (pointer?.id !== event.pointerId) return;
    const sensitivity = (view.fov * Math.PI) / (180 * Math.max(1, canvas.clientWidth));
    view.yaw = (view.yaw - (event.clientX - pointer.x) * sensitivity) % (2 * Math.PI);
    view.pitch = Math.max(
      -Math.PI / 2 + 0.01,
      Math.min(Math.PI / 2 - 0.01, view.pitch + (event.clientY - pointer.y) * sensitivity),
    );
    pointer = { id: event.pointerId, x: event.clientX, y: event.clientY };
  }

  /** @param event 结束或取消的触点。@returns 清理拖拽，不影响播放。 */
  function pointerUp(event: PointerEvent): void {
    if (pointer?.id === event.pointerId) pointer = undefined;
  }

  /** @param event 滚轮缩放。@returns 只改变视场角，不滚动背后的图库。 */
  function wheel(event: WheelEvent): void {
    event.preventDefault();
    zoom(event.deltaY > 0 ? 5 : -5);
  }

  /** @param event 视口键盘操作。@returns 方向键移动视角，空格播放，其他键不拦截。 */
  function keyDown(event: KeyboardEvent): void {
    switch (event.key) {
      case 'ArrowLeft': {
        view.yaw = (view.yaw - 0.1) % (2 * Math.PI);
        break;
      }
      case 'ArrowRight': {
        view.yaw = (view.yaw + 0.1) % (2 * Math.PI);
        break;
      }
      case 'ArrowUp': {
        view.pitch = Math.min(Math.PI / 2 - 0.01, view.pitch + 0.1);
        break;
      }
      case 'ArrowDown': {
        view.pitch = Math.max(-Math.PI / 2 + 0.01, view.pitch - 0.1);
        break;
      }
      case ' ': {
        togglePlay();
        break;
      }
      default: {
        return;
      }
    }
    event.preventDefault();
  }

  /** @param source 当前播放 URL。@returns 加载解码媒体，失败仅允许一次原片回退，关闭后不再更新状态。 */
  function load(source: string): void {
    release?.();
    renderer?.dispose();
    const owned = createPanoramaVideoSource(source, 480, onProgress);
    const video = owned.video;
    media = owned;
    const controller = new AbortController();
    const options = { signal: controller.signal };
    release = () => {
      controller.abort();
      owned.dispose();
    };
    renderer = new SoftwarePanoramaRenderer(canvas, video);
    /** @returns 同步当前媒体的播放状态和已公布时长。 */
    const update = () => {
      if (stopped || media !== owned) return;
      current = video.currentTime;
      duration = Number.isFinite(video.duration)
        ? video.duration
        : video.seekable.length > 0
          ? video.seekable.end(video.seekable.length - 1)
          : 0;
      playing = !video.paused;
      muted = video.muted;
    };
    /** @returns 解码失败后最多回退一次；INSV 已拼接 HLS 不回退单路鱼眼。 */
    const error = () => {
      if (stopped || media !== owned) return;
      if (source !== fallbackSource) {
        try {
          load(fallbackSource);
          return;
        } catch {
          release?.();
        }
      }
      failed = true;
      loading = false;
      release?.();
    };
    video.addEventListener('error', error, options);
    video.addEventListener(
      'loadedmetadata',
      () => {
        void owned
          .waitForDimensions()
          .then(() => {
            if (!autoPlay && media === owned) video.pause();
            update();
          })
          .catch(error);
      },
      options,
    );
    video.addEventListener(
      'loadeddata',
      () => {
        update();
        if (autoPlay) {
          video.muted = false;
          void video.play().catch(() => {
            if (stopped || media !== owned) return;
            video.muted = true;
            void video.play().catch(() => {
              playing = false;
            });
          });
        }
      },
      { ...options, once: true },
    );
    for (const name of ['play', 'pause', 'timeupdate', 'durationchange', 'volumechange', 'ended'])
      video.addEventListener(name, update, options);
  }

  onMount(() => {
    let frame = 0,
      lastDraw = -Infinity;
    try {
      load(sourceUrl);
    } catch {
      release?.();
      failed = true;
      loading = false;
    }
    /** @param now 动画时钟毫秒。@returns 最多 12 fps 绘制；不使用视频帧回调或 WebGL。 */
    const draw = (now: number) => {
      if (stopped) return;
      if (!failed && now - lastDraw >= 1000 / 12) {
        try {
          if (renderer?.draw(view)) loading = false;
        } catch {
          failed = true;
          loading = false;
          release?.();
        }
        lastDraw = now;
      }
      frame = requestAnimationFrame(draw);
    };
    frame = requestAnimationFrame(draw);
    return () => {
      stopped = true;
      cancelAnimationFrame(frame);
      release?.();
      renderer?.dispose();
    };
  });
</script>

<AssetViewerEvents {onZoom} />
<div class="relative size-full bg-black text-white">
  <canvas
    bind:this={canvas}
    class="panorama-software-canvas size-full touch-none cursor-grab active:cursor-grabbing"
    aria-label={$t('panorama')}
    tabindex="0"
    onpointerdown={pointerDown}
    onpointermove={pointerMove}
    onpointerup={pointerUp}
    onpointercancel={pointerUp}
    onwheel={wheel}
    onkeydown={keyDown}
  ></canvas>
  <p class="pointer-events-none absolute top-20 left-4 rounded bg-black/70 px-3 py-2 text-sm">
    {$t('panorama_compatibility_mode')}
  </p>
  {#if failed}
    <p role="alert" class="absolute inset-0 flex items-center justify-center bg-black/70">
      {$t('errors.unable_to_play_video')}
    </p>
  {:else if loading}
    <p role="status" class="pointer-events-none absolute inset-0 flex items-center justify-center">{$t('loading')}</p>
  {/if}
  <div class="absolute right-0 bottom-0 left-0 flex items-center gap-3 bg-black/70 p-3">
    <button type="button" onclick={togglePlay} aria-label={playing ? $t('pause') : $t('play')}
      >{playing ? 'Ⅱ' : '▶'}</button
    >
    <button type="button" onclick={toggleMute}>{muted ? $t('media_chrome.unmute') : $t('media_chrome.mute')}</button>
    <span class="panorama-software-time whitespace-nowrap">{time(current)} / {time(duration)}</span>
    <input
      type="range"
      class="min-w-0 flex-1"
      aria-label={$t('media_chrome.playback_time')}
      min="0"
      max={Math.max(0, duration)}
      step="0.1"
      value={current}
      oninput={seek}
    />
    <button type="button" onclick={() => zoom(10)} aria-label={$t('pipeline.zoom_out')}>−</button>
    <button type="button" onclick={() => zoom(-10)} aria-label={$t('pipeline.zoom_in')}>+</button>
  </div>
</div>
