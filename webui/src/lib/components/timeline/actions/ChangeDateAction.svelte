<script lang="ts">
  import MenuOption from '#lib/components/shared-components/context-menu/MenuOption.svelte';
  import { assetMultiSelectManager } from '#lib/managers/asset-multi-select-manager.svelte.ts';
  import AssetSelectionChangeDateModal from '#lib/modals/AssetSelectionChangeDateModal.svelte';
  import { getTimelineEditDate } from '#lib/modals/timezone-utils.ts';
  import { modalManager } from '@immich/ui';
  import { mdiCalendarEditOutline } from '@mdi/js';
  import { DateTime } from 'luxon';
  import { t } from 'svelte-i18n';

  type Props = {
    menuItem?: boolean;
  };

  let { menuItem = false }: Props = $props();

  const handleChangeDate = async () => {
    const assets = assetMultiSelectManager.ownedAssets;
    const initialDate = assets.length === 1 ? getTimelineEditDate(assets[0]) : DateTime.now();
    const success = await modalManager.show(AssetSelectionChangeDateModal, {
      initialDate,
      initialTimeZone: initialDate.zoneName ?? undefined,
      assets,
    });
    if (success) {
      assetMultiSelectManager.clear();
    }
  };
</script>

{#if menuItem}
  <MenuOption text={$t('change_date')} icon={mdiCalendarEditOutline} onClick={handleChangeDate} />
{/if}
