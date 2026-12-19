<script lang="ts">
  import { headingReorder } from '#lib/actions/album-heading-order.ts';
  import { scrollMemory } from '#lib/actions/scroll-memory.svelte.ts';
  import { shortcut } from '#lib/actions/shortcut.ts';
  import OnEvents from '#lib/components/OnEvents.svelte';
  import RatingFilter from '#lib/components/album-page/RatingFilter.svelte';
  import UserPageLayout from '#lib/components/layouts/UserPageLayout.svelte';
  import { QueryParameter } from '#lib/constants.ts';
  import SearchBar from '#lib/elements/SearchBar.svelte';
  import { authManager } from '#lib/managers/auth-manager.svelte.ts';
  import AlbumHeadingModal from '#lib/modals/AlbumHeadingModal.svelte';
  import PeopleFilterModal from '#lib/modals/PeopleFilterModal.svelte';
  import PersonMergeSuggestionModal from '#lib/modals/PersonMergeSuggestionModal.svelte';
  import { searchDirectoryPeople } from '#lib/queries/people-directory.ts';
  import {
    savePeopleHeadings,
    savePeopleOrder,
    setIgnoredPeople,
    setPeopleTimelineExcluded,
    type PeoplePlacement,
  } from '#lib/queries/people-preferences.ts';
  import { Route } from '#lib/route.ts';
  import { getPeopleUserActions } from '#lib/services/person-user.service.ts';
  import { handleUpdatePersonName } from '#lib/services/person.service.ts';
  import { customPeopleOrders, locale } from '#lib/stores/preferences.store.ts';
  import { websocketEvents } from '#lib/stores/websocket.ts';
  import { browsePreferences } from '#lib/utils/browse-preferences.ts';
  import { encodeRatings } from '#lib/utils/browse-ratings.ts';
  import { cardReorder, moveCard, orderCards, type InsertSide } from '#lib/utils/card-order.ts';
  import { handleError } from '#lib/utils/handle-error.ts';
  import { normalizeSearchString } from '#lib/utils/string-utils.ts';
  import { getClusterGroupUsers, getPerson, type PersonResponseDto, type UserResponseDto } from '@immich/sdk';
  import { ActionButton, Button, Field, Icon, IconButton, Switch, modalManager, toastManager } from '@immich/ui';
  import {
    mdiAccountOff,
    mdiCheckCircle,
    mdiCircleOutline,
    mdiDragVertical,
    mdiEyeOffOutline,
    mdiEyeOutline,
    mdiPencilOutline,
    mdiTune,
  } from '@mdi/js';
  import { onMount, tick, untrack } from 'svelte';
  import { t } from 'svelte-i18n';
  import { goto } from '$app/navigation';
  import { page } from '$app/state';
  import type { PageData } from './$types';
  import PeopleCard from './PeopleCard.svelte';
  import PeopleInfiniteScroll from './PeopleInfiniteScroll.svelte';
  import PeoplePortrait from './PeoplePortrait.svelte';
  import PeopleSortSelect from './PeopleSortSelect.svelte';
  import PeopleTabs, { inlinePeopleTabs } from './PeopleTabs.svelte';
  import { peopleSections } from './people-directory.ts';

  interface Props {
    data: PageData;
  }

  let { data }: Props = $props();

  function listUrl(url: URL) {
    if (!url.search) url.searchParams.set('view', 'list');
    return url;
  }
  const preferences = browsePreferences('people');
  let hideNames = $state(preferences.read('hideNames') === 'true');
  function changeNameVisibility(hidden: boolean) {
    hideNames = hidden;
    preferences.save('hideNames', String(hidden));
  }

  const ratings = $derived(data.ratings);
  async function changeRatings(next: (number | null)[]) {
    cancelSelection();
    preferences.saveRatings(next);
    const url = new URL(page.url.href);
    url.searchParams.delete('peoplePage');
    url.searchParams.set('ratings', next.length > 0 ? encodeRatings(next) : 'all');
    await goto(listUrl(url), { reset: false, replace: true });
  }
  let searchName = $state('');
  let newName = $state('');
  $effect(() => {
    searchName = data.filter.name ?? '';
    if (!untrack(() => paging)) cancelSelection();
  });
  let personMerge1 = $state<PersonResponseDto>();
  let personMerge2 = $state<PersonResponseDto>();
  let potentialMergePeople: PersonResponseDto[] = $state([]);
  let editingPerson: PersonResponseDto | null = $state(null);

  let clusterGroupUsers: UserResponseDto[] = $state([]);

  onMount(async () => {
    try {
      const users = await getClusterGroupUsers({ id: authManager.user.clusterGroupId });
      clusterGroupUsers = users.filter(({ id }) => id !== authManager.user.id);
    } catch (error) {
      handleError(error, $t('errors.something_went_wrong'));
    }
  });

  onMount(() =>
    websocketEvents.on('on_person_thumbnail', (personId: string) => {
      for (const person of people) {
        if (person.id === personId) {
          person.updatedAt = new Date().toISOString();
        }
      }
    }),
  );

  const handleSearchByName = async () => {
    const url = new URL(page.url.href);
    url.searchParams.delete('peoplePage');
    const getSearchedPeople = url.searchParams.get(QueryParameter.SEARCHED_PEOPLE);
    if (getSearchedPeople !== searchName) {
      cancelSelection();
      if (searchName) {
        url.searchParams.set(QueryParameter.SEARCHED_PEOPLE, searchName);
      } else {
        url.searchParams.delete(QueryParameter.SEARCHED_PEOPLE);
      }
      await goto(listUrl(url), { reset: false, replace: true, refreshAll: true });
    }
  };

  const handleMerge = async () => {
    if (!editingPerson || !personMerge1 || !personMerge2) {
      return;
    }

    const response = await modalManager.show(PersonMergeSuggestionModal, {
      personToMerge: personMerge1,
      personToBeMergedInto: personMerge2,
      potentialMergePeople,
    });

    if (!response) {
      await updateName(personMerge1.id, newName);
      return;
    }

    const [personToMerge, personToBeMergedInto] = response;

    const mergedPerson = await getPerson({ id: personToBeMergedInto.id });

    people = people.filter((person: PersonResponseDto) => person.id !== personToMerge.id);
    people = people.map((person: PersonResponseDto) => (person.id === personToBeMergedInto.id ? mergedPerson : person));

    if (personToBeMergedInto.name !== newName && editingPerson.id === personToBeMergedInto.id) {
      /*
       *
       * If the user merges one of the suggested people into the person he's editing, it's merging the suggested person AND renames
       * the person he's editing
       *
       */
      await handleUpdatePersonName({ id: personToBeMergedInto.id, name: newName }, { notify: true });
    }
  };

  const handleMergePeople = async (detail: PersonResponseDto) => {
    await goto(Route.viewPerson(detail, { previousRoute: page.url.pathname + page.url.search, action: 'merge' }));
  };

  const hasFilter = $derived(Object.values(data.filter).some((value) => value !== undefined));

  const handleFilter = async () => {
    const filter = await modalManager.show(PeopleFilterModal, { filter: data.filter });
    if (!filter) {
      return;
    }

    const url = new URL(page.url.href);
    url.searchParams.delete('peoplePage');
    cancelSelection();
    for (const [key, value] of [
      [QueryParameter.SHARED_BY_ID, filter.sharedById],
      [QueryParameter.SHARED_WITH_ID, filter.sharedWithId],
      [QueryParameter.IS_FAVORITE, filter.isFavorite],
    ] as const) {
      if (value === undefined) {
        url.searchParams.delete(key);
      } else {
        url.searchParams.set(key, String(value));
      }
    }

    await goto(listUrl(url), { reset: false });
  };

  let people = $derived(data.people.people);
  const { ManageAccess } = $derived(
    getPeopleUserActions($t, clusterGroupUsers, data.people.hasNextPage || data.current > 1 ? undefined : people),
  );

  const filteredPeople = $derived(people.filter((person) => !person.isHidden));
  const order = $derived($customPeopleOrders[authManager.user.id] ?? []);
  const visiblePeople = $derived(data.custom && order.length > 0 ? orderCards(filteredPeople, order) : filteredPeople);

  let headings = $derived(data.headings?.titles ?? {});
  let headingOrder = $derived(data.headings?.order ?? []);
  let savingHeadings = $state(false);
  let selecting = $state(false);
  let selected = $state<string[]>([]);
  let rangeStart: { id: string; before: string[] } | undefined;
  function cancelSelection() {
    rangeStart = undefined;
    selecting = false;
    selected = [];
  }
  async function changeTimeline(excluded: boolean) {
    if (selected.length === 0 || savingHeadings) return;
    const scope = data;
    savingHeadings = true;
    try {
      await setPeopleTimelineExcluded(selected, excluded);
      if (scope !== data) return;
      cancelSelection();
      toastManager.primary($t('settings_saved'));
    } catch (error) {
      handleError(error, $t('errors.unable_to_save_settings'));
    } finally {
      savingHeadings = false;
    }
  }
  async function changeIgnored(ids: string[]) {
    if (ids.length === 0 || savingHeadings) return;
    savingHeadings = true;
    const scope = data;
    try {
      await setIgnoredPeople(ids, !scope.ignored);
      if (scope !== data) return;
      cancelSelection();
      await goto(page.url.href, { replace: true, reset: false, refreshAll: true });
    } catch (error) {
      handleError(error, $t('errors.unable_to_save_settings'));
    } finally {
      savingHeadings = false;
    }
  }
  async function changeSort(custom: boolean) {
    const url = new URL(page.url.href);
    url.searchParams.delete('peoplePage');
    url.searchParams.set('peopleSort', custom ? 'custom' : 'recent');
    cancelSelection();
    await goto(listUrl(url), { replace: true, reset: false });
  }
  const sections = $derived(peopleSections(visiblePeople, data.custom ? headings : undefined, headingOrder));
  // 所有小标题也包含未加载或被搜索条件过滤的人物所属的组。
  const allTitles = $derived.by(() => {
    const all = new Set(Object.values(headings).filter(Boolean));
    return [...new Set([...headingOrder.filter((title) => all.has(title)), ...sections.titles, ...all])];
  });
  const canMoveHeading = $derived(!selecting && sections.titles.length > 1);
  async function moveHeading(source: string, target: string) {
    if (!canMoveHeading || savingHeadings || source === target) return;
    const scope = data;
    const visible = sections.titles;
    const base = allTitles;
    const next = moveCard(base, visible, source, target);
    if (next === base) return;
    const focused = document.activeElement;
    savingHeadings = true;
    try {
      await savePeopleHeadings(authManager.user.id, { headingOrder: JSON.stringify(next) });
      if (data !== scope) return;
      headingOrder = next;
    } catch (error) {
      handleError(error, $t('people_heading_order_failed'));
    } finally {
      savingHeadings = false;
      await tick();
      if (
        focused instanceof HTMLButtonElement &&
        focused.dataset.headingHandle === source &&
        focused.isConnected &&
        document.activeElement === document.body
      )
        focused.focus({ preventScroll: true });
    }
  }
  async function assignHeading(
    scope: PageData,
    user: string,
    keys: string[],
    value: string,
    title?: string,
    placement?: PeoplePlacement,
  ) {
    const patch = Object.fromEntries(keys.map((id) => [id, value]));
    const updated = { ...headings, ...patch };
    const remaining = new Set(Object.values(updated).filter(Boolean));
    // 改名保留原位置，合并到已有标题时沿用目标位置。
    const next = headingOrder
      .map((name) => (name === title && !headingOrder.includes(value) ? value : name))
      .filter((name) => remaining.has(name));
    if (!title && headingOrder.length === 0 && sections.titles.length > 1 && sections.titles.includes(value)) {
      next.push(...sections.titles.filter((name) => remaining.has(name)));
    }
    const changed = next.some((name, i) => headingOrder[i] !== name) || next.length !== headingOrder.length;
    await savePeopleHeadings(user, changed ? { ...patch, headingOrder: JSON.stringify(next) } : patch, placement);
    if (data === scope) {
      headings = updated;
      headingOrder = next;
    }
  }
  async function editHeading(title?: string) {
    const scope = data;
    const user = authManager.user.id;
    const keys = title ? Object.keys(headings).filter((id) => headings[id] === title) : selected;
    const saved = await modalManager.show(AlbumHeadingModal, {
      label: '',
      keys,
      editing: !!title,
      headings,
      choices: allTitles,
      savePeople: async (value: string) => {
        await assignHeading(scope, user, keys, value, title);
      },
    });
    if (!saved || scope !== data) return;
    cancelSelection();
    await refreshGroups();
  }
  async function refreshGroups() {
    // 分组数量改变会移动未分组的分页边界。
    if (data.people.hasNextPage || data.batches > 1 || data.current > 1) {
      await goto(page.url.href, { replace: true, reset: false, refreshAll: true });
    }
  }
  async function moveToHeading(ids: string[], to: string, placement?: PeoplePlacement) {
    if (!data.headings || savingHeadings) return;
    const keys = ids.filter((id) => (headings[id] ?? '') !== to);
    if (keys.length === 0) return;
    const scope = data;
    savingHeadings = true;
    try {
      await assignHeading(scope, authManager.user.id, keys, to, undefined, placement);
      if (scope !== data) return;
      cancelSelection();
      await refreshGroups();
    } catch (error) {
      handleError(error, $t('errors.unable_to_save_settings'));
    } finally {
      savingHeadings = false;
    }
  }
  const draggable = $derived(data.custom && !selecting && !savingHeadings);
  async function movePerson(source: string, target: string, side?: InsertSide) {
    if (!draggable) return;
    const from = headings[source] ?? '';
    const groupDrop = target.startsWith('group:');
    const to = groupDrop ? target.slice(6) : (headings[target] ?? '');
    if (from !== to) {
      let placement: PeoplePlacement | undefined;
      if (side) {
        const visible = visiblePeople.map(({ id }) => id);
        placement = {
          previous: order.length > 0 ? order : visible,
          next: moveCard(order, visible, source, target, side),
        };
      }
      return moveToHeading([source], to, placement);
    }
    if (groupDrop) return;
    const members = from ? sections.groups.get(from) : sections.ungrouped;
    if (!members) return;
    savePeopleOrder(
      moveCard(
        order,
        members.map(({ id }) => id),
        source,
        target,
      ),
    );
  }

  const countVisiblePeople = $derived(data.people.total - data.people.hidden);
  const groupedCount = $derived(visiblePeople.length - sections.ungrouped.length);
  const total = $derived(Math.max(0, countVisiblePeople - groupedCount));
  const pages = $derived(Math.max(1, Math.ceil(total / data.pageSize)));
  const current = $derived(Math.min(data.current, pages));
  const start = $derived((current - 1) * data.pageSize);
  const membersOnPage = $derived(
    data.custom ? sections.ungrouped.slice(start, start + data.pageSize) : sections.ungrouped,
  );
  function selectPortrait(id: string, event: MouseEvent) {
    if (savingHeadings || paging) return;
    if (event.shiftKey && rangeStart) {
      // 按实际显示顺序跨分组连选，只计入当前页可见的未分组人物。
      const ids = [...sections.titles.flatMap((title) => sections.groups.get(title)!), ...membersOnPage].map(
        (person) => person.id,
      );
      const from = ids.indexOf(rangeStart.id);
      const to = ids.indexOf(id);
      if (from !== -1 && to !== -1) {
        const range = ids.slice(Math.min(from, to), Math.max(from, to) + 1);
        const keep = event.ctrlKey || event.metaKey ? selected : rangeStart.before;
        selected = [...new Set([...keep, ...range])];
        return;
      }
    }
    // 普通点击与 Ctrl / ⌘ 点击都只切换当前头像，保留其他勾选。
    selected = selected.includes(id) ? selected.filter((other) => other !== id) : [...selected, id];
    rangeStart = { id, before: selected };
  }
  let pageTop: HTMLElement | undefined = $state();
  let paging = $state(false);
  async function changePage(target: number) {
    if (paging || savingHeadings || target < 1 || target > pages || target === current) return;
    const url = new URL(page.url.href);
    if (target === 1) url.searchParams.delete('peoplePage');
    else url.searchParams.set('peoplePage', String(target));
    rangeStart = undefined;
    paging = true;
    try {
      await goto(listUrl(url), { reset: false, replace: true });
      await tick();
      pageTop?.scrollIntoView({ block: 'start' });
    } finally {
      paging = false;
    }
  }

  const onNameChangeInputFocus = (person: PersonResponseDto) => {
    editingPerson = person;
    newName = person.name;
  };

  const onNameChangeSubmit = async (name: string, targetPerson: PersonResponseDto) => {
    try {
      if (name === targetPerson.name) {
        return;
      }

      if (name === '') {
        await updateName(targetPerson.id, '');
        return;
      }

      const personWithSimilarName = await findPeopleWithSimilarName(name, targetPerson.id);
      if (personWithSimilarName) {
        personMerge1 = targetPerson;
        personMerge2 = personWithSimilarName;
        potentialMergePeople = people
          .filter(
            (person: PersonResponseDto) =>
              normalizeSearchString(personMerge2?.name ?? '') === normalizeSearchString(person.name) &&
              person.id !== personMerge2?.id &&
              person.id !== personMerge1?.id &&
              !person.isHidden,
          )
          .slice(0, 3);
        await handleMerge();
        return;
      }
      await updateName(targetPerson.id, name);
    } catch (error) {
      handleError(error, $t('errors.unable_to_save_name'));
    }
  };

  const onNameChangeInputUpdate = (event: Event) => {
    if (event.target) {
      newName = (event.target as HTMLInputElement).value;
    }
  };

  const updateName = async (id: string, name: string) => {
    await handleUpdatePersonName({ id, name });
    newName = '';
  };

  const findPeopleWithSimilarName = async (name: string, personId: string) => {
    const searchResult = await searchDirectoryPeople({ name, withHidden: false });
    const normalizedName = normalizeSearchString(name);
    return searchResult.find(
      (person) => normalizeSearchString(person.name) === normalizedName && person.id !== personId && person.name,
    );
  };

  const onPersonUpdate = (response: PersonResponseDto) => {
    people = people.map((person: PersonResponseDto) => {
      if (person.id === response.id) {
        return response;
      }
      return person;
    });
  };
