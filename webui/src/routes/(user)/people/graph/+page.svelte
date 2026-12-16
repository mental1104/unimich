<script lang="ts">
  import UserPageLayout from '#lib/components/layouts/UserPageLayout.svelte';
  import { authManager } from '#lib/managers/auth-manager.svelte.ts';
  import { graphPreferences, loadPeopleHeadings } from '#lib/queries/people-preferences.ts';
  import { Route } from '#lib/route.ts';
  import { getPeopleThumbnailUrl } from '#lib/utils.ts';
  import { browsePreferences } from '#lib/utils/browse-preferences.ts';
  import { Button, toastManager } from '@immich/ui';
  import { onMount } from 'svelte';
  import { t } from 'svelte-i18n';
  import { goto } from '$app/navigation';
  import { directory, evidence, layout, network, pairKey, suggestion } from './graph.ts';

  const hideNames = browsePreferences('people').read('hideNames') === 'true';
  const account = graphPreferences(authManager.user.id);
  let people = $state.raw<Awaited<ReturnType<typeof directory>>>(new Map());
  let facts = $state.raw<NonNullable<Awaited<ReturnType<typeof evidence>>>>([]);
  let prefs = $state.raw<Record<string, string>>({});
  let titles = $state.raw<Record<string, string>>({});
  let status = $state('loading'),
    saving = $state(false),
    selected = $state(''),
    source = $state(''),
    query = $state(''),
    page = $state(0);
  const me = $derived(people.has(prefs.self) ? prefs.self : '');
  const anchor = $derived(source || me);
  const graph = $derived(network(people, facts, prefs));
  const chart = $derived(layout(graph, me, anchor, selected));
  const key = $derived(anchor && selected && anchor !== selected ? pairKey(anchor, selected) : '');
  const pair = $derived(graph.pairs.get(key));
  const person = $derived(people.get(selected));
  const hint = $derived(
    selected && (titles[selected] ?? '') === '' ? suggestion(graph.adjacent.get(selected) ?? [], titles) : undefined,
  );
  function name(id: string) {
    return (!hideNames && people.get(id)?.name) || '#' + id.slice(0, 6);
  }
  const matches = $derived.by(() => {
    const ids = [...new Set([...(graph.adjacent.get(anchor) ?? []), ...people.keys()])];
    return ids.filter((id) => (people.get(id)?.name || name(id)).toLowerCase().includes(query.trim().toLowerCase()));
  });

  const enabled = $derived(Boolean(me));
  let phase = $state('idle'),
    revision = $state(0);
  $effect(() => {
    const controller = new AbortController();
    const { signal } = controller;
    let timer: ReturnType<typeof setTimeout>;
    async function refresh() {
      try {
        const data = await evidence(signal);
        if (signal.aborted) return;
        if (data === undefined) {
          phase = 'building';
          timer = setTimeout(() => void refresh(), 4000);
          return;
        }
        facts = data;
        phase = 'ready';
      } catch {
        if (!signal.aborted) phase = 'failed';
      }
    }
    void revision;
    if (enabled) {
      phase = 'loading';
      void refresh();
    } else {
      facts = [];
      phase = 'idle';
    }
    return () => {
      clearTimeout(timer);
      controller.abort();
    };
  });
  async function retry() {
    if (await save('self', me)) revision++;
  }
  async function load() {
    status = 'loading';
    try {
      const [list, values, headings] = await Promise.all([directory(), account.load(), loadPeopleHeadings()]);
      if (!values) throw new Error('Graph preferences unavailable');
      people = list;

      prefs = values;
      titles = headings?.titles ?? {};
      status = 'ready';
    } catch {
      status = 'error';
    }
  }
  onMount(() => {
    void load();
  });
  async function save(field: string, value: string) {
    saving = true;
    try {
      await account.save({ [field]: value });
      prefs = { ...prefs, [field]: value };
      if (field === 'self') {
        source = '';
        selected = '';
        page = 0;
        query = '';
      }
      return true;
    } catch {
      toastManager.danger($t('errors.unable_to_save_settings'));
      return false;
    } finally {
      saving = false;
    }
  }
  function focus(id: string) {
    source = id;
    selected = '';
    page = 0;
    query = '';
  }
