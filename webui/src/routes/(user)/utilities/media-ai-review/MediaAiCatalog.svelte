<script lang="ts">
  import { queryClient } from '#lib/queries/client.ts';
  import {
    MediaAiCatalogError,
    getMediaAiCatalogDetailQuery,
    getMediaAiCatalogQuery,
    mediaAiCatalogKey,
    type MediaAiCatalogPage,
    type MediaAiCatalogProfile,
    type MediaAiCatalogSort,
    type MediaAiDimension,
  } from '#lib/queries/media-ai-review.query.ts';
  import { Route } from '#lib/route.ts';
  import { getAssetMediaUrl, getAssetPlaybackUrl } from '#lib/utils.ts';
  import { setMediaReviewDraft } from '#lib/utils/media-review-draft.ts';
  import { AssetMediaSize } from '@immich/sdk';
  import { createQuery } from '@tanstack/svelte-query';
  import { tick } from 'svelte';
  import { t, type Translations } from 'svelte-i18n';
  import { goto } from '$app/navigation';

  /** 账户隔离缓存，初始原片可从照片页带回；排序和视频筛选由当前索引版本决定。 */
  interface Props {
    userId: string;
    initialAssetId?: string;
    canRank: boolean;
    canFilterVideo: boolean;
  }

  let { userId, initialAssetId, canRank, canFilterVideo }: Props = $props();
  const tabs = ['photo', 'video', 'group'] as const;
  const tabLabels = { photo: 'photos', video: 'videos', group: 'media_ai_catalog.groups' } as const;
  const facets = {
    landscape: 'media_ai_catalog.landscape',
    wildlife: 'media_ai_catalog.wildlife',
    portrait: 'media_ai_catalog.portrait',
    street_documentary: 'media_ai_catalog.street',
    architecture: 'media_ai_catalog.architecture',
    macro: 'media_ai_catalog.macro',
    astrophotography: 'media_ai_catalog.astro',
    travel: 'media_ai_catalog.travel',
    everyday: 'media_ai_catalog.everyday',
    other: 'other',
    soft_focus: 'media_ai_catalog.soft_focus',
    unrated_focus: 'media_ai_catalog.unrated_focus',
  } satisfies Record<string, Translations>;
  const videoFacets = {
    video_highlights: 'media_ai_catalog.video_highlights',
    video_edit_worthy: 'media_ai_catalog.video_edit_worthy',
  } satisfies Record<string, Translations>;
  const relations: Readonly<Record<string, Translations>> = {
    exact_duplicate: 'media_ai_catalog.exact_duplicate',
    visual_duplicate: 'media_ai_catalog.visual_duplicate',
    burst_sequence: 'media_ai_catalog.burst_sequence',
    same_scene: 'media_ai_catalog.same_scene',
    same_subject: 'media_ai_catalog.same_subject',
  };
  const advice: Readonly<Record<string, Translations>> = {
    primary_keep: 'media_ai_catalog.primary_keep',
    alternative_keep: 'media_ai_catalog.alternative_keep',
    review: 'media_ai_catalog.review',
    low_priority: 'media_ai_catalog.low_priority',
    duplicate_candidate: 'media_ai_catalog.duplicate_candidate',
    keep: 'media_ai_catalog.keep',
  };
  const scoreLabels = {
    technical: 'media_ai_catalog.technical',
    aesthetic: 'media_ai_catalog.aesthetic',
    keeper: 'media_ai_catalog.keeper',
  } satisfies Record<MediaAiCatalogSort, Translations>;

  let profile = $state<MediaAiCatalogProfile>('photo');
  let filter = $state('');
  let sort = $state<MediaAiCatalogSort | ''>('');
  let cursors = $state<(number | undefined)[]>([undefined]);
  let revision = $state<string>();
  let selected = $state<{ id: string; revision?: string }>();
  let detailPanel = $state<HTMLElement>();
  let player = $state<HTMLVideoElement>();
  let requestedTime = $state<number>();
  const button =
    'rounded-lg border border-gray-300 px-3 py-2 text-sm hover:bg-gray-100 disabled:opacity-50 dark:border-gray-600 dark:hover:bg-gray-800';
  const card = 'rounded-xl border border-gray-200 p-4 dark:border-gray-700';
  const list = createQuery(() =>
    getMediaAiCatalogQuery(userId, profile, {
      filter: filter || undefined,
      sort: sort || undefined,
      before: cursors.at(-1),
      revision,
    }),
  );
  const detail = createQuery(() => getMediaAiCatalogDetailQuery(userId, profile, selected?.id, selected?.revision));
  const changed = $derived(
    [list.error, detail.error].some((error) => error instanceof MediaAiCatalogError && error.status === 409),
  );
  const item = $derived(detail.data);

  $effect(() => {
    if (initialAssetId) {
      profile = 'photo';
      filter = '';
      sort = '';
      cursors = [undefined];
      revision = undefined;
      selected = { id: initialAssetId };
      requestedTime = undefined;
    }
  });

  $effect(() => {
    // 回退到旧索引时恢复其支持的浏览方式，丢弃此前的筛选或排序游标。
    if (!canRank && sort) selectSort('');
    if (!canFilterVideo && profile === 'video' && filter) selectFilter('');
  });

  /** @param next 新分类。切分类后重置旧分类的筛选、页和详情。 */
  function selectProfile(next: MediaAiCatalogProfile) {
    profile = next;
    sort = '';
    selectFilter('');
  }

  /** @param next 当前分类支持的筛选键，空字符串表示全部。 */
  function selectFilter(next: string) {
    filter = next;
    resetPage();
  }

  /** @param next 新排序维度或默认时间顺序。保留当前筛选，丢弃旧排序游标。 */
  function selectSort(next: MediaAiCatalogSort | '') {
    sort = next;
    resetPage();
  }

  /** 重置游标及详情，以当前筛选和排序从首页开始。 */
  function resetPage() {
    cursors = [undefined];
    revision = undefined;
    selectItem();
  }

  /** @param id 将要打开的资产或组，省略时合上详情。同行详情绑定点击时的索引版本。 */
  function selectItem(id?: string) {
    selected = id ? { id, revision: list.data?.revision } : undefined;
    requestedTime = undefined;
    if (id) void tick().then(() => detailPanel?.scrollIntoView({ block: 'start' }));
  }

  /** @param current 当前页结果。保持同一索引版本，并记住上一页位置。 */
  function nextPage(current: MediaAiCatalogPage) {
    if (current.nextBefore === null) return;
    revision = current.revision;
    cursors = [...cursors, current.nextBefore];
    selectItem();
  }

  /** 使用上一步已保存的位置返回，版本更替时仍由服务拒绝旧游标。 */
  function previousPage() {
    if (cursors.length < 2) return;
    cursors = cursors.slice(0, -1);
    selectItem();
  }

  /** 再次从首页读取，丢弃当前账号旧索引缓存；不会刷新整个 Immich 页面。 */
  async function refresh() {
    resetPage();
    await tick();
    // 一并更新入口探测，避免索引回退时继续展示已经不可用的排序。
    await queryClient.invalidateQueries({ queryKey: mediaAiCatalogKey(userId) });
  }

  /** @param id 原片。@param action 用户主动选择的追问或后期草稿。@param quote 来源评语，限制在原入口允许的长度。 */
  function openDraft(id: string, action: 'ask' | 'edit', quote: string) {
    setMediaReviewDraft({ userId, assetId: id, action, quote: quote.slice(0, 1000) });
    void goto(action === 'ask' ? Route.viewAsset({ id }, { review: 'ask' }) : Route.photoEditAdvice(id));
  }

  /** @param ms 已存采样时间，单位毫秒。@returns 带毫秒的播放器时间标签。 */
  function timeLabel(ms: number) {
    return `${Math.floor(ms / 60_000)}:${((ms % 60_000) / 1000).toFixed(3).padStart(6, '0')}`;
  }

  /** @param ms 用户选择的精彩帧时间。只定位，不自动播放。 */
  function requestSeek(ms: number) {
    requestedTime = ms;
    seekWhenReady();
  }

  /** 等播放器收到原生媒体元数据后定位；隐藏或已关掉的播放器不会收到旧指令。 */
  function seekWhenReady() {
    if (player && requestedTime !== undefined && player.readyState > 0) {
      player.currentTime = requestedTime / 1000;
      requestedTime = undefined;
    }
  }
