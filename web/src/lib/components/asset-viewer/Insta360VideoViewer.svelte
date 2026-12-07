<script lang="ts">
  import VideoPanoramaViewer from '#lib/components/asset-viewer/VideoPanoramaViewer.svelte';
  import { getAssetMediaUrl, getAssetPlaybackUrl } from '#lib/utils.ts';
  import { getBaseUrl, type AssetResponseDto } from '@immich/sdk';
  import { Icon, LoadingSpinner } from '@immich/ui';
  import { mdiPlay } from '@mdi/js';
  import { onDestroy } from 'svelte';
  import { t } from 'svelte-i18n';

  /** 原始 INSV 的显式播放门禁；组件挂载只显示封面，不创建视频或请求生成接口。 */
  interface Props {
    asset: AssetResponseDto;
    onVideoStarted?: () => void;
  }
  let { asset, onVideoStarted }: Props = $props();
  let previewState = $state<'idle' | 'processing' | 'ready' | 'failed'>('idle');
  let busy = $state(false);
  let request: AbortController | undefined;
  let timer: ReturnType<typeof setTimeout> | undefined;
  let progress = { seconds: 0, playing: false };
  let generationFailed = $state(false);

  /** @param seconds 解码器实际播放位置。@param playing 是否正在播放。@returns 保存下一窗口的需求，不因封面或暂停发起生成。 */
  function onProgress(seconds: number, playing: boolean): void {
    progress = { seconds, playing };
  }

  /** @param controller 当前点击的生命周期。@param milliseconds 有界等待毫秒。@returns 到期或关闭页面时结束，不遗留悬挂定时器。 */
  function wait(controller: AbortController, milliseconds: number): Promise<void> {
    return new Promise((resolve) => {
      /** @returns 清理同一次等待的定时器和取消监听。 */
      const finish = () => {
        clearTimeout(timer);
        controller.signal.removeEventListener('abort', finish);
        resolve();
      };
      timer = setTimeout(finish, milliseconds);
      controller.signal.addEventListener('abort', finish, { once: true });
      if (controller.signal.aborted) finish();
    });
  }

  /** @param controller 点击后已启动的生命周期。@returns 仅在播放中续订前方窗口，关闭或暂停后不申请后续批次；网络连续失败三次即停止。 */
  async function followPlayback(controller: AbortController): Promise<void> {
    let failures = 0;
    while (!controller.signal.aborted) {
      await wait(controller, 2000);
      if (controller.signal.aborted) return;
      if (!progress.playing) continue;
      try {
        const response = await fetch(endpoint(), {
          method: 'POST',
          signal: controller.signal,
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ positionSeconds: progress.seconds }),
        });
        if (response.status === 503) continue;
        if (!response.ok) throw new Error('Panorama window unavailable');
        const result = await response.json();
        if (result.state === 'failed') throw new Error('Panorama window failed');
        failures = 0;
        if (result.complete) return;
      } catch {
        if (controller.signal.aborted) return;
        if (++failures >= 3) {
          generationFailed = true;
          return;
        }
      }
    }
  }

  /** @param suffix 可选 HLS 清单路径。@returns 保留应用基路径与共享链接凭据的同源地址。 */
  function endpoint(suffix = ''): string {
    const query = getAssetPlaybackUrl({ id: asset.id }).split('?', 2)[1];
    return `${getBaseUrl()}/fork/insta360-preview/${asset.id}/stream${suffix}${query ? '?' + query : ''}`;
  }

  /**
  只有点击播放或失败后的重试调用；轮询 GET 不会启动新任务，切换资产时中止网络轮询。
  @returns 首批分片就绪后挂载自适应播放器，不等待整段生成；错误保留显式重试入口。
  */
  async function play(): Promise<void> {
    if (previewState === 'processing') return;
    request?.abort();
    const controller = new AbortController();
    request = controller;
    previewState = 'processing';
    busy = false;
    generationFailed = false;
    progress = { seconds: 0, playing: false };
    const deadline = Date.now() + 60_000;
    try {
      let method = 'POST';
      while (!controller.signal.aborted) {
        const response = await fetch(endpoint(), {
          method,
          signal: controller.signal,
          ...(method === 'POST' && {
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify({ positionSeconds: 0 }),
          }),
        });
        if (response.status === 503 && Date.now() < deadline) {
          busy = true;
          method = 'POST';
          await wait(controller, 1000);
          continue;
        }
        if (!response.ok) {
          busy = response.status === 503;
          throw new Error('Panorama preview unavailable');
        }
        const result = await response.json();
        busy = false;
        if (result.state === 'ready') {
          previewState = 'ready';
          onVideoStarted?.();
          if (!result.complete) void followPlayback(controller);
          return;
        }
        if (result.state !== 'processing') throw new Error('Panorama preview failed');
        method = 'GET';
        if (Date.now() >= deadline) throw new Error('Panorama preparation timed out');
        await wait(controller, 500);
      }
    } catch {
      if (!controller.signal.aborted) previewState = 'failed';
    }
  }

  /** 关闭页面停止等待和窗口续订；正在执行的有界批次完成后释放资源，已提交缓存可复用。 */
  onDestroy(() => {
    request?.abort();
    clearTimeout(timer);
  });
</script>

{#if previewState === 'ready'}
  <div class="relative size-full">
    <VideoPanoramaViewer {asset} sourceUrl={endpoint('/master.m3u8')} {onProgress} autoPlay />
    {#if generationFailed}<p role="alert" class="absolute top-20 left-4 rounded bg-black/70 p-3 text-white">
        {$t('errors.unable_to_play_video')}
      </p>{/if}
  </div>
{:else}
  <div class="relative flex size-full items-center justify-center bg-black">
    <img src={getAssetMediaUrl({ id: asset.id })} alt="" class="absolute size-full object-contain" />
    <div class="z-10 flex max-w-lg flex-col items-center gap-4 rounded-xl bg-black/70 p-6 text-center text-white">
      {#if previewState === 'processing'}
        <LoadingSpinner />
        <p role="status">{$t(busy ? 'panorama_waiting_stream' : 'panorama_preparing_stream')}</p>
      {:else}
        {#if previewState === 'failed'}
          <p role="alert">{busy ? $t('panorama_prepare_busy') : $t('errors.unable_to_play_video')}</p>
        {/if}
        <button
          type="button"
          class="rounded-full bg-white/20 p-5 hover:bg-white/30"
          aria-label={$t('play')}
          onclick={play}
        >
          <Icon icon={mdiPlay} size="48" />
        </button>
      {/if}
    </div>
  </div>
{/if}
