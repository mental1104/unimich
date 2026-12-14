<script lang="ts">
  import ReviewInsight from '#lib/components/asset-viewer/ReviewInsight.svelte';
  import ReviewPreview from '#lib/components/asset-viewer/ReviewPreview.svelte';
  import {
    containsPoint,
    hasHeat,
    measure,
    objectAt,
    region,
    selectionHelp,
    suggested,
    switchRole,
    togglePoint,
    validChoice,
  } from '#lib/components/asset-viewer/photography.ts';
  import { queryClient } from '#lib/queries/client.ts';
  import {
    FramingError,
    getSubjectQuery,
    saveSubjectMutation,
    subjectRoles,
    type SubjectChoice,
    type SubjectEntry,
  } from '#lib/queries/framing.query.ts';
  import type { Point } from '#lib/utils/container-utils.ts';
  import { Icon, Modal, ModalBody, ModalFooter } from '@immich/ui';
  import {
    mdiBrightness6,
    mdiCheck,
    mdiChevronLeft,
    mdiChevronRight,
    mdiClose,
    mdiImageFilterCenterFocus,
    mdiRestore,
  } from '@mdi/js';
  import { createMutation, createQuery } from '@tanstack/svelte-query';
  import { onDestroy, tick } from 'svelte';
  import { t, type Translations } from 'svelte-i18n';

  type Props = {
    entry: SubjectEntry;
    owner: string;
    lighting: boolean;
    browse?: { readonly entries: SubjectEntry[][]; readonly more: boolean; load: () => Promise<boolean> };
    onClose: (refresh: boolean) => void;
  };
  let { entry, owner, lighting, browse, onClose }: Props = $props();
  let current = $derived(entry);
  let loadingMore = $state(false);
  const position = $derived(browse?.entries.findIndex(([item]) => item.id === current.id) ?? -1);
  const last = $derived(position + 1 === browse?.entries.length);
  const detail = createQuery(
    () => getSubjectQuery(owner, current),
    () => queryClient,
  );
  const write = createMutation(saveSubjectMutation, () => queryClient);
  const abort = new AbortController();
  onDestroy(() => abort.abort());
  let ready = $state(false);
  let draft = $state.raw<SubjectChoice>();
  let refresh = false;
  let message = $state<Translations>();
  const photo = $derived(detail.data);
  const review = $derived(photo?.review);
  const choice = $derived(draft ?? photo?.choice ?? (review && suggested(review)));
  const stale = $derived(
    [detail.error, write.error].some((error) => error instanceof FramingError && [404, 409].includes(error.status)),
  );
  const locked = $derived(!ready || loadingMore || write.isPending || stale);
  const bands = ['top', 'middle', 'bottom'] as const;

  async function step(direction: -1 | 1) {
    if (!browse || position < 0 || loadingMore || write.isPending || draft) return;
    if (direction > 0 && last && browse.more) {
      loadingMore = true;
      try {
        if (!(await browse.load())) {
          message = 'loading_search_results_failed';
          return;
        }
        await tick();
      } finally {
        loadingMore = false;
      }
    }
    if (abort.signal.aborted || position < 0) return;
    const next = browse.entries[position + direction]?.[0];
    if (!next) return;
    refresh ||= stale;
    write.reset();
    ready = false;
    message = undefined;
    current = next;
  }

  function edit(next: SubjectChoice) {
    if (locked || !choice) return;
    // 点到当前主体时，保留翻图入口，不产生内容相同的草稿。
    if (
      next.role === choice.role &&
      next.points.length === choice.points.length &&
      next.points.every((point, index) => containsPoint([choice.points[index]], point))
    )
      return;
    message = undefined;
    draft = next;
  }
  function pick(point: Point) {
    if (choice) edit(togglePoint(choice, point));
  }
  async function save(next: SubjectChoice | null) {
    if (locked || !photo || (next && !validChoice(next))) return;
    message = undefined;
    try {
      await write.mutateAsync([{ owner, entry: photo, choice: next, signal: abort.signal }]);
      refresh = true;
      draft = undefined;
      message = next ? 'framing.saved' : 'photography.reset_done';
    } catch {
      if (!abort.signal.aborted) message = 'framing.write_failed';
    }
  }
</script>

