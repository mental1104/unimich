<script lang="ts">
  import { authManager } from '#lib/managers/auth-manager.svelte.ts';
  import { queryClient } from '#lib/queries/client.ts';
  import { getAssetMediaUrl } from '#lib/utils.ts';
  import { AssetTypeEnum, AssetVisibility, searchRandom } from '@immich/sdk';
  import { createQuery } from '@tanstack/svelte-query';
  import { onMount } from 'svelte';

  let {
    albumId,
    name,
    first,
    position,
  }: { albumId: string; name: string; first: string | null | undefined; position: number } = $props();
  let frame: HTMLDivElement;
  let visible = $state(false);
  let reduced = $state(true);
  let ratio = $state(1);
  onMount(() => {
    const motion = matchMedia('(prefers-reduced-motion: reduce)');
    const update = () => {
      reduced = motion.matches;
    };
    update();
    motion.addEventListener('change', update);
    const observer = new IntersectionObserver(([entry]) => {
      visible = entry.isIntersecting;
      if (visible && entry.boundingClientRect.height)
        ratio = entry.boundingClientRect.width / entry.boundingClientRect.height;
    });
    observer.observe(frame);
    return () => {
      observer.disconnect();
      motion.removeEventListener('change', update);
    };
  });

  // 只在卡片进入视口时抽样。按实际裁切比例选图，切换时不再请求搜索接口。
  const sample = createQuery(
    () => ({
      queryKey: ['explore-theme-sample', authManager.user.id, albumId],
      enabled: visible && !reduced,
      staleTime: 5 * 60_000,
      retry: false,
      queryFn: ({ signal }) =>
        searchRandom(
          {
            randomSearchDto: {
              size: 12,
              filter: {
                albumIds: { any: [albumId] },
                type: { eq: AssetTypeEnum.Image },
                visibility: { eq: AssetVisibility.Timeline },
                trashedAt: { eq: null },
              },
            },
          },
          { signal },
        ),
    }),
    () => queryClient,
  );
  const photos = $derived.by(() => {
    const ids = first ? [first] : [];
    const candidates = (sample.data ?? [])
      .map(({ id, width, height }) => ({
        id,
        crop: width && height ? Math.abs(Math.log(width / height / ratio)) : Infinity,
      }))
      .sort((a, b) => a.crop - b.crop);
    for (const { id } of candidates) {
      if (!ids.includes(id)) ids.push(id);
      if (ids.length === 4) break;
    }
    return ids;
  });
  let current = $derived(photos[0]);
  let loaded = $state<string[]>([]);
  $effect(() => {
    const ids = photos;
    if (!visible || reduced || ids.length < 2) return;
    // 首次切换按卡片顺序错开，悬停或键盘聚焦只暂停当前卡片。
    const advance = () => {
      if (document.hidden || frame.closest('a')?.matches(':hover,:focus-within')) return;
      const start = ids.indexOf(current);
      for (let step = 1; step < ids.length; step++) {
        const next = ids[(start + step) % ids.length];
        if (loaded.includes(next)) {
          current = next;
          break;
        }
      }
    };
    const tick = () => {
      advance();
      timer = setTimeout(tick, 14_000);
    };
    let timer = setTimeout(tick, 4200 + position * 1400);
    return () => clearTimeout(timer);
  });
</script>

<div bind:this={frame} class="absolute inset-0">
  {#each photos as id, index (id)}
    {#if index === 0 || (!reduced && (visible || loaded.includes(id)))}
      <img
        src={getAssetMediaUrl({ id })}
        alt={name}
        draggable="false"
        loading="lazy"
        aria-hidden={id !== (reduced ? photos[0] : current)}
        class="absolute inset-0 size-full object-cover motion-safe:transition-opacity motion-safe:duration-1000"
        class:opacity-0={id !== (reduced ? photos[0] : current)}
        onload={() => {
          if (!loaded.includes(id)) loaded.push(id);
        }}
        onerror={() => {
          loaded = loaded.filter((value) => value !== id);
          if (current === id && loaded.length > 0) current = loaded[0];
        }}
      />
    {/if}
  {/each}
</div>
