<script lang="ts">
  import { cardReorder, type MoveCard } from '#lib/utils/card-order.ts';
  import type { PersonResponseDto } from '@immich/sdk';

  interface Props {
    onMove?: MoveCard;
    pageKey?: number;
    people: PersonResponseDto[];
    hasNextPage?: boolean | undefined;
    loadNextPage: () => void;
    children?: import('svelte').Snippet<[{ person: PersonResponseDto; index: number }]>;
  }

  let { people, onMove, pageKey, hasNextPage = undefined, loadNextPage, children }: Props = $props();

  let lastPersonContainer: HTMLElement | undefined = $state();

  const intersectionObserver = new IntersectionObserver((entries) => {
    const entry = entries.find((entry) => entry.target === lastPersonContainer);
    if (entry?.isIntersecting) {
      loadNextPage();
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

<div
  use:cardReorder={onMove}
  class="grid w-full grid-cols-2 gap-1 sm:grid-cols-3 lg:grid-cols-5 xl:grid-cols-7 2xl:grid-cols-10"
>
  {#each people as person, index (person.id)}
    <div data-order-id={onMove ? person.id : undefined} draggable={!!onMove} class:cursor-grab={!!onMove}>
      {@render children?.({ person, index })}
    </div>
  {/each}
</div>
{#if hasNextPage}
  {#key pageKey ?? people.length}<div bind:this={lastPersonContainer} class="h-px"></div>{/key}
{/if}
