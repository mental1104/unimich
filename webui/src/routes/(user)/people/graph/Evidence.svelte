<script lang="ts">
  import { getAssetMediaUrl } from '#lib/utils.ts';
  import { AssetMediaSize, AssetTypeEnum, getBaseUrl, searchAssets } from '@immich/sdk';
  import { t } from 'svelte-i18n';
  import GraphPhoto from './GraphPhoto.svelte';
  import type { Evidence } from './graph.ts';

  let {
    facts,
    initial,
    name,
    hideNames,
    id,
    participants,
    onUndo,
    fallback,
    evidenceOnly = false,
  }: {
    fallback?: import('svelte').Snippet;
    evidenceOnly?: boolean;
    onUndo?: () => void;
    facts: Evidence[];
    initial?: Evidence;
    hideNames: boolean;
    name: (id: string) => string;
    id: string;
    participants?: string[];
  } = $props();
  type Sample = { photo: string; other?: string; at: number; gapSeconds?: number; nearby?: boolean };
  let modal: HTMLDialogElement;
  let choice = $state<number>(),
    page = $state(1),
    items = $state.raw<Sample[]>([]),
    pages = $state(1),
    index = $state(-1),
    status = $state('loading'),
    retry = $state(0);
  // 点击头像默认查看本人的照片，点击连线才优先展示该关系的证据。
  const preferred = $derived(initial ? facts.findIndex((f) => f.from === initial.from && f.kind === initial.kind) : -1);
  const fact = $derived(facts[choice ?? preferred] as Evidence | undefined);
  const active = $derived(items[index]);
  function url(photo: string) {
    return getAssetMediaUrl({ id: photo, size: AssetMediaSize.Thumbnail });
  }
  function date(v: Sample) {
    return new Date(v.at * 1000).toLocaleString(undefined, { dateStyle: 'medium', timeStyle: 'short' });
  }
  async function load(signal: AbortSignal, source: Evidence | undefined, n: number) {
    if (!source) {
      const { assets } = await searchAssets(
        {
          metadataSearchDto: {
            personIds: participants ?? [id],
            type: AssetTypeEnum.Image,
            withDeleted: false,
            size: 24,
            page: n,
          },
        },
        { signal },
      );
      return {
        items: assets.items.map((asset) => ({ photo: asset.id, at: Date.parse(asset.fileCreatedAt) / 1000 })),
        // 元数据搜索的 total 只统计本页，是否可翻页以 nextPage 为准。
        pages: assets.nextPage ? n + 1 : n,
      };
    }
    const query = new URLSearchParams({ from: source.from, to: source.to, kind: source.kind, page: String(n) });
    const res = await fetch(getBaseUrl() + '/fork/people/graph?' + query, {
      signal,
      credentials: 'include',
      cache: 'no-store',
    });
    if (res.status !== 200) throw new Error('Evidence unavailable');
    return res.json() as Promise<{ items: Sample[]; pages: number }>;
  }
  $effect(() => {
    const ctrl = new AbortController();
    void retry;
    status = 'loading';
    items = [];
    index = -1;
    void load(AbortSignal.any([ctrl.signal, AbortSignal.timeout(15_000)]), fact, page)
      .then((data) => {
        if (!ctrl.signal.aborted) {
          items = data.items;
          pages = Math.max(1, data.pages);
          status = 'ready';
        }
      })
      .catch(() => {
        if (!ctrl.signal.aborted) status = 'failed';
      });
    return () => ctrl.abort();
  });
</script>

