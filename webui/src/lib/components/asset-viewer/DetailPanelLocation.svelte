<script lang="ts">
  import PersonalPlaceButton from '#lib/components/shared-components/map/PersonalPlaceButton.svelte';
  import { timeToLoadTheMap } from '#lib/constants.ts';
  import { assetViewerManager } from '#lib/managers/asset-viewer-manager.svelte.ts';
  import { authManager } from '#lib/managers/auth-manager.svelte.ts';
  import { offlinePlaces } from '#lib/managers/offline-places.svelte.ts';
  import GeolocationPointPickerModal from '#lib/modals/GeolocationPointPickerModal.svelte';
  import { createPreloadedQuery } from '#lib/queries/client.ts';
  import { getPublicConfigQuery } from '#lib/queries/config-public.query.ts';
  import { Route } from '#lib/route.ts';
  import { delay } from '#lib/utils/asset-utils.ts';
  import { handleError } from '#lib/utils/handle-error.ts';
  import { hasCoordinates } from '#lib/utils/offline-places.ts';
  import { updateAsset, type AssetResponseDto } from '@immich/sdk';
  import { Icon, Link, LoadingSpinner, Text, modalManager } from '@immich/ui';
  import { mdiChevronRight, mdiMapMarkerOutline, mdiPencil } from '@mdi/js';
  import { onMount } from 'svelte';
  import { t } from 'svelte-i18n';
  import { goto } from '$app/navigation';

  type Props = {
    isOwner: boolean;
    asset: AssetResponseDto;
  };

  let { isOwner, asset = $bindable() }: Props = $props();

  const config = createPreloadedQuery(getPublicConfigQuery);
  const exif = $derived(asset.exifInfo);
  const ownerView = $derived(isOwner && authManager.authenticated && !authManager.isSharedLink);
  const center = $derived(exif && hasCoordinates(exif) ? { lat: exif.latitude, lng: exif.longitude } : undefined);
  const location = $derived(offlinePlaces.describe(exif ?? {}, ownerView));
  const title = $derived(location.title || (center ? center.lat.toFixed(5) + ', ' + center.lng.toFixed(5) : ''));
  const zoom = 15;
  const mapHref = $derived(
    center && config.data.map.enabled && authManager.authenticated && !authManager.isSharedLink
      ? Route.map({ ...center, zoom })
      : undefined,
  );

  onMount(() => {
    void offlinePlaces.load();
  });

  const openMap = () => {
    if (mapHref) return goto(mapHref);
  };

  const onAction = async () => {
    const id = asset.id;
    const point = await modalManager.show(GeolocationPointPickerModal, { asset });
    if (!point || asset.id !== id || !ownerView) return;
    try {
      const updated = await updateAsset({
        id,
        updateAssetDto: { latitude: point.lat, longitude: point.lng },
      });
      if (asset.id === id) asset = updated;
    } catch (error) {
      handleError(error, $t('errors.unable_to_change_location'));
    }
  };
</script>

{#snippet caption()}
  <span class="min-w-0 wrap-anywhere" data-testid="detail-location-caption">
    <span class="block text-[15px]/5 font-medium">{title}</span>
    {#if location.subtitle}
      <span class="mt-1 block text-[13px]/4 text-gray-600 dark:text-gray-400">{location.subtitle}</span>
    {/if}
  </span>
{/snippet}

{#if title}
  <div data-testid="detail-location" class="mt-3 overflow-hidden rounded-2xl bg-gray-100 dark:bg-gray-800">
    {#if center && config.data.map.enabled}
      <div class="h-52" data-testid="detail-location-map">
        {#await import('#lib/components/shared-components/map/Map.svelte')}
          {#await delay(timeToLoadTheMap) then}
            <div class="flex size-full items-center justify-center"><LoadingSpinner /></div>
          {/await}
        {:then { default: Map }}
          <Map
            mapMarkers={[
              {
                lat: center.lat,
                lon: center.lng,
                id: asset.id,
                city: exif?.city ?? null,
                state: exif?.state ?? null,
                country: exif?.country ?? null,
              },
            ]}
            {center}
            {zoom}
            showSettings={false}
            simplified
            showSimpleControls={!assetViewerManager.isEditFacesPanelOpen}
            useLocationPin
            onOpenInMapView={mapHref ? openMap : undefined}
          >
            {#snippet popup({ marker })}
              <div class="flex flex-col items-center gap-1">
                {const { lat, lon } = $derived(marker)}
                <Text fontWeight="bold">{lat.toPrecision(6)}, {lon.toPrecision(6)}</Text>
                <Link
                  href="https://www.openstreetmap.org/?mlat={lat}&mlon={lon}&zoom=13#map=15/{lat}/{lon}"
                  class="text-primary"
                >
                  {$t('open_in_openstreetmap')}
                </Link>
              </div>
            {/snippet}
          </Map>
        {/await}
      </div>
    {/if}
    <div class="flex min-h-13 items-center gap-1 py-2 ps-3 pe-2">
      {#if mapHref}
        <a
          class="flex min-w-0 flex-1 items-center gap-1 py-1 text-primary"
          href={mapHref}
          title={$t('open_in_map_view')}
          data-testid="detail-location-open"
        >
          {@render caption()}
          <Icon icon={mdiChevronRight} size="17" class="shrink-0 opacity-65" />
        </a>
      {:else}
        <div class="min-w-0 flex-1 py-1">{@render caption()}</div>
      {/if}
      {#if center && ownerView}
        <PersonalPlaceButton latitude={center.lat} longitude={center.lng} />
      {/if}
      {#if ownerView}
        <button
          type="button"
          class="flex size-9 shrink-0 items-center justify-center rounded-full text-primary hover:bg-black/5 dark:hover:bg-white/10"
          title={$t('edit_location')}
          aria-label={$t('edit_location')}
          onclick={onAction}
        >
          <Icon icon={mdiPencil} size="18" />
        </button>
      {/if}
    </div>
  </div>
{:else if ownerView}
  <button
    type="button"
    class="flex w-full place-items-start justify-between gap-3 rounded-lg py-2.5 text-start hover:text-primary"
    onclick={onAction}
    title={$t('add_location')}
  >
    <div class="flex min-w-0 gap-3 wrap-anywhere">
      <div><Icon icon={mdiMapMarkerOutline} size="20" /></div>
      <p>{$t('add_a_location')}</p>
    </div>
    <div class="p-1 focus:outline-none"><Icon icon={mdiPencil} size="20" /></div>
  </button>
{/if}