</script>

<UserPageLayout title={$t('people_graph.title')}>
  {#snippet buttons()}<Button variant="outline" size="small" onclick={() => goto(Route.people())}
      >← {$t('people')}</Button
    >{/snippet}
  {#if status === 'loading'}<p role="status">{$t('loading')}…</p>
  {:else if status === 'error'}<Button onclick={load}>{$t('retry')}</Button>
  {:else}
    <div class="workspace">
      <section class="canvas">
        <div class="legend">
          <span>↔ {$t('people_graph.together')}</span><span>⇢ {$t('people_graph.near')}</span><span class="time"
            >⋯→ {$t('people_graph.time')}</span
          ><span class="green">↔ {$t('people_graph.confirmed')}</span>
        </div>
        <div class="orbit">
          <svg viewBox="0 0 640 640" aria-hidden="true">
            <defs>
              {#each ['#5485ca', '#8696aa', '#13977a', '#ab70de'] as color, i (color)}
                <marker
                  id={'arrow' + i}
                  viewBox="0 0 10 10"
                  refX="9"
                  refY="5"
                  markerUnits="userSpaceOnUse"
                  markerWidth="8"
                  markerHeight="8"
                  orient="auto-start-reverse"><path d="M0 0L10 5L0 10L2 5Z" fill={color} /></marker
                >
              {/each}
            </defs>
            {#each [74, 146, 265] as r (r)}<circle
                cx="320"
                cy="320"
                {r}
                fill="none"
                stroke="currentColor"
                opacity=".12"
                stroke-dasharray="3 6"
              />{/each}
            {#each chart.edges as e (e.key)}
              {const style = $derived(
                e.confirmed
                  ? 2
                  : e.facts.some((f) => f.kind === 'together')
                    ? 0
                    : e.facts.some((f) => f.kind === 'near')
                      ? 1
                      : 3,
              )}
              {const marker = $derived('url(#arrow' + style + ')')}
              <line
                data-edge={e.key}
                x1={e.x1}
                y1={e.y1}
                x2={e.x2}
                y2={e.y2}
                stroke={['#5485ca', '#8696aa', '#13977a', '#ab70de'][style]}
                stroke-width={e.confirmed ? 3 : 1 + Math.min(2, Math.log2(1 + e.score) / 3)}
                stroke-dasharray={style === 1 ? '5 5' : style === 3 ? '2 4' : undefined}
                opacity={selected && e.a !== selected && e.b !== selected
                  ? 0.12
                  : !selected && anchor && e.a !== anchor && e.b !== anchor
                    ? 0.32
                    : 0.86}
                marker-start={e.backward ? marker : undefined}
                marker-end={e.forward ? marker : undefined}
              />
            {/each}
          </svg>
          {#each chart.nodes as n (n.id)}
            {const p = $derived(people.get(n.id))}
            <button
              type="button"
              class="node"
              class:center={n.id === me}
              class:chosen={!!n.id && n.id === selected}
              data-node={n.id}
              title={p ? name(n.id) : $t('people_graph.me')}
              style:left={n.x / 6.4 + '%'}
              style:top={n.y / 6.4 + '%'}
              style:width={n.r / 3.2 + '%'}
              onclick={() => {
                if (n.id === me) focus('');
                selected = n.id;
              }}
            >
              {#if p}<img alt="" src={getPeopleThumbnailUrl(p)} />{:else}{$t('people_graph.me')}{/if}
              {#if p}<span>{n.id === me ? $t('people_graph.me') : name(n.id)}</span>{/if}
            </button>
          {/each}
        </div>
        <p class="text-center text-xs text-subtle">{$t('people_graph.help')}</p>
      </section>
      <aside>
        {#if phase === 'building'}<p class="notice" role="status">{$t('people_graph.building')}</p>
        {:else if phase === 'failed'}<p class="notice" role="alert">
            {$t('people_graph.failed')}
            <button type="button" class="link" disabled={saving} onclick={retry}>{$t('retry')}</button>
          </p>{/if}
        {#if !me}<p class="notice">{$t('people_graph.bind')}</p>{/if}
        {#if anchor}<div class="row">
            <strong>{$t('people_graph.focus')} · {name(anchor)}</strong>
            {#if source}<button type="button" class="link" onclick={() => focus('')}>↩ {$t('people_graph.me')}</button
              >{/if}
          </div>{/if}
        {#if person}
          <div class="detail">
            <a class="link" href={Route.viewPerson(person, { previousRoute: Route.peopleGraph() })}
              >{name(selected)} ↗</a
            >
            {#if titles[selected]}<p>{titles[selected]}</p>{:else if hint}<p>
                {$t('people_graph.suggest')} · {hint[0]} ({hint[1]})
              </p>{/if}
            {#if key}
              <div class="row">{name(anchor)} · {name(selected)}</div>
              {#each pair?.facts ?? [] as f (f.kind + f.from)}
                <div class="row">
                  {#if f.other}
                    <span class:time={f.kind === 'time'}
                      >{$t(f.kind === 'time' ? 'people_graph.time' : 'people_graph.near')}{#if f.gapSeconds}
                        · {f.gapSeconds} {$t('people_graph.seconds')}{/if}</span
                    >
                    <a class="link" href={Route.viewAsset({ id: f.other })}>{name(f.from)}</a> →
                    <a class="link" href={Route.viewAsset({ id: f.photo })}>{name(f.to)}</a>
                  {:else}
                    <a class="link" href={Route.viewAsset({ id: f.photo })}>{$t('people_graph.together')} ↗</a>
                  {/if}
                  <span>{f.count} · {f.events} {$t('people_graph.events')}</span>
                </div>
              {/each}
              {#if !pair?.facts.length}<p>{$t('people_graph.none')}</p>{/if}
              <div class="row">
                {#if prefs[key]}
                  <strong
                    >{prefs[key] === 'confirmed' ? $t('people_graph.confirmed') : $t('people_graph.rejected')}</strong
                  >
                  <Button size="small" variant="outline" disabled={saving} onclick={() => save(key, '')}
                    >{$t('undo')}</Button
                  >
                {:else}
                  <Button size="small" disabled={saving} onclick={() => save(key, 'confirmed')}
                    >{$t('people_graph.connect')}</Button
                  >
                  {#if pair}<Button
                      size="small"
                      variant="outline"
                      disabled={saving}
                      onclick={() => save(key, 'rejected')}>{$t('people_graph.reject')}</Button
                    >{/if}
                {/if}
              </div>
            {/if}
            <div class="row">
              {#if selected !== me && selected !== anchor}<button
                  type="button"
                  class="link"
                  onclick={() => focus(selected)}>{$t('people_graph.explore')}</button
                >{/if}
              <button
                type="button"
                disabled={saving}
                class="link"
                onclick={() => save('self', selected === me ? '' : selected)}
                >{selected === me ? $t('people_graph.unset') : $t('people_graph.set')}</button
              >
            </div>
          </div>
        {/if}
        <div class="row">
          <input
            type="search"
            placeholder={$t('search')}
            aria-label={$t('search')}
            bind:value={query}
            oninput={() => (page = 0)}
          />
          <span>{matches.length}</span>
        </div>
        <div class="directory">
          {#each matches.slice(page * 20, page * 20 + 20) as id (id)}
            {const entry = $derived(people.get(id))}
            {#if entry}
              <button type="button" class:active={id === selected} data-person={id} onclick={() => (selected = id)}>
                <img src={getPeopleThumbnailUrl(entry)} alt="" /><span>{name(id)}</span>
                {#if id === me}<small>{$t('people_graph.me')}</small
                  >{:else if anchor && prefs[pairKey(anchor, id)] === 'confirmed'}<small class="green">✓</small>{/if}
              </button>
            {/if}
          {/each}
        </div>
        {#if matches.length > 20}<div class="row">
            <button type="button" disabled={!page} onclick={() => page--}>{$t('previous')}</button>{page + 1} / {Math.ceil(
              matches.length / 20,
            )}<button type="button" disabled={(page + 1) * 20 >= matches.length} onclick={() => page++}
              >{$t('next')}</button
            >
          </div>{/if}
      </aside>
    </div>
  {/if}
</UserPageLayout>

<style>
  .workspace {
    display: grid;
    grid-template-columns: minmax(0, 1fr) minmax(285px, 30%);
    gap: 1rem;
    padding: 8px 0 28px;
  }
  .canvas,
  aside {
    border: 1px solid #8994a338;
    border-radius: 20px;
    padding: 16px;
    min-width: 0;
  }
  .canvas {
    background:
      radial-gradient(circle, #638bef12, transparent 70%),
      radial-gradient(#8994a31f 1px, transparent 1px) 0 0/18px 18px;
    display: flex;
    flex-direction: column;
    justify-content: space-between;
  }
  .legend,
  .row {
    display: flex;
    align-items: center;
    gap: 0.65rem;
    flex-wrap: wrap;
    font-size: 13px;
    overflow-wrap: anywhere;
  }
  .legend {
    justify-content: center;
    color: light-dark(#345889, #a5caff);
  }
  .time {
    color: light-dark(#7640ad, #d6b4ff);
  }
  .green {
    color: light-dark(#06725c, #65dcc0);
  }
  .orbit {
    position: relative;
    width: min(100%, 71dvh);
    aspect-ratio: 1;
    margin: auto;
    container-type: inline-size;
  }
  svg {
    width: 100%;
  }
  .node {
    transition:
      left 0.24s ease,
      top 0.24s ease,
      box-shadow 0.16s;
    position: absolute;
    transform: translate(-50%, -50%);
    aspect-ratio: 1;
    border-radius: 50%;
    box-shadow: 0 0 0 2px #8da7c3;
    background: light-dark(white, #172637);
    font-weight: 600;
  }
  .node img {
    width: 100%;
    height: 100%;
    border-radius: 50%;
    object-fit: cover;
  }
  .node span {
    position: absolute;
    left: 50%;
    top: calc(100% + 5px);
    transform: translateX(-50%);
    max-width: 13cqw;
    white-space: nowrap;
    text-overflow: ellipsis;
    overflow: hidden;
    font-size: clamp(9px, 2cqw, 14px);
    padding: 0 3px;
    background: light-dark(#f8fafc, #202634);
    border-radius: 4px;
  }
  .node.center {
    box-shadow:
      0 0 0 4px #558de5,
      0 0 0 13px #558de51f;
  }
  .node.chosen,
  .node:hover {
    box-shadow:
      0 0 0 4px #18af90,
      0 0 0 10px #18af901f;
    z-index: 1;
  }
  aside,
  .detail {
    display: flex;
    flex-direction: column;
    gap: 12px;
    font-size: 14px;
    overflow-wrap: anywhere;
  }
  .detail,
  .notice {
    background: #668bd515;
    border-radius: 12px;
    padding: 12px;
  }
  .link {
    color: light-dark(#215db9, #a2c7ff);
    font-weight: 600;
  }
  input {
    flex: 1;
    min-width: 0;
    border-radius: 10px;
    background: #8797ab18;
    padding: 10px;
  }
  .directory {
    display: grid;
    grid-template-columns: repeat(2, minmax(0, 1fr));
    gap: 5px;
    max-height: 44dvh;
    overflow: auto;
  }
  .directory button {
    display: flex;
    align-items: center;
    gap: 7px;
    border-radius: 10px;
    padding: 6px;
    font-size: 13px;
  }
  .directory img {
    width: 32px;
    height: 32px;
    border-radius: 50%;
  }
  .directory span {
    overflow: hidden;
    white-space: nowrap;
    text-overflow: ellipsis;
  }
  .directory button:hover,
  .active {
    background: #659de62b;
  }
  button:disabled {
    opacity: 0.45;
  }
  @media (max-width: 900px) {
    .workspace {
      grid-template-columns: 1fr;
    }
    .canvas {
      padding: 10px;
    }
    .orbit {
      margin: 10px auto;
    }
  }
  @media (prefers-reduced-motion: reduce) {
    .node {
      transition: none;
    }
  }
</style>
