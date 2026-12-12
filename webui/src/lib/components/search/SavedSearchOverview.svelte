<script lang="ts">
  import SavedSearchCard from '#lib/components/search/SavedSearchCard.svelte';
  import SavedSearchEditor from '#lib/modals/SavedSearchEditor.svelte';
  import type { SearchPresetCatalog } from '#lib/queries/search-preset.query.ts';
  import { Route } from '#lib/route.ts';
  import { Button, modalManager } from '@immich/ui';
  import { mdiPlus } from '@mdi/js';
  import { t } from 'svelte-i18n';
  import { goto } from '$app/navigation';

  let { catalog, folderId }: { catalog: SearchPresetCatalog; folderId?: string } = $props();
  const groups = $derived(
    [
      ...catalog.folders
        .filter((folder) => !folderId || folder.id === folderId)
        .map((folder) => ({
          ...folder,
          presets: catalog.presets.filter((preset) => preset.folderId === folder.id),
        })),
      {
        id: 'ungrouped',
        name: $t('saved_searches_ungrouped'),
        presets: folderId ? [] : catalog.presets.filter((preset) => !preset.folderId),
      },
    ].filter((group) => group.presets.length > 0 || group.id === folderId),
  );
  async function create() {
    const id = await modalManager.show(SavedSearchEditor, { folders: catalog.folders, folderId });
    if (id) await goto(Route.savedSearches({ ruleId: id }));
  }
</script>

<div class="mx-auto max-w-400 space-y-10 px-4 py-6 md:px-8">
  <div class="flex flex-wrap items-center justify-between gap-4">
    <p class="max-w-2xl text-sm opacity-65">
      {$t(folderId ? 'saved_searches_folder_hint' : 'saved_searches_overview_hint')}
    </p>
    <Button leadingIcon={mdiPlus} size="small" onclick={create}>{$t('saved_searches_new')}</Button>
  </div>
  {#each groups as group (group.id)}
    <section aria-label={group.name}>
      <div class="mb-4 flex items-baseline gap-3">
        <h2 class="text-lg font-semibold">{group.name}</h2>
        <span class="text-sm opacity-50">{group.presets.length}</span>
      </div>
      <div class="grid grid-cols-1 gap-5 min-[480px]:grid-cols-2 xl:grid-cols-3 2xl:grid-cols-4">
        {#each group.presets as preset (preset.id)}<SavedSearchCard {preset} />{:else}<p
            class="col-span-full py-8 text-sm opacity-60"
          >
            {$t('saved_searches_empty_folder')}
          </p>{/each}
      </div>
    </section>
  {:else}
    <p class="py-16 text-center opacity-60">{$t('saved_searches_select_rule')}</p>
  {/each}
</div>
