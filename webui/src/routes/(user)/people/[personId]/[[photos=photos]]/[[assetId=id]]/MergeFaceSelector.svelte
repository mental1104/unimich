<script lang="ts">
  import ControlAppBar from '#lib/components/shared-components/ControlAppBar.svelte';
  import SearchBar from '#lib/elements/SearchBar.svelte';
  import { authManager } from '#lib/managers/auth-manager.svelte.ts';
  import { getDirectoryPeople } from '#lib/queries/people-directory.ts';
  import { getOrderedPeople, loadPeopleHeadings, loadPeopleOrder } from '#lib/queries/people-preferences.ts';
  import { Route } from '#lib/route.ts';
  import { customPeopleOrders } from '#lib/stores/preferences.store.ts';
  import { browsePreferences } from '#lib/utils/browse-preferences.ts';
  import { orderCards } from '#lib/utils/card-order.ts';
  import { handleError } from '#lib/utils/handle-error.ts';
  import { getPerson, mergePeople, type PersonResponseDto } from '@immich/sdk';
  import { Button, Icon, IconButton, modalManager, toastManager } from '@immich/ui';
  import { mdiCallMerge, mdiMerge, mdiSwapHorizontal } from '@mdi/js';
  import { onMount } from 'svelte';
  import { t } from 'svelte-i18n';
  import { flip } from 'svelte/animate';
  import { quintOut } from 'svelte/easing';
  import { fly } from 'svelte/transition';
  import { goto } from '$app/navigation';
  import PeopleInfiniteScroll from '../../../PeopleInfiniteScroll.svelte';
  import PeoplePortrait from '../../../PeoplePortrait.svelte';
  import PeopleSortSelect from '../../../PeopleSortSelect.svelte';
  import { peopleSections, type PeopleSort } from '../../../people-directory.ts';
  import FaceThumbnail from './FaceThumbnail.svelte';

  interface Props {
    previousRoute: string;
    person: PersonResponseDto;
    onBack: () => void;
    onMerge: (mergedPerson: PersonResponseDto) => void;
  }

  let { previousRoute, person = $bindable(), onBack, onMerge }: Props = $props();

  let people: PersonResponseDto[] = $state([]);
  let selectedPeople: PersonResponseDto[] = $state([]);
  const hasSelection = $derived(selectedPeople.length > 0);
  const hideNames = browsePreferences('people').read('hideNames') === 'true';
  const selectedIds = $derived(new Set(selectedPeople.map(({ id }) => id)));
  let sort = $state<PeopleSort>('recent');
  let headings = $state<Awaited<ReturnType<typeof loadPeopleHeadings>>>();
  let searchName = $state('');
  let nextPage = $state<number>();
  let loading = $state(false);
  let searchRevision = 0;
  let timer: ReturnType<typeof setTimeout>;
  let scrollArea: HTMLDivElement;
  const candidates = $derived(people.filter((p) => p.id !== person.id && !p.isHidden));
  const order = $derived($customPeopleOrders[authManager.user.id]);
  const visible = $derived(sort === 'custom' && order?.length ? orderCards(candidates, order) : candidates);
  const sections = $derived(peopleSections(visible, headings?.titles, headings?.order));

  const loadPage = async (page: number) => {
    const revision = searchRevision;
    loading = true;
    try {
      if (page === 1 && sort === 'custom') {
        const [groups] = await Promise.all([loadPeopleHeadings(), loadPeopleOrder()]);
        if (revision !== searchRevision) return;
        headings = groups;
      }
      const params = { withHidden: false, page, name: searchName.trim() || undefined };
      const data =
        sort === 'similar'
          ? await getDirectoryPeople({ ...params, closestPersonId: person.id })
          : await getOrderedPeople(params, sort === 'custom');
      if (revision !== searchRevision) return;
      people = [...new Map([...people, ...data.people].map((p) => [p.id, p])).values()];
      nextPage = data.hasNextPage ? page + 1 : undefined;
    } catch (error) {
      if (revision === searchRevision) handleError(error, $t('errors.failed_to_load_people'));
    } finally {
      if (revision === searchRevision) loading = false;
    }
  };

  function reload(delay = 0) {
    clearTimeout(timer);
    searchRevision++;
    people = [];
    headings = undefined;
    nextPage = undefined;
    scrollArea.scrollTop = 0;
    loading = true;
    timer = setTimeout(() => void loadPage(1), delay);
  }
  const loadNextPage = () => {
    if (nextPage && !loading) void loadPage(nextPage);
  };

  onMount(() => {
    const from = new URL(previousRoute, document.baseURI);
    if (from.pathname === Route.people() && !['recent', 'ignored'].includes(from.searchParams.get('peopleSort') ?? ''))
      sort = 'custom';
    reload();
    return () => {
      clearTimeout(timer);
      searchRevision++;
    };
  });

  const handleSwapPeople = async () => {
    // eslint-disable-next-line unicorn/no-unreadable-array-destructuring
    [person, selectedPeople[0]] = [selectedPeople[0], person];
    if (sort === 'similar') reload();
    await goto(Route.viewPerson(person, { previousRoute, action: 'merge' }));
  };

  const onSelect = async (selected: PersonResponseDto) => {
    if (selectedIds.has(selected.id)) {
      selectedPeople = selectedPeople.filter((person) => person.id !== selected.id);
      return;
    }

    if (selectedPeople.length >= 5) {
      toastManager.warning($t('merge_people_limit'));
      return;
    }

    selectedPeople = [selected, ...selectedPeople];

    if (selectedPeople.length === 1 && !person.name && selected.name) {
      await handleSwapPeople();
    }
  };

  const handleMerge = async () => {
    const isConfirm = await modalManager.showDialog({ prompt: $t('merge_people_prompt') });
    if (!isConfirm) {
      return;
    }

    try {
      let results = await mergePeople({ mergePersonDto: { ids: [person.id, ...selectedPeople.map(({ id }) => id)] } });
      const mergedPerson = await getPerson({ id: person.id });
      const count = results.filter(({ success }) => success).length;
      toastManager.primary($t('merged_people_count', { values: { count } }));
      onMerge(mergedPerson);
    } catch (error) {
      handleError(error, $t('cannot_merge_people'));
    }
  };
