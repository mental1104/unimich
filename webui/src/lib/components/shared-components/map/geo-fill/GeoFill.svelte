<script lang="ts">
  import { offlinePlaces } from '#lib/managers/offline-places.svelte.ts';
  import GeolocationPointPickerModal from '#lib/modals/GeolocationPointPickerModal.svelte';
  import { getAllAlbumsQuery } from '#lib/queries/album.query.ts';
  import { queryClient } from '#lib/queries/client.ts';
  import {
    GeoFillError,
    geoFillMutation,
    getGeoOptionsQuery,
    getGeoPhotosQuery,
    getGeoReferencesQuery,
    type GeoBatch,
    type GeoMode,
    type GeoPhoto,
    type GeoPoint,
  } from '#lib/queries/geo-fill.query.ts';
  import { lang } from '#lib/stores/preferences.store.ts';
  import { getAssetMediaUrl } from '#lib/utils.ts';
  import { cameraLabel } from '#lib/utils/capture-devices.ts';
  import { AssetMediaSize } from '@immich/sdk';
  import { Icon, modalManager } from '@immich/ui';
  import {
    mdiArrowLeft,
    mdiCheckCircle,
    mdiCheckCircleOutline,
    mdiCheckboxBlankCircleOutline,
    mdiChevronLeft,
    mdiChevronRight,
    mdiContentCut,
    mdiImageOutline,
    mdiMapMarkerOutline,
    mdiRefresh,
    mdiTuneVariant,
    mdiUndo,
    mdiViewGridOutline,
  } from '@mdi/js';
  import { createInfiniteQuery, createMutation, createQuery } from '@tanstack/svelte-query';
  import { onMount, tick } from 'svelte';
  import { t } from 'svelte-i18n';
  import { SvelteMap, SvelteSet } from 'svelte/reactivity';
  import PersonalPlaceButton from '../PersonalPlaceButton.svelte';
  import GeoFillMap from './GeoFillMap.svelte';
  import GeoWriteReview from './GeoWriteReview.svelte';
  import {
    captureClock,
    coordinates,
    dayGroups,
    located,
    matchReferences,
    maxBatchSize,
    photoGroup,
    references,
    selectionRange,
    updateSelection,
    validPoint,
  } from './geo-fill.ts';

  let { onClose }: { onClose: () => void } = $props();
  let showFilters = $state(false);
  let camera = $state(''),
    year = $state(''),
    albumId = $state('');
  let mode = $state<GeoMode>('missing');
  let index = $state(0);
  let manual = $state<GeoPoint | null>();
  let grid = $state(false);
  let marked = $state.raw<ReadonlySet<string>>(new Set());
  let anchor: string | undefined;
  let overLimit = $state(false);
  let last = $state<GeoBatch>();
  let review = $state.raw<GeoPhoto[]>();
  let writing = $state(false);
  let failure = $state<'geo_fill_conflict' | 'geo_fill_save_failed'>();
  let strip = $state<HTMLElement>();
  const splits = new SvelteSet<string>();
  const checked = new SvelteSet<string>();
  const offsets = new SvelteMap<string, number>();
  const missing = $derived(mode === 'missing');
  const filters = $derived({ camera, year, albumId });
  const options = createQuery(getGeoOptionsQuery, () => queryClient);
  const albums = createQuery(
    () => ({ ...getAllAlbumsQuery(), enabled: showFilters }),
    () => queryClient,
  );
  const listOptions = $derived(getGeoPhotosQuery(mode, filters));
  const list = createInfiniteQuery(
    () => listOptions,
    () => queryClient,
  );
  const mutation = createMutation(geoFillMutation, () => queryClient);
  const busy = $derived(mutation.isPending || writing);
  const photos = $derived(list.data?.pages.flatMap((page) => page.items) ?? []);
  const current = $derived(photos[index]);
  let shownId: string | undefined;
  // 单张拍摄点随照片切换。选中一批后，手选位置属于这一批，浏览其他照片不重置。
  $effect.pre(() => {
    const id = current?.id;
    if (shownId !== id) {
      shownId = id;
      if (marked.size === 0) manual = undefined;
    }
  });
  const shift = $derived(current?.camera ? (offsets.get(current.camera) ?? 0) : 0);
  const clock = $derived(current && missing ? captureClock(current, shift) : undefined);
  const context = createQuery(
    () => getGeoReferencesQuery(clock?.range),
    () => queryClient,
  );
  onMount(() => {
    void offlinePlaces.load();
  });
  const points = $derived(references(context.data ?? []));
  const pair = $derived(matchReferences(points, clock?.match ?? 0));
  const group = $derived(photoGroup(photos, index, splits));
  const days = $derived(grid ? dayGroups(photos) : undefined);
  const groupIds = $derived(new Set(group.map((p) => p.id)));
  const groupSelected = $derived(group.length > 0 && group.every((p) => marked.has(p.id)));
  const selectedIds = $derived(photos.filter((p) => marked.has(p.id)).map((p) => p.id));
  const stale = $derived(selectedIds.length !== marked.size);
  // 时间推荐只适用于当前照片和同组连拍。跨组或只勾了其他照片时，须明确选点。
  const useSuggestion = $derived(
    marked.size === 0 || (marked.has(current?.id) && selectedIds.every((id) => groupIds.has(id))),
  );
  const selection = $derived(
    missing && current
      ? manual === null
        ? undefined
        : (manual ?? (useSuggestion ? pair.suggestion : undefined))
      : current && located(current)
        ? current
        : undefined,
  );
  const writable = $derived(photos.filter((p) => p.batch && !p.embedded && located(p)));
  const canConfirm = $derived(
    missing &&
      !!current &&
      !busy &&
      !failure &&
      !list.isFetching &&
      !stale &&
      !overLimit &&
      (!grid || marked.size > 0) &&
      !!selection &&
      validPoint(selection),
  );
  const distance = $derived(
    pair.distance === undefined
      ? ''
      : pair.distance < 1000
        ? pair.distance + ' m'
        : (pair.distance / 1000).toFixed(1) + ' km',
  );
  const relative = $derived(new Intl.RelativeTimeFormat($lang, { style: 'short' }));

  function clearMarked() {
    marked = new Set();
    anchor = undefined;
    overLimit = false;
    manual = undefined;
  }
  function mark(ids: string[], add: boolean, target?: string) {
    if (busy || !missing) return;
    const next = updateSelection(marked, ids, add);
    overLimit = !next;
    if (!next) return;
    if (next.size === 0) return clearMarked();
    marked = next;
    anchor = target;
  }
  function toggle(id: string, range: boolean) {
    mark(selectionRange(photos, id, range ? anchor : undefined), !marked.has(id), id);
  }
  function resetSelection() {
    clearMarked();
    failure = undefined;
  }
  function reset(next: GeoMode) {
    if (busy || review) return;
    mode = next;
    index = 0;
    grid = false;
    checked.clear();
    splits.clear();
    last = undefined;
    resetSelection();
  }
  async function refresh() {
    reset(mode);
    await Promise.all([list.refetch(), options.refetch(), ...(missing && current ? [context.refetch()] : [])]);
  }
  function select(i: number) {
    if (i < 0 || i >= photos.length || busy) return;
    index = i;
  }
  async function next() {
    if (index + 1 === photos.length && list.hasNextPage) {
      const result = await list.fetchNextPage();
      if (result.isError) return;
      await tick();
    }
    select((index + 1) % photos.length);
  }
  function split(id: string) {
    if (splits.has(id)) splits.delete(id);
    else splits.add(id);
  }
  function calibrate(minutes: number) {
    if (!current.camera || !Number.isSafeInteger(minutes) || Math.abs(minutes) > 1440) return;
    offsets.set(current.camera, minutes);
    manual = undefined;
  }
  function pick(point: GeoPoint) {
    if (!busy && current && missing)
      manual = validPoint(point) ? { latitude: point.latitude, longitude: point.longitude } : null;
  }
  async function search() {
    const target = current?.id;
    const selected = await modalManager.show(
      GeolocationPointPickerModal,
      selection ? { point: { lat: selection.latitude, lng: selection.longitude } } : {},
    );
    if (selected && current?.id === target) pick({ latitude: selected.lat, longitude: selected.lng });
  }
  function updateRows(transform: (photo: GeoPhoto) => GeoPhoto[]) {
    queryClient.setQueryData(
      listOptions.queryKey,
      (old) =>
        old && {
          ...old,
          pages: old.pages.map((page) => ({ ...page, items: page.items.flatMap((photo) => transform(photo)) })),
        },
    );
  }
  function failed(error: unknown) {
    failure = error instanceof GeoFillError && error.status === 409 ? 'geo_fill_conflict' : 'geo_fill_save_failed';
  }
  async function confirm() {
    if (!canConfirm || !selection) return;
    const ids = marked.size > 0 ? selectedIds : [current.id];
    const { latitude, longitude } = selection;
    const removed = new Set(ids);
    const target = photos.slice(0, index).filter((p) => !removed.has(p.id)).length;
    try {
      const result = await mutation.mutateAsync([{ action: 'confirm', data: { ids, latitude, longitude } }]);
      if (!result?.batch) throw new Error('Missing confirmation receipt');
      last = { batch: result.batch, ids };
      updateRows((p) => (removed.has(p.id) ? [] : [p]));
      resetSelection();
      index = target;
      await tick();
      if (!current && list.hasNextPage) await list.fetchNextPage();
      await tick();
      if (!current) index = 0;
    } catch (error) {
      failed(error);
    }
  }
  async function undo(receipt: GeoBatch) {
    if (busy || failure) return;
    try {
      await mutation.mutateAsync([{ action: 'undo', data: receipt }]);
      last = undefined;
      resetSelection();
      if (missing) {
        await list.refetch();
        index = Math.max(
          0,
          photos.findIndex((p) => p.id === receipt.ids[0]),
        );
      } else {
        checked.delete(receipt.ids[0]);
        updateRows((p) => (p.id === receipt.ids[0] ? [] : [p]));
        index = Math.max(0, Math.min(index, photos.length - 2));
      }
    } catch (error) {
      failed(error);
    }
  }
  function finishReview(ids: string[]) {
    review = undefined;
    if (ids.length === 0) return;
    const done = new Set(ids);
    for (const id of done) checked.delete(id);
    updateRows((p) => [done.has(p.id) ? { ...p, embedded: true } : p]);
  }

  $effect(() => {
    const element = strip,
      id = current?.id,
      expanded = grid;
    if (element && id)
      void tick().then(() => {
        const target = element.querySelector('[data-current=true]');
        if (!target) return;
        const viewport = element.getBoundingClientRect(),
          item = target.getBoundingClientRect();
        if (item.left < viewport.left) element.scrollLeft += item.left - viewport.left;
        if (item.right > viewport.right) element.scrollLeft += item.right - viewport.right;
        if (expanded && (item.top < viewport.top || item.bottom > viewport.bottom))
          element.scrollTop += item.top - viewport.top;
      });
  });
