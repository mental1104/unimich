<script lang="ts">
  import { authManager } from '#lib/managers/auth-manager.svelte.ts';
  import { getAssetMediaUrl } from '#lib/utils.ts';
  import { onMount } from 'svelte';
  import { fade } from 'svelte/transition';
  import { coverCycle } from './cover-cycle.ts';

  let { albumId, name, ids, position }: { albumId: string; name: string; ids: string[]; position: number } = $props();
  let frame: HTMLDivElement;
  let visible = $state(false);
  let reduced = $state(true);
  const latest = $derived(albumId === 'latest');
  const key = $derived(`immich.explore.seen.${authManager.user.id}.${albumId}`);
  const cycle = $derived.by(() => {
    let history: string[] = [];
    try {
      const saved = JSON.parse(sessionStorage.getItem(key) ?? '[]');
      if (Array.isArray(saved)) history = saved;
    } catch {
      /* 禁用浏览器存储时仍保留本页的轮换进度。 */
    }
    const deck = coverCycle(ids, history, latest ? ids[0] : undefined);
    return { deck, first: deck.draw(), second: ids.length > 1 ? deck.draw() : undefined };
  });
  let current = $derived(cycle.first);
  let next = $derived(cycle.second);
  let ready = $state<string>();
  let failed = $derived(ids.length);
  onMount(() => {
    const motion = matchMedia('(prefers-reduced-motion: reduce)');
    const update = () => {
      reduced = motion.matches;
    };
    update();
    motion.addEventListener('change', update);
    const observer = new IntersectionObserver(([entry]) => {
      visible = entry.isIntersecting;
    });
    observer.observe(frame);
    return () => {
      observer.disconnect();
      motion.removeEventListener('change', update);
    };
  });
  function remember(id: string) {
    if (cycle.deck.history.at(-1) === id) return;
    cycle.deck.show(id);
    try {
      sessionStorage.setItem(key, JSON.stringify(cycle.deck.history));
    } catch {
      /* 存储不可用。 */
    }
  }
  // 只为当前卡片预取一张；失败的候选跳过，整轮不可用时停止重试。
  $effect(() => {
    const id = next;
    ready = undefined;
    if (!visible || reduced || !id) return;
    const image = new Image();
    const loadedNext = () => {
      ready = id;
      failed = ids.length;
    };
    const skip = () => {
      next = --failed > 0 ? cycle.deck.draw() : undefined;
    };
    image.addEventListener('load', loadedNext);
    image.addEventListener('error', skip);
    image.src = getAssetMediaUrl({ id });
    return () => {
      image.removeEventListener('load', loadedNext);
      image.removeEventListener('error', skip);
    };
  });
  let loaded = $state<string>();
  $effect(() => {
    if (visible && current && loaded === current) remember(current);
  });
  $effect(() => {
    if (!visible || reduced || ids.length < 2) return;
    const interval = latest ? 6500 : 14_000;
    const tick = () => {
      if (!document.hidden && !frame.closest('a')?.matches(':hover,:focus-within') && next && ready === next) {
        current = next;
        loaded = next;
        remember(current);
        ready = undefined;
        next = cycle.deck.draw();
      }
      timer = setTimeout(tick, interval);
    };
    let timer = setTimeout(tick, latest ? interval : 4200 + position * 1400);
    return () => clearTimeout(timer);
  });
</script>

<div bind:this={frame} class="absolute inset-0">
  {#key current}
    {#if current}
      <img
        src={getAssetMediaUrl({ id: current })}
        alt={name}
        draggable="false"
        loading="lazy"
        class="absolute inset-0 size-full object-cover"
        transition:fade={{ duration: reduced ? 0 : 900 }}
        onload={() => (loaded = current)}
      />
    {/if}
  {/key}
</div>