</script>

<section
  transition:fly={{ y: 500, duration: 100, easing: quintOut }}
  class="absolute inset-s-0 top-0 size-full bg-light"
>
  <ControlAppBar onClose={onBack}>
    {#snippet leading()}
      {#if hasSelection}
        {$t('selected_count', { values: { count: selectedPeople.length } })}
      {:else}
        {$t('merge_people')}
      {/if}
      <div></div>
    {/snippet}
    {#snippet trailing()}
      <Button leadingIcon={mdiMerge} size="small" shape="round" disabled={!hasSelection} onclick={handleMerge}>
        {$t('merge')}
      </Button>
    {/snippet}
  </ControlAppBar>
  <section class="h-full px-4 pt-18 sm:px-10">
    <section id="merge-face-selector" class="flex h-full flex-col">
      <div class="shrink-0 overflow-x-auto py-2">
        <p class="mb-2 text-center uppercase dark:text-white">{$t('choose_matching_people_to_merge')}</p>

        <div class="mx-auto grid w-max grid-flow-col-dense place-items-center gap-3">
          {#each selectedPeople as person (person.id)}
            <div animate:flip={{ duration: 250, easing: quintOut }}>
              <FaceThumbnail border circle {person} selectable thumbnailSize={80} onClick={() => onSelect(person)} />
            </div>
          {/each}

          {#if hasSelection}
            <div class="relative h-full">
              <div class="flex h-full flex-col justify-between">
                <div class="flex h-full items-center justify-center">
                  <Icon icon={mdiCallMerge} size="48" class="rotate-90 dark:text-white" />
                </div>
                {#if selectedPeople.length === 1}
                  <div class="absolute bottom-2">
                    <IconButton
                      shape="round"
                      color="secondary"
                      variant="ghost"
                      aria-label={$t('swap_merge_direction')}
                      icon={mdiSwapHorizontal}
                      size="large"
                      onclick={handleSwapPeople}
                    />
                  </div>
                {/if}
              </div>
            </div>
          {/if}
          <FaceThumbnail {person} border circle selectable={false} thumbnailSize={104} />
        </div>
      </div>
      <div class="flex flex-wrap items-center justify-between gap-2 py-2">
        <div class="h-10 min-w-36 flex-1 md:max-w-80">
          <SearchBar
            bind:name={searchName}
            placeholder={$t('search_people')}
            showLoadingSpinner={loading}
            onSearch={({ force } = {}) => reload(force ? 0 : 200)}
            onReset={() => reload()}
          />
        </div>
        <PeopleSortSelect
          similarity
          value={sort}
          onchange={(value) => {
            sort = value;
            reload();
          }}
        />
      </div>
      <div bind:this={scrollArea} class="min-h-0 flex-1 immich-scrollbar overflow-y-auto pb-6">
        {#if !loading && sort === 'custom' && !headings}<span role="alert">{$t('errors.something_went_wrong')}</span
          >{/if}
        {#each sections.titles as title, index (title)}
          {@render section(
            title,
            sections.groups.get(title)!,
            index === sections.titles.length - 1 && sections.ungrouped.length === 0,
          )}
        {/each}
        {#if sections.ungrouped.length || sections.titles.length === 0}
          {@render section('', sections.ungrouped, true)}
        {/if}
        {#if !nextPage && !loading && visible.length === 0}
          <p class="py-8 text-center text-subtle">{$t(searchName ? 'search_no_people_named' : 'search_no_people')}</p>
        {/if}
      </div>
      {#snippet section(title: string, members: PersonResponseDto[], last = true)}
        {#if sections.titles.length}
          <div class="mt-5 flex items-center gap-2">
            <h3 class="min-w-0 text-base font-semibold wrap-anywhere text-immich-fg dark:text-immich-dark-fg">
              {title || $t('ungrouped')}
            </h3>
            <span class="min-w-4 grow border-t border-gray-200 dark:border-zinc-700"></span>
          </div>
        {/if}
        <PeopleInfiniteScroll people={members} hasNextPage={last && !!nextPage} pageKey={nextPage} {loadNextPage}>
          {#snippet children({ person: candidate })}
            <button
              type="button"
              aria-pressed={selectedIds.has(candidate.id)}
              aria-label={hideNames || !candidate.name ? $t('select_people') : candidate.name}
              class="w-full rounded-xl border-2 border-transparent p-2 transition-all hover:border-immich-primary/50 hover:bg-gray-200 hover:shadow-sm aria-pressed:border-immich-primary aria-pressed:bg-immich-primary/10 hover:dark:border-immich-dark-primary/25 dark:hover:bg-immich-dark-primary/20"
              onclick={() => onSelect(candidate)}
            >
              <div><PeoplePortrait person={candidate} {hideNames} /></div>
              {#if !hideNames}<span
                  class="mt-2 block truncate rounded-2xl bg-white py-2 text-center text-sm text-primary dark:bg-immich-dark-gray"
                  >{candidate.name || $t('unknown')}</span
                >{/if}
            </button>
          {/snippet}
        </PeopleInfiniteScroll>
      {/snippet}
    </section>
  </section>
</section>
