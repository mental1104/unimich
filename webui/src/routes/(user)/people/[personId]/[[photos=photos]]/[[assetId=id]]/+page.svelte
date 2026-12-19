<script lang="ts">
  import { clickOutside } from '#lib/actions/click-outside.ts';
  import { listNavigation } from '#lib/actions/list-navigation.ts';
  import { scrollMemoryClearer } from '#lib/actions/scroll-memory.svelte.ts';
  import ActionMenuItem from '#lib/components/ActionMenuItem.svelte';
  import OnEvents from '#lib/components/OnEvents.svelte';
  import RatingFilter from '#lib/components/album-page/RatingFilter.svelte';
  import ImageThumbnail from '#lib/components/assets/thumbnail/ImageThumbnail.svelte';
  import PersonIndicator from '#lib/components/faces-page/PersonIndicator.svelte';
  import ControlAppBar from '#lib/components/shared-components/ControlAppBar.svelte';
  import ButtonContextMenu from '#lib/components/shared-components/context-menu/ButtonContextMenu.svelte';
  import MenuOption from '#lib/components/shared-components/context-menu/MenuOption.svelte';
  import AssetSelectControlBar from '#lib/components/timeline/AssetSelectControlBar.svelte';
  import PhotoOrder from '#lib/components/timeline/PhotoOrder.svelte';
  import Timeline from '#lib/components/timeline/Timeline.svelte';
  import ChangeDate from '#lib/components/timeline/actions/ChangeDateAction.svelte';
  import ChangeDescription from '#lib/components/timeline/actions/ChangeDescriptionAction.svelte';
  import ChangeLocation from '#lib/components/timeline/actions/ChangeLocationAction.svelte';
  import DeleteAssets from '#lib/components/timeline/actions/DeleteAssetsAction.svelte';
  import DownloadAction from '#lib/components/timeline/actions/DownloadAction.svelte';
  import FavoriteAction from '#lib/components/timeline/actions/FavoriteAction.svelte';
  import SelectAllAssets from '#lib/components/timeline/actions/SelectAllAction.svelte';
  import SetVisibilityAction from '#lib/components/timeline/actions/SetVisibilityAction.svelte';
  import { PersonPageViewMode, QueryParameter, SessionStorageKey } from '#lib/constants.ts';
  import { assetMultiSelectManager } from '#lib/managers/asset-multi-select-manager.svelte.ts';
  import { assetViewerManager } from '#lib/managers/asset-viewer-manager.svelte.ts';
  import { TimelineManager } from '#lib/managers/timeline-manager/timeline-manager.svelte.ts';
  import type { TimelineAsset } from '#lib/managers/timeline-manager/types.ts';
  import PersonEditModal from '#lib/modals/PersonEditModal.svelte';
  import PersonMergeSuggestionModal from '#lib/modals/PersonMergeSuggestionModal.svelte';
  import { searchDirectoryPeople } from '#lib/queries/people-directory.ts';
  import { movePersonFirst } from '#lib/queries/people-preferences.ts';
  import { Route } from '#lib/route.ts';
  import { getAssetBulkActions } from '#lib/services/asset.service.ts';
  import { getPersonActions, groupPerson, handleUpdatePersonName } from '#lib/services/person.service.ts';
  import { locale } from '#lib/stores/preferences.store.ts';
  import { websocketEvents } from '#lib/stores/websocket.ts';
  import { getPeopleThumbnailUrl } from '#lib/utils.ts';
  import { browsePreferences } from '#lib/utils/browse-preferences.ts';
  import { encodeRatings } from '#lib/utils/browse-ratings.ts';
  import { handleError } from '#lib/utils/handle-error.ts';
  import { pageReturn } from '#lib/utils/page-return.ts';
  import { photoOrder } from '#lib/utils/photo-order.svelte.ts';
  import { normalizeSearchString } from '#lib/utils/string-utils.ts';
  import { AssetTypeEnum, AssetVisibility, updatePerson, type PersonResponseDto } from '@immich/sdk';
  import {
    ActionButton,
    CommandPaletteDefaultProvider,
    ContextMenuButton,
    IconButton,
    LoadingSpinner,
    modalManager,
    toastManager,
    type ActionItem,
  } from '@immich/ui';
  import {
    mdiAccountBoxOutline,
    mdiAccountMultipleCheckOutline,
    mdiArrowCollapseUp,
    mdiArrowLeft,
    mdiDotsVertical,
    mdiFolderAccountOutline,
    mdiPencilOutline,
  } from '@mdi/js';
  import { DateTime } from 'luxon';
  import { onMount } from 'svelte';
  import { t } from 'svelte-i18n';
  import { afterNavigate, goto, refreshAll } from '$app/navigation';
  import { page } from '$app/state';
  import type { PageData } from './$types';
  import EditNameInput from './EditNameInput.svelte';
  import MergeFaceSelector from './MergeFaceSelector.svelte';
  import UnmergeFaceSelector from './UnmergeFaceSelector.svelte';

  interface Props {
    data: PageData;
  }

  let { data }: Props = $props();

  let person = $derived(data.person);
  const altNames = $derived([
    ...new Set(person.otherPeople.map(({ name }) => name).filter((name) => !!name && name !== person.name)),
  ]);
  let thumbnailData = $derived(getPeopleThumbnailUrl(person));

  let timelineManager = $state<TimelineManager>() as TimelineManager;
  let movingFirst = $state(false);
  const personId = $derived(data.person.id);
  const preferences = $derived(browsePreferences(`person:${personId}`));
  // 人物列表携带的是默认筛选，优先恢复此人的快照。直接链接仍可临时指定星级。
  let ratings = $derived(
    preferences.ratings(
      page.url.searchParams.has(QueryParameter.PREVIOUS_ROUTE)
        ? (preferences.read('ratings') ?? page.url.searchParams.get('ratings'))
        : page.url.searchParams.get('ratings'),
    ),
  );
  function selectRatings(next: (number | null)[]) {
    ratings = preferences.saveRatings(next);
    if (page.url.searchParams.has('ratings')) {
      const url = new URL(page.url.href);
      url.searchParams.delete('ratings');
      void goto(url, { replace: true, reset: false });
    }
  }
  const media = $derived(page.url.searchParams.get('media'));
  const mediaType = $derived(
    media === 'video' ? AssetTypeEnum.Video : media === 'photo' ? AssetTypeEnum.Image : undefined,
  );
  function selectMedia(value: string) {
    const url = new URL(page.url.href);
    if (value === 'all') url.searchParams.delete('media');
    else url.searchParams.set('media', value);
    url.searchParams.delete('at');
    return goto(url, { replace: true, reset: false });
  }
  let viewMode: PersonPageViewMode = $state(PersonPageViewMode.VIEW_ASSETS);
  const sorting = $derived(photoOrder(preferences));
  const numberOfAssets = $derived(
    sorting.value === 'random' ? data.statistics.assets : (timelineManager?.assetCount ?? data.statistics.assets),
  );
  const options = $derived.by(() => ({
    ...sorting.timeline,
    assetType: viewMode === PersonPageViewMode.SELECT_PERSON ? AssetTypeEnum.Image : mediaType,
    ratings: encodeRatings(ratings),
    visibility: AssetVisibility.Timeline,
    personId: data.person.id,
    withPartners: true,
  }));

  let isEditingName = $state(false);
  let previousRoute = $state<string>(Route.explore());
  let personMerge1: PersonResponseDto | undefined = $state();
  let personMerge2: PersonResponseDto | undefined = $state();
  let potentialMergePeople: PersonResponseDto[] = $state([]);
  let isSuggestionSelectedByUser = $state(false);

  let personName = $derived(person.name);
  let suggestedPeople: PersonResponseDto[] = $state([]);

  /**
  Save the word used to search people name: for example,
  if searching 'r' and the server returns 15 people with names starting with 'r',
  there's no need to search again people with name starting with 'ri'.
  However, it needs to make a new api request if searching 'r' returns 20 names (arbitrary value, the limit sent back by the server).
  or if the new search word starts with another word / letter
  */
  let isSearchingPeople = $state(false);
  let suggestionContainer: HTMLElement | undefined = $state();

  onMount(() => {
    const action = page.url.searchParams.get(QueryParameter.ACTION);
    const fallbackRoute = page.params.assetId ? Route.viewPerson(data.person) : Route.people();

    previousRoute = Route.continue(page.url.searchParams.get(QueryParameter.PREVIOUS_ROUTE), fallbackRoute).toString();

    if (action === 'merge') {
      viewMode = PersonPageViewMode.MERGE_PEOPLE;
    }

    return websocketEvents.on('on_person_thumbnail', (personId: string) => {
      if (person.id === personId) {
        thumbnailData = getPeopleThumbnailUrl(person, Date.now().toString());
      }
    });
  });

  const returnToList = pageReturn(() => previousRoute);
  const handleEscape = async () => {
    if (assetMultiSelectManager.selectionActive) {
      assetMultiSelectManager.clear();
      return;
    }

    await returnToList();
    return;
  };

  const updateAssetCount = async () => {
    await refreshAll();
  };

  afterNavigate(({ from, shallow, type }) => {
    if (shallow || type === 'popstate') return;

    // Prevent setting previousRoute to the current page.
    if (from?.url && from.route.id !== page.route.id) {
      previousRoute = from.url.href;
    }
  });

  const handleUnmerge = () => {
    timelineManager.removeAssets(assetMultiSelectManager.assets.map((a) => a.id));
    assetMultiSelectManager.clear();
    viewMode = PersonPageViewMode.VIEW_ASSETS;
  };

  const handleReassignAssets = () => {
    viewMode = PersonPageViewMode.UNASSIGN_ASSETS;
  };

  const fromGraphMerge = () =>
    page.url.searchParams.get(QueryParameter.ACTION) === 'merge' &&
    new URL(previousRoute, document.baseURI).pathname === Route.peopleGraph();

  const handleMerge = async (person: PersonResponseDto) => {
    if (fromGraphMerge()) return handleGoBack();
    await updateAssetCount();
    await handleGoBack();

    data = { ...data, person };
  };

  let savingPortrait = $state(false);
  const handleSelectFeaturePhoto = async (assetId: string) => {
    if (savingPortrait) {
      return;
    }
    savingPortrait = true;
    const id = person.id;
    try {
      const updated = await updatePerson({ id: person.id, personUpdateDto: { featureFaceAssetId: assetId } });
      if (person.id !== id) return;
      person = updated;
      toastManager.primary($t('feature_photo_updated'));
    } catch (error) {
      handleError(error, $t('errors.unable_to_set_feature_photo'));
      return;
    } finally {
      savingPortrait = false;
    }

    assetMultiSelectManager.clear();

    viewMode = PersonPageViewMode.VIEW_ASSETS;
  };

  const handleMergeSuggestion = async (): Promise<{ merged: boolean }> => {
    if (!personMerge1 || !personMerge2) {
      return { merged: false };
    }

    const result = await modalManager.show(PersonMergeSuggestionModal, {
      personToMerge: personMerge1,
      personToBeMergedInto: personMerge2,
      potentialMergePeople,
    });

    if (!result) {
      return { merged: false };
    }

    const [, personToBeMergedInto] = result;

    if (personToBeMergedInto.name !== personName && person.id === personToBeMergedInto.id) {
      await updateAssetCount();
      return { merged: true };
    }
    await goto(Route.viewPerson(personToBeMergedInto), { replaceState: true });
    return { merged: true };
  };

  const handleSuggestPeople = async (person2: PersonResponseDto) => {
    isEditingName = false;
    if (person.id !== person2.id) {
      potentialMergePeople = [];
      personMerge1 = person;
      personMerge2 = person2;
      isSuggestionSelectedByUser = true;

      await handleMergeSuggestion();
    }
  };

  const changeName = async () => {
    viewMode = PersonPageViewMode.VIEW_ASSETS;
    person.name = personName;
    isEditingName = false;

    if (isSuggestionSelectedByUser) {
      // User canceled the merge
      isSuggestionSelectedByUser = false;
      return;
    }

    person = (await handleUpdatePersonName({ id: person.id, name: personName }, { notify: true })) ?? person;
  };

  const handleCancelEditName = () => {
    isSearchingPeople = false;
    isEditingName = false;
  };

  const handleNameChange = async (name: string) => {
    isEditingName = false;
    potentialMergePeople = [];
    personName = name;

    if (person.name === personName) {
      return;
    }
    if (name === '') {
      await changeName();
      return;
    }

    const result = await searchDirectoryPeople({ name: personName, withHidden: false });

    const normalizedPersonName = normalizeSearchString(personName);
    const existingPerson = result.find(
      ({ name, id }: PersonResponseDto) =>
        normalizeSearchString(name) === normalizedPersonName && id !== person.id && name,
    );
    if (existingPerson) {
      personMerge2 = existingPerson;
      personMerge1 = person;
      potentialMergePeople = result
        .filter(
          (person: PersonResponseDto) =>
            normalizeSearchString(personMerge2?.name ?? '') === normalizeSearchString(person.name) &&
            person.id !== personMerge2?.id &&
            person.id !== personMerge1?.id &&
            !person.isHidden,
        )
        .slice(0, 3);
      const { merged } = await handleMergeSuggestion();
      if (merged) {
        return;
      }
    }
    await changeName();
  };

  const handleGoBack = async () => {
    if (fromGraphMerge()) {
      await goto(previousRoute, { replace: true });
      return;
    }
    viewMode = PersonPageViewMode.VIEW_ASSETS;
    if (page.url.searchParams.has(QueryParameter.ACTION)) {
      const url = new URL(page.url.href);
      url.searchParams.delete(QueryParameter.ACTION);
      await goto(url);
    }
  };

  const handleDeleteAssets = async (assetIds: string[]) => {
    timelineManager.removeAssets(assetIds);
    await updateAssetCount();
  };

  const handleUndoDeleteAssets = async (assets: TimelineAsset[]) => {
    timelineManager.upsertAssets(assets);
    await updateAssetCount();
  };

  const handleSetVisibility = (assetIds: string[]) => {
    timelineManager.removeAssets(assetIds);
    assetMultiSelectManager.clear();
  };

  const onPersonUpdate = async (response: PersonResponseDto) => {
    if (response.id !== person.id) {
      return;
    }

    if (response.isHidden) {
      await goto(previousRoute);
      return;
    }

    person = response;
  };

  const handlePersonAssetDelete = async ({ id, assetId }: { id: string; assetId: string }) => {
    if (id !== person.id) {
      return;
    }
    timelineManager.removeAssets([assetId]);
    await updateAssetCount();
  };

  const {
    Timeline: TimelineAction,
    Edit,
    Favorite,
    Unfavorite,
    HidePerson,
    ShowPerson,
    Access,
  } = $derived(getPersonActions($t, person));
  const SelectFeaturePhoto: ActionItem = {
    title: $t('select_featured_photo'),
    icon: mdiAccountBoxOutline,
    onAction: () => {
      viewMode = PersonPageViewMode.SELECT_PERSON;
    },
  };

  const Merge: ActionItem = {
    title: $t('merge_people'),
    icon: mdiAccountMultipleCheckOutline,
    onAction: () => {
      viewMode = PersonPageViewMode.MERGE_PEOPLE;
    },
    shortcuts: { key: 'm' },
  };

  const Group: ActionItem = {
    title: $t('people_heading_set'),
    icon: mdiFolderAccountOutline,
    onAction: () => {
      const id = personId;
      return groupPerson(id, () => personId === id);
    },
  };
  const personActions = $derived([
    SelectFeaturePhoto,
    Edit,
    Group,
    TimelineAction,
    HidePerson,
    ShowPerson,
    Merge,
    Favorite,
    Unfavorite,
  ]);
  const personActionsEnabled = $derived(!assetViewerManager.isViewing && !assetMultiSelectManager.selectionActive);
