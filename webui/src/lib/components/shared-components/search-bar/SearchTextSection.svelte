<script lang="ts">
  import { searchManager } from '#lib/managers/search-manager.svelte.ts';
  import { createPreloadedQuery } from '#lib/queries/client.ts';
  import { getUserConfigQuery } from '#lib/queries/config-user.query.ts';
  import type { SearchFilter } from '#lib/types.ts';
  import { Text } from '@immich/ui';
  import { t } from 'svelte-i18n';
  import { getSearchTypeTitle } from './search-bar-utils';

  let { compact = false }: { compact?: boolean } = $props();
  const query = createPreloadedQuery(getUserConfigQuery);
  const config = $derived(query.data);
  const types = $derived([
    ...(config.machineLearning.clip.enabled ? ['smart' as const] : []),
    'metadata' as const,
    'description' as const,
    'fullPath' as const,
    ...(config.machineLearning.ocr.enabled ? ['ocr' as const] : []),
  ] satisfies SearchFilter['queryType'][]);
</script>

<fieldset>
  <legend class="mb-2 text-xs font-medium text-immich-fg/50 dark:text-immich-dark-fg/50">{$t('search_type')}</legend>
  {#if !compact}<Text class="mb-5">{$t('search_type_description')}</Text>{/if}
  <div class="flex flex-wrap gap-1">
    {#each types as type (type)}
      <button
        type="button"
        aria-pressed={searchManager.filter.queryType === type}
        class="min-h-8 rounded-md px-2.5 py-1 text-xs text-immich-fg/60 transition-colors hover:bg-light-100 focus-visible:outline-2 focus-visible:outline-primary aria-pressed:bg-primary/10 aria-pressed:font-medium aria-pressed:text-primary dark:text-immich-dark-fg/60 dark:hover:bg-dark-600 dark:aria-pressed:text-immich-dark-primary"
        onclick={() => searchManager.setQueryType(type)}
        >{type === 'smart' ? $t('search_smart_visual') : getSearchTypeTitle(type)}</button
      >
    {/each}
  </div>
</fieldset>
