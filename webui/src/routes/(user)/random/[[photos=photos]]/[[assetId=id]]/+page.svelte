<script lang="ts">
  import RatingFilter from '#lib/components/album-page/RatingFilter.svelte';
  import UserPageLayout from '#lib/components/layouts/UserPageLayout.svelte';
  import RandomGallery from '#lib/components/timeline/RandomGallery.svelte';
  import { assetMultiSelectManager } from '#lib/managers/asset-multi-select-manager.svelte.ts';
  import { browsePreferences } from '#lib/utils/browse-preferences.ts';
  import { AssetTypeEnum } from '@immich/sdk';
  import { Button } from '@immich/ui';
  import { mdiShuffleVariant } from '@mdi/js';
  import { t } from 'svelte-i18n';

  const preferences = $derived(browsePreferences('random'));
  let ratings = $derived(preferences.ratings());
  let gallery = $state<RandomGallery>();
</script>

<UserPageLayout title={$t('random_photos')} hideNavbar={assetMultiSelectManager.selectionActive} scrollbar={false}>
  {#snippet buttons()}<div class="flex min-w-0 items-center gap-2 overflow-x-auto">
      <RatingFilter {ratings} onchange={(next) => (ratings = preferences.saveRatings(next))} />
      <Button leadingIcon={mdiShuffleVariant} onclick={() => gallery?.refresh()}>{$t('shuffle_photos')}</Button>
    </div>{/snippet}
  <RandomGallery bind:this={gallery} {ratings} assetType={AssetTypeEnum.Image} />
</UserPageLayout>