{#if facts.length}
  <select
    aria-label={$t('people_graph.source')}
    value={choice ?? preferred}
    onchange={(event) => {
      choice = Number(event.currentTarget.value);
      page = 1;
    }}
  >
    {#each facts as f, i (f.from + f.kind)}
      <option value={i}
        >{$t(
          f.kind === 'time' ? 'people_graph.time' : f.kind === 'near' ? 'people_graph.near' : 'people_graph.together',
        )}
        {f.other && !hideNames ? name(f.from) + ' → ' + name(f.to) : ''} · {f.count}</option
      >
    {/each}
    {#if !evidenceOnly}<option value={-1}>{$t('people_graph.personal')}</option>{/if}
  </select>
{:else}<p class="caption">{participants ? $t('people_graph.shared') : $t('people_graph.personal')}</p>{/if}
{#if status === 'loading'}<p role="status">{$t('loading')}</p>
{:else if status === 'failed'}<button type="button" onclick={() => retry++}>{$t('retry')}</button>
{:else}
  <div class="grid" class:paired={!!fact?.other}>
    {#each items as item, i (item.photo)}
      <button
        type="button"
        class="tile"
        title={date(item)}
        aria-label={date(item)}
        onclick={() => {
          index = i;
          modal.showModal();
        }}
      >
        {#if item.other}<img loading="lazy" src={url(item.other)} alt={name(fact?.from ?? id)} />{/if}
        <img loading="lazy" src={url(item.photo)} alt={name(fact?.to ?? id)} />
        {#if item.gapSeconds}<span>{item.gapSeconds} {$t('people_graph.seconds')}</span>{/if}
      </button>
    {:else}<div class="empty">
        <p>{participants ? $t('people_graph.no_shared') : $t('people_graph.none')}</p>
        {#if participants && onUndo}
          <button type="button" onclick={onUndo}
            >{$t('undo')}{#if !hideNames}
              · {name(participants.at(-1)!)}{/if}</button
          >
        {/if}
      </div>{/each}
  </div>
  {#if items.length === 0 && page === 1}{@render fallback?.()}{/if}
  {#if pages > 1}
    <footer>
      <button type="button" disabled={page === 1} onclick={() => page--}>{$t('previous')}</button>{page}{#if fact}
        / {pages}{/if}<button type="button" disabled={page >= pages} onclick={() => page++}>{$t('next')}</button>
    </footer>
  {/if}
{/if}
<dialog bind:this={modal} aria-label={$t('people_graph.album')} onclose={() => (index = -1)}>
  {#if active}
    <header>
      {#if hideNames}<strong>{$t('people_graph.album')}</strong>{:else}<strong
          >{participants ? participants.map((personId) => name(personId)).join(' · ') : name(fact?.from ?? id)}
          {#if fact}{fact.other ? '→' : '↔'} {name(fact.to)}{/if}</strong
        >
      {/if}
      <button type="button" aria-label={$t('close')} onclick={() => modal.close()}>✕</button>
    </header>
    <div class="preview">
      {#key active.photo}
        {#if active.other}<GraphPhoto id={active.other} alt={name(fact?.from ?? id)} />{/if}
        <GraphPhoto id={active.photo} alt={name(fact?.to ?? id)} />
      {/key}
    </div>
    <footer>
      <button type="button" disabled={!index} aria-label={$t('previous')} onclick={() => index--}>←</button>
      <span
        >{date(active)}{#if active.gapSeconds}
          · {active.gapSeconds} {$t('people_graph.seconds')}{/if}{#if active.nearby}
          · {$t('people_graph.place')}{/if}</span
      >
      <button type="button" disabled={index === items.length - 1} aria-label={$t('next')} onclick={() => index++}
        >→</button
      >
    </footer>
  {/if}
</dialog>

<style>
  select {
    width: 100%;
    font: inherit;
    font-size: 13px;
    background: transparent;
    color: inherit;
    border: 1px solid #8295b240;
    border-radius: 9px;
    padding: 8px;
    margin-bottom: 10px;
    text-overflow: ellipsis;
  }
  option {
    color: CanvasText;
    background: Canvas;
  }
  .caption {
    font-size: 13px;
    margin-bottom: 8px;
    opacity: 0.7;
  }
  dialog {
    margin: auto;
    width: min(94vw, 1050px);
    border: 0;
    border-radius: 20px;
    padding: 16px;
    color: white;
    background: #121723;
    max-height: 92dvh;
  }
  dialog::backdrop {
    background: #060e21a8;
    backdrop-filter: blur(5px);
  }
  header,
  footer {
    display: flex;
    gap: 8px;
    align-items: center;
    justify-content: space-between;
    font-size: 13px;
  }
  button {
    padding: 7px 10px;
    background: #899abc20;
    border-radius: 10px;
    font-size: 13px;
  }
  button:hover {
    background: #366ccb;
    color: white;
  }
  button:disabled {
    opacity: 0.4;
  }
  .grid {
    flex-shrink: 0;
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(min(100%, 90px), 1fr));
    gap: 4px;
    max-height: var(--photo-height, 49dvh);
    overflow: auto;
    overscroll-behavior: contain;
  }
  .empty {
    grid-column: 1/-1;
    display: grid;
    gap: 10px;
    justify-items: start;
  }
  .paired .tile {
    min-height: 80px;
  }
  .grid.paired {
    grid-template-columns: 1fr;
    gap: 8px;
  }
  .tile {
    display: flex;
    position: relative;
    padding: 0;
    overflow: hidden;
    aspect-ratio: 1;
    border-radius: 6px;
    gap: 2px;
    width: 100%;
  }
  .paired .tile {
    aspect-ratio: 2.55;
  }
  .tile img {
    flex: 1;
    min-width: 0;
    width: 100%;
    height: 100%;
    object-fit: cover;
  }
  .tile:hover img {
    opacity: 0.84;
  }
  .tile span {
    position: absolute;
    bottom: 5px;
    left: 50%;
    transform: translateX(-50%);
    background: #080f21ba;
    color: white;
    padding: 2px 7px;
    border-radius: 8px;
    font-size: 11px;
  }
  .preview {
    margin: 12px 0;
    background: #090e18;
    display: flex;
    gap: 2px;
  }
  footer {
    margin-top: 10px;
  }
  @media (max-width: 640px) {
    .preview {
      flex-direction: column;
    }
  }
</style>
