<script lang="ts">
  import { localizedLocationManager } from '#lib/managers/localized-location-manager.svelte.ts';
  import GeolocationPointPickerModal from '#lib/modals/GeolocationPointPickerModal.svelte';
  import { handleError } from '#lib/utils/handle-error.ts';
  import { updateAsset, type AssetResponseDto } from '@immich/sdk';
  import { Icon, modalManager } from '@immich/ui';
  import { mdiMapMarkerOutline, mdiPencil } from '@mdi/js';
  import { onMount } from 'svelte';
  import { t } from 'svelte-i18n';

  type Props = {
    isOwner: boolean;
    asset: AssetResponseDto;
  };

  let { isOwner, asset = $bindable() }: Props = $props();

  onMount(() => {
    void localizedLocationManager.load();
  });

  const onAction = async () => {
    const point = await modalManager.show(GeolocationPointPickerModal, { asset });
    if (!point) {
      return;
    }

    try {
      asset = await updateAsset({
        id: asset.id,
        updateAssetDto: { latitude: point.lat, longitude: point.lng },
      });
    } catch (error) {
      handleError(error, $t('errors.unable_to_change_location'));
    }
  };
</script>

{#if asset.exifInfo?.city || asset.exifInfo?.state || asset.exifInfo?.country}
  {const { city, state, country } = $derived(asset.exifInfo)}
  {const places = $derived(
    [
      city && localizedLocationManager.display('city', city, asset.exifInfo),
      state && localizedLocationManager.display('state', state, asset.exifInfo),
      country && localizedLocationManager.display('country', country),
    ].filter(Boolean),
  )}
  <button
    type="button"
    class="flex w-full place-items-start justify-between gap-3 py-2.5 text-start"
    onclick={isOwner ? onAction : undefined}
    title={isOwner ? $t('edit_location') : ''}
    class:hover:text-primary={isOwner}
  >
    <div class="flex min-w-0 gap-3 wrap-anywhere">
      <div><Icon icon={mdiMapMarkerOutline} size="20" /></div>

      <div>
        <p>{places[0]}</p>
        {#if places.length > 1}<p class="text-[13px]/5 text-gray-600 dark:text-gray-400">
            {places.slice(1).join(' · ')}
          </p>{/if}
      </div>
    </div>

    {#if isOwner}
      <div>
        <Icon icon={mdiPencil} size="20" />
      </div>
    {/if}
  </button>
{:else if isOwner}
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
    <div class="p-1 focus:outline-none">
      <Icon icon={mdiPencil} size="20" />
    </div>
  </button>
{/if}