</script>

<OnEvents
  {onPersonUpdate}
  onPersonAssetDelete={handlePersonAssetDelete}
  onAssetsDelete={updateAssetCount}
  onAssetsArchive={updateAssetCount}
  onAssetsUnarchive={updateAssetCount}
/>
<CommandPaletteDefaultProvider name={$t('person')} actions={personActionsEnabled ? personActions : []} />

<main
  class="relative z-0 h-dvh overflow-hidden px-2 pt-(--navbar-height) md:px-6 md:pt-(--navbar-height-md)"
  {@attach scrollMemoryClearer({
    routeStartsWith: Route.people(),
    beforeClear: () => {
      sessionStorage.removeItem(SessionStorageKey.INFINITE_SCROLL_PAGE);
    },
  })}
>
  {#key person.id}
    <Timeline
      enableAssetContextMenu
      onSetPortrait={viewMode === PersonPageViewMode.VIEW_ASSETS ? handleSelectFeaturePhoto : undefined}
      enableRouting={true}
      {person}
      bind:timelineManager
      {options}
      assetInteraction={assetMultiSelectManager}
      isSelectionMode={viewMode === PersonPageViewMode.SELECT_PERSON}
      singleSelect={viewMode === PersonPageViewMode.SELECT_PERSON}
      onSelect={(asset) => {
        if (viewMode === PersonPageViewMode.SELECT_PERSON) return handleSelectFeaturePhoto(asset.id);
      }}
      onEscape={handleEscape}
    >
      {#if viewMode === PersonPageViewMode.VIEW_ASSETS}
        <!-- Person information block -->
        <div
          class="relative w-fit p-4 pt-12 sm:px-6"
          use:clickOutside={{
            onOutclick: handleCancelEditName,
            onEscape: isEditingName ? handleCancelEditName : undefined,
          }}
          use:listNavigation={suggestionContainer}
        >
          <section class="flex w-64 place-items-center border-black sm:w-96">
            {#if isEditingName}
              <EditNameInput
                {person}
                bind:suggestedPeople
                name={person.name}
                bind:isSearchingPeople
                onChange={handleNameChange}
                {thumbnailData}
              />
            {:else}
              <div class="relative flex gap-4">
                <div class="@container relative size-13.5">
                  <ImageThumbnail
                    circle
                    shadow
                    url={thumbnailData}
                    altText={person.name}
                    widthStyle="100%"
                    hidden={person.isHidden}
                  />
                  <PersonIndicator {person} />
                </div>
                <div class="flex flex-col text-start text-primary">
                  <div class="flex gap-2">
                    <button type="button" title={$t('edit_name')} onclick={() => (isEditingName = true)}>
                      <p class="w-max-40 sm:w-max-72 truncate text-start font-medium">
                        {person.name || $t('add_a_name')}
                      </p>
                    </button>
                    <IconButton
                      icon={mdiPencilOutline}
                      shape="round"
                      size="small"
                      variant="ghost"
                      onclick={() => modalManager.show(PersonEditModal, { person })}
                      aria-label={$t('edit')}
                    />
                  </div>
                  {#if altNames.length > 0}
                    <p class="text-sm text-gray-500 dark:text-gray-400">
                      {$t('also_known_as')}
                      {new Intl.ListFormat($locale).format(altNames)}
                    </p>
                  {/if}
                  {#if sorting.value !== 'random' || !mediaType}
                    <p class="text-sm text-gray-500 dark:text-gray-400">
                      {$t('assets_count', { values: { count: numberOfAssets } })}
                    </p>
                  {/if}
                  {#if person.birthDate}
                    <p class="text-sm text-gray-500 dark:text-gray-400">
                      {$t('person_birthdate', {
                        values: {
                          date: DateTime.fromISO(person.birthDate).toLocaleString(
                            {
                              month: 'numeric',
                              day: 'numeric',
                              year: 'numeric',
                            },
                            { locale: $locale },
                          ),
                        },
                      })}
                    </p>
                  {/if}
                </div>
              </div>
            {/if}
          </section>
          {#if isEditingName}
            <div class="absolute z-1 w-64 sm:w-96">
              {#if isSearchingPeople}
                <div
                  class="flex h-14 place-items-center rounded-b-lg border border-gray-400 bg-gray-200 p-2 dark:border-immich-dark-gray dark:bg-gray-700"
                >
                  <div class="flex w-full place-items-center">
                    <LoadingSpinner />
                  </div>
                </div>
              {:else}
                <div bind:this={suggestionContainer}>
                  {#each suggestedPeople as person, index (person.id)}
                    <button
                      type="button"
                      class="flex h-14 w-full place-items-center border border-gray-200 bg-gray-100 p-2 hover:bg-gray-300 focus:bg-gray-300 dark:border-immich-dark-gray dark:bg-gray-700 hover:dark:bg-[#232932] focus:dark:bg-[#232932] {index ===
                      suggestedPeople.length - 1
                        ? 'rounded-b-lg border-b'
                        : ''}"
                      onclick={() => handleSuggestPeople(person)}
                    >
                      <ImageThumbnail
                        circle
                        shadow
                        url={getPeopleThumbnailUrl(person)}
                        altText={person.name}
                        widthStyle="2rem"
                        heightStyle="2rem"
                      />
                      <p class="ms-4 text-gray-700 dark:text-gray-100">{person.name}</p>
                    </button>
                  {/each}
                </div>
              {/if}
            </div>
          {/if}
        </div>
      {/if}
    </Timeline>
  {/key}
</main>

<header>
  {#if assetMultiSelectManager.selectionActive}
    <AssetSelectControlBar>
      {const Actions = $derived(getAssetBulkActions($t))}
      <CommandPaletteDefaultProvider name={$t('assets')} actions={Object.values(Actions)} />
      <ActionButton action={Actions.CreateSharedLink} />

      <SelectAllAssets {timelineManager} assetInteraction={assetMultiSelectManager} />

      {#if assetMultiSelectManager.assets.length === 1 && assetMultiSelectManager.assets[0].isImage}
        <IconButton
          icon={mdiAccountBoxOutline}
          aria-label={$t('set_as_featured_photo')}
          title={$t('set_as_featured_photo')}
          disabled={savingPortrait}
          onclick={() => handleSelectFeaturePhoto(assetMultiSelectManager.assets[0].id)}
        />
      {/if}
      <ActionButton action={Actions.AddToAlbum} />
      <FavoriteAction
        removeFavorite={assetMultiSelectManager.isAllFavorite}
        onFavorite={(ids, isFavorite) => timelineManager.update(ids, (asset) => (asset.isFavorite = isFavorite))}
      />
      <ButtonContextMenu icon={mdiDotsVertical} title={$t('menu')}>
        <DownloadAction menuItem filename={person.name || 'immich'} />
        <MenuOption
          icon={mdiAccountMultipleCheckOutline}
          text={$t('fix_incorrect_match')}
          onClick={handleReassignAssets}
        />
        <ChangeDate menuItem />
        <ChangeDescription menuItem />
        <ChangeLocation menuItem />
        <ActionMenuItem action={Actions.Archive} />
        <ActionMenuItem action={Actions.Unarchive} />
        <ActionMenuItem action={Actions.Tag} />
        <SetVisibilityAction menuItem onVisibilitySet={handleSetVisibility} />
        <DeleteAssets
          menuItem
          onAssetDelete={(assetIds) => handleDeleteAssets(assetIds)}
          onUndoDelete={(assets) => handleUndoDeleteAssets(assets)}
        />
      </ButtonContextMenu>
    </AssetSelectControlBar>
  {:else}
    {#if viewMode === PersonPageViewMode.VIEW_ASSETS}
      <ControlAppBar backIcon={mdiArrowLeft} onClose={returnToList}>
        {#snippet trailing()}
          <select
            aria-label={$t('media_type')}
            class="h-10 shrink-0 rounded-full bg-gray-100 px-3 text-sm dark:bg-gray-800"
            value={mediaType ? media : 'all'}
            onchange={(event) => selectMedia(event.currentTarget.value)}
          >
            <option value="all">{$t('all')}</option>
            <option value="photo">{$t('photos')}</option>
            <option value="video">{$t('videos')}</option>
          </select>
          <RatingFilter {ratings} onchange={selectRatings} />
          <PhotoOrder value={sorting.value} onchange={sorting.select} />
          <IconButton
            icon={mdiArrowCollapseUp}
            aria-label={$t('move_person_first')}
            title={$t('move_person_first')}
            disabled={movingFirst}
            onclick={async () => {
              movingFirst = true;
              try {
                await movePersonFirst(personId);
              } finally {
                movingFirst = false;
              }
            }}
          />
          <ActionButton action={Access} />
          <ContextMenuButton items={personActions} aria-label={$t('open')} />
        {/snippet}
      </ControlAppBar>
    {/if}

    {#if viewMode === PersonPageViewMode.SELECT_PERSON}
      <ControlAppBar onClose={() => (viewMode = PersonPageViewMode.VIEW_ASSETS)}>
        {#snippet leading()}
          {$t('select_featured_photo')}
        {/snippet}
      </ControlAppBar>
    {/if}
  {/if}
</header>

{#if viewMode === PersonPageViewMode.UNASSIGN_ASSETS}
  <UnmergeFaceSelector
    assetIds={assetMultiSelectManager.assets.map((a) => a.id)}
    personAssets={person}
    onClose={() => (viewMode = PersonPageViewMode.VIEW_ASSETS)}
    onConfirm={handleUnmerge}
  />
{/if}

{#if viewMode === PersonPageViewMode.MERGE_PEOPLE}
  <MergeFaceSelector {previousRoute} {person} onBack={handleGoBack} onMerge={handleMerge} />
{/if}
