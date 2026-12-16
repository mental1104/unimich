<script lang="ts">
  import { cardReorder, type MoveCard } from '#lib/utils/card-order.ts';
  import type { PersonResponseDto } from '@immich/sdk';

  interface Props {
    gridClass?: string;
    onMove?: MoveCard | undefined;
    directory?: boolean;
    pageKey?: number | undefined;
    people: PersonResponseDto[];
    hasNextPage?: boolean | undefined;
    loadNextPage?: (() => void) | undefined;
    children?: import('svelte').Snippet<[{ person: PersonResponseDto; index: number }]>;
  }

  let {
    gridClass = 'grid w-full grid-cols-[repeat(auto-fill,min(10rem,calc(50%_-_0.125rem)))] justify-around gap-1',
    people,
    directory = false,
    onMove,
    pageKey,
    hasNextPage = undefined,
    loadNextPage,
    children,
  }: Props = $props();

  let lastPersonContainer: HTMLElement | undefined = $state();

  const intersectionObserver = new IntersectionObserver((entries) => {
    const entry = entries.find((entry) => entry.target === lastPersonContainer);
    if (entry?.isIntersecting) {
      loadNextPage?.();
    }
  });

  $effect(() => {
    if (!lastPersonContainer) {
      return;
    }

    intersectionObserver.disconnect();
    intersectionObserver.observe(lastPersonContainer);
    return () => intersectionObserver.disconnect();
  });
</script>

<div use:cardReorder={onMove} class={gridClass}>
  {#each people as person, index (person.id)}
    <div data-order-id={directory || onMove ? person.id : undefined} draggable={!!onMove} class:cursor-grab={!!onMove}>
      {@render children?.({ person, index })}
    </div>
  {/each}
</div>
{#if hasNextPage}
  {#key pageKey ?? people.length}<div bind:this={lastPersonContainer} class="h-px"></div>{/key}
{/if}
