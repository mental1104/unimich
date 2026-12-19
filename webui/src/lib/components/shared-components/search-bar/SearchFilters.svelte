<script lang="ts">
  import { authManager } from '#lib/managers/auth-manager.svelte.ts';
  import { searchManager } from '#lib/managers/search-manager.svelte.ts';
  import SearchPresetModal from '#lib/modals/SearchPresetModal.svelte';
  import { createPreloadedQuery } from '#lib/queries/client.ts';
  import { getUserConfigQuery } from '#lib/queries/config-user.query.ts';
  import type { Match } from '#lib/queries/quick-search.ts';
  import { Button, Icon, modalManager } from '@immich/ui';
  import { mdiChevronDown, mdiChevronRight, mdiClose, mdiMagnify, mdiTune } from '@mdi/js';
  import { tick } from 'svelte';
  import { t } from 'svelte-i18n';
  import PixelSizeEditor from './PixelSizeEditor.svelte';
  import QuickSearch from './QuickSearch.svelte';
  import SearchButton from './SearchButton.svelte';
  import SearchExifSection from './SearchExifSection.svelte';
  import SearchHistorySection from './SearchHistorySection.svelte';
  import SearchTextSection from './SearchTextSection.svelte';
  import {
    countSearchFilter,
    describeSearchAtom,
    getSearchFilterDefinitions,
    isSmartAlbumFilter,
    matchesSearchFilter,
    searchRelationshipMode,
    type SearchChoice,
    type SearchFilterDefinition,
  } from './search-filter-definitions.ts';

  interface Props {
    id: string;
    isOpen?: boolean;
    onSelectSearchTerm: (searchTerm: string) => void;
    onClearSearchTerm: (searchTerm: string) => void;
    onClearAllSearchTerms: () => void;
    onActiveSelectionChange: (selectedId: string | undefined) => void;
    onSearch: () => void;
    onKeepOpen: () => void;
  }
  let {
    id,
    isOpen = false,
    onSelectSearchTerm,
    onClearSearchTerm,
    onClearAllSearchTerms,
    onActiveSelectionChange,
    onSearch,
    onKeepOpen,
  }: Props = $props();

  const config = createPreloadedQuery(getUserConfigQuery);
  let quickSearch = $state<ReturnType<typeof QuickSearch>>();
  let searchHistory = $state<SearchHistorySection>();
  let searchExifSection = $state<ReturnType<typeof SearchExifSection>>();
  let editorElement = $state<HTMLElement>();
  let activeFilter = $state<string>();
  let showMore = $state(false);
  let filterQuery = $state('');
  let definitions = $derived(
    getSearchFilterDefinitions($t, {
      tags: authManager.authenticated && authManager.preferences.tags.enabled,
      ratings: false,
    }).filter((item) => !isSmartAlbumFilter(item)),
  );
  let atoms = $derived(searchManager.conditionAtoms);
  let effective = $derived(searchManager.effectiveFilter);
  let active = $derived(definitions.find((item) => item.id === activeFilter));
  let visibleDefinitions = $derived(definitions.filter((item) => matchesSearchFilter(item, filterQuery)));
  let groups = $derived([
    { id: 'content', title: $t('search_panel_content') },
    { id: 'time-place', title: $t('search_panel_time_place') },
    { id: 'capture', title: $t('search_panel_capture') },
    { id: 'organization', title: $t('search_panel_organization') },
  ]);

  // 只有数值编辑器需要显式提交；普通选择立即生效，已保存条件在编辑前按现有机制展平。
  export function commitPendingCondition() {
    const controls = editorElement?.querySelectorAll('input, textarea, select') ?? [];
    for (const control of controls) {
      if (
        (control instanceof HTMLInputElement ||
          control instanceof HTMLTextAreaElement ||
          control instanceof HTMLSelectElement) &&
        !control.reportValidity()
      )
        return false;
    }
    return !searchExifSection?.hasDraft() || searchExifSection.addCondition();
  }
  async function openFilter(item: SearchFilterDefinition) {
    if (!commitPendingCondition()) return;
    searchManager.applyPreset({});
    activeFilter = activeFilter === item.id ? undefined : item.id;
    onKeepOpen();
    await tick();
    editorElement?.scrollIntoView({ block: 'nearest' });
  }
  function toggleChoice(choice: SearchChoice) {
    if (!commitPendingCondition()) return;
    searchManager.applyPreset({});
    choice.toggle(searchManager.filter);
    onKeepOpen();
  }
  function clear() {
    searchManager.reset();
    searchExifSection?.clearPendingCondition();
    onKeepOpen();
  }
  function saveCurrentSearch() {
    if (!commitPendingCondition()) return;
    onKeepOpen();
    void modalManager.show(SearchPresetModal, {});
  }
  function choose({ field, value }: Match) {
    if (!commitPendingCondition()) return;
    searchManager.applyPreset({});
    const filter = searchManager.filter;
    filter.query = '';
    switch (field) {
      case 'person': {
        filter.personIds.add(value);
        break;
      }
      case 'country':
      case 'state':
      case 'city': {
        filter.location = { [field]: value };
        delete filter.geo;
        break;
      }
      case 'make':
      case 'model': {
        filter.camera = { [field]: value };
        delete filter.deviceModels;
        break;
      }
      case 'lensModel': {
        filter.camera.lensModel = value;
        break;
      }
    }
    onSearch();
  }
  export function moveSelection(increment: 1 | -1) {
    if (!quickSearch?.moveSelection(increment)) searchHistory?.moveSelection(increment);
  }
  export function clearSelection() {
    quickSearch?.clearSelection();
    searchHistory?.clearSelection();
  }
  export function selectActiveOption() {
    if (!quickSearch?.selectActiveOption()) searchHistory?.selectActiveOption();
  }
