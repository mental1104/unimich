<script lang="ts">
  import UserPageLayout from '#lib/components/layouts/UserPageLayout.svelte';
  import NearbyPlace from '#lib/components/shared-components/search-bar/NearbyPlace.svelte';
  import SearchBar from '#lib/elements/SearchBar.svelte';
  import { offlinePlaces } from '#lib/managers/offline-places.svelte.ts';
  import { Route } from '#lib/route.ts';
  import { locale, placesViewSettings } from '#lib/stores/preferences.store.ts';
  import { searchCircle, type PlaceChoice } from '#lib/utils/offline-places.ts';
  import type { AssetResponseDto, SearchFilter } from '@immich/sdk';
  import { onMount } from 'svelte';
  import { t } from 'svelte-i18n';
  import type { PageData } from './$types';
  import PlacesControls from './PlacesControls.svelte';
  import Places from './PlacesList.svelte';

  interface Props {
    data: PageData;
  }

  let { data }: Props = $props();

  type AssetWithCity = AssetResponseDto & {
    exifInfo: {
      city: string;
    };
  };

  let searchQuery = $state('');
  let searchResultCount = $state(0);
  let placesGroups: string[] = $state([]);

  let places = $derived(data.items.filter((item): item is AssetWithCity => !!item.exifInfo?.city));
  const nearby = $derived(offlinePlaces.search(searchQuery));
  let countVisiblePlaces = $derived(searchQuery ? searchResultCount + nearby.length : places.length);
  onMount(() => {
    void offlinePlaces.load();
  });
  function nearbyLink(place: PlaceChoice) {
    // 城市封面不能代表整座城市，按附近查找始终使用独立的坐标筛选。
    const filter: SearchFilter = {};
    Object.assign(filter, { forkGeo: { within: searchCircle(place) } });
    return Route.search({ filter });
  }

  let innerHeight: number = $state(0);
</script>

<svelte:window bind:innerHeight />

<UserPageLayout
  title={$t('places')}
  description={countVisiblePlaces === 0 && !searchQuery ? undefined : `(${countVisiblePlaces.toLocaleString($locale)})`}
>
  {#snippet buttons()}
    <div class="flex place-items-center gap-2">
      <PlacesControls {placesGroups} bind:searchQuery />
    </div>
  {/snippet}

  <div class="mb-3 md:hidden">
    <SearchBar placeholder={$t('search_places')} bind:name={searchQuery} showLoadingSpinner={false} />
  </div>
  {#if nearby.length}
    <div class="mb-5 grid gap-2 lg:grid-cols-2" data-testid="places-nearby">
      {#each nearby as place, index (index)}
        <a
          href={nearbyLink(place)}
          class="flex items-center gap-3 rounded-xl bg-light-100 px-3 py-2 text-sm hover:bg-light-200 dark:bg-dark-700 dark:hover:bg-dark-600"
          ><NearbyPlace {place} /></a
        >
      {/each}
    </div>
  {/if}
  {#if places.length || nearby.length === 0}
    <Places
      {places}
      userSettings={$placesViewSettings}
      {searchQuery}
      bind:searchResultCount
      bind:placesGroupIds={placesGroups}
    />
  {/if}
</UserPageLayout>
