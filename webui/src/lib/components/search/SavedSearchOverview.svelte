<script lang="ts">
  import AlbumCategories from '#lib/components/album-page/AlbumCategories.svelte';
  import AlbumViewToggle from '#lib/components/album-page/AlbumViewToggle.svelte';
  import SavedSearchCard from '#lib/components/search/SavedSearchCard.svelte';
  import SearchBar from '#lib/elements/SearchBar.svelte';
  import SavedSearchEditor from '#lib/modals/SavedSearchEditor.svelte';
  import SavedSearchFolderEditor from '#lib/modals/SavedSearchFolderEditor.svelte';
  import { getAlbumCategoriesQuery } from '#lib/queries/album-category.query.ts';
  import { executeMutation, queryClient } from '#lib/queries/client.ts';
  import {
    searchCatalogQueryKey,
    searchPresetMoveMutation,
    type SearchPresetCatalog,
  } from '#lib/queries/search-preset.query.ts';
  import { Route } from '#lib/route.ts';
  import { AlbumViewMode, albumViewSettings } from '#lib/stores/preferences.store.ts';
  import { Button, modalManager } from '@immich/ui';
  import {
    mdiCheckboxMultipleMarkedOutline,
    mdiFolderPlusOutline,
    mdiPencilOutline,
    mdiPlusBoxOutline,
    mdiSortAlphabeticalAscending,
    mdiSortAlphabeticalDescending,
  } from '@mdi/js';
  import { createQuery } from '@tanstack/svelte-query';
  import { t } from 'svelte-i18n';
  import { goto } from '$app/navigation';

  let {
    catalog,
    folderId,
    embedded = false,
  }: { catalog: SearchPresetCatalog; folderId?: string; embedded?: boolean } = $props();
  // 两种相册共用大组导航，规则仍按原目录 ID 归类。
  const directory = createQuery(
    () => ({ ...getAlbumCategoriesQuery(), enabled: !embedded }),
    () => queryClient,
  );
  let input = $state('');
  let order = $state(0);
  let selecting = $state(false);
  let selected = $state<string[]>([]);
  let moving = $state(false);
  let target = $state('');
  const folder = $derived(catalog.folders.find((f) => f.id === folderId));
  const needle = $derived(input.trim().toLocaleLowerCase());
  const list = $derived($albumViewSettings.view === AlbumViewMode.List);
  const groups = $derived(
    [...catalog.folders, { id: '', name: $t('saved_searches_ungrouped') }].map((group) => ({
      ...group,
      presets: catalog.presets.filter((p) => (p.folderId ?? '') === group.id),
    })),
  );
  const visible = $derived(
    groups
      .filter((g) => folderId === undefined || g.id === folderId)
      .map((g) => {
        const presets = g.presets.filter(
          (p) => !needle || g.name.toLocaleLowerCase().includes(needle) || p.name.toLocaleLowerCase().includes(needle),
        );
        if (order) presets.sort((a, b) => order * a.name.localeCompare(b.name));
        return { ...g, presets };
      })
      .filter((g) => g.presets.length),
  );
  const ids = $derived(visible.flatMap((g) => g.presets.map((p) => p.id)));
  const all = $derived(ids.length > 0 && ids.every((id) => selected.includes(id)));
  async function directoryRetry() {
    await queryClient.invalidateQueries({ queryKey: searchCatalogQueryKey });
  }
  function toggle(id: string) {
    if (moving) return;
    selected = selected.includes(id) ? selected.filter((key) => key !== id) : [...selected, id];
  }
  async function create() {
    const id = await modalManager.show(SavedSearchEditor, {
      folders: catalog.folders,
      folderId: folderId || undefined,
    });
    if (id) await goto(Route.savedSearches({ ruleId: id }));
  }
  // 顺序提交位置变更，失败时保留尚未移动的选项，不重写规则。
  async function move() {
    if (moving) return;
    moving = true;
    try {
      for (const p of catalog.presets) {
        if (!selected.includes(p.id)) continue;
        if ((p.folderId ?? '') !== target)
          await executeMutation(searchPresetMoveMutation, [{ id: p.id, folderId: target || null, beforeId: null }]);
        selected = selected.filter((id) => id !== p.id);
      }
      selecting = false;
    } finally {
      moving = false;
    }
  }
</script>