</script>

{#if isOpen}
  <div
    {id}
    role="dialog"
    aria-label={$t('filter_by')}
    class="absolute z-1 flex max-h-[min(80svh,760px)] w-full flex-col overflow-hidden rounded-b-2xl border border-t-0 border-light-200 bg-white text-immich-fg shadow-xl dark:border-dark-600 dark:bg-immich-dark-gray dark:text-immich-dark-fg"
    data-testid="search-filter-panel"
  >
    <div class="min-h-0 overflow-y-auto overscroll-contain" data-testid="search-filter-scroll">
      <QuickSearch bind:this={quickSearch} onChoose={choose} {onActiveSelectionChange} />
      <div class="border-b border-light-200 px-4 py-3 sm:px-5 dark:border-dark-600">
        <SearchTextSection />
      </div>
      <section class="p-4 sm:px-5" aria-label={$t('search_panel_selected')}>
        <div class="mb-2 flex items-center justify-between gap-3">
          <h2 class="text-xs font-semibold text-immich-fg/60 dark:text-immich-dark-fg/60">
            {$t('search_panel_selected')}{#if atoms.length}<span class="ms-1.5 tabular-nums">{atoms.length}</span>{/if}
          </h2>
          {#if atoms.length}
            <span class="text-xs text-immich-fg/50 dark:text-immich-dark-fg/50">{$t('search_panel_match_all')}</span>
          {/if}
        </div>
        {#if atoms.length}
          <div class="flex flex-wrap gap-2" aria-live="polite">
            {#each atoms as atom (atom.id)}
              {const label = $derived(describeSearchAtom(atom, $t))}
              <button
                type="button"
                class="flex max-w-full items-center gap-2 rounded-lg bg-primary/10 px-2.5 py-1.5 text-start text-xs text-primary transition-colors hover:bg-primary/20 focus-visible:outline-2 focus-visible:outline-primary dark:text-immich-dark-primary"
                aria-label={$t('search_panel_remove', { values: { condition: label } })}
                onclick={() => {
                  searchManager.removeConditionAtom(atom.id);
                  onKeepOpen();
                }}
                ><span class="min-w-0 wrap-anywhere">{label}</span><Icon
                  icon={mdiClose}
                  size="14"
                  class="shrink-0"
                /></button
              >
            {/each}
          </div>
        {:else}
          <p class="text-sm text-immich-fg/50 dark:text-immich-dark-fg/50">{$t('search_panel_unrestricted')}</p>
        {/if}
      </section>

      <section class="px-4 pb-4 sm:px-5" aria-label={$t('search_panel_common')}>
        <h2 class="mb-2 text-xs font-semibold text-immich-fg/60 dark:text-immich-dark-fg/60">
          {$t('search_panel_common')}
        </h2>
        <div class="flex flex-wrap items-center gap-2">
          {#each definitions.filter((item) => item.common) as item (item.id)}
            {@render categoryButton(item)}
          {/each}
        </div>
      </section>

      <section class="px-4 pb-4 sm:px-5" aria-label={$t('search_panel_more')}>
        <button
          type="button"
          class="flex min-h-9 w-full items-center gap-2 rounded-lg text-start text-sm font-medium text-immich-fg/70 hover:text-primary focus-visible:outline-2 focus-visible:outline-primary dark:text-immich-dark-fg/70"
          aria-expanded={showMore}
          aria-controls={`${id}-catalog`}
          onclick={() => (showMore = !showMore)}
        >
          <Icon icon={mdiTune} size="18" /><span>{$t('search_panel_more')}</span>
          <Icon
            icon={mdiChevronDown}
            size="16"
            class={`ms-auto transition-transform ${showMore ? 'rotate-180' : ''}`}
          />
        </button>
        {#if showMore}
          <div
            id={`${id}-catalog`}
            class="@container mt-2 overflow-hidden rounded-xl border border-light-200 dark:border-dark-500"
            data-testid="search-filter-catalog"
          >
            <label class="m-3 flex items-center gap-2 rounded-lg bg-light-100 px-3 dark:bg-dark-700">
              <Icon icon={mdiMagnify} size="18" class="shrink-0 text-immich-fg/40 dark:text-immich-dark-fg/40" />
              <input
                type="search"
                onkeydown={(event) => {
                  if (event.key === 'Enter') event.preventDefault();
                }}
                class="min-h-10 min-w-0 flex-1 bg-transparent text-sm outline-hidden"
                bind:value={filterQuery}
                aria-label={$t('search_panel_find')}
                placeholder={$t('search_panel_find')}
              />
            </label>
            {#each groups as group (group.id)}
              {const items = $derived(visibleDefinitions.filter((item) => item.group === group.id))}
              {#if items.length}
                <div
                  class="border-t border-light-200 p-3 @min-[36rem]:grid @min-[36rem]:grid-cols-[8rem_minmax(0,1fr)] @min-[36rem]:gap-3 dark:border-dark-600"
                  role="group"
                  aria-label={group.title}
                >
                  <h3
                    class="mb-2 px-1 text-xs/5 font-medium text-immich-fg/50 @min-[36rem]:mb-0 @min-[36rem]:pt-3 dark:text-immich-dark-fg/50"
                  >
                    {group.title}
                  </h3>
                  <div class="grid grid-cols-1 gap-1 @min-[36rem]:grid-cols-2 @min-[48rem]:grid-cols-3">
                    {#each items as item (item.id)}
                      <button
                        type="button"
                        aria-label={item.title}
                        title={item.description}
                        aria-expanded={activeFilter === item.id}
                        class="flex min-h-11 min-w-0 items-center gap-2.5 rounded-lg px-3 py-2 text-start transition-colors hover:bg-light-100 focus-visible:outline-2 focus-visible:outline-primary aria-expanded:bg-primary/10 aria-expanded:text-primary dark:hover:bg-dark-600 dark:aria-expanded:bg-primary/15 dark:aria-expanded:text-immich-dark-primary"
                        onclick={() => openFilter(item)}
                      >
                        <Icon icon={item.icon} size="18" class="shrink-0 opacity-60" />
                        <span class="min-w-0 flex-1 text-sm font-medium wrap-anywhere">{item.title}</span>
                        {#if countSearchFilter(item, atoms)}
                          <span
                            class="rounded-sm bg-primary/10 px-1.5 text-xs text-primary dark:text-immich-dark-primary"
                            >{countSearchFilter(item, atoms)}</span
                          >
                        {/if}
                        <Icon icon={mdiChevronRight} size="14" class="shrink-0 opacity-40" />
                      </button>
                    {/each}
                  </div>
                </div>
              {/if}
            {/each}
            {#if visibleDefinitions.length === 0}<p
                class="p-4 text-center text-sm text-immich-fg/60 dark:text-immich-dark-fg/60"
              >
                {$t('search_panel_no_filters')}
              </p>{/if}
          </div>
        {/if}
      </section>

      {#if active}
        <section
          class="mx-4 mb-4 rounded-xl border border-light-200 p-4 sm:mx-5 dark:border-dark-500"
          aria-label={active.title}
          data-testid="search-filter-editor"
          bind:this={editorElement}
        >
          <div class="mb-3 flex items-center gap-2">
            <Icon icon={active.icon} size="18" />
            <h2 class="text-sm font-semibold">{active.title}</h2>
            <button
              type="button"
              class="ms-auto rounded-md p-1 text-immich-fg/50 hover:bg-light-100 dark:text-immich-dark-fg/50 dark:hover:bg-dark-600"
              aria-label={$t('search_panel_close_editor')}
              onclick={() => {
                if (commitPendingCondition()) activeFilter = undefined;
              }}><Icon icon={mdiClose} size="18" /></button
            >
          </div>
          {#if active.combination === 'search-mode'}
            <p class="mb-3 text-xs text-immich-fg/60 dark:text-immich-dark-fg/60">
              {$t(
                searchRelationshipMode(effective, config.data.machineLearning.clip.enabled) === 'any'
                  ? 'search_panel_match_any'
                  : 'search_panel_match_group_all',
              )}
            </p>
          {/if}
          {#if active.editor.kind === 'choices'}
            <p class="mb-3 text-sm text-immich-fg/60 dark:text-immich-dark-fg/60">{active.description}</p>
            <div class="flex flex-wrap gap-2">
              {#each active.editor.choices as choice (choice.id)}
                <SearchButton checked active={choice.selected(effective)} onclick={() => toggleChoice(choice)}
                  >{choice.label}</SearchButton
                >
              {/each}
            </div>
          {:else if active.editor.kind === 'versionCount'}
            <label class="flex items-center gap-3"
              >{$t('photo_versions_gt')}
              <input
                class="w-28 rounded-lg border bg-gray-100 p-2.5 text-gray-900 dark:bg-gray-800 dark:text-gray-100"
                type="number"
                min="0"
                max="2147483647"
                step="1"
                inputmode="numeric"
                placeholder="3"
                bind:value={searchManager.filter.versionCount}
              />
            </label>
            <p class="mt-2 text-sm text-immich-fg/60 dark:text-immich-dark-fg/60">{active.description}</p>
          {:else if active.editor.kind === 'pixelSizes'}
            <PixelSizeEditor bind:sizes={searchManager.filter.pixelSizes} />
          {:else if active.editor.kind === 'custom'}
            <active.editor.component />
          {:else}
            <SearchExifSection bind:this={searchExifSection} />
          {/if}
        </section>
      {/if}
      <SearchHistorySection
        bind:this={searchHistory}
        {onSelectSearchTerm}
        {onClearSearchTerm}
        {onClearAllSearchTerms}
        {onActiveSelectionChange}
      />
    </div>
    <div
      class="flex shrink-0 items-center gap-2 border-t border-light-200 bg-white px-4 py-3 sm:px-5 dark:border-dark-600 dark:bg-immich-dark-gray"
      data-testid="search-filter-actions"
    >
      <Button
        size="small"
        variant="ghost"
        color="secondary"
        disabled={atoms.length === 0 && !searchExifSection?.hasDraft()}
        onclick={clear}>{$t('clear_all')}</Button
      >
      <div class="flex-1"></div>
      {#if authManager.authenticated}<Button size="small" variant="ghost" onclick={saveCurrentSearch}
          >{$t('search_panel_save')}</Button
        >{/if}
      <Button size="small" onclick={onSearch}>{$t('search')}</Button>
    </div>
  </div>
{/if}

{#snippet categoryButton(item: SearchFilterDefinition)}
  <button
    type="button"
    aria-expanded={activeFilter === item.id}
    class="flex min-h-9 items-center gap-1.5 rounded-lg px-2.5 text-sm text-immich-fg/70 transition-colors hover:bg-light-100 focus-visible:outline-2 focus-visible:outline-primary aria-expanded:bg-light-100 aria-expanded:text-primary dark:text-immich-dark-fg/70 dark:hover:bg-dark-600 dark:aria-expanded:bg-dark-600 dark:aria-expanded:text-immich-dark-primary"
    aria-label={item.title}
    onclick={() => openFilter(item)}
  >
    <Icon icon={item.icon} size="16" />{item.title}
    {#if countSearchFilter(item, atoms)}<span
        class="rounded-sm bg-primary/10 px-1 text-xs text-primary dark:text-immich-dark-primary"
        >{countSearchFilter(item, atoms)}</span
      >{/if}
  </button>
{/snippet}
