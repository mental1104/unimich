<script lang="ts">
  import { localizedLocationManager } from '#lib/managers/localized-location-manager.svelte.ts';
  import { offlinePlaces } from '#lib/managers/offline-places.svelte.ts';
  import { searchManager } from '#lib/managers/search-manager.svelte.ts';
  import { handlePromiseError } from '#lib/utils.ts';
  import type { LocationKind } from '#lib/utils/localized-location.ts';
  import { combine, searchCircle } from '#lib/utils/offline-places.ts';
  import { SearchSuggestionType, getSearchSuggestions } from '@immich/sdk';
  import { Icon } from '@immich/ui';
  import { mdiCheck, mdiClose, mdiMagnify } from '@mdi/js';
  import { onMount, tick, untrack } from 'svelte';
  import { t } from 'svelte-i18n';
  import GeoCircleEditor from './GeoCircleEditor.svelte';
  import NearbyPlace from './NearbyPlace.svelte';

  let filters = $derived(searchManager.filter.location);
  let countries = $state<string[]>([]);
  let states = $state<string[]>([]);
  let cities = $state<string[]>([]);
  let query = $state('');
  let selectedIndex = $state(-1);
  let pending = $state(0);
  const id = $props.id();
  const kinds: LocationKind[] = ['country', 'state', 'city'];
  const normalize = (value: string) => value.normalize('NFKD').replaceAll(/\p{M}/gu, '').toLocaleLowerCase().trim();
  let country = $derived(filters.country);
  let stateFilter = $derived(filters.state);
  let entries = $derived([
    ...countries.map((value) => ({ kind: 'country' as const, value })),
    ...states.map((value) => ({ kind: 'state' as const, value })),
    ...cities.map((value) => ({ kind: 'city' as const, value })),
  ]);
  let matches = $derived.by(() => {
    const words = normalize(query).split(/\s+/).filter(Boolean);
    if (words.length === 0) return [];
    const context = { country, state: stateFilter };
    const matches = entries.filter(({ kind, value }) => {
      const terms = [
        localizedLocationManager.display(kind, value, context) || $t('unknown'),
        ...localizedLocationManager.searchTerms(kind, value, context),
      ]
        .map((value) => normalize(value))
        .join(' ');
      return words.every((word) => terms.includes(word));
    });
    const nearby = offlinePlaces
      .search(query)
      .map((place, index) => ({ kind: 'nearby' as const, value: String(index), place }));
    // 直接输入图库中的城市名时保留原有筛选，地标和个人地点则按 GPS 范围检索。
    const exact = matches.filter(
      ({ kind, value }) => normalize(localizedLocationManager.display(kind, value, context)) === normalize(query),
    );
    return [...exact, ...nearby, ...matches.filter((match) => !exact.includes(match))];
  });
  const circle = $derived(searchManager.filter.geo);
  const center = $derived(circle && offlinePlaces.describe({ latitude: circle[0], longitude: circle[1] }, true));

  async function suggestions(request: Parameters<typeof getSearchSuggestions>[0]) {
    pending = untrack(() => pending) + 1;
    try {
      return await getSearchSuggestions(request);
    } finally {
      pending--;
    }
  }
  async function updateCountries() {
    const values = await suggestions({ $type: SearchSuggestionType.Country, includeNull: true });
    countries = [...new Set(values.map((value) => (value === null ? '' : value)))];
  }
  async function updateStates(selectedCountry?: string) {
    states = [];
    const values = await suggestions({
      $type: SearchSuggestionType.State,
      country: selectedCountry,
      includeNull: true,
    });
    // 旧请求不能覆盖用户刚切换的地点范围，也不因辅助列表刷新删除已保存条件。
    if (filters.country === selectedCountry)
      states = [...new Set(values.map((value) => (value === null ? '' : value)))];
  }
  async function updateCities(selectedCountry?: string, selectedState?: string) {
    cities = [];
    const values = await suggestions({
      $type: SearchSuggestionType.City,
      country: selectedCountry,
      state: selectedState,
    });
    if (filters.country === selectedCountry && filters.state === selectedState)
      cities = [...new Set(values.map((value) => (value === null ? '' : value)))];
  }
  $effect(() => handlePromiseError(updateStates(country)));
  $effect(() => handlePromiseError(updateCities(country, stateFilter)));
  onMount(() => {
    void offlinePlaces.load();
    handlePromiseError(updateCountries());
  });

  function select(match: (typeof matches)[number]) {
    if (match.kind === 'nearby') {
      searchManager.filter.geo = searchCircle(match.place);
      // 旧地名可能来自相邻省份，不应与刚选择的坐标取交集。
      for (const key of kinds) filters[key] = undefined;
      query = '';
      selectedIndex = -1;
      return;
    }
    const { kind, value } = match;
    const next = filters[kind] === value ? undefined : value;
    if (next !== undefined) {
      if (kind === 'country') {
        filters.state = undefined;
        filters.city = undefined;
      } else if (kind === 'state') filters.city = undefined;
    }
    filters[kind] = next;
  }
</script>