{#snippet cards()}
  {#each visible as group (group.id)}
    <section aria-label={group.name} class="mb-5">
      <h2 aria-label={group.name} class="mb-3 flex items-center gap-2 text-lg font-semibold">
        <span>{group.name}</span><span class="text-sm font-normal opacity-60">{group.presets.length}</span>
      </h2>
      <div class={list ? 'divide-y' : 'grid grid-cols-[repeat(auto-fill,minmax(min(100%,140px),1fr))] gap-3'}>
        {#each group.presets as preset (preset.id)}
          <svelte:boundary>
            <SavedSearchCard
              {preset}
              folders={catalog.folders}
              {list}
              coversOnly={$albumViewSettings.coversOnly ?? true}
              {selecting}
              selected={selected.includes(preset.id)}
              toggle={() => toggle(preset.id)}
            />
            {#snippet failed(_, reset)}
              <div role="alert" class="rounded-xl border p-3 text-sm wrap-break-word">
                {preset.name} · {$t('error_loading_albums')}
                <Button
                  size="small"
                  onclick={async () => {
                    await directoryRetry();
                    reset();
                  }}>{$t('retry')}</Button
                >
              </div>
            {/snippet}
          </svelte:boundary>
        {/each}
      </div>
    </section>
  {:else}
    {#if !embedded}<p class="py-16 text-center opacity-60">
        {$t(
          needle
            ? 'no_albums_found'
            : folderId === undefined
              ? 'saved_searches_select_rule'
              : 'saved_searches_empty_folder',
        )}
      </p>{/if}
  {/each}
{/snippet}
{#if embedded}
  {#if ids.length}
    <section class="mt-6 border-t pt-3">
      <a class="mb-4 inline-block font-semibold text-primary" href={Route.savedSearches()}
        >{$t('saved_searches')} ({ids.length})</a
      >
      {@render cards()}
    </section>
  {/if}
{:else}
  <section class="min-w-0 rounded-xl border border-gray-200 dark:border-immich-dark-gray">
    <AlbumCategories
      smart
      categories={directory.data?.categories}
      selectCategory={(id) => goto(id === null ? Route.albums() : Route.albumCategory(id))}
    >
      <Button
        size="small"
        variant="ghost"
        leadingIcon={mdiFolderPlusOutline}
        onclick={() => modalManager.show(SavedSearchFolderEditor, {})}>{$t('saved_searches_new_folder')}</Button
      >
      {#if folder}<Button
          size="small"
          variant="ghost"
          leadingIcon={mdiPencilOutline}
          onclick={() => modalManager.show(SavedSearchFolderEditor, { folder })}
          >{$t('saved_searches_rename_folder')}</Button
        >{/if}
    </AlbumCategories>
    <div
      role="group"
      aria-label={$t('album_management_toolbar')}
      class="flex flex-wrap items-center gap-2 border-b p-3"
    >
      <Button
        size="small"
        variant="ghost"
        disabled={moving}
        leadingIcon={mdiCheckboxMultipleMarkedOutline}
        onclick={() => {
          selecting = !selecting;
          selected = [];
        }}>{$t(selecting ? 'cancel_album_selection' : 'select_albums')}</Button
      >
      {#if selecting}
        <Button
          size="small"
          variant="ghost"
          disabled={moving || ids.length === 0}
          onclick={() =>
            (selected = all ? selected.filter((id) => !ids.includes(id)) : [...new Set([...selected, ...ids])])}
          >{$t(all ? 'deselect_all_filtered_albums' : 'select_all_filtered_albums')}</Button
        >
        {#if selected.length}
          <select
            aria-label={$t('saved_searches_folder')}
            disabled={moving}
            class="max-w-48 rounded-lg border bg-transparent p-2 text-sm"
            bind:value={target}
          >
            {#each groups as g (g.id)}<option value={g.id}>{g.name}</option>{/each}
          </select>
          <Button size="small" disabled={moving} onclick={move}>{$t('move')} ({selected.length})</Button>
        {/if}
      {/if}
      <div class="order-first h-10 w-full sm:order-0 sm:w-60 sm:grow">
        <SearchBar
          placeholder={$t('search_albums_and_groups')}
          bind:name={input}
          onReset={() => (input = '')}
          showLoadingSpinner={false}
        />
      </div>
      <Button size="small" variant="ghost" color="secondary" leadingIcon={mdiPlusBoxOutline} onclick={create}
        >{$t('saved_searches_new')}</Button
      >
      <Button
        size="small"
        variant="ghost"
        color="secondary"
        aria-pressed={order !== 0}
        leadingIcon={order === -1 ? mdiSortAlphabeticalDescending : mdiSortAlphabeticalAscending}
        onclick={() => (order = order === 0 ? 1 : order === 1 ? -1 : 0)}>{$t('sort_title')}</Button
      >
      <AlbumViewToggle />
    </div>
    <div class="grid min-w-0 md:grid-cols-[180px_minmax(0,1fr)]">
      <nav
        aria-label={$t('album_group_navigation')}
        class="flex gap-1 overflow-x-auto border-b bg-gray-50 p-2 md:block md:overflow-visible md:border-e md:border-b-0 dark:bg-immich-dark-gray/20"
      >
        <h2 class="hidden px-3 py-2 text-sm font-semibold opacity-70 md:block">{$t('group_custom')}</h2>
        {#each [{ id: undefined, name: $t('album_all_groups'), presets: catalog.presets }, ...groups] as g (g.id)}
          <button
            type="button"
            class="mb-1 flex shrink-0 items-center gap-2 rounded-lg px-3 py-2 text-start text-sm hover:bg-gray-100 aria-pressed:bg-immich-primary/10 md:w-full dark:hover:bg-immich-dark-gray"
            aria-pressed={folderId === g.id}
            onclick={() => goto(Route.savedSearches({ folderId: g.id === '' ? 'ungrouped' : g.id }))}
            ><span class="grow whitespace-nowrap md:break-all md:whitespace-normal">{g.name}</span><span
              class="tabular-nums opacity-70">{g.presets.length}</span
            ></button
          >
        {/each}
      </nav>
      <div class="min-w-0 p-3 md:p-4">
        <p class="mb-3 text-sm opacity-70">{$t('albums')} / {$t('saved_searches')}</p>
        {@render cards()}
      </div>
    </div>
  </section>
{/if}
