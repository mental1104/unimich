<script module lang="ts">
  import { defaultRatings as initialRatings } from '#lib/utils/browse-ratings.ts';

  export const defaultRatings = initialRatings;
  const options = [5, 4, 3, 2, 1, null];
  export function selectedRatings(ratings: (number | null)[]) {
    return ratings.length === options.length ? undefined : ratings;
  }
</script>

<script lang="ts">
  import { t } from 'svelte-i18n';

  let { ratings, onchange }: { ratings: (number | null)[]; onchange: (next: (number | null)[]) => void } = $props();
  const all = $derived(!selectedRatings(ratings));
  function toggle(rating: number | null) {
    onchange(ratings.includes(rating) ? ratings.filter((value) => value !== rating) : [...ratings, rating]);
  }
</script>

<div
  role="group"
  aria-label={$t('rating')}
  class="flex shrink-0 items-center gap-0.5 rounded-full bg-gray-100 p-1 text-xs sm:gap-1 sm:text-sm dark:bg-gray-800"
>
  {#each options as rating (rating)}
    {const active = ratings.includes(rating)}
    <button
      type="button"
      class="h-8 min-w-7 rounded-full px-1 font-medium hover:bg-immich-primary/10 aria-pressed:bg-immich-primary aria-pressed:text-white sm:px-3 dark:aria-pressed:bg-immich-dark-primary dark:aria-pressed:text-immich-dark-bg"
      aria-pressed={active}
      disabled={active && ratings.length === 1}
      onclick={() => toggle(rating)}
    >
      {#if rating === null}
        {$t('rating_count', { values: { count: 0 } })}
      {:else}
        <span aria-hidden="true">{rating}★</span>
        <span class="sr-only">{$t('rating_count', { values: { count: rating } })}</span>
      {/if}
    </button>
  {/each}
  <button
    type="button"
    class="h-8 rounded-full px-1.5 font-medium text-immich-primary hover:underline sm:px-3 dark:text-immich-dark-primary"
    onclick={() => onchange(all ? defaultRatings : options)}
  >
    {all ? $t('reset') : $t('all')}
  </button>
</div>
