<script lang="ts">
  import { authManager } from '#lib/managers/auth-manager.svelte.ts';
  import { searchManager } from '#lib/managers/search-manager.svelte.ts';
  import { suggest, type Match } from '#lib/queries/quick-search.ts';
  import { Icon } from '@immich/ui';
  import { mdiCameraIris, mdiCameraOutline, mdiMagnify, mdiMapMarkerOutline } from '@mdi/js';
  import { tick } from 'svelte';
  import { t } from 'svelte-i18n';

  let {
    onChoose,
    onActiveSelectionChange,
  }: { onChoose: (match: Match) => void; onActiveSelectionChange: (id: string | undefined) => void } = $props();
  const labels = {
    person: 'people',
    city: 'city',
    state: 'state',
    country: 'country',
    make: 'make',
    model: 'camera_model',
    lensModel: 'lens_model',
  } as const;
  const id = $props.id();
  let matches = $state.raw<Match[]>([]);
  let index = $state(-1);
  const text = $derived(searchManager.filter.query.trim());

  $effect(() => {
    const query = text;
    matches = [];
    clearSelection();
    if (!query || !authManager.authenticated || authManager.isSharedLink) return;
    const user = authManager.user.id;
    const controller = new AbortController();
    const timer = setTimeout(
      () =>
        suggest(user, query, controller.signal, (items) => {
          // 键盘选定后固定候选位置，避免迟到的结果改变回车目标。
          if (index === -1) matches = items;
        }),
      220,
    );
    return () => {
      clearTimeout(timer);
      controller.abort();
    };
  });

  export function clearSelection() {
    index = -1;
    onActiveSelectionChange(undefined);
  }
  export function moveSelection(direction: 1 | -1) {
    if (matches.length === 0) return false;
    const next = index === -1 && direction === -1 ? matches.length - 1 : index + direction;
    if (next >= 0 && next < matches.length) {
      index = next;
      const target = id + '-' + index;
      onActiveSelectionChange(target);
      void tick().then(() => document.querySelector('#' + CSS.escape(target))?.scrollIntoView({ block: 'nearest' }));
    } else {
      clearSelection();
    }
    return true;
  }
  export function selectActiveOption() {
    if (index < 0 || index >= matches.length) return false;
    onChoose(matches[index]);
    return true;
  }
</script>

{#if matches.length}
  <div
    role="listbox"
    aria-label={$t('suggestions')}
    class="max-h-[min(38svh,22rem)] overflow-y-auto border-b border-light-200 p-2 dark:border-dark-600"
  >
    {#each matches as match, i (match.field + ':' + match.value)}
      <button
        type="button"
        role="option"
        id={id + '-' + i}
        aria-selected={i === index}
        class="flex w-full items-center gap-3 rounded-xl px-3 py-2 text-start hover:bg-light-100 aria-selected:bg-primary/10 dark:hover:bg-dark-600"
        onclick={() => onChoose(match)}
      >
        {#if match.image}
          <img src={match.image} alt="" class="size-8 shrink-0 rounded-full object-cover" />
        {:else}
          <span class="grid size-8 shrink-0 place-items-center rounded-full bg-primary/10 text-primary">
            <Icon
              icon={match.field === 'lensModel'
                ? mdiCameraIris
                : match.field === 'model' || match.field === 'make'
                  ? mdiCameraOutline
                  : mdiMapMarkerOutline}
              size="18"
            />
          </span>
        {/if}
        <span class="min-w-0 flex-1 truncate font-medium">{match.label}</span>
        <span
          class="shrink-0 rounded-md bg-primary/10 px-2 py-1 text-xs font-medium text-primary dark:text-immich-dark-primary"
          >{$t(labels[match.field])}</span
        >
        <Icon icon={mdiMagnify} size="16" class="shrink-0 text-immich-fg/60 dark:text-immich-dark-fg/60" />
      </button>
    {/each}
  </div>
{/if}