<Modal
  size="full"
  icon={lighting ? mdiBrightness6 : mdiImageFilterCenterFocus}
  title={$t(lighting ? 'photography.lighting' : 'photography.subjects')}
  closeOnEsc={!write.isPending}
  onClose={() => {
    if (!write.isPending) onClose(refresh || stale);
  }}
>
  <ModalBody class="p-0">
    <div data-testid="review-dialog" class="h-full">
      {#if stale || detail.isError}
        <div role="alert" class="flex h-full flex-wrap items-center justify-center gap-3 p-5 text-sm">
          {$t(stale ? 'photography.changed' : 'loading_search_results_failed')}
          {#if stale}
            <button type="button" class="text-primary" onclick={() => onClose(true)}>{$t('photography.refresh')}</button
            >
          {:else}
            <button type="button" class="text-primary" onclick={() => void detail.refetch()}>{$t('retry')}</button>
          {/if}
        </div>
      {:else if !photo || !review || !choice}
        <p role="status" class="grid h-full place-items-center">{$t('loading')}</p>
      {:else}
        {#key photo.id}
          <div class="review-layout">
            <ReviewPreview
              entry={photo}
              {choice}
              {lighting}
              edited={!!draft || !!photo.choice}
              busy={write.isPending || loadingMore}
              onpick={pick}
              bind:ready
            />
            <aside class="space-y-5 overflow-y-auto overscroll-contain p-4 text-sm tabular-nums sm:p-5">
              <ReviewInsight {review} {choice} {lighting} />
              {#snippet distribution()}
                <section class="space-y-3">
                  <div class="flex items-center justify-between gap-2">
                    <h3>{$t('photography.distribution')}</h3>
                    {#if !lighting}<span class="text-xs text-primary"
                        >{$t('photography.auto')} · {$t(`photography.${review.light}`)}</span
                      >{/if}
                  </div>
                  <div class="space-y-1.5" data-testid="review-bands">
                    {#each bands as band, i (band)}
                      <div class="flex items-center gap-3 text-xs">
                        <span class="w-14">{$t(`photography.${band}`)}</span>
                        <span class="h-2 grow overflow-hidden rounded-full bg-subtle">
                          <span class="block h-full rounded-full bg-immich-primary" style:width={review.bands[i] + '%'}
                          ></span>
                        </span>
                        <span class="w-16 text-end">{measure(review.bands[i])} L*</span>
                      </div>
                    {/each}
                  </div>
                  <details class="text-xs/relaxed text-slate-600 dark:text-slate-300">
                    <summary class="cursor-pointer">{$t('photography.bands_help')}</summary>
                    <p class="pt-2">{$t('photography.light_help')}</p>
                  </details>
                </section>
              {/snippet}
              {#if lighting}{@render distribution()}{/if}
              <section class="space-y-2">
                <div class="flex items-center justify-between gap-2">
                  <h3>{$t('photography.adjust')}</h3>
                  {#if photo.choice || draft}<span class="text-xs text-primary"
                      >{$t('photography.auto')} · {$t(`photography.${review.role}`)}</span
                    >{/if}
                </div>
                <div class="grid grid-cols-4 gap-1">
                  {#each subjectRoles as mode (mode)}
                    <button
                      type="button"
                      data-testid={'review-mode-' + mode}
                      class="option justify-center"
                      aria-pressed={mode === choice.role}
                      disabled={locked}
                      onclick={() => edit(switchRole(choice, mode))}>{$t(`photography.${mode}`)}</button
                    >
                  {/each}
                </div>
                <p class="text-xs/relaxed text-slate-600 dark:text-slate-300">
                  {$t(`photography.${selectionHelp(choice)}`)}
                </p>
                {#if choice.role === 'group' && choice.points.length > 0}
                  <div class="flex flex-wrap gap-1" aria-label={$t('photography.points')}>
                    {#each choice.points as p, i (i)}
                      <button
                        type="button"
                        class="option gap-1"
                        aria-label={$t('photography.remove_point', { values: { number: i + 1 } })}
                        disabled={locked}
                        onclick={() => edit({ ...choice, points: choice.points.filter((_, index) => index !== i) })}
                      >
                        {const index = $derived(objectAt(review, p))}
                        <strong>{index >= 0 ? index + 1 : '•'}</strong>
                        <span>{$t(`photography.region_${region(p)}` as Translations)}</span>
                        <Icon icon={mdiClose} size="13" />
                      </button>
                    {/each}
                  </div>
                {/if}
                {#if review.objects.length}
                  <div class="flex flex-wrap gap-1">
                    {#each review.objects as obj, i (i)}
                      <button
                        class="option gap-1"
                        type="button"
                        data-testid={'review-object-' + i}
                        aria-pressed={containsPoint(choice.points, obj)}
                        disabled={locked}
                        onclick={() => pick(obj)}
                      >
                        <strong>{i + 1}</strong>{$t(`photography.objects.${obj.classId}` as Translations)}
                      </button>
                    {/each}
                  </div>
                {/if}
              </section>
              <details data-testid="review-data" class="space-y-4 border-t border-slate-200 pt-3 dark:border-slate-700">
                <summary class="cursor-pointer py-1 font-medium text-primary">{$t('photography.inspector')}</summary>
                {#if review.objects.length}
                  <section class="space-y-2">
                    <h3>{$t('photography.candidates')}</h3>
                    <div class="stats text-xs text-slate-600 dark:text-slate-300">
                      <span></span>
                      <span>{$t('photography.area')}</span>
                      <span>{$t('photography.density')}</span>
                      <span>ΔL*</span>
                    </div>
                    {#each review.objects as obj, i (i)}
                      <button
                        class="option stats"
                        type="button"
                        data-testid={'review-measurement-' + i}
                        aria-pressed={containsPoint(choice.points, obj)}
                        disabled={locked}
                        onclick={() => pick(obj)}
                      >
                        <span class="flex items-center gap-1 text-start font-medium">
                          <strong>{i + 1}</strong>
                          {$t(`photography.objects.${obj.classId}` as Translations)}
                        </span>
                        <span>{measure(obj.area)}%</span>
                        <span>{hasHeat(review) ? measure(obj.density) + '×' : '—'}</span>
                        <span dir="ltr"
                          >{obj.delta === null ? '—' : (obj.delta > 0 ? '+' : '') + measure(obj.delta)}</span
                        >
                      </button>
                    {/each}
                    {#if review.truncated}<p class="text-xs text-slate-600 dark:text-slate-300">
                        {$t('photography.truncated')}
                      </p>{/if}
                    <p class="text-xs/relaxed text-slate-600 dark:text-slate-300">
                      {$t('photography.candidates_help')}
                    </p>
                  </section>
                {/if}
                {#if review.spots.length}
                  <section class="space-y-2">
                    <h3>{$t('photography.spots')}</h3>
                    <p class="text-xs text-slate-600 dark:text-slate-300">{$t('photography.mass')}</p>
                    <div class="flex flex-wrap gap-1">
                      {#each review.spots as spot, i (i)}
                        <button
                          class="option gap-1"
                          type="button"
                          data-testid={'review-spot-' + i}
                          aria-pressed={containsPoint(choice.points, spot)}
                          disabled={locked}
                          onclick={() => pick(spot)}
                        >
                          <strong>{i + 1}</strong>
                          {measure(spot.mass)}%
                        </button>
                      {/each}
                    </div>
                  </section>
                {/if}
                <div class="grid grid-cols-2 gap-2">
                  <div class="rounded-xl bg-subtle p-3">
                    <span class="text-xs text-slate-600 dark:text-slate-300">{$t('photography.a50')}</span>
                    <p class="text-lg font-semibold">{hasHeat(review) ? measure(review.a50) + '%' : '—'}</p>
                  </div>
                  <div class="rounded-xl bg-subtle p-3">
                    <span class="text-xs text-slate-600 dark:text-slate-300">{$t('photography.vertical')}</span>
                    <p class="text-lg font-semibold">{review.vertical} / 64</p>
                  </div>
                </div>
                <p class="text-xs/relaxed text-slate-600 dark:text-slate-300">{$t('photography.values_help')}</p>
                {#if !lighting}{@render distribution()}{/if}
              </details>
            </aside>
          </div>
        {/key}
      {/if}
    </div>
  </ModalBody>
  <ModalFooter class="flex-wrap justify-between gap-2 px-4 py-2 empty:hidden">
    {#if browse && !draft}
      <div class="flex items-center gap-1 text-sm tabular-nums">
        <button
          type="button"
          class="step"
          aria-label={$t('view_previous_asset')}
          title={$t('view_previous_asset')}
          data-testid="review-previous"
          disabled={loadingMore || write.isPending || position <= 0}
          onclick={() => void step(-1)}
        >
          <Icon icon={mdiChevronLeft} size="22" />
        </button>
        {#if position >= 0}
          <span class="text-xs" dir="ltr">{position + 1} / {browse.entries.length}{browse.more ? '+' : ''}</span>
        {/if}
        <button
          type="button"
          class="step"
          aria-label={$t('view_next_asset')}
          title={$t('view_next_asset')}
          data-testid="review-next"
          disabled={loadingMore || write.isPending || position < 0 || (last && !browse.more)}
          onclick={() => void step(1)}
        >
          <Icon icon={mdiChevronRight} size="22" />
        </button>
      </div>
    {/if}
    {#if photo && choice && !stale}
      <button
        type="button"
        class="flex min-h-10 items-center gap-1 text-sm text-primary disabled:opacity-50"
        class:hidden={!photo.choice && !draft}
        data-testid="review-reset"
        disabled={locked || (!photo.choice && !draft)}
        onclick={() => {
          if (draft) {
            draft = undefined;
            message = undefined;
          } else if (photo.choice) void save(null);
        }}
      >
        <Icon icon={mdiRestore} size="18" />{$t(draft ? 'photography.undo_edit' : 'photography.reset')}
      </button>
      <div class="ms-auto flex items-center gap-3">
        <span role="status" class="text-xs text-slate-600 dark:text-slate-300">
          {#if loadingMore}{$t('loading')}{:else if message}{$t(message)}{:else if draft}{$t(
              'photography.draft',
            )}{:else}{$t(photo.choice ? 'photography.confirmed' : 'photography.auto')}{/if}
        </span>
        {#if draft || !photo.choice}
          <button
            type="button"
            data-testid="review-save"
            class="flex min-h-10 items-center gap-1 rounded-full bg-immich-primary px-4 text-sm font-semibold text-white disabled:opacity-50"
            disabled={locked || !validChoice(choice)}
            onclick={() => void save(choice)}
          >
            <Icon icon={mdiCheck} size="18" />{$t(draft ? 'save' : 'photography.confirm')}
          </button>
        {/if}
      </div>
    {/if}
  </ModalFooter>
</Modal>

<style>
  .step {
    display: grid;
    place-items: center;
    width: 40px;
    height: 40px;
    border-radius: 50%;
    background: color-mix(in srgb, currentColor 6%, transparent);
  }
  .step:hover:enabled {
    background: color-mix(in srgb, currentColor 13%, transparent);
  }
  .step:disabled {
    opacity: 0.35;
  }
  .review-layout {
    --review-active: rgb(var(--immich-primary));
    display: grid;
    height: 100%;
    grid-template-columns: minmax(0, 1fr) clamp(355px, 34vw, 460px);
    grid-template-rows: minmax(0, 1fr);
  }
  :global(.dark) .review-layout {
    --review-active: rgb(var(--immich-dark-primary));
  }
  h3 {
    font-size: 15px;
    font-weight: 600;
  }
  .option {
    display: flex;
    min-height: 36px;
    align-items: center;
    border-radius: 10px;
    background: color-mix(in srgb, currentColor 5%, transparent);
    font-size: 12px;
    padding: 5px 8px;
    overflow-wrap: anywhere;
  }
  .option[aria-pressed='true'] {
    background: color-mix(in srgb, var(--review-active) 13%, transparent);
    box-shadow: inset 0 0 0 1.5px var(--review-active);
  }
  .option:hover:enabled {
    outline: 1px solid currentColor;
  }
  .option:disabled {
    opacity: 0.65;
  }
  strong {
    display: grid;
    place-items: center;
    width: 18px;
    height: 18px;
    flex-shrink: 0;
    border-radius: 50%;
    background: color-mix(in srgb, currentColor 9%, transparent);
    font-size: 11px;
  }
  .stats {
    display: grid;
    width: 100%;
    grid-template-columns: 1.7fr 1fr 1fr 1fr;
    padding-inline: 8px;
    text-align: end;
  }
  @media (width < 820px) and (orientation: portrait) {
    .review-layout {
      grid-template-columns: minmax(0, 1fr);
      grid-template-rows: 49% minmax(0, 1fr);
    }
  }
  @media (width < 620px) and (orientation: landscape) {
    .review-layout {
      grid-template-columns: minmax(0, 1fr) minmax(0, 1fr);
    }
  }
</style>
