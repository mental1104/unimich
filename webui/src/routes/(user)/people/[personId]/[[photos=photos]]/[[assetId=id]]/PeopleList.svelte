<script lang="ts">
  import SearchPeople from '#lib/components/faces-page/PeopleSearch.svelte';
  import { authManager } from '#lib/managers/auth-manager.svelte.ts';
  import { customPeopleOrders } from '#lib/stores/preferences.store.ts';
  import { orderCards } from '#lib/utils/card-order.ts';
  import { type PersonResponseDto } from '@immich/sdk';
  import { IconButton } from '@immich/ui';
  import { mdiSwapVertical } from '@mdi/js';
  import { t } from 'svelte-i18n';
  import PeopleInfiniteScroll from '../../../PeopleInfiniteScroll.svelte';
  import FaceThumbnail from './FaceThumbnail.svelte';

  interface Props {
    screenHeight: number;
    people: PersonResponseDto[];
    peopleToNotShow: PersonResponseDto[];
    onSelect: (person: PersonResponseDto) => void;
    nextPage?: number | undefined;
    loadNextPage?: () => void;
    handleSearch?: (sortFaces: boolean) => void;
  }

  let { screenHeight, people, peopleToNotShow, onSelect, handleSearch, nextPage, loadNextPage }: Props = $props();
  let searchedPeopleLocal: PersonResponseDto[] = $state([]);
  let sortBySimilarity = $state(false);
  let name = $state('');

  const filteredPeople = $derived(
    (name ? searchedPeopleLocal : people).filter((person) =>
      peopleToNotShow.every((unselectedPerson) => unselectedPerson.id !== person.id),
    ),
  );
  const order = $derived(handleSearch && !sortBySimilarity ? $customPeopleOrders[authManager.user.id] : undefined);
  const showPeople = $derived(order?.length ? orderCards(filteredPeople, order) : filteredPeople);
</script>

<div class="flex h-14 w-40 place-items-center gap-4 sm:w-48 md:w-full">
  <div class="md:w-96">
    <SearchPeople type="searchBar" placeholder={$t('search_people')} bind:searchName={name} bind:searchedPeopleLocal />
  </div>

  {#if handleSearch}
    <IconButton
      shape="round"
      color="secondary"
      variant="ghost"
      icon={mdiSwapVertical}
      onclick={() => {
        sortBySimilarity = !sortBySimilarity;
        handleSearch(sortBySimilarity);
      }}
      aria-label={$t('sort_people_by_similarity')}
    />
  {/if}
</div>

<div
  class="mt-6 immich-scrollbar overflow-y-auto rounded-3xl bg-gray-200 p-10 dark:bg-immich-dark-gray"
  style:max-height={screenHeight - 400 + 'px'}
>
  <PeopleInfiniteScroll
    people={showPeople}
    hasNextPage={!name && !!nextPage}
    pageKey={nextPage}
    {loadNextPage}
    gridClass="grid-col-2 grid gap-8 md:grid-cols-3 lg:grid-cols-6 xl:grid-cols-8 2xl:grid-cols-10"
  >
    {#snippet children({ person })}
      <FaceThumbnail {person} onClick={() => onSelect(person)} circle border selectable />
    {/snippet}
  </PeopleInfiniteScroll>
</div>
