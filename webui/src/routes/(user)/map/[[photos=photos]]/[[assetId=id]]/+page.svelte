<script lang="ts">
  import RatingFilter from '#lib/components/album-page/RatingFilter.svelte';
  import UserPageLayout from '#lib/components/layouts/UserPageLayout.svelte';
  import type { MapMode, SelectionBBox } from '#lib/components/shared-components/map/types.ts';
  import { timeToLoadTheMap } from '#lib/constants.ts';
  import Portal from '#lib/elements/Portal.svelte';
  import { assetViewerManager } from '#lib/managers/asset-viewer-manager.svelte.ts';
  import { createPreloadedQuery } from '#lib/queries/client.ts';
  import { getUserConfigQuery } from '#lib/queries/config-user.query.ts';
  import { Route } from '#lib/route.ts';
  import { mapSettings } from '#lib/stores/preferences.store.ts';
  import { handlePromiseError } from '#lib/utils.ts';
  import { delay } from '#lib/utils/asset-utils.ts';
  import { browsePreferences } from '#lib/utils/browse-preferences.ts';
  import { encodeRatings } from '#lib/utils/browse-ratings.ts';
  import { navigate } from '#lib/utils/navigation.ts';
  import { LoadingSpinner } from '@immich/ui';
  import { onDestroy } from 'svelte';
  import { goto } from '$app/navigation';
  import { page } from '$app/state';
  import type { PageData } from './$types';
  import MapTimelinePanel from './MapTimelinePanel.svelte';

  const query = createPreloadedQuery(getUserConfigQuery);
  const config = $derived(query.data);

  interface Props {
    data: PageData;
  }

  let { data }: Props = $props();
  // 仅在进入页面时读取定位链接。地图移动也会更新 hash，筛选或补位置后保留当前模式。
  let mode = $state<MapMode>(page.url.hash ? 'photos' : 'city');
  let selectedClusterIds = $state.raw(new Set<string>());
  let city = $state<string>();
  let selectedClusterBBox = $state.raw<SelectionBBox>();
  const preferences = $derived(browsePreferences('map'));
  let ratings = $derived(preferences.ratings());
  let isTimelinePanelVisible = $state(false);
  let fillingLocations = $state(false);

  let reopenPanel = $state(false);

  function closeTimelinePanel() {
    reopenPanel = false;
    isTimelinePanelVisible = false;
    selectedClusterBBox = undefined;
    selectedClusterIds = new Set();
  }

  onDestroy(() => {
    assetViewerManager.showAssetViewer(false);
  });

  $effect(() => {
    if (!config.map.enabled) {
      handlePromiseError(goto(Route.photos()));
    }
  });

  async function onViewAssets(assetIds: string[]) {
    await assetViewerManager.setAssetId(assetIds[0]);
    closeTimelinePanel();
  }

  function onClusterSelect(assetIds: string[], bbox: SelectionBBox, name?: string) {
    city = name;
    selectedClusterIds = new Set(assetIds);
    selectedClusterBBox = bbox;
    isTimelinePanelVisible = true;
    assetViewerManager.showAssetViewer(false);
    handlePromiseError(navigate({ targetRoute: 'current', assetId: null }));
  }
</script>

{#if config.map.enabled}
  {#snippet ratingButtons()}
    <RatingFilter
      {ratings}
      onchange={(next) => {
        const wasOpen = isTimelinePanelVisible || reopenPanel;
        closeTimelinePanel();
        reopenPanel = wasOpen;
        ratings = preferences.saveRatings(next);
      }}
    />
  {/snippet}
  <UserPageLayout buttons={fillingLocations ? undefined : ratingButtons}>
    <h1 class="sr-only">{data.meta.title}</h1>
    <div class="relative isolate -m-2 flex h-[calc(100%+1rem)] flex-col sm:flex-row">
      {#if fillingLocations}
        {#await import('#lib/components/shared-components/map/geo-fill/GeoFill.svelte')}
          <div class="grid size-full place-items-center"><LoadingSpinner /></div>
        {:then { default: GeoFill }}
          <GeoFill onClose={() => (fillingLocations = false)} />
        {/await}
      {:else}
        <div class={['min-h-0', isTimelinePanelVisible ? 'h-1/2 w-full sm:h-full sm:w-2/3' : 'size-full']}>
          {#await import('#lib/components/shared-components/map/Map.svelte')}
            {#await delay(timeToLoadTheMap) then}
              <!-- show the loading spinner only if loading the map takes too much time -->
              <div class="flex size-full items-center justify-center">
                <LoadingSpinner />
              </div>
            {/await}
          {:then { default: Map }}
            {#key ratings}<Map
                bind:mode
                ratings={encodeRatings(ratings)}
                hash
                onSelect={onViewAssets}
                {onClusterSelect}
                onViewportClose={closeTimelinePanel}
                onGeoFill={() => {
                  closeTimelinePanel();
                  fillingLocations = true;
                }}
                viewportGridActive={isTimelinePanelVisible}
                autoOpenPanel={reopenPanel || $mapSettings.showAssetPanel}
              />{/key}
          {/await}
        </div>

        {#if isTimelinePanelVisible && selectedClusterBBox}
          <div class="h-1/2 min-h-0 w-full bg-immich-bg px-3 pt-2 shadow-lg sm:h-full sm:w-1/3 dark:bg-immich-dark-bg">
            <MapTimelinePanel
              ratings={encodeRatings(ratings)}
              bbox={selectedClusterBBox}
              {selectedClusterIds}
              {city}
              assetCount={selectedClusterIds.size}
              onClose={closeTimelinePanel}
            />
          </div>
        {/if}
      {/if}
    </div>
  </UserPageLayout>
  <Portal target="body">
    {#if assetViewerManager.isViewing && !isTimelinePanelVisible}
      {#await import('#lib/components/asset-viewer/AssetViewer.svelte') then { default: AssetViewer }}
        <AssetViewer
          cursor={{ current: assetViewerManager.asset! }}
          showNavigation={false}
          onClose={() => {
            assetViewerManager.showAssetViewer(false);
            handlePromiseError(navigate({ targetRoute: 'current', assetId: null }));
          }}
          isShared={false}
        />
      {/await}
    {/if}
  </Portal>
{/if}
