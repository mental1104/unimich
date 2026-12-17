<script lang="ts">
  import { assetMultiSelectManager } from '#lib/managers/asset-multi-select-manager.svelte.ts';
  import { Icon } from '@immich/ui';
  import { mdiShuffleVariant } from '@mdi/js';
  import { t } from 'svelte-i18n';

  let {
    value,
    onchange,
    recentlyAdded = false,
    reshuffle,
  }: {
    value: string | null;
    onchange: (value: string) => void;
    recentlyAdded?: boolean;
    reshuffle?: () => void;
  } = $props();
</script>

{#if value === 'random'}
  <button
    type="button"
    disabled={assetMultiSelectManager.selectionActive}
    aria-label={$t('shuffle_photos')}
    title={$t('shuffle_photos')}
    class="shrink-0 rounded-full p-2 text-primary hover:bg-subtle"
    onclick={() => (reshuffle ? reshuffle() : onchange('random'))}><Icon icon={mdiShuffleVariant} size="20" /></button
  >
{/if}
<select
  aria-label={$t('display_order')}
  title={$t('display_order')}
  class="h-10 shrink-0 rounded-full bg-gray-100 px-3 text-sm dark:bg-gray-800"
  disabled={assetMultiSelectManager.selectionActive}
  value={value ?? 'latest'}
  onchange={(event) => onchange(event.currentTarget.value)}
>
  <option value="latest">{$t('newest_first')}</option>
  {#if recentlyAdded}
    <option value="recent">{$t('recently_added_page_title')}</option>
  {/if}
  <option value="oldest">{$t('oldest_first')}</option>
  <option value="random">{$t('shuffle')}</option>
</select>
