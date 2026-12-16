<script lang="ts">
  import { getAssetMediaUrl } from '#lib/utils.ts';
  import { AssetMediaSize, getBaseUrl } from '@immich/sdk';
  import { onMount } from 'svelte';
  import { t } from 'svelte-i18n';
  import type { Evidence } from './graph.ts';

  let {
    facts,
    initial,
    name,
    close,
  }: { facts: Evidence[]; initial: Evidence; name: (id: string) => string; close: () => void } = $props();
  type Sample = { photo: string; other?: string; at: number; gapSeconds?: number; nearby?: boolean };
  let modal: HTMLDialogElement;
  let current = $state.raw<Evidence>(),
    page = $state(1),
    items = $state.raw<Sample[]>([]),
    pages = $state(1),
    index = $state(-1),
    status = $state('loading'),
    retry = $state(0);
  const fact = $derived(current ?? initial);
  const active = $derived(items[index]);
  function url(id: string, large = false) {
    return getAssetMediaUrl({ id, size: large ? AssetMediaSize.Preview : AssetMediaSize.Thumbnail });
  }
  function date(v: Sample) {
    return new Date(v.at * 1000).toLocaleString(undefined, { dateStyle: 'medium', timeStyle: 'short' });
  }
  onMount(() => {
    modal.showModal();
  });
  $effect(() => {
    const { from, to, kind } = fact;
    const query = new URLSearchParams({ from, to, kind, page: String(page) });
    const ctrl = new AbortController();
    void retry;
    status = 'loading';
    items = [];
    index = -1;
    void fetch(getBaseUrl() + '/fork/people/graph?' + query, {
      signal: AbortSignal.any([ctrl.signal, AbortSignal.timeout(15_000)]),
      credentials: 'include',
      cache: 'no-store',
    })
      .then(async (res) => {
        if (res.status !== 200) throw new Error('Evidence unavailable');
        const data = await res.json();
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

<dialog
  bind:this={modal}
  aria-label={$t('people_graph.album')}
  onclose={close}
  oncancel={(event) => {
    if (active) {
      event.preventDefault();
      index = -1;
    }
  }}
>
  <header>
    <strong>{name(fact.from)} {fact.other ? '→' : '↔'} {name(fact.to)}</strong>
    {#if active}<button type="button" onclick={() => (index = -1)}>← {$t('people_graph.album')}</button>{/if}
    <button type="button" aria-label={$t('close')} onclick={close}>✕</button>
  </header>
  {#if active}
    <div class="preview">
      {#if active.other}<img src={url(active.other, true)} alt={name(fact.from)} />{/if}
      <img src={url(active.photo, true)} alt={name(fact.to)} />
    </div>
    <footer>
      <button type="button" disabled={!index} onclick={() => index--}>←</button>
      <span
        >{date(active)}
        {#if active.gapSeconds}
          · {active.gapSeconds} {$t('people_graph.seconds')}{/if}</span
      >
      <button type="button" disabled={index === items.length - 1} onclick={() => index++}>→</button>
    </footer>
  {:else}
    <nav>
      {#each facts as f (f.from + f.kind)}
        <button
          type="button"
          aria-pressed={fact === f}
          onclick={() => {
            current = f;
            page = 1;
          }}
          >{$t(
            f.kind === 'time' ? 'people_graph.time' : f.kind === 'near' ? 'people_graph.near' : 'people_graph.together',
          )}
          {f.other ? name(f.from) + ' → ' + name(f.to) : ''} · {f.count}</button
        >
      {/each}
    </nav>
    {#if status === 'loading'}<p>{$t('loading')}</p>
    {:else if status === 'failed'}<button type="button" onclick={() => retry++}>{$t('retry')}</button>
    {:else}
      <div class="grid" class:paired={!!fact.other}>
        {#each items as item, i (item.photo)}
          <button type="button" class="tile" onclick={() => (index = i)}>
            <div>
              {#if item.other}<img loading="lazy" src={url(item.other)} alt={name(fact.from)} />{/if}
              <img loading="lazy" src={url(item.photo)} alt={name(fact.to)} />
            </div>
            <span
              >{date(item)}
              {#if item.gapSeconds}
                · {item.gapSeconds} {$t('people_graph.seconds')}{/if}{#if item.nearby}
                · {$t('people_graph.place')}{/if}</span
            >
          </button>
        {:else}<p>{$t('people_graph.none')}</p>{/each}
      </div>
      <footer>
        <button type="button" disabled={page === 1} onclick={() => page--}>{$t('previous')}</button>{page} / {pages}<button
          type="button"
          disabled={page >= pages}
          onclick={() => page++}>{$t('next')}</button
        >
      </footer>
    {/if}
  {/if}
</dialog>

<style>
  dialog {
    margin: auto;
    width: min(94vw, 1050px);
    border: 0;
    border-radius: 22px;
    padding: 18px;
    color: inherit;
    background: light-dark(#fff, #19202d);
    max-height: 92dvh;
  }
  dialog::backdrop {
    background: #060e21a8;
    backdrop-filter: blur(5px);
  }
  header,
  footer,
  nav {
    display: flex;
    gap: 8px;
    align-items: center;
    justify-content: space-between;
    flex-wrap: wrap;
  }
  strong {
    margin-right: auto;
  }
  nav {
    justify-content: flex-start;
    margin: 12px 0;
  }
  button {
    padding: 7px 10px;
    background: #899abc20;
    border-radius: 10px;
    font-size: 13px;
  }
  button[aria-pressed='true'],
  button:hover {
    background: #366ccb;
    color: white;
  }
  button:disabled {
    opacity: 0.4;
  }
  .grid {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(min(145px, 100%), 1fr));
    gap: 10px;
    max-height: 57dvh;
    overflow: auto;
  }
  .grid.paired {
    grid-template-columns: repeat(auto-fill, minmax(min(295px, 100%), 1fr));
  }
  .tile {
    padding: 0;
    overflow: hidden;
  }
  .tile div,
  .preview {
    display: flex;
    gap: 2px;
  }
  .tile img {
    flex: 1;
    min-width: 0;
    aspect-ratio: 1;
    object-fit: cover;
    width: 100%;
  }
  .tile span {
    display: block;
    padding: 6px;
    font-size: 11px;
  }
  .preview {
    margin: 12px 0;
    background: #090e18;
  }
  .preview img {
    width: 100%;
    min-width: 0;
    object-fit: contain;
    max-height: 70dvh;
  }
  footer {
    margin-top: 12px;
  }
  @media (max-width: 640px) {
    .preview {
      flex-direction: column;
    }
    .preview img:not(:only-child) {
      max-height: 32dvh;
    }
  }
</style>