</script>

{#snippet dimension(label: string, value: MediaAiDimension)}
  <details class={card}>
    <summary class="cursor-pointer font-semibold">{label} · {value.score ?? $t('media_ai_catalog.unrated')}</summary>
    <p class="my-2">{value.reason}</p>
    {#if value.evidence.length || value.issues.length || value.suggestions.length}
      <ul class="list-disc space-y-1 ps-5 text-sm">
        {#each [...value.evidence, ...value.issues, ...value.suggestions] as sentence, index (index)}<li>
            {sentence}
          </li>{/each}
      </ul>
    {/if}
  </details>
{/snippet}

<div class="mx-auto max-w-7xl space-y-5 p-4 md:p-6">
  <div class="flex flex-wrap items-center justify-between gap-3">
    <div class="flex flex-wrap gap-2" aria-label={$t('media_ai_review')}>
      {#each tabs as tab (tab)}
        <button class={button} type="button" aria-pressed={profile === tab} onclick={() => selectProfile(tab)}
          >{$t(tabLabels[tab])}</button
        >
      {/each}
    </div>
    <button class={button} type="button" onclick={refresh}>{$t('refresh')}</button>
  </div>
  {#if profile !== 'video' || canFilterVideo}
    <div class="flex flex-wrap items-center gap-2 text-sm">
      <label for="media-ai-catalog-filter">{$t('filter')}</label>
      <select
        id="media-ai-catalog-filter"
        class={button}
        value={filter}
        onchange={(event) => selectFilter(event.currentTarget.value)}
      >
        <option value="">{$t('no_filter')}</option>
        {#each Object.entries(profile === 'photo' ? facets : profile === 'video' ? videoFacets : relations) as [value, key] (value)}
          <option {value}>{$t(key)}</option>
        {/each}
      </select>
      {#if profile === 'photo' && canRank}
        <label for="media-ai-catalog-sort">{$t('media_ai_catalog.sort')}</label>
        <select
          id="media-ai-catalog-sort"
          class={button}
          value={sort}
          onchange={(event) => selectSort(event.currentTarget.value as MediaAiCatalogSort | '')}
        >
          <option value="">{$t('newest_first')}</option>
          {#each Object.entries(scoreLabels) as [value, key] (value)}
            <option {value}>{$t(key)}</option>
          {/each}
        </select>
      {/if}
    </div>
  {/if}

  {#if changed}
    <p class={card} role="alert">{$t('media_ai_catalog.changed')}</p>
  {:else}
    {#if list.isPending}
      <p role="status">{$t('loading')}</p>
    {:else if list.isError}
      <p role="alert">{$t('media_ai_catalog.read_error')}</p>
    {:else if list.data}
      <p class="text-sm text-gray-500">
        {$t('media_ai_catalog.captured', { values: { date: new Date(list.data.capturedAt).toLocaleString() } })}
      </p>
      {#if list.data.items.length === 0}<p>{$t('no_results')}</p>{/if}
      <ul class="grid gap-3 sm:grid-cols-2 xl:grid-cols-3">
        {#each list.data.items as row (row.id)}
          <li>
            <button
              class="{card} flex size-full items-start gap-3 text-start hover:bg-gray-100 dark:hover:bg-gray-800"
              type="button"
              aria-pressed={selected?.id === row.id}
              onclick={() => selectItem(row.id)}
            >
              {#if row.summary !== null}
                <img
                  class="size-16 shrink-0 rounded-sm object-cover"
                  loading="lazy"
                  alt=""
                  src={getAssetMediaUrl({ id: row.id, size: AssetMediaSize.Thumbnail, edited: false })}
                />
                <span class="min-w-0 wrap-break-word">
                  <span class="line-clamp-3 font-medium">{row.summary}</span>
                  {#if profile === 'photo'}<span class="text-xs text-gray-500"
                      >{$t(scoreLabels[sort || 'keeper'])} {row[sort || 'keeper'] ?? '–'}</span
                    >{/if}
                </span>
              {:else}
                <span
                  ><strong>{$t(relations[row.relation ?? ''] ?? 'media_ai_catalog.groups')}</strong><br />
                  {$t('media_ai_catalog.member_count', { values: { count: row.members ?? 0 } })} · {$t(
                    row.accepted === 1 ? 'media_ai_catalog.confirmed' : 'media_ai_catalog.unconfirmed',
                  )}
                </span>
              {/if}
            </button>
          </li>
        {/each}
      </ul>
      <div class="flex flex-wrap items-center gap-3">
        <button class={button} type="button" disabled={cursors.length < 2} onclick={previousPage}
          >{$t('previous')}</button
        >
        <span class="text-sm" aria-live="polite"
          >{$t('media_ai_catalog.page', { values: { number: cursors.length } })}</span
        >
        <button
          class={button}
          type="button"
          disabled={list.data.nextBefore === null}
          onclick={() => list.data && nextPage(list.data)}>{$t('next')}</button
        >
      </div>
    {/if}

    {#if selected}
      <section bind:this={detailPanel} class="{card} space-y-4" aria-label={$t('details')}>
        <div class="flex flex-wrap items-center justify-between gap-2">
          <h2 class="text-lg font-semibold">{$t('details')}</h2>
          <button class={button} type="button" onclick={() => selectItem()}>{$t('close')}</button>
        </div>
        {#if detail.isPending}<p role="status">{$t('loading')}</p>
        {:else if detail.isError}<p role="alert">{$t('media_ai_catalog.read_error')}</p>
        {:else if !item}<p>{$t('media_ai_catalog.item_unavailable')}</p>
        {:else if item.kind === 'group'}
          <p class="font-semibold">
            {$t(relations[item.relation] ?? 'media_ai_catalog.groups')} · {$t(
              item.accepted ? 'media_ai_catalog.confirmed' : 'media_ai_catalog.unconfirmed',
            )}
          </p>
          {#if item.reason}<p>{item.reason}</p>{/if}
          <ul class="grid gap-3 md:grid-cols-2">
            {#each item.members as member (member.id)}
              <li class="{card} space-y-2">
                <a class="block" href={Route.viewAsset({ id: member.id })} aria-label={$t('photo_edit_open_original')}>
                  <img
                    class="h-32 w-full rounded-lg object-contain"
                    loading="lazy"
                    src={getAssetMediaUrl({ id: member.id, size: AssetMediaSize.Preview, edited: false })}
                    alt=""
                  />
                </a>
                <p>
                  {member.rank ? `#${member.rank} · ` : ''}{$t(
                    advice[member.aiRecommendation ?? ''] ?? 'media_ai_catalog.no_advice',
                  )}
                </p>
                {#if member.selectionReason}<p class="text-sm">{member.selectionReason}</p>{/if}
                {#if member.comparisonEvidence?.length}
                  <ul class="list-disc ps-5 text-sm">
                    {#each member.comparisonEvidence as sentence, index (index)}<li>{sentence}</li>{/each}
                  </ul>
                {/if}
                {#if member.userDecision}
                  {const decision = $derived(advice[member.userDecision])}
                  <p class="text-sm">
                    {$t('media_ai_catalog.user_decision')}: {decision ? $t(decision) : member.userDecision}
                  </p>
                {/if}
              </li>
            {/each}
          </ul>
        {:else}
          <p class="font-semibold">{item.summary}</p>
          <div class="flex flex-wrap gap-2">
            <a class={button} href={Route.viewAsset({ id: item.id })}>{$t('media_ai_catalog.open_asset')}</a>
            {#if item.profile === 'photo'}
              {const photo = $derived(item)}
              <button
                class={button}
                type="button"
                onclick={() => openDraft(photo.id, 'ask', photo.result.composition.reason || photo.summary)}
                >{$t('media_ai_catalog.ask')}</button
              >
              <button
                class={button}
                type="button"
                onclick={() => openDraft(photo.id, 'edit', photo.result.editing.crop || photo.summary)}
                >{$t('media_ai_catalog.edit')}</button
              >
            {/if}
          </div>
          {#if item.profile === 'photo'}
            <img
              class="max-h-96 w-full rounded-lg object-contain"
              loading="lazy"
              src={getAssetMediaUrl({ id: item.id, size: AssetMediaSize.Preview, edited: false })}
              alt=""
            />
            <div class="grid gap-2 md:grid-cols-2">
              {@render dimension($t('media_ai_catalog.technical'), item.result.technical)}
              {@render dimension($t('media_ai_catalog.aesthetic'), item.result.aesthetic)}
              {@render dimension($t('media_ai_catalog.keeper'), item.result.keeper)}
              {@render dimension($t('media_ai_catalog.focus'), item.result.focus)}
              {@render dimension($t('media_ai_catalog.composition'), item.result.composition)}
              {@render dimension($t('media_ai_catalog.exposure'), item.result.exposure)}
              {@render dimension($t('media_ai_catalog.light'), item.result.lightColor)}
            </div>
            <details class={card}>
              <summary class="cursor-pointer font-semibold">{$t('media_ai_review_direction')}</summary>
              <ul class="list-disc ps-5">
                {#each [item.result.editing.crop, item.result.editing.tonalRecovery, item.result.editing.color, ...item.result.editing.localAdjustments] as sentence, index (index)}<li
                  >
                    {sentence}
                  </li>{/each}
              </ul>
            </details>
          {:else}
            {#key item.id}
              <!-- 图库原始视频可能没有字幕，评审另外展示可读的片段描述。 -->
              <!-- svelte-ignore a11y_media_has_caption -->
              <video
                bind:this={player}
                class="max-h-96 w-full rounded-lg"
                controls
                playsinline
                preload="metadata"
                src={getAssetPlaybackUrl({ id: item.id })}
                onloadedmetadata={seekWhenReady}
              ></video>
            {/key}
            <ol class="space-y-3" aria-label={$t('media_ai_catalog.segments')}>
              {#each item.result.segments as segment (segment.index)}
                {const bounds = $derived(item.inputManifest.segments?.[segment.index])}
                <li class="{card} space-y-2">
                  {#if bounds}<p class="font-mono text-sm">
                      {timeLabel(bounds.startMs)} – {timeLabel(bounds.endMs)}
                    </p>{/if}
                  <p>{segment.action} · {segment.motion}</p>
                  <p class="text-sm font-semibold">
                    {$t('media_ai_catalog.video_editing_score')} · {segment.editingValue.score ??
                      $t('media_ai_catalog.unrated')}
                  </p>
                  <p class="text-sm">{segment.editingValue.reason}</p>
                  <div class="flex flex-wrap gap-2">
                    {#each segment.highlightFrameIndices as frameIndex (frameIndex)}
                      {const timestamp = $derived(item.inputManifest.frames?.[frameIndex]?.timestampMs)}
                      {#if timestamp !== undefined && bounds && (bounds.frameIndices?.includes(frameIndex) ?? true) && timestamp >= bounds.startMs && timestamp < bounds.endMs}
                        <button class={button} type="button" onclick={() => requestSeek(timestamp)}
                          >{$t('media_ai_catalog.seek', { values: { time: timeLabel(timestamp) } })}</button
                        >
                      {/if}
                    {/each}
                  </div>
                </li>
              {/each}
            </ol>
          {/if}
          {#each [{ title: 'media_ai_catalog.observations', values: item.result.observations }, { title: 'media_ai_catalog.inferences', values: item.result.inferences }] as evidence (evidence.title)}
            {#if evidence.values.length}
              <details class={card}>
                <summary class="cursor-pointer font-semibold">{$t(evidence.title as Translations)}</summary>
                <ul class="list-disc ps-5">
                  {#each evidence.values as sentence, index (index)}<li>{sentence}</li>{/each}
                </ul>
              </details>
            {/if}
          {/each}
        {/if}
      </section>
    {/if}
  {/if}
</div>