<GeoCircleEditor bind:circle={searchManager.filter.geo} />

<div data-testid="search-location-section">
  {#if center?.title && circle}
    <div class="mb-3 rounded-lg bg-primary/10 px-3 py-2 text-sm" data-testid="nearby-center">
      <p class="font-medium">{combine(center.title, center.subtitle)}</p>
      <span class="text-xs opacity-75">{$t('geo_search_circle')}</span>
    </div>
  {/if}
  <label for={id} class="mb-2 block text-sm font-medium">{$t('search_location_name')}</label>
  <div
    class="flex items-center gap-2 rounded-lg border border-light-200 px-3 focus-within:border-primary dark:border-dark-500"
  >
    <Icon icon={mdiMagnify} size="18" class="shrink-0 opacity-50" />
    <input
      {id}
      type="search"
      autocomplete="off"
      class="min-h-11 min-w-0 flex-1 bg-transparent text-sm outline-hidden"
      placeholder={$t('search_location_name')}
      aria-describedby={`${id}-hint`}
      role="combobox"
      aria-autocomplete="list"
      aria-controls={`${id}-results`}
      aria-expanded={!!query.trim()}
      aria-activedescendant={selectedIndex >= 0 && selectedIndex < Math.min(matches.length, 30)
        ? `${id}-result-${selectedIndex}`
        : undefined}
      bind:value={query}
      oninput={() => (selectedIndex = -1)}
      onkeydown={(event) => {
        if (event.isComposing) return;
        if (event.key === 'Enter') {
          event.preventDefault();
          event.stopPropagation();
          const match = matches[selectedIndex] ?? matches[0];
          if (match) select(match);
        } else if (event.key === 'ArrowDown' || event.key === 'ArrowUp') {
          event.preventDefault();
          const count = Math.min(matches.length, 30);
          selectedIndex =
            selectedIndex < 0
              ? event.key === 'ArrowDown'
                ? 0
                : count - 1
              : (selectedIndex + (event.key === 'ArrowDown' ? 1 : -1) + count) % (count || 1);
          void tick().then(() =>
            document
              .querySelector(`[id="${CSS.escape(id)}-result-${CSS.escape(String(selectedIndex))}"]`)
              ?.scrollIntoView({ block: 'nearest' }),
          );
        } else if (event.key === 'Escape' && query) {
          event.stopPropagation();
          query = '';
          selectedIndex = -1;
        }
      }}
    />
  </div>
  <p id={`${id}-hint`} class="mt-2 text-xs text-immich-fg/60 dark:text-immich-dark-fg/60">
    {$t('search_location_prompt')}
  </p>
  <div class="mt-3 flex flex-wrap gap-2">
    {#each kinds as kind (kind)}
      {#if filters[kind] !== undefined}
        <button
          type="button"
          class="flex items-center gap-2 rounded-lg bg-primary/10 px-2.5 py-1.5 text-xs text-primary dark:text-immich-dark-primary"
          aria-label={$t('search_panel_remove', {
            values: {
              condition: `${$t(kind)}: ${localizedLocationManager.display(kind, filters[kind], filters) || $t('unknown')}`,
            },
          })}
          onclick={() => (filters[kind] = undefined)}
        >
          {$t(kind)} · {localizedLocationManager.display(kind, filters[kind], filters) || $t('unknown')}
          <Icon icon={mdiClose} size="14" />
        </button>
      {/if}
    {/each}
  </div>
  {#if query.trim()}
    <div
      class="mt-3 max-h-56 overflow-y-auto rounded-lg border border-light-200 dark:border-dark-500"
      id={`${id}-results`}
      role="listbox"
      aria-label={$t('search_location_matches')}
      aria-busy={pending > 0}
    >
      {#each matches.slice(0, 30) as match, index (`${match.kind}:${match.value}`)}
        <button
          type="button"
          class="flex min-h-11 w-full items-center gap-3 px-3 py-2 text-start text-sm hover:bg-light-100 focus-visible:outline-2 focus-visible:outline-primary data-[active=true]:bg-primary/10 dark:hover:bg-dark-600"
          id={`${id}-result-${index}`}
          role="option"
          aria-selected={index === selectedIndex}
          data-active={index === selectedIndex}
          onclick={() => select(match)}
        >
          {#if match.kind === 'nearby'}
            <NearbyPlace place={match.place} />
          {:else}
            <span class="min-w-0 flex-1 wrap-anywhere"
              >{localizedLocationManager.display(match.kind, match.value, filters) || $t('unknown')}</span
            >
            <span class="shrink-0 text-xs opacity-50">{$t(match.kind)}</span>
            {#if filters[match.kind] === match.value}<Icon
                icon={mdiCheck}
                size="16"
                class="shrink-0 text-primary"
              />{/if}
          {/if}
        </button>
      {:else}
        <p class="p-3 text-sm opacity-60" role="status">{pending ? $t('loading') : $t('no_results')}</p>
      {/each}
    </div>
    {#if matches.length > 30}<p class="mt-2 text-xs opacity-60">{$t('search_location_refine')}</p>{/if}
  {/if}
</div>
