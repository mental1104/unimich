<script lang="ts">
  import { combine, type PlaceChoice } from '#lib/utils/offline-places.ts';
  import { t } from 'svelte-i18n';

  let { place, showRadius = true }: { place: PlaceChoice; showRadius?: boolean } = $props();
  const note = $derived(
    place.kind === 'county' ? $t('geo_county_center') : place.kind === 'personal' ? $t('geo_personal') : '',
  );
</script>

<span class="min-w-0 flex-1 text-start">
  <span class="block truncate font-medium" title={place.title}>{place.title}</span>
  <span class="block truncate text-xs opacity-70" title={combine(place.subtitle, note)}
    >{combine(place.subtitle, note)}</span
  >
</span>
{#if showRadius}
  <span class="shrink-0 text-xs text-primary dark:text-immich-dark-primary"
    >{$t('geo_search_nearby', { values: { radius: place.radius } })}</span
  >
{/if}