</script>

<OnEvents
  {onPersonUpdate}
  onPeopleHeadingsUpdate={(updated) => {
    headings = updated.titles;
    headingOrder = updated.order;
  }}
/>

{#snippet peopleHeader()}
  <span class="me-3 text-base font-semibold whitespace-nowrap">{$t('people')}</span>
  {#if inlinePeopleTabs.current}<PeopleTabs />{/if}
{/snippet}

<UserPageLayout
  titleContent={data.ignored ? undefined : peopleHeader}
  title={$t(data.ignored ? 'ignored_people' : 'people')}
  description={countVisiblePeople === 0 && !searchName ? undefined : `(${countVisiblePeople.toLocaleString($locale)})`}
  {@attach scrollMemory({ routeStartsWith: Route.people() })}
>
  {#snippet buttons()}
    {#if data.ignored}<Button size="small" variant="outline" onclick={() => goto(Route.people() + '?view=list')}
        >{$t('people')}</Button
      >{:else}
      <div class="ms-3 flex min-w-0 items-center gap-2">
        <div class="flex min-w-0 items-center gap-2 overflow-x-auto">
          <Field label={$t('hide_people_names')} class="w-auto shrink-0 whitespace-nowrap">
            <Switch bind:checked={() => hideNames, changeNameVisibility} />
          </Field>

          <div class="hidden sm:block">
            <div class="h-10 w-40 xl:w-56 2xl:w-80">
              <SearchBar
                bind:name={searchName}
                placeholder={$t('search_people')}
                onSearch={() => handleSearchByName()}
                showLoadingSpinner={false}
                onReset={() => handleSearchByName()}
              />
            </div>
          </div>
          <ActionButton action={ManageAccess} />
        </div>
        <IconButton
          shape="round"
          color="secondary"
          variant="ghost"
          indicator={hasFilter ? 'primary' : undefined}
          icon={mdiTune}
          aria-label={$t('filters')}
          onclick={handleFilter}
        />
        <PeopleSortSelect
          value={data.custom ? 'custom' : 'recent'}
          onchange={(sort) => changeSort(sort === 'custom')}
        />
      </div>
    {/if}{/snippet}

  {#if !data.ignored && !inlinePeopleTabs.current}<PeopleTabs />{/if}
  {#if data.ignored}<p class="py-3 text-sm text-subtle">{$t('ignored_people_description')}</p>{/if}
  {#if countVisiblePeople > 0 || !data.ignored}
    <div class="sticky top-0 z-10 flex flex-wrap items-center gap-3 bg-immich-bg py-2 dark:bg-immich-dark-bg">
      {#if !data.ignored && !selecting}
        <Button
          leadingIcon={mdiAccountOff}
          onclick={() => goto(Route.ignoredPeople())}
          size="small"
          variant="ghost"
          color="secondary">{$t('ignored_people')}</Button
        >
      {/if}
      {#if selecting}
        <Button
          size="small"
          leadingIcon={mdiEyeOffOutline}
          disabled={selected.length === 0 || savingHeadings}
          onclick={() => changeTimeline(true)}
        >
          {$t('exclude_people_timeline')} ({selected.length})
        </Button>
        <Button
          size="small"
          variant="outline"
          leadingIcon={mdiEyeOutline}
          disabled={selected.length === 0 || savingHeadings}
          onclick={() => changeTimeline(false)}
        >
          {$t('restore_people_timeline')}
        </Button>
        <Button size="small" disabled={selected.length === 0 || savingHeadings} onclick={() => changeIgnored(selected)}
          >{$t(data.ignored ? 'restore' : 'ignore_people')} ({selected.length})</Button
        >
        {#if data.custom && data.headings}
          {#if allTitles.length}
            <select
              aria-label={$t('move_to')}
              class="max-w-60 rounded-lg border border-gray-200 bg-transparent p-2 text-sm text-primary disabled:opacity-50 dark:border-zinc-700 dark:bg-immich-dark-gray"
              disabled={selected.length === 0 || savingHeadings}
              onchange={(event) => {
                const menu = event.currentTarget;
                const destination = menu.value;
                menu.selectedIndex = 0;
                void moveToHeading(selected, destination);
              }}
            >
              <option disabled selected>{$t('move_to')}</option>
              {#each [...allTitles, ''] as destination (destination)}
                <option value={destination} disabled={selected.every((id) => (headings[id] ?? '') === destination)}>
                  {destination || $t('ungrouped')}
                </option>
              {/each}
            </select>
          {/if}
          <Button size="small" disabled={selected.length === 0 || savingHeadings} onclick={() => editHeading()}
            >{$t('people_heading_set')} ({selected.length})</Button
          >
        {/if}<Button size="small" variant="ghost" disabled={savingHeadings} onclick={cancelSelection}
          >{$t('cancel')}</Button
        >
        <p class="w-full text-sm text-subtle">
          <span class="hidden pointer-fine:inline">{$t('people_selection_hint')} </span>{$t('people_timeline_hint')}
        </p>
      {:else if countVisiblePeople > 0}
        <Button size="small" variant="outline" disabled={savingHeadings} onclick={() => (selecting = true)}
          >{$t('select_people')}</Button
        >
        {#if groupedCount > 0 && total > 0}<Button
            size="small"
            variant="ghost"
            onclick={() => pageTop?.scrollIntoView({ block: 'start' })}>{$t('ungrouped')} ({total}) ↓</Button
          >{/if}
        {#if data.custom && !data.headings}<span role="alert">{$t('errors.something_went_wrong')}</span>
        {:else if data.custom && visiblePeople.length > 1}<span class="text-sm text-subtle"
            >{$t('drag_to_reorder')}</span
          >{/if}
      {/if}
      {#if !data.ignored && !selecting}
        <div class="ms-auto max-w-full overflow-x-auto"><RatingFilter {ratings} onchange={changeRatings} /></div>
      {/if}
    </div>
  {/if}
  {#if countVisiblePeople > 0}
    <div class="people-directory" use:cardReorder={draggable ? movePerson : undefined}>
      <div data-heading-list={authManager.user.id}>
        {#each sections.titles as title (title)}
          {@render section(title, sections.groups.get(title)!)}
        {/each}
      </div>
      {#if sections.ungrouped.length || sections.titles.length === 0}
        <div bind:this={pageTop} class="scroll-mt-20">
          {@render section('', membersOnPage)}
          {#if pages > 1}{@render pager()}{/if}
        </div>
      {/if}
      {#if sections.titles.length > 0 && sections.ungrouped.length === 0}
        <div
          class="empty-group mt-4 rounded-lg border border-dashed p-3 text-sm text-subtle"
          data-order-target="group:"
        >
          {$t('ungrouped')}
        </div>
      {/if}
    </div>
    {#snippet pager()}
      <nav
        class="flex flex-wrap items-center justify-center gap-2 py-3 text-sm text-subtle tabular-nums"
        aria-label={$t('people_page_jump')}
      >
        <span class="me-2">{start + 1}–{start + membersOnPage.length} / {total}</span>
        <Button
          size="small"
          variant="outline"
          disabled={paging || savingHeadings || current <= 1}
          onclick={() => changePage(current - 1)}>{$t('people_page_previous')}</Button
        >
        <select
          aria-label={$t('people_page_jump')}
          class="rounded-lg border border-gray-200 bg-immich-bg px-2 py-1.5 text-sm text-primary dark:border-zinc-700 dark:bg-immich-dark-bg"
          value={current}
          disabled={paging || savingHeadings}
          onchange={(event) => changePage(Number(event.currentTarget.value))}
        >
          {#each Array.from({ length: pages }) as _, i (i)}<option value={i + 1}>{i + 1} / {pages}</option>{/each}
        </select>
        <Button
          size="small"
          variant="outline"
          disabled={paging || savingHeadings || current >= pages}
          onclick={() => changePage(current + 1)}>{$t('people_page_next')}</Button
        >
      </nav>
    {/snippet}
    {#snippet section(title: string, members: PersonResponseDto[])}
      <div data-order-target={'group:' + title}>
        {#if title || sections.titles.length}
          <div class="mt-5 flex items-center gap-2">
            <h3 class="min-w-0 text-base font-semibold wrap-anywhere text-immich-fg dark:text-immich-dark-fg">
              {#if title && canMoveHeading}
                <button
                  type="button"
                  use:headingReorder={moveHeading}
                  data-heading-handle={title}
                  class="flex min-h-9 max-w-full touch-none items-center gap-1 rounded-md pe-2 text-start select-none hover:bg-subtle hover:text-immich-primary focus-visible:outline-2 focus-visible:outline-primary active:cursor-grabbing enabled:cursor-grab disabled:cursor-wait dark:hover:text-immich-dark-primary"
                  disabled={savingHeadings}
                  aria-keyshortcuts="Alt+ArrowUp Alt+ArrowDown"
                  title={$t('people_heading_reorder')}
                  ><span class="shrink-0 text-gray-500 dark:text-gray-300"
                    ><Icon icon={mdiDragVertical} size="20" /></span
                  >{title}</button
                >
              {:else}{title || $t('ungrouped')}{/if}
            </h3>
            {#if title && !selecting}<IconButton
                size="small"
                variant="ghost"
                icon={mdiPencilOutline}
                disabled={savingHeadings}
                aria-label={$t('people_heading_edit')}
                onclick={() => editHeading(title)}
              />{/if}
            <span class="min-w-4 grow border-t border-gray-200 dark:border-zinc-700"></span>
          </div>
        {/if}
        {#if !title && pages > 1}{@render pager()}{/if}
        <PeopleInfiniteScroll directory {draggable} people={members}>
          {#snippet children({ person })}
            <div class="relative">
              <div
                inert={selecting}
                class="rounded-xl border-2 border-transparent p-2 transition-all hover:border-immich-primary/50 hover:bg-gray-200 hover:shadow-sm hover:dark:border-immich-dark-primary/25 dark:hover:bg-immich-dark-primary/20"
              >
                {#if data.ignored}<a
                    href={Route.viewPerson(person, {
                      previousRoute: page.url.pathname + page.url.search,
                      ratings: 'all',
                    })}
                    ><PeoplePortrait {person} {hideNames} />{#if !hideNames && person.name}<p
                        class="mt-2 truncate text-center text-sm"
                      >
                        {person.name}
                      </p>{/if}</a
                  >{:else}
                  <PeopleCard
                    onIgnore={() => changeIgnored([person.id])}
                    ratings={browsePreferences(`person:${person.id}`).read('ratings') ??
                      (ratings.length > 0 ? encodeRatings(ratings) : 'all')}
                    {person}
                    {hideNames}
                    onMergePeople={() => handleMergePeople(person)}
                  />

                  {#if !hideNames}
                    <input
                      type="text"
                      class="mt-2 w-full rounded-2xl border-gray-100 bg-white py-2 text-center text-sm text-primary placeholder-gray-400 dark:border-gray-900 dark:bg-immich-dark-gray"
                      value={person.name}
                      placeholder={$t('add_a_name')}
                      use:shortcut={{ shortcut: { key: 'Enter' }, onShortcut: (e) => e.currentTarget.blur() }}
                      onfocusin={() => onNameChangeInputFocus(person)}
                      onfocusout={() => onNameChangeSubmit(newName, person)}
                      oninput={(event) => onNameChangeInputUpdate(event)}
                    />
                  {/if}
                {/if}
              </div>
              {#if selecting}
                <button
                  type="button"
                  aria-label={hideNames || !person.name ? $t('select_people') : person.name}
                  aria-pressed={selected.includes(person.id)}
                  disabled={savingHeadings}
                  class="absolute inset-0 flex justify-end rounded-xl p-2 text-immich-primary select-none hover:bg-immich-primary/10 aria-pressed:bg-immich-primary/10 aria-pressed:ring-2 aria-pressed:ring-immich-primary"
                  onclick={(event) => selectPortrait(person.id, event)}
                  oncontextmenu={(event) => {
                    // macOS 会把 Ctrl + 左键转换成上下文菜单事件。
                    if (!event.ctrlKey) return;
                    event.preventDefault();
                    selectPortrait(person.id, event);
                  }}
                >
                  <span class="h-fit rounded-full bg-white"
                    ><Icon icon={selected.includes(person.id) ? mdiCheckCircle : mdiCircleOutline} size="24" /></span
                  >
                </button>
              {/if}
            </div>
          {/snippet}
        </PeopleInfiniteScroll>
      </div>
    {/snippet}
  {:else}
    <div class="flex min-h-[calc(66vh-11rem)] w-full place-content-center items-center dark:text-white">
      <div class="flex flex-col content-center items-center text-center">
        <Icon icon={mdiAccountOff} size="3.5em" />
        <p class="mt-5 line-clamp-2 max-w-lg overflow-hidden text-3xl font-medium">
          {$t(data.ignored ? 'ignored_people_empty' : searchName ? 'search_no_people_named' : 'search_no_people', {
            values: { name: searchName },
          })}
        </p>
      </div>
    </div>
  {/if}
</UserPageLayout>

<style>
  .people-directory :global([data-insert-side]) {
    position: relative;
  }
  .people-directory :global([data-insert-side])::after {
    content: '';
    position: absolute;
    inset-block: 0;
    width: 4px;
    border-radius: 2px;
    background: var(--color-primary);
    pointer-events: none;
  }
  .people-directory :global([data-insert-side='before'])::after {
    inset-inline-start: 0;
  }
  .people-directory :global([data-insert-side='after'])::after {
    inset-inline-end: 0;
  }
  .people-directory:not(:has([data-order-id]:global(.opacity-50))) .empty-group {
    display: none;
  }
</style>
