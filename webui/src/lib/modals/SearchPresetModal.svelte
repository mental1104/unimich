<script lang="ts">
  import DuplicateHints from '#lib/components/DuplicateHints.svelte';
  import SearchButton from '#lib/components/shared-components/search-bar/SearchButton.svelte';
  import {
    getSearchFilterDefinitions,
    isSmartAlbumFilter,
  } from '#lib/components/shared-components/search-bar/search-filter-definitions.ts';
  import { savedSearchSidebarManager } from '#lib/managers/saved-search-sidebar-manager.svelte.ts';
  import { searchManager } from '#lib/managers/search-manager.svelte.ts';
  import { getAlbumCategoriesQuery } from '#lib/queries/album-category.query.ts';
  import { executeMutation, queryClient } from '#lib/queries/client.ts';
  import { getSearchCatalogQuery, searchPresetMutation } from '#lib/queries/search-preset.query.ts';
  import { recentAlbumsDropdown } from '#lib/stores/preferences.store.ts';
  import { groupPath } from '#lib/utils/album-directory.ts';
  import {
    captureSearchConditions,
    combineSearchConditions,
    getSearchConditionAtoms,
  } from '#lib/utils/search-presets.ts';
  import { Button, Field, Input, Modal, ModalBody, Switch } from '@immich/ui';
  import { createQuery } from '@tanstack/svelte-query';
  import { t } from 'svelte-i18n';

  type Props = { onClose: () => void };
  const { onClose }: Props = $props();
  const catalog = createQuery(getSearchCatalogQuery, () => queryClient);
  // 固定打开时的有效条件；保存、取消和失败均不改动搜索栏。
  const draft = $state(searchManager.effectiveFilter);
  const atoms = $derived(getSearchConditionAtoms(captureSearchConditions(draft), $t));
  const options = $derived(getSearchFilterDefinitions($t, { tags: false, ratings: true }).filter(isSmartAlbumFilter));
  const directory = createQuery(getAlbumCategoriesQuery, () => queryClient);
  let name = $state('');
  let folderId = $state('');
  let organized = $state(true);
  let busy = $state(false);

  async function save() {
    if (busy || !name.trim() || atoms.length === 0 || !catalog.isSuccess) return;
    busy = true;
    try {
      await executeMutation(
        searchPresetMutation,
        [
          {
            method: 'POST',
            name: name.trim(),
            folderId: folderId || null,
            conditions: combineSearchConditions(atoms),
            countsAsOrganized: organized ? undefined : false,
          },
        ],
        {
          onSuccess: () => {
            recentAlbumsDropdown.set(true);
            if (folderId) savedSearchSidebarManager.folders.add(folderId);
            onClose();
          },
        },
      );
    } finally {
      busy = false;
    }
  }
</script>

<Modal
  title={$t('saved_searches_new')}
  onClose={() => {
    if (!busy) onClose();
  }}
>
  <ModalBody>
    <form
      class="flex flex-col gap-5 p-5"
      onsubmit={(event) => {
        event.preventDefault();
        void save();
      }}
    >
      <Field label={$t('saved_searches_rule_name')}>
        <Input
          bind:value={name}
          maxlength={100}
          required
          disabled={busy}
          placeholder={$t('saved_searches_rule_placeholder')}
        />
      </Field>
      <DuplicateHints draft={{ kind: 'album', name, conditions: combineSearchConditions(atoms) }} />
      <label class="flex flex-col gap-2 text-sm">
        {$t('saved_searches_folder')}
        <select
          class="rounded-lg border bg-gray-100 p-3 text-gray-900 dark:bg-gray-800 dark:text-gray-100"
          bind:value={folderId}
          disabled={busy || !catalog.isSuccess}
        >
          <option value="">{$t('saved_searches_ungrouped')}</option>
          {#each catalog.data?.folders ?? [] as folder (folder.id)}<option value={folder.id}
              >{groupPath(directory.data, folder.name, $t('album_category_default'))}</option
            >{/each}
        </select>
      </label>
      <Field label={$t('saved_searches_organized')} description={$t('saved_searches_organized_hint')} disabled={busy}>
        <Switch bind:checked={organized} />
      </Field>
      {#if catalog.isError}
        <div role="alert" class="flex items-center gap-2 text-sm">
          <span>{$t('errors.something_went_wrong')}</span>
          <Button variant="outline" onclick={() => catalog.refetch()}>{$t('retry')}</Button>
        </div>
      {/if}
      {#each options as option (option.id)}
        {#if option.editor.kind === 'choices'}
          <div role="group" aria-label={option.title} class="flex flex-wrap items-center gap-2">
            <span class="min-w-16 text-sm font-medium">{option.title}</span>
            {#each option.editor.choices as choice (choice.id)}
              <SearchButton
                type="button"
                checked
                disabled={busy}
                active={choice.selected(draft)}
                onclick={() => choice.toggle(draft)}>{choice.label}</SearchButton
              >
            {/each}
          </div>
        {/if}
      {/each}
      <section aria-label={$t('saved_searches_match_all')} class="rounded-xl border p-4">
        <p class="mb-3 text-sm font-semibold">{$t('saved_searches_match_all')}</p>
        {#if atoms.length === 0}<p class="text-sm">{$t('saved_searches_rule_required')}</p>{/if}
        {#each atoms as atom (atom.id)}<p class="py-1 text-sm wrap-anywhere">{atom.label}</p>{/each}
      </section>
      <div class="flex justify-end gap-2">
        <Button variant="ghost" disabled={busy} onclick={() => onClose()}>{$t('cancel')}</Button>
        <Button type="submit" disabled={busy || !name.trim() || atoms.length === 0 || !catalog.isSuccess}
          >{$t('save')}</Button
        >
      </div>
    </form>
  </ModalBody>
</Modal>