</script>

{#snippet reference(photo: typeof pair.before, before: boolean)}
  <button
    class="reference"
    class:before
    class:chosen={photo && selection?.latitude === photo.latitude && selection.longitude === photo.longitude}
    data-testid={before ? 'geo-fill-before' : 'geo-fill-after'}
    type="button"
    disabled={!photo || busy}
    onclick={() => photo && pick(photo)}
  >
    {#if photo}<img
        src={getAssetMediaUrl({ id: photo.id, size: AssetMediaSize.Thumbnail })}
        alt={photo.fileName}
      />{/if}
    <span
      ><strong>{before ? $t('geo_fill_earlier') : $t('geo_fill_later')}</strong>
      {#if photo && clock}
        {const seconds = $derived((Date.parse(photo.takenAt) - clock.match) / 1000)}
        {const place = $derived(offlinePlaces.describe(photo, true))}
        {#if place.title}<small class="place" title={place.title}>{place.title}</small>{/if}
        <small>{photo.localDateTime.slice(5, 16).replace('T', ' ')}</small>
        <small
          >{Math.abs(seconds) < 60
            ? relative.format(Math.round(seconds), 'second')
            : relative.format(Math.round(seconds / 60), 'minute')}</small
        >
      {:else}<small>{$t('geo_fill_no_ref')}</small>{/if}
    </span>
  </button>
{/snippet}

<section id="geo-fill" data-testid="geo-fill" aria-label={$t('geo_fill')}>
  <header>
    <button type="button" class="back" aria-label={$t('back')} disabled={busy || !!review} onclick={onClose}
      ><Icon icon={mdiArrowLeft} size="21" /><span>{$t('geo_fill')}</span></button
    >
    <div class="tabs">
      <button
        type="button"
        data-testid="geo-fill-missing"
        aria-pressed={missing}
        disabled={busy || !!review}
        onclick={() => !missing && reset('missing')}>{$t('geo_fill_missing')}</button
      >
      <button
        type="button"
        data-testid="geo-fill-filled"
        aria-pressed={!missing}
        disabled={busy || !!review}
        onclick={() => missing && reset('filled')}>{$t('geo_fill_filled')}</button
      >
    </div>
    <div class="tools">
      <button
        type="button"
        data-testid="geo-fill-filters"
        aria-label={$t('filter')}
        aria-expanded={showFilters}
        disabled={busy || !!review}
        class:active={showFilters || !!camera || !!year || !!albumId || !!shift}
        onclick={() => (showFilters = !showFilters)}
      >
        <Icon icon={mdiTuneVariant} size="19" /><span>{$t('filter')}</span>
      </button>
      <button
        type="button"
        aria-label={$t('refresh')}
        title={$t('refresh')}
        disabled={busy || !!review || list.isFetching}
        onclick={refresh}><Icon icon={mdiRefresh} size="19" /></button
      >
    </div>
  </header>
  {#if showFilters && !review}
    <fieldset disabled={busy} class="filters">
      <label
        >{$t('camera')}
        <select bind:value={camera} onchange={() => reset(mode)}>
          <option value="">{$t('all')}</option>
          {#each options.data?.cameras ?? [] as value (value)}<option {value}>{cameraLabel(value)}</option>{/each}
        </select>
      </label>
      <label
        >{$t('year')}
        <select bind:value={year} onchange={() => reset(mode)}>
          <option value="">{$t('all')}</option>
          {#each options.data?.years ?? [] as value (value)}<option value={String(value)}>{value}</option>{/each}
        </select>
      </label>
      <label
        >{$t('album')}
        <select bind:value={albumId} onchange={() => reset(mode)}>
          <option value="">{$t('all')}</option>
          {#each albums.data ?? [] as album (album.id)}<option value={album.id}>{album.albumName}</option>{/each}
        </select>
      </label>
      {#if missing}
        <label title={$t('geo_fill_offset_hint')}
          >{$t('geo_fill_offset')}
          <input
            type="number"
            min="-1440"
            max="1440"
            step="1"
            disabled={!current?.camera}
            data-testid="geo-fill-offset"
            value={shift}
            onchange={(e) => {
              calibrate(e.currentTarget.valueAsNumber);
              e.currentTarget.value = String(shift);
            }}
          />
        </label>
        <small>{$t('geo_fill_offset_hint')}</small>
      {/if}
      {#if options.isError || albums.isError}<button
          type="button"
          onclick={() => {
            void options.refetch();
            void albums.refetch();
          }}>{$t('retry')}</button
        >{/if}
    </fieldset>
  {/if}
  <div class="workspace">
    <GeoFillMap
      photos={points}
      before={pair.before}
      after={pair.after}
      point={selection}
      holdPoint={!!manual && marked.size > 0}
      refsReady={!context.isPending}
      editable={missing && !!current}
      onPick={pick}
      onSearch={search}
    />
    <aside>
      {#if review}
        <GeoWriteReview photos={review} bind:writing onClose={finishReview} />
      {:else}
        {#if failure || list.isError}
          <div class="notice warning" role="alert">
            {failure ? $t(failure) : $t('geo_fill_load_failed')}<button type="button" onclick={refresh}
              >{$t('refresh')}</button
            >
          </div>
        {/if}
        {#if missing && last}
          <div class="notice" role="status">
            {$t('geo_fill_saved', { values: { count: last.ids.length } })}
            <button
              type="button"
              data-testid="geo-fill-undo"
              disabled={busy || !!failure || list.isFetching}
              onclick={() => last && undo(last)}><Icon icon={mdiUndo} size="17" />{$t('undo')}</button
            >
          </div>
        {/if}
        {#if current}
          <div class="body" class:expanded={grid}>
            <div class="subject">
              <div class="title">
                <div>
                  <strong>{current.localDateTime.slice(0, 19).replace('T', ' ')}</strong>
                  <small
                    >{[
                      cameraLabel(current.camera || ''),
                      current.fNumber && 'ƒ/' + current.fNumber,
                      current.iso && 'ISO ' + current.iso,
                    ]
                      .filter(Boolean)
                      .join(' · ')}</small
                  >
                </div>
                <div class="nav">
                  <button
                    type="button"
                    disabled={busy || index === 0}
                    aria-label={$t('previous')}
                    onclick={() => select(index - 1)}><Icon icon={mdiChevronLeft} size="20" /></button
                  >
                  <span>{index + 1} / {photos.length}{list.hasNextPage ? '+' : ''}</span>
                  <button
                    type="button"
                    disabled={busy || list.isFetching || (!list.hasNextPage && index + 1 === photos.length)}
                    aria-label={$t('next')}
                    onclick={next}><Icon icon={mdiChevronRight} size="20" /></button
                  >
                </div>
              </div>
              {#if shift && clock}<small
                  >{$t('geo_fill_match_time', { values: { time: clock.local.replace('T', ' ') } })}</small
                >{/if}
              {#if !grid}<div class="preview">
                  <img
                    alt={current.fileName}
                    src={getAssetMediaUrl({ id: current.id, size: AssetMediaSize.Preview })}
                  />
                  <span>{current.fileName}</span>
                </div>{/if}
            </div>
            {#if missing}
              {#if context.isFetching}<p role="status">{$t('loading')}…</p>
              {:else if context.isError}
                <div class="notice warning" role="alert">
                  {$t('geo_fill_load_failed')}<button type="button" onclick={() => context.refetch()}
                    >{$t('retry')}</button
                  >
                </div>
              {:else}
                {#if points.length}
                  <div class="refs">{@render reference(pair.before, true)}{@render reference(pair.after, false)}</div>
                {/if}
                {#if !manual}<p class:warning={!pair.suggestion || !useSuggestion}>
                    {#if !useSuggestion}{$t('geo_fill_choose_batch')}
                    {:else if pair.suggestion}{$t('geo_fill_suggest', { values: { distance } })}
                    {:else if pair.distance !== undefined && pair.distance > 100}{$t('geo_fill_far', {
                        values: { distance },
                      })}
                    {:else if points.length}{$t('geo_fill_manual')}
                    {:else}{$t('geo_fill_manual_point')}{/if}
                  </p>{/if}
              {/if}
            {/if}
            {#if selection}
              {const place = $derived(offlinePlaces.describe(selection, true))}
              <div class="coords" data-testid="geo-fill-place" aria-live="polite">
                <Icon icon={mdiMapMarkerOutline} size="17" />
                <div class="min-w-0 flex-1 wrap-anywhere">
                  {#if place.title}<strong>{place.title}</strong>{/if}
                  {#if place.subtitle}<small>{place.subtitle}</small>{/if}
                  <small class="tabular-nums">{coordinates(selection)}</small>
                </div>
                <PersonalPlaceButton latitude={selection.latitude} longitude={selection.longitude} />
              </div>
            {/if}
            {#if !missing}
              <div class="title">
                <small>{current.embedded ? $t('geo_fill_written') : $t('geo_fill_filled')}</small>
                {#if current.batch && !current.embedded}
                  <button
                    type="button"
                    disabled={busy || !!failure}
                    data-testid="geo-fill-undo"
                    onclick={() => current.batch && undo({ ids: [current.id], batch: current.batch })}
                    ><Icon icon={mdiUndo} size="17" />{$t('geo_fill_undo')}</button
                  >
                {/if}
              </div>
            {/if}
            {#if missing}
              <div class="title batch-tools">
                <button
                  class="layout"
                  type="button"
                  data-testid="geo-fill-grid"
                  aria-pressed={grid}
                  disabled={busy}
                  onclick={() => (grid = !grid)}
                >
                  <Icon icon={grid ? mdiImageOutline : mdiViewGridOutline} size="17" />
                  {grid ? $t('geo_fill_preview') : $t('geo_fill_multi')}
                </button>
                {#if grid}
                  <small data-testid="geo-fill-count" aria-live="polite"
                    >{$t('geo_fill_marked', { values: { count: marked.size } })}</small
                  >
                  {#if photos.length <= maxBatchSize}
                    <button
                      type="button"
                      data-testid="geo-fill-all"
                      disabled={busy || list.isFetching}
                      onclick={() =>
                        mark(
                          photos.map((p) => p.id),
                          marked.size !== photos.length,
                        )}
                    >
                      {marked.size === photos.length ? $t('deselect_all') : $t('geo_fill_select_loaded')}
                    </button>
                  {/if}
                {:else}
                  {#if group.length > 1}
                    <label>
                      <input
                        type="checkbox"
                        data-testid="geo-fill-group"
                        checked={groupSelected}
                        disabled={busy}
                        onchange={(e) => {
                          mark([...groupIds], !groupSelected);
                          e.currentTarget.checked = groupSelected;
                        }}
                      />
                      {$t('geo_fill_group', { values: { count: group.length } })}
                    </label>
                  {/if}
                  {#if splits.has(current.id) || group[0]?.id !== current.id}
                    <button
                      type="button"
                      data-testid="geo-fill-split"
                      disabled={busy}
                      onclick={() => split(current.id)}
                    >
                      <Icon icon={mdiContentCut} size="16" />{splits.has(current.id)
                        ? $t('geo_fill_join')
                        : $t('geo_fill_split')}
                    </button>
                  {/if}
                {/if}
              </div>
            {/if}
            {#if overLimit || stale}
              <div role="alert" class="notice warning">
                {stale ? $t('geo_fill_conflict') : $t('geo_fill_limit', { values: { count: maxBatchSize } })}
              </div>
            {:else if grid}
              <small class="range-hint">{$t('geo_fill_range', { values: { count: maxBatchSize } })}</small>
            {/if}
            <div class="film" class:grid-mode={grid} bind:this={strip}>
              {#each photos as photo, i (photo.id)}
                {const day = $derived(days?.get(i))}
                {#if day}
                  <div class="day">
                    <strong>{photo.localDateTime.slice(0, 10)}</strong>
                    {#if day.length > 1 && day.length <= maxBatchSize && day.length < photos.length}
                      {const all = $derived(day.every((id) => marked.has(id)))}
                      <button
                        type="button"
                        data-testid="geo-fill-day"
                        disabled={busy}
                        aria-pressed={all}
                        onclick={() => mark(day, !all)}
                      >
                        {$t(all ? 'geo_fill_unmark_day' : 'geo_fill_mark_day', { values: { count: day.length } })}
                      </button>
                    {/if}
                  </div>
                {/if}
                <div class="shot" class:also={marked.has(photo.id)} class:split={!grid && splits.has(photo.id)}>
                  <button
                    type="button"
                    class="thumbnail"
                    data-photo={photo.id}
                    data-current={index === i}
                    aria-pressed={grid ? marked.has(photo.id) : index === i}
                    disabled={busy}
                    onclick={(e) => (grid || (missing && e.shiftKey) ? toggle(photo.id, e.shiftKey) : select(i))}
                    title={photo.fileName}
                  >
                    <img
                      loading="lazy"
                      src={getAssetMediaUrl({ id: photo.id, size: AssetMediaSize.Thumbnail })}
                      alt={photo.fileName}
                    />
                    <span>{photo.localDateTime.slice(11, 16)}</span>
                    {#if grid}
                      <span class="tick"
                        ><Icon
                          icon={marked.has(photo.id) ? mdiCheckCircle : mdiCheckboxBlankCircleOutline}
                          size="19"
                        /></span
                      >
                    {/if}
                  </button>
                  {#if missing && !grid}
                    <button
                      type="button"
                      class="mark"
                      data-mark={photo.id}
                      aria-pressed={marked.has(photo.id)}
                      aria-label={$t('geo_fill_mark_photo', { values: { name: photo.fileName } })}
                      disabled={busy}
                      onclick={(e) => toggle(photo.id, e.shiftKey)}
                    >
                      <span class="tick"
                        ><Icon
                          icon={marked.has(photo.id) ? mdiCheckCircle : mdiCheckboxBlankCircleOutline}
                          size="19"
                        /></span
                      >
                    </button>
                  {:else if !missing}
                    {#if photo.embedded}<span class="check"><Icon icon={mdiCheckCircleOutline} size="18" /></span>
                    {:else if photo.batch && located(photo)}
                      <label class="check"
                        ><input
                          type="checkbox"
                          aria-label={$t('geo_fill_review_photo', { values: { name: photo.fileName } })}
                          data-embed={photo.id}
                          checked={checked.has(photo.id)}
                          onchange={(e) => (e.currentTarget.checked ? checked.add(photo.id) : checked.delete(photo.id))}
                        /></label
                      >
                    {/if}
                  {/if}
                </div>
              {/each}
              {#if list.hasNextPage}<button
                  type="button"
                  class="more"
                  disabled={busy || list.isFetching}
                  onclick={() => list.fetchNextPage()}>{$t('geo_fill_more')}</button
                >{/if}
            </div>
          </div>
          <footer>
            {#if missing}
              {#if marked.size}
                <button type="button" data-testid="geo-fill-clear" disabled={busy} onclick={clearMarked}
                  >{$t('clear')}</button
                >
              {:else}
                <button
                  type="button"
                  data-testid="geo-fill-skip"
                  disabled={busy || list.isFetching || (photos.length === 1 && !list.hasNextPage)}
                  onclick={next}>{$t('skip')}</button
                >
              {/if}
              <button
                type="button"
                class="primary"
                data-testid="geo-fill-confirm"
                disabled={!canConfirm}
                onclick={confirm}
              >
                {marked.size > 0 ? $t('geo_fill_batch', { values: { count: marked.size } }) : $t('geo_fill_save')}
              </button>
            {:else}
              <button
                type="button"
                disabled={writable.length === 0 || busy}
                onclick={() => {
                  if (checked.size === writable.length) checked.clear();
                  else for (const p of writable) checked.add(p.id);
                }}
              >
                {checked.size > 0 && checked.size === writable.length ? $t('deselect_all') : $t('select_all')}
              </button>
              <button
                type="button"
                data-testid="geo-fill-review"
                class="primary"
                disabled={busy || checked.size === 0 || !!failure}
                onclick={() => (review = writable.filter((p) => checked.has(p.id)))}
              >
                {$t('geo_fill_review', { values: { count: checked.size } })}
              </button>
            {/if}
          </footer>
        {:else if !list.isError}
          <div class="empty" role="status">
            {#if list.isFetching}{$t('loading')}…
            {:else if list.hasNextPage}<button type="button" onclick={() => list.fetchNextPage()}
                >{$t('geo_fill_more')}</button
              >
            {:else}
              <Icon icon={mdiCheckCircleOutline} size="35" />
              {missing ? $t('geo_fill_empty') : $t('geo_fill_none')}
              {#if missing}<button type="button" onclick={() => reset('filled')}
                  >{$t('geo_fill_filled')}<Icon icon={mdiChevronRight} size="18" /></button
                >{/if}
            {/if}
          </div>
        {/if}
      {/if}
    </aside>
  </div>
</section>

<style>
  #geo-fill {
    --gf-bg: #fff;
    --gf-ink: #1b2b40;
    --gf-muted: #53667d;
    --gf-line: #dce4ec;
    --gf-subtle: #f1f4f8;
    --gf-soft: #edf5ff;
    --gf-accent: #095ecf;
    --gf-before: #995513;
    position: absolute;
    inset: 0;
    z-index: 5;
    display: flex;
    flex-direction: column;
    overflow: hidden;
    background: var(--gf-bg);
    color: var(--gf-ink);
    font-size: 14px;
    line-height: 1.4;
    font-variant-numeric: tabular-nums;
    container-type: inline-size;
  }
  :global(.dark) #geo-fill {
    --gf-bg: #1e232c;
    --gf-ink: #edf3ff;
    --gf-muted: #afc1d8;
    --gf-line: #374358;
    --gf-subtle: #292f3b;
    --gf-soft: #233c58;
    --gf-accent: #8dbdff;
    --gf-before: #ffc382;
  }
  header,
  .title,
  footer,
  .notice,
  .nav,
  .tools,
  .tabs,
  .coords,
  label,
  button {
    display: flex;
    gap: 7px;
    align-items: center;
  }
  header,
  .title,
  footer,
  .notice {
    justify-content: space-between;
  }
  header {
    border-bottom: 1px solid var(--gf-line);
    padding: 9px 15px;
    flex: none;
  }
  button {
    border: none;
    padding: 8px 11px;
    border-radius: 11px;
    cursor: pointer;
    color: inherit;
    font-weight: 520;
    justify-content: center;
    min-height: 36px;
  }
  button:disabled {
    opacity: 0.48;
    cursor: default;
  }
  button:hover:enabled,
  button.active {
    background: var(--gf-soft);
    color: var(--gf-accent);
  }
  .back {
    font-size: 16px;
    font-weight: 600;
  }
  .tabs {
    background: var(--gf-subtle);
    padding: 3px;
    border-radius: 13px;
    gap: 2px;
  }
  .tabs button {
    padding: 6px 14px;
    min-height: 32px;
    color: var(--gf-muted);
  }
  .tabs [aria-pressed='true'] {
    background: var(--gf-bg);
    color: var(--gf-accent);
    box-shadow: 0 1px 4px #19304e19;
  }
  .filters {
    padding: 10px 16px;
    display: flex;
    flex-wrap: wrap;
    gap: 12px;
    align-items: center;
    border-bottom: 1px solid var(--gf-line);
    max-height: 35%;
    overflow-y: auto;
  }
  .filters label {
    flex: 1;
    min-width: 125px;
    justify-content: space-between;
    white-space: nowrap;
    color: var(--gf-muted);
    font-size: 13px;
  }
  .filters label:last-of-type {
    min-width: 190px;
  }
  select,
  input[type='number'] {
    border: 1px solid var(--gf-line);
    padding: 7px;
    border-radius: 9px;
    background: var(--gf-bg);
    color: var(--gf-ink);
    width: 100%;
    min-width: 0;
  }
  input[type='number'] {
    min-width: 74px;
  }
  input[type='checkbox'] {
    width: 17px;
    height: 17px;
    accent-color: #1165de;
    cursor: pointer;
  }
  .workspace {
    display: grid;
    grid-template-columns: minmax(0, 1fr) clamp(380px, 34%, 510px);
    flex: 1;
    min-height: 0;
  }
  aside {
    display: flex;
    flex-direction: column;
    gap: 8px;
    min-height: 0;
    min-width: 0;
    padding: 14px 16px 12px;
    border-inline-start: 1px solid var(--gf-line);
    overflow-y: auto;
  }
  .body {
    display: flex;
    flex-direction: column;
    gap: 10px;
    flex: 1;
    min-height: 0;
    overflow-y: auto;
  }
  .body > :not(.subject) {
    flex: none;
  }
  .subject {
    display: flex;
    flex: 1;
    flex-direction: column;
    gap: 8px;
    min-height: 173px;
  }
  .title {
    flex-wrap: wrap;
  }
  strong {
    font-size: 15px;
    font-weight: 560;
  }
  small,
  p {
    font-size: 13px;
    color: var(--gf-muted);
  }
  small {
    display: block;
  }
  .nav {
    color: var(--gf-muted);
    font-size: 12px;
    gap: 2px;
  }
  .nav button {
    padding: 5px;
  }
  .preview {
    display: grid;
    place-items: center;
    min-height: 118px;
    background: var(--gf-subtle);
    border-radius: 14px;
    position: relative;
    overflow: hidden;
    flex: 1;
    max-height: 45vh;
  }
  .preview img {
    width: 100%;
    height: 100%;
    object-fit: contain;
    position: absolute;
  }
  .preview span {
    position: absolute;
    left: 8px;
    bottom: 8px;
    color: white;
    background: #121a288f;
    padding: 4px 8px;
    font-size: 12px;
    border-radius: 7px;
    max-width: calc(100% - 16px);
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .refs {
    display: grid;
    grid-template-columns: repeat(2, minmax(0, 1fr));
    gap: 8px;
  }
  .reference {
    border: 1px solid var(--gf-line);
    text-align: start;
    justify-content: flex-start;
    padding: 6px;
    overflow: hidden;
  }
  .reference img {
    width: 38%;
    max-width: 65px;
    height: 60px;
    border-radius: 7px;
    object-fit: cover;
    background: var(--gf-subtle);
  }
  .reference strong {
    font-size: 12px;
    color: var(--gf-accent);
  }
  .reference small {
    font-size: 12px;
  }
  .reference span {
    min-width: 0;
  }
  .reference .place {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .reference.before strong,
  .warning {
    color: var(--gf-before);
  }
  .reference.chosen {
    background: var(--gf-soft);
    border-color: var(--gf-accent);
  }
  .coords {
    color: var(--gf-accent);
  }
  .film {
    display: flex;
    overflow-x: auto;
    gap: 6px;
    align-items: center;
    scrollbar-width: thin;
    padding-bottom: 3px;
  }
  .batch-tools {
    border-top: 1px solid var(--gf-line);
    padding-top: 6px;
    gap: 4px;
  }
  .batch-tools button {
    padding-inline: 7px;
  }
  .batch-tools .layout {
    color: var(--gf-accent);
    background: var(--gf-soft);
  }
  .body.expanded .subject {
    display: flex;
    min-height: auto;
    flex: none;
  }
  .body.expanded .subject .title {
    flex-direction: row;
    align-items: center;
  }
  .body .film.grid-mode {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(82px, 1fr));
    align-content: start;
    align-items: start;
    gap: 4px;
    overflow-y: auto;
    overscroll-behavior: contain;
    flex: 1;
    min-height: 125px;
  }
  .grid-mode .more,
  .day {
    grid-column: 1 / -1;
    display: flex;
    justify-content: space-between;
    align-items: center;
    padding: 5px;
  }
  .day strong,
  .day button {
    font-size: 13px;
  }
  .day button {
    color: var(--gf-accent);
    min-height: 28px;
    padding: 3px 6px;
  }
  .grid-mode .shot {
    width: 100%;
    min-width: 0;
  }
  .grid-mode .shot img {
    aspect-ratio: 1.22;
    height: auto;
  }
  @media (pointer: coarse) {
    .range-hint {
      display: none;
    }
  }
  .shot {
    flex: none;
    width: 78px;
    position: relative;
  }
  .shot .thumbnail {
    display: flex;
    width: 100%;
    padding: 4px;
    flex-direction: column;
    gap: 4px;
    font-size: 12px;
    color: var(--gf-muted);
  }
  .shot img {
    width: 100%;
    height: 52px;
    border-radius: 7px;
    object-fit: cover;
    background: var(--gf-subtle);
  }
  .shot.also .thumbnail {
    background: var(--gf-soft);
    box-shadow: inset 0 0 0 2px var(--gf-accent);
    color: var(--gf-accent);
  }
  .film:not(.grid-mode) .thumbnail[data-current='true'] {
    background: var(--gf-subtle);
    color: var(--gf-accent);
    font-weight: 650;
    text-decoration: underline;
    text-underline-offset: 3px;
  }
  .shot .mark {
    position: absolute;
    top: 0;
    right: 0;
    min-height: 32px;
    width: 32px;
    padding: 0;
    background: transparent;
  }
  .tick {
    display: flex;
    background: #ffffffef;
    color: #5c7185;
    border-radius: 50%;
    box-shadow: 0 1px 4px #172b4552;
  }
  .also .tick,
  .mark:hover .tick {
    color: #1165de;
  }
  .thumbnail .tick {
    position: absolute;
    top: 7px;
    right: 7px;
  }
  .shot.split {
    margin-inline-start: 8px;
  }
  .shot.split::before {
    content: '';
    position: absolute;
    inset: 0 auto 0 -8px;
    width: 2px;
    background: var(--gf-line);
  }
  .check {
    position: absolute;
    right: 5px;
    top: 5px;
    background: var(--gf-bg);
    border-radius: 7px;
    padding: 4px;
    color: var(--gf-accent);
  }
  .more {
    flex-shrink: 0;
  }
  .title label,
  .title button,
  .notice {
    font-size: 13px;
  }
  .title label {
    cursor: pointer;
    min-height: 34px;
  }
  .notice {
    border-radius: 10px;
    background: var(--gf-soft);
    padding-inline: 10px;
  }
  .notice button,
  .empty button {
    color: var(--gf-accent);
  }
  .empty {
    display: flex;
    flex: 1;
    flex-direction: column;
    justify-content: center;
    align-items: center;
    gap: 10px;
    color: var(--gf-muted);
  }
  footer {
    border-top: 1px solid var(--gf-line);
    padding-top: 10px;
    flex: none;
  }
  footer button {
    min-height: 41px;
  }
  footer .primary {
    background: #1165de;
    color: white;
    font-weight: 550;
    padding-inline: 20px;
  }
  footer .primary:hover:enabled {
    background: #0756bf;
    color: white;
  }
  @container (max-width:815px) {
    .range-hint {
      display: none;
    }
    .workspace {
      grid-template-columns: 100%;
      grid-template-rows: minmax(160px, 36%) minmax(0, 1fr);
    }
    header {
      padding: 6px;
    }
    .back span,
    .tools span {
      display: none;
    }
    button,
    .tabs button {
      padding: 6px 8px;
    }
    .tools {
      gap: 0;
    }
    aside {
      padding: 10px 12px 7px;
      overflow: hidden;
      border: none;
    }
    .body {
      min-height: 0;
      overflow-y: auto;
      gap: 7px;
    }
    .body > * {
      flex: none;
    }
    .subject {
      display: grid;
      grid-template-columns: 1fr 39%;
      grid-template-rows: 1fr auto;
      min-height: 96px;
      column-gap: 6px;
      row-gap: 0;
    }
    .subject .title {
      flex-direction: column;
      align-items: start;
      gap: 2px;
    }
    .subject .title strong {
      font-size: 14px;
    }
    .subject .title small {
      font-size: 12px;
    }
    .body .preview {
      grid-column: 2;
      grid-row: 1/3;
      height: clamp(96px, 13vh, 150px);
      min-height: 0;
    }
    .shot {
      width: 70px;
    }
    .shot img {
      height: 44px;
    }
    .reference img {
      height: 52px;
    }
    footer {
      padding-top: 6px;
      padding-bottom: env(safe-area-inset-bottom, 0);
    }
    .filters {
      gap: 6px 12px;
      padding: 7px 12px;
    }
    .filters label {
      min-width: 40%;
    }
    .filters label:last-of-type {
      min-width: 52%;
    }
  }
  @container (max-width:360px) {
    button,
    .tabs button {
      padding-inline: 5px;
      font-size: 13px;
    }
    .reference img {
      width: 29%;
    }
  }
  @media (max-height: 560px) {
    aside {
      overflow-y: auto;
    }
    .body {
      flex: none;
      overflow: visible;
    }
  }
</style>
