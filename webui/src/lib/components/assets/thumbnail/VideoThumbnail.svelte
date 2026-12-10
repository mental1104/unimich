<script lang="ts">
  import { cleanClass } from '#lib';
  import { authManager } from '#lib/managers/auth-manager.svelte.ts';
  import { getAssetHlsSessionUrl } from '#lib/utils.ts';
  import { Icon, LoadingSpinner } from '@immich/ui';
  import { mdiAlertCircleOutline, mdiPauseCircleOutline, mdiPlayCircleOutline } from '@mdi/js';
  import 'hls-video-element';
  import type HlsVideoElement from 'hls-video-element';
  import Hls, { type HlsConfig } from 'hls.js';
  import { Duration } from 'luxon';
  import type { ClassValue } from 'svelte/elements';

  interface Props {
    url: string;
    hlsUrl?: string;
    hlsAssetId?: string;
    durationInSeconds?: number;
    enablePlayback?: boolean;
    playbackOnIconHover?: boolean;
    showTime?: boolean;
    curve?: boolean;
    playIcon?: string;
    pauseIcon?: string;
    class?: ClassValue;
  }

  let {
    url,
    hlsUrl,
    hlsAssetId,
    durationInSeconds = 0,
    enablePlayback = $bindable(false),
    playbackOnIconHover = false,
    showTime = true,
    curve = false,
    playIcon = mdiPlayCircleOutline,
    pauseIcon = mdiPauseCircleOutline,
    class: className,
  }: Props = $props();

  let remainingSeconds = $state(durationInSeconds);
  let loading = $state(true);
  let error = $state(false);
  let player: HTMLVideoElement | undefined = $state();
  let hlsPlayer: HlsVideoElement | undefined = $state();
  let activeSession: { assetId: string; id: string } | undefined;
  const sessionIdRegex = /\/video\/stream\/([0-9a-f-]{36})\//;
  const hlsConfig: Partial<HlsConfig> = {
    // 悬浮只需短小预览；限制前后缓冲，避免弱网持续预取挤占下一张。
    startLevel: 0,
    maxBufferLength: 3,
    maxMaxBufferLength: 5,
    backBufferLength: 0,
    xhrSetup: (xhr, url) => {
      const authenticatedUrl = new URL(url, location.origin);
      for (const [key, value] of Object.entries(authManager.params)) {
        if (value) {
          authenticatedUrl.searchParams.set(key, value as string);
        }
      }
      xhr.open('GET', authenticatedUrl.href);
    },
  };

  const releaseSession = () => {
    const session = activeSession;
    activeSession = undefined;
    if (session) {
      void fetch(getAssetHlsSessionUrl(session.assetId, session.id), { method: 'DELETE' }).catch(() =>
        console.warn('Failed to release HLS thumbnail session', session),
      );
    }
  };

  $effect(() => {
    if (enablePlayback) {
      // 请求低码率预览不再依赖额外元数据或原片；每次进入只重置可见加载状态。
      loading = true;
      error = false;
    }
  });

  $effect(() => {
    if (!enablePlayback || !hlsUrl || !hlsAssetId || !hlsPlayer) {
      return;
    }
    const element = hlsPlayer;
    const assetId = hlsAssetId;
    let disposed = false;
    element.config = hlsConfig;
    element.src = hlsUrl;
    queueMicrotask(() => {
      // 快速移出后不能再为旧元素注册回调或污染下一段预览的租约。
      if (disposed) {
        return;
      }
      const api = element.api;
      if (!api) {
        return;
      }
      api.autoLevelCapping = 0;
      api.on(Hls.Events.MANIFEST_PARSED, () => {
        if (disposed || hlsPlayer !== element) {
          return;
        }
        const id = api.levels[0]?.url[0]?.match(sessionIdRegex)?.[1];
        if (id) {
          activeSession = { assetId, id };
        }
      });
    });
    return () => {
      disposed = true;
      element.pause();
      element.removeAttribute('src');
      element.load();
      releaseSession();
    };
  });

  $effect(() => {
    if (!enablePlayback) {
      remainingSeconds = durationInSeconds;
      return;
    }
    if (!player) {
      return;
    }
    const video = player;
    return () => {
      video.pause();
      video.removeAttribute('src');
      video.load();
    };
  });
  const onMouseEnter = () => {
    if (playbackOnIconHover) {
      enablePlayback = true;
    }
  };

  const onMouseLeave = () => {
    if (playbackOnIconHover) {
      enablePlayback = false;
    }
  };
</script>

{#if enablePlayback && hlsUrl}
  <hls-video
    bind:this={hlsPlayer}
    class={cleanClass('h-full w-full object-cover', className)}
    class:rounded-xl={curve}
    muted
    autoplay
    loop
    onplaying={() => {
      loading = false;
      error = false;
    }}
    onerror={() => {
      error = true;
      loading = false;
    }}
    ontimeupdate={(event: Event) => {
      const video = event.currentTarget as HlsVideoElement;
      const remaining = video.duration - video.currentTime;
      remainingSeconds = Math.min(Math.ceil(Number.isNaN(remaining) ? Infinity : remaining), durationInSeconds);
    }}
  ></hls-video>
{:else if enablePlayback}
  <video
    bind:this={player}
    class={cleanClass('h-full w-full object-cover', className)}
    class:rounded-xl={curve}
    muted
    autoplay
    loop
    src={url}
    onplay={() => {
      loading = false;
      error = false;
    }}
    onerror={() => {
      if (!player?.src) {
        // Do not show error when the URL is empty.
        return;
      }
      error = true;
      loading = false;
    }}
    ontimeupdate={({ currentTarget }) => {
      const remaining = currentTarget.duration - currentTarget.currentTime;
      remainingSeconds = Math.min(Math.ceil(Number.isNaN(remaining) ? Infinity : remaining), durationInSeconds);
    }}
  ></video>
{/if}

<div
  class="@container absolute inset-x-0 top-0 flex place-items-center justify-end gap-1 text-xs font-medium text-white text-shadow-[1px_1px_6px_rgb(0_0_0)]"
>
  {#if showTime}
    <span class="hidden pt-2 tabular-nums @min-[100px]:inline">
      {#if remainingSeconds < 60}
        {Duration.fromObject({ seconds: remainingSeconds }).toFormat('m:ss')}
      {:else if remainingSeconds < 3600}
        {Duration.fromObject({ seconds: remainingSeconds }).toFormat('mm:ss')}
      {:else}
        {Duration.fromObject({ seconds: remainingSeconds }).toFormat('h:mm:ss')}
      {/if}
    </span>
  {/if}

  <!-- svelte-ignore a11y_no_static_element_interactions -->
  <span
    class="pe-2 pt-2 drop-shadow-[1px_1px_6px_rgb(0_0_0)] @max-[99px]:scale-75 @max-[99px]:pe-1 @max-[99px]:pt-1"
    onmouseenter={onMouseEnter}
    onmouseleave={onMouseLeave}
  >
    {#if enablePlayback}
      {#if loading}
        <LoadingSpinner size="large" />
      {:else if error}
        <Icon icon={mdiAlertCircleOutline} size="24" class="text-red-600" />
      {:else}
        <Icon icon={pauseIcon} size="24" />
      {/if}
    {:else}
      <Icon icon={playIcon} size="24" />
    {/if}
  </span>
</div>
