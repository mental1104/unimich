<script lang="ts">
  import { getAlbumCategoriesQuery } from '#lib/queries/album-category.query.ts';
  import { executeMutation, queryClient } from '#lib/queries/client.ts';
  import {
    getSearchCatalogQuery,
    moveSmartAlbumsMutation,
    resolveAlbumFolder,
    type SearchPreset,
  } from '#lib/queries/search-preset.query.ts';
  import { ensureAlbumGroup } from '#lib/services/album-group.service.ts';
  import { handleUpdateAlbumsCustomGroup } from '#lib/services/album.service.ts';
  import { categoryFor, groupLabel } from '#lib/utils/album-directory.ts';
  import { Field, FormModal, Input } from '@immich/ui';
  import { mdiFolderEditOutline } from '@mdi/js';
  import { createQuery } from '@tanstack/svelte-query';
  import { t } from 'svelte-i18n';

  type Props = {
    albumIds: string[];
    selectedPresets?: SearchPreset[];
    categoryId?: string;
    groupNames?: string[];
    onDone: () => void;
    onClose: () => void;
  };

  let { categoryId = '', albumIds, selectedPresets = [], groupNames = [], onDone, onClose }: Props = $props();
  const directory = createQuery(getAlbumCategoriesQuery, () => queryClient);
  const catalog = createQuery(getSearchCatalogQuery, () => queryClient);
  let destination = $state(categoryId);
  const choices = $derived(groupNames.filter((k) => categoryFor(directory.data, k) === destination));
  let customGroupName = $state('');

  const onSubmit = async () => {
    const label = customGroupName.trim();
    if (!directory.data || !catalog.data) return;
    const name =
      label && (destination || groupNames.includes(label) || directory.data.labels)
        ? await ensureAlbumGroup(directory.data, groupNames, destination, label)
        : label;
    if (name === undefined) return;
    if (selectedPresets.length > 0) {
      const folderId = await resolveAlbumFolder(name);
      if (
        folderId === undefined ||
        !(await executeMutation(moveSmartAlbumsMutation, [{ presets: selectedPresets, folderId }]))
      )
        return;
    }
    const success = albumIds.length === 0 || (await handleUpdateAlbumsCustomGroup(albumIds, name || null));
    if (success) {
      onDone();
      onClose();
    }
  };
</script>

<FormModal
  icon={mdiFolderEditOutline}
  title={$t('bulk_custom_group_title', { values: { count: albumIds.length + selectedPresets.length } })}
  size="medium"
  {onClose}
  {onSubmit}
>
  <div class="m-4 flex flex-col gap-3">
    {#if directory.data?.categories.length}
      <label class="flex flex-col gap-2"
        >{$t('album_target_category')}
        <select
          class="rounded-lg border bg-transparent p-2"
          bind:value={destination}
          onchange={() => (customGroupName = '')}
        >
          <option value="">{$t('album_category_default')}</option>
          {#each directory.data.categories as c (c.id)}<option value={c.id}>{c.name}</option>{/each}
        </select></label
      >{/if}
    <Field label={$t('custom_group')} description={$t('bulk_custom_group_description')}>
      <datalist id="album-groups"
        >{#each choices as name (name)}<option value={groupLabel(directory.data, name)}></option>{/each}</datalist
      ><Input list="album-groups" bind:value={customGroupName} placeholder={$t('custom_group_placeholder')} />
    </Field>
  </div>
</FormModal>
