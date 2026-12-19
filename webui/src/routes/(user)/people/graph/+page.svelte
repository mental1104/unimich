<script lang="ts">
  import OnEvents from '#lib/components/OnEvents.svelte';
  import UserPageLayout from '#lib/components/layouts/UserPageLayout.svelte';
  import { authManager } from '#lib/managers/auth-manager.svelte.ts';
  import AlbumHeadingModal from '#lib/modals/AlbumHeadingModal.svelte';
  import {
    graphPreferences,
    loadPeopleHeadings,
    savePeopleHeadings,
    setIgnoredPeople,
  } from '#lib/queries/people-preferences.ts';
  import { Route } from '#lib/route.ts';
  import { getPersonActions } from '#lib/services/person.service.ts';
  import { getPeopleThumbnailUrl } from '#lib/utils.ts';
  import { browsePreferences } from '#lib/utils/browse-preferences.ts';
  import type { PersonResponseDto } from '@immich/sdk';
  import { Button, Field, Switch, modalManager, toastManager } from '@immich/ui';
  import { mdiAccountMultipleCheckOutline, mdiAccountOff, mdiFolderAccountOutline } from '@mdi/js';
  import { onMount, tick } from 'svelte';
  import { t } from 'svelte-i18n';
  import { SvelteMap } from 'svelte/reactivity';
  import { goto } from '$app/navigation';
  import { page as routePage } from '$app/state';
  import PeopleTabs, { inlinePeopleTabs } from '../PeopleTabs.svelte';
  import { showPersonMenu } from '../person-menu.ts';
  import Album from './Evidence.svelte';
  import PersonName from './PersonName.svelte';
  import {
    commonNeighbors,
    directory,
    evidence,
    layout,
    network,
    pairKey,
    project,
    scaledRadius,
    suggestion,
    world,
    type Evidence,
  } from './graph.ts';

  const preferences = browsePreferences('people');
  let hideNames = $state(preferences.read('hideNames') === 'true');
  function changeNameVisibility(hidden: boolean) {
    hideNames = hidden;
    preferences.save('hideNames', String(hidden));
  }
  const account = graphPreferences(authManager.user.id);
  let people = $state.raw<Awaited<ReturnType<typeof directory>>>(new Map());
  let facts = $state.raw<NonNullable<Awaited<ReturnType<typeof evidence>>>>([]);
  let prefs = $state.raw<Record<string, string>>({});
  let titles = $state.raw<Record<string, string>>({});
  let status = $state('loading'),
    saving = $state(false),
    inspected = $state(''),
    source = $state(''),
    query = $state(''),
    page = $state(0);
  const me = $derived(people.has(prefs.self) ? prefs.self : '');
  let searching = $state(false);
  let picked = $state.raw<string[]>([]);
  const selected = $derived(inspected || (picked.length === 1 ? picked[0] : ''));
  const picking = $derived(picked.length > 0);
  function removePerson(id: string) {
    const next = new SvelteMap(people);
    next.delete(id);
    people = next;
    picked = picked.filter((value) => value !== id);
    trail = trail.filter((view) => view.source !== id);
    if (id === source || id === prefs.self) home();
    else if (inspected === id || endpoint === id) dismiss();
    page = Math.min(page, Math.max(0, Math.ceil(matches.length / 20) - 1));
  }
  function onPersonUpdate(updated: PersonResponseDto) {
    if (!people.has(updated.id)) return;
    if (updated.isHidden) removePerson(updated.id);
    else people = new SvelteMap(people).set(updated.id, updated);
  }
  async function groupPerson(id: string) {
    const user = authManager.user.id;
    const snapshot = await loadPeopleHeadings();
    if (!snapshot) {
      toastManager.danger($t('errors.something_went_wrong'));
      return;
    }
    if (user !== authManager.user.id || !people.has(id)) return;
    const { titles: headings, order } = snapshot;
    const existing = new Set(Object.values(headings).filter(Boolean));
    const choices = [...new Set([...order.filter((name) => existing.has(name)), ...existing])];
    await modalManager.show(AlbumHeadingModal, {
      label: '',
      keys: [id],
      editing: false,
      headings,
      choices,
      savePeople: async (value: string) => {
        const updated = { ...headings, [id]: value };
        const remaining = new Set(Object.values(updated));
        const next = order.filter((name) => remaining.has(name));
        await savePeopleHeadings(user, {
          [id]: value,
          ...(next.length !== order.length && { headingOrder: JSON.stringify(next) }),
        });
        titles = updated;
      },
    });
  }
  function menu(event: MouseEvent, id: string) {
    const entry = people.get(id);
    if (!entry) return;
    const { Edit, HidePerson } = getPersonActions($t, entry);
    const ignore = {
      title: $t('ignore_people'),
      icon: mdiAccountOff,
      onAction: async () => {
        try {
          await setIgnoredPeople([id], true);
          removePerson(id);
        } catch {
          toastManager.danger($t('errors.unable_to_save_settings'));
        }
      },
    };
    const merge = {
      title: $t('merge_people'),
      icon: mdiAccountMultipleCheckOutline,
      onAction: () =>
        goto(
          Route.viewPerson(entry, { previousRoute: routePage.url.pathname + routePage.url.search, action: 'merge' }),
        ),
    };
    const group = {
      title: $t('album_heading_set'),
      icon: mdiFolderAccountOutline,
      onAction: () => groupPerson(id),
    };
    return showPersonMenu(event, [Edit, merge, group, ignore, HidePerson], $t('show_person_options'));
  }
  function clearSelection() {
    picked = [];
    dismiss();
  }
  function togglePerson(id: string) {
    dismiss();
    if (picked.length === 2 && !picked.includes(id) && !common.nodes.has(id)) {
      blocked = true;
      return;
    }
    picked = picked.includes(id) ? picked.filter((person) => person !== id) : [...picked, id];
    if (sidebar) sidebar.scrollTop = 0;
  }

  let globalView = $state(false);
  let endpoint = $state('');
  const center = $derived(globalView ? '' : source || me);
  const anchor = $derived(endpoint || center);
  type View = {
    source: string;
    globalView: boolean;
    zoom: number;
    panX: number;
    panY: number;
    depth: number;
    threshold: number;
  };
  let trail = $state.raw<View[]>([]);
  const graph = $derived(network(people, facts, prefs));

  let threshold = $state(5),
    depth = $state(1),
    zoom = $state(1),
    panX = $state(0),
    panY = $state(0);

  let analysis = $state(false);
  let initial = $state.raw<Evidence>();
  let sidebar = $state<HTMLElement>();
  function panel(f?: Evidence) {
    clearTimeout(pendingClick);
    pendingId = '';
    analysis = false;
    initial = f;
    void tick().then(() => {
      if (!sidebar?.isConnected) return;
      sidebar.scrollTop = 0;
      if (matchMedia('(max-width:900px)').matches) sidebar.scrollIntoView({ block: 'nearest' });
    });
  }
  let pendingId = $state('');
  let pendingClick: ReturnType<typeof setTimeout> | undefined;
  function dismiss() {
    blocked = false;
    clearTimeout(pendingClick);
    pendingId = '';
    endpoint = '';
    inspected = '';
    initial = undefined;
    analysis = false;
  }

  const common = $derived(commonNeighbors(graph, picked, threshold));
  const focusing = $derived(picked.length === 2 || picked.length === 3);
  let blocked = $state(false);
  const scene = $derived(
    globalView
      ? world(graph, people, threshold)
      : layout(graph, center, selected, threshold, depth, [...picked, ...common.nodes]),
  );
  let canvasWidth = $state(0);
  let canvasHeight = $state(0);
  // 保持纵向 640 单位，横向按实际宽高比扩展，头像与连线共用同一坐标系。
  const aspect = $derived(canvasHeight && canvasWidth ? canvasWidth / canvasHeight : 1);
  const direct = $derived(picked.length === 2 ? pairKey(picked[0], picked[1]) : '');
  const directPair = $derived(prefs[direct] === 'rejected' ? undefined : graph.pairs.get(direct));
  const chart = $derived(project(scene, selected, zoom, panX, panY, aspect, common.edges, directPair));
  function activateEdge(edge: (typeof chart.edges)[number]) {
    if (edge.key !== direct) {
      inspect(edge.a, edge.b, edge.facts[0]);
      return;
    }
    if (!saving) void save({ [edge.key]: edge.confirmed ? '' : 'confirmed' });
  }
  function reset(scale = 1) {
    zoom = scale;
    panX = 0;
    panY = 0;
  }
  function fit() {
    reset(Math.min(1, (globalView ? 296 : 250) / scene.radius));
  }
  function magnify(factor: number, x = 0, y = 0) {
    const next = Math.min(3, Math.max(globalView ? Math.min(0.12, 250 / scene.radius) : 0.12, zoom * factor));
    panX = x + ((panX - x) * next) / zoom;
    panY = y + ((panY - y) * next) / zoom;
    zoom = next;
  }
  function canvas(el: HTMLElement) {
    let x = 0,
      y = 0;
    let pointer = -1,
      dragging = false;
    function down(e: PointerEvent) {
      if (!e.isPrimary || e.button !== 0) return;
      pointer = e.pointerId;
      dragging = false;
      x = e.clientX;
      y = e.clientY;
    }
    function move(e: PointerEvent) {
      if (e.pointerId !== pointer || !(e.buttons & 1)) return;
      if (!dragging) {
        if (Math.hypot(e.clientX - x, e.clientY - y) < 4) return;
        el.setPointerCapture(pointer);
        dragging = true;
        clearTimeout(pendingClick);
        pendingId = '';
      }
      panX += ((e.clientX - x) * 640) / el.clientHeight;
      panY += ((e.clientY - y) * 640) / el.clientHeight;
      x = e.clientX;
      y = e.clientY;
    }
    function stop(e: PointerEvent) {
      if (e.pointerId === pointer) pointer = -1;
    }
    function suppressDragClick(e: MouseEvent) {
      if (dragging && e.detail > 0) {
        e.preventDefault();
        e.stopPropagation();
        dragging = false;
      }
    }
    let lastPan = -Infinity;
    function wheel(e: WheelEvent) {
      if (e.metaKey) return;
      e.preventDefault();
      const box = el.getBoundingClientRect();
      const unit = e.deltaMode === 1 ? 16 : e.deltaMode === 2 ? box.height : 1;
      // 双指滚动按像素连续上报，延续同一手势，避免加速时切回缩放。
      if (
        !e.ctrlKey &&
        (e.shiftKey ||
          e.deltaX !== 0 ||
          (e.deltaMode === 0 && (Math.abs(e.deltaY) < 50 || e.timeStamp - lastPan < 160)))
      ) {
        lastPan = e.timeStamp;
        panX -= ((e.deltaX || (e.shiftKey ? e.deltaY : 0)) * unit * 640) / box.height;
        if (!e.shiftKey) panY -= (e.deltaY * unit * 640) / box.height;
        return;
      }
      magnify(
        Math.exp(-Math.max(-130, Math.min(130, e.deltaY * unit)) * (e.ctrlKey ? 0.01 : 0.002)),
        ((e.clientX - box.left - box.width / 2) * 640) / box.height,
        ((e.clientY - box.top - box.height / 2) * 640) / box.height,
      );
    }
    el.addEventListener('pointerup', stop);
    el.addEventListener('pointercancel', stop);
    el.addEventListener('click', suppressDragClick, { capture: true });
    el.addEventListener('wheel', wheel, { passive: false });
    el.addEventListener('pointerdown', down);
    el.addEventListener('pointermove', move);
    return () => {
      el.removeEventListener('pointerup', stop);
      el.removeEventListener('pointercancel', stop);
      el.removeEventListener('click', suppressDragClick, true);
      el.removeEventListener('wheel', wheel);
      el.removeEventListener('pointerdown', down);
      el.removeEventListener('pointermove', move);
    };
  }
  function choose(id: string, locate = true) {
    searching = false;
    if (!id) return;
    if (me) togglePerson(id);
    else inspected = id;
    panel();
    if (!locate || selected !== id) return;
    if (id === center) {
      reset();
      return;
    }
    const n = scene.nodes.get(id);
    if (
      n &&
      (globalView ||
        chart.nodes.every((v) => v.id !== id) ||
        Math.abs(n.x * zoom + panX) > 260 ||
        Math.abs(n.y * zoom + panY) > 260)
    ) {
      zoom = 1;
      panX = (globalView ? 0 : 145) - n.x;
      panY = -n.y;
    }
  }
  function inspect(a: string, b: string, f?: Evidence) {
    endpoint = center === b ? b : a;
    inspected = endpoint === b ? a : b;
    panel(f);
  }

  const key = $derived(anchor && selected && anchor !== selected ? pairKey(anchor, selected) : '');
  const pair = $derived(graph.pairs.get(key));

  // 三人模式只审阅第三人与前两人的两条边，不推断前两人也已获确认。
  const legs = $derived(
    picked.length === 3 && common.nodes.has(picked[2]) ? picked.slice(0, 2).map((id) => pairKey(id, picked[2])) : [],
  );
  const person = $derived(people.get(selected));
  const hint = $derived(
    selected && (titles[selected] ?? '') === '' ? suggestion(graph.adjacent.get(selected) ?? [], titles) : undefined,
  );
  function name(id: string) {
    if (hideNames) return '';
    return people.get(id)?.name || '#' + id.slice(0, 6);
  }
  function relationName(id: string) {
    return id === me ? $t('people_graph.me') : name(id);
  }
  const matches = $derived.by(() => {
    if (me && !searching) return [];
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
        if (globalView) fit();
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
    if (await save({ self: me })) revision++;
  }
  async function load() {
    status = 'loading';
    try {
      const [list, values, headings] = await Promise.all([
        directory(routePage.url.searchParams.get('ratings')),
        account.load(),
        loadPeopleHeadings(),
      ]);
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
    return () => clearTimeout(pendingClick);
  });
  async function save(patch: Record<string, string>) {
    if (saving) return false;
    saving = true;
    try {
      await account.save(patch);
      prefs = { ...prefs, ...patch };
      if ('self' in patch) {
        picked = [];
        home();
      }
      return true;
    } catch {
      toastManager.danger($t('errors.unable_to_save_settings'));
      return false;
    } finally {
      saving = false;
    }
  }
  function clearPanel() {
    searching = false;
    if (picked.length === 1) picked = [];
    dismiss();
    page = 0;
    query = '';
  }
  function home() {
    trail = [];
    globalView = false;
    source = '';
    clearPanel();
    reset();
  }
  function focus(id: string) {
    if (!me || (id ? center === id : globalView)) return;
    trail = [...trail, { source, globalView, zoom, panX, panY, depth, threshold }];
    globalView = !id;
    source = id === me ? '' : id;
    clearPanel();
    if (globalView) fit();
    else reset();
  }
  function back() {
    const last = trail.at(-1);
    if (!last) return;
    trail = trail.slice(0, -1);
    ({ source, globalView, zoom, panX, panY, depth, threshold } = last);
    clearPanel();
  }
</script>

{#snippet connection(a: string, b: string)}
  {const id = $derived(pairKey(a, b))}
  <div class="connection" data-connection={id}>
    <div class="ends">
      {#each [a, b] as participant, i (participant)}
        {const entry = $derived(people.get(participant))}
        {const label = $derived(relationName(participant))}
        {#if i}↔{/if}
        {#if entry}<img src={getPeopleThumbnailUrl(entry)} alt="" />{/if}
        {#if label}<span title={label}>{label}</span>{/if}
      {/each}
    </div>
    {#if prefs[id]}
      <span class:green={prefs[id] === 'confirmed'} role="status"
        >{prefs[id] === 'confirmed' ? $t('people_graph.confirmed') : $t('people_graph.rejected')}</span
      >
      <button type="button" class="link" disabled={saving} onclick={() => save({ [id]: '' })}>{$t('undo')}</button>
    {:else}
      <Button variant="outline" size="small" disabled={saving} onclick={() => save({ [id]: 'confirmed' })}
        >{$t('people_graph.connect')}</Button
      >
    {/if}
  </div>
{/snippet}
<OnEvents {onPersonUpdate} />
{#snippet peopleHeader()}
  <span class="me-3 text-base font-semibold">{$t('people')}</span>
  <PeopleTabs graph />
{/snippet}

<UserPageLayout titleContent={inlinePeopleTabs.current ? peopleHeader : undefined} title={$t('people')}>
  {#snippet buttons()}
    <Field label={$t('hide_people_names')} class="w-auto shrink-0 whitespace-nowrap">
      <Switch bind:checked={() => hideNames, changeNameVisibility} />
    </Field>
  {/snippet}
  {#if !inlinePeopleTabs.current}<PeopleTabs graph />{/if}
  {#if status === 'loading'}<p role="status">{$t('loading')}…</p>
  {:else if status === 'error'}<Button onclick={load}>{$t('retry')}</Button>
  {:else}
    <div class="controls row">
      {#if me}
        <div class="modes section-tabs">
          <button type="button" aria-pressed={center === me} onclick={home}>{$t('people_graph.mine')}</button>
          <button
            type="button"
            disabled={!source && !selected}
            aria-pressed={!!source}
            onclick={() => focus(selected || source)}
            >{$t('people_graph.person')}{source && !hideNames ? ' · ' + name(source) : ''}</button
          >
          <button type="button" aria-pressed={globalView} onclick={() => focus('')}>{$t('people_graph.world')}</button>
        </div>
        {#if trail.length}
          <button type="button" class="link" onclick={back}>← {$t('people_graph.back')}</button>
          <button type="button" class="link" onclick={home}>↩ {$t('people_graph.home')}</button>
        {/if}
        <button
          type="button"
          class="link"
          aria-expanded={searching}
          onclick={() => {
            searching = !searching;
            query = '';
            page = 0;
          }}>{$t('search_people')}</button
        >
      {/if}
      {#if !globalView}
        <div class="modes section-tabs">
          <button
            type="button"
            aria-pressed={depth === 1}
            onclick={() => {
              depth = 1;
              reset();
            }}>{$t('people_graph.direct')}</button
          >
          <button
            type="button"
            aria-pressed={depth === 2}
            onclick={() => {
              depth = 2;
              reset();
            }}>{$t('people_graph.second')}</button
          >
        </div>
      {/if}
      <label
        >{$t('people_graph.strength')}
        <input
          type="range"
          min="0"
          max="20"
          step=".5"
          bind:value={threshold}
          oninput={() => (globalView ? void tick().then(fit) : reset())}
        />
        <b>{threshold || $t('people_graph.all')}</b></label
      >
      <span
        >{#if !globalView}{scene.direct} {$t('people_graph.direct')} ·
        {/if}{scene.nodes.size - (globalView ? 0 : 1)}
        {$t('people_graph.shown')}</span
      >
    </div>
    {#snippet directoryList()}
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
            <button
              type="button"
              class:active={picked.includes(id)}
              aria-pressed={me ? picked.includes(id) : undefined}
              data-person={id}
              aria-label={hideNames ? $t('select_people') : undefined}
              oncontextmenu={(event) => menu(event, id)}
              onclick={() => choose(id)}
            >
              <img src={getPeopleThumbnailUrl(entry)} alt="" />{#if !hideNames}<span>{name(id)}</span>{/if}
              {#if picked.includes(id)}<small class="green">✓</small>{:else if id === me}<small
                  >{$t('people_graph.me')}</small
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
    {/snippet}
    {#if me && searching}
      <div class="lookup">{@render directoryList()}</div>
    {/if}
    {#if phase === 'building'}<p class="notice" role="status">{$t('people_graph.building')}</p>
    {:else if phase === 'failed'}<p class="notice" role="alert">
        {$t('people_graph.failed')}
        <button type="button" class="link" disabled={saving} onclick={retry}>{$t('retry')}</button>
      </p>{/if}
    {const showResults = $derived(!me || !!person || picked.length > 0)}
    <div class="workspace" class:expanded={!showResults}>
      <div class="graph-column">
        <section class="canvas">
          {#if picking}
            <div class="selection row" aria-live="polite">
              <strong>{$t('people_graph.picked_count')} · {picked.length}</strong>
              <div class="row chips">
                {#each picked as id, i (id)}
                  {const entry = $derived(people.get(id))}
                  {const label = $derived(relationName(id))}
                  {#if entry}
                    <button
                      type="button"
                      title={label || undefined}
                      aria-label={label ? undefined : $t('undo') + ' ' + (i + 1)}
                      data-picked={id}
                      oncontextmenu={(event) => menu(event, id)}
                      onclick={() => togglePerson(id)}
                    >
                      <b aria-hidden="true">{i + 1}</b>
                      <img src={getPeopleThumbnailUrl(entry)} alt="" />{#if label}<span>{label}</span>{/if} ×
                    </button>
                  {/if}
                {/each}
              </div>
              <button type="button" class="restart" onclick={clearSelection}>{$t('people_graph.new_pair')}</button>
            </div>
          {/if}
          <div class="legend">
            {#if picked.length === 1}
              <span>{$t('people_graph.next_person')}</span>
            {:else if focusing}
              {#if directPair && chart.edges.at(-1)?.key === direct}
                <strong class:green={directPair.confirmed} aria-live="polite"
                  >{directPair.confirmed ? $t('people_graph.edge_undo') : $t('people_graph.edge_confirm')}</strong
                >
              {/if}
              {#if picked.length === 2 && common.nodes.size > 0}<strong
                  >{common.nodes.size} {$t('people_graph.mutual')}</strong
                >{/if}
              <span class="common" role="status"
                >● {common.nodes.size === 0
                  ? $t('people_graph.no_both')
                  : blocked && picked.length === 2
                    ? $t('people_graph.choose_both')
                    : $t('people_graph.both_hint')}</span
              >
            {:else}
              <span class="inferred">{$t('people_graph.inferred')}</span><span>↔ {$t('people_graph.together')}</span
              ><span>⇢ {$t('people_graph.near')}</span><span class="time">⋯→ {$t('people_graph.time')}</span><span
                class="green solid">↔ {$t('people_graph.confirmed')}</span
              >
            {/if}
          </div>
          <div
            class="orbit"
            class:world={globalView}
            bind:clientWidth={canvasWidth}
            bind:clientHeight={canvasHeight}
            {@attach canvas}
          >
            <svg viewBox="{320 * (1 - aspect)} 0 {640 * aspect} 640">
              <defs>
                {#each ['#5485ca', '#8696aa', '#13977a', '#ab70de', '#e68719'] as color, i (color)}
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
              {#if !globalView}{#each [135, 245, 345, 445, 545, 645] as r (r)}<circle
                    cx={320 + panX}
                    cy={320 + panY}
                    r={scaledRadius(r, zoom)}
                    stroke="currentColor"
                    fill="none"
                    opacity=".12"
                    stroke-dasharray="3 6"
                  />{/each}
              {/if}{#each chart.edges as e (e.key)}
                {const actionable = $derived(e.key === direct)}
                {const shared = $derived(common.edges.has(e.key))}
                {const style = $derived(
                  e.confirmed
                    ? 2
                    : e.facts.some((f) => f.kind === 'together')
                      ? 0
                      : e.facts.some((f) => f.kind === 'near')
                        ? 1
                        : 3,
                )}
                {const marker = $derived('url(#arrow' + (shared ? 4 : style) + ')')}
                <line
                  class="hit"
                  data-direct={actionable || undefined}
                  aria-pressed={actionable ? e.confirmed : undefined}
                  aria-disabled={(actionable && saving) || undefined}
                  role="button"
                  aria-label={(hideNames ? $t('people_graph.person') : name(e.a) + ' — ' + name(e.b)) +
                    (actionable ? ' · ' + (e.confirmed ? $t('undo') : $t('people_graph.connect')) : '')}
                  tabindex="0"
                  x1={e.x1}
                  y1={e.y1}
                  x2={e.x2}
                  y2={e.y2}
                  stroke="transparent"
                  stroke-width={actionable ? 20 : zoom < 0.5 ? 5 : 12}
                  onclick={(event) => {
                    if (event.detail < 2) activateEdge(e);
                  }}
                  onkeydown={(event) => {
                    if (event.key === 'Enter' || event.key === ' ') {
                      event.preventDefault();
                      if (!event.repeat) activateEdge(e);
                    }
                  }}
                />
                <line
                  pointer-events="none"
                  data-edge={e.key}
                  data-shared={shared || undefined}
                  x1={e.x1}
                  y1={e.y1}
                  x2={e.x2}
                  y2={e.y2}
                  stroke={['#5485ca', '#8696aa', '#13977a', '#ab70de', '#e68719'][shared ? 4 : style]}
                  stroke-width={actionable
                    ? 4
                    : shared
                      ? 3.5
                      : e.confirmed
                        ? 3
                        : zoom < 0.5
                          ? 1.25
                          : 1.5 + Math.min(1, Math.log2(1 + e.score) / 4)}
                  stroke-dasharray={e.confirmed
                    ? undefined
                    : actionable
                      ? '8 4'
                      : style === 3
                        ? '2 4'
                        : zoom < 0.5
                          ? '4 3'
                          : '6 4'}
                  opacity={shared || e.key === direct
                    ? 1
                    : focusing
                      ? 0.11
                      : selected && (e.a === selected || e.b === selected)
                        ? 1
                        : e.confirmed
                          ? 0.95
                          : selected
                            ? 0.32
                            : chart.edges.length > 65
                              ? 0.56
                              : 0.76}
                  marker-start={zoom >= 0.45 && e.backward ? marker : undefined}
                  marker-end={zoom >= 0.45 && e.forward ? marker : undefined}
                />
              {/each}
            </svg>
            {#each chart.nodes as n (n.id)}
              {const p = $derived(people.get(n.id))}
              <button
                type="button"
                class="node"
                class:center={!globalView && n.id === center}
                class:dot={globalView && zoom < 0.35 && n.id !== selected}
                class:self={n.id === me}
                aria-label={relationName(n.id) || $t('select_people')}
                class:tiny={zoom < 0.55 && (globalView || n.id !== center) && n.id !== selected}
                class:soft={focusing && !picked.includes(n.id) && !common.nodes.has(n.id)}
                class:shared={picked.length === 2 && common.nodes.has(n.id)}
                class:chosen={picked.includes(n.id) || pendingId === n.id}
                class:inspected={n.id === inspected}
                aria-pressed={me ? picked.includes(n.id) : undefined}
                data-node={n.id}
                oncontextmenu={(event) => menu(event, n.id)}
                title={hideNames ? undefined : p ? name(n.id) : $t('people_graph.me')}
                style:left={50 + (n.x - 320) / (6.4 * aspect) + '%'}
                style:top={n.y / 6.4 + '%'}
                style:width={(globalView && n.id === selected ? Math.max(n.r, 14) : n.r) / (3.2 * aspect) + '%'}
                onclick={(event) => {
                  // 先区分单击与双击，避免照片栏展开后第二次点击落在另一个头像上。
                  clearTimeout(pendingClick);
                  const previous = pendingId;
                  pendingId = '';
                  if (previous && previous !== n.id && people.has(previous)) choose(previous, false);
                  if (event.detail > 1) return;
                  if (!picking && event.detail === 1 && n.id !== center) {
                    pendingId = n.id;
                    pendingClick = setTimeout(() => {
                      pendingId = '';
                      if (people.has(n.id)) choose(n.id, false);
                    }, 300);
                  } else choose(n.id, false);
                }}
                ondblclick={() => {
                  focus(n.id);
                }}
              >
                {#if p && (!globalView || zoom >= 0.35 || n.id === selected)}<img
                    draggable="false"
                    alt=""
                    src={getPeopleThumbnailUrl(p)}
                  />{:else if !p}{$t('people_graph.me')}{/if}
                {#if picked.includes(n.id) || pendingId === n.id}
                  <b class="order" aria-hidden="true">{pendingId === n.id ? 1 : picked.indexOf(n.id) + 1}</b>
                {/if}
                {#if p && (!hideNames || n.id === me)}<span>{relationName(n.id)}</span>{/if}
              </button>
            {/each}
          </div>
          <div class="tools row">
            <button type="button" aria-label={$t('people_graph.out')} onclick={() => magnify(0.8)}>−</button>
            <button type="button" onclick={() => reset()}>{Math.round(zoom * 100)}%</button>
            <button type="button" aria-label={$t('people_graph.in')} onclick={() => magnify(1.25)}>+</button>
            <button type="button" onclick={fit}>{$t('people_graph.fit')}</button>
            <button type="button" onclick={() => (globalView ? fit() : reset())}>{$t('people_graph.reset')}</button>
          </div>
          <p class="text-center text-xs text-subtle">
            {picking ? $t('people_graph.pick_help') : $t('people_graph.navigate')}
            {$t('people_graph.help')}
          </p>
        </section>
      </div>
      {#if showResults}
        <aside bind:this={sidebar} class:showing={!!person || picking} class:picking>
          {#if !me && !person && !picking}<p class="notice">{$t('people_graph.bind')}</p>{/if}
          {#if person}
            <div class="profile">
              <button
                type="button"
                aria-label={$t('show_person_options')}
                oncontextmenu={(event) => menu(event, person.id)}
                onclick={(event) => menu(event, person.id)}><img src={getPeopleThumbnailUrl(person)} alt="" /></button
              >
              <div>
                {#key person.id + hideNames}
                  <PersonName
                    {person}
                    {hideNames}
                    label={relationName(selected) || $t('view_details')}
                    href={Route.viewPerson(person, { previousRoute: routePage.url.pathname + routePage.url.search })}
                  />
                {/key}
                {#if key && (!hideNames || anchor === me)}<small
                    >{$t('people_graph.focus')} · {anchor === me ? $t('people_graph.me') : name(anchor)}</small
                  >{/if}
              </div>
              <button
                type="button"
                class="dismiss"
                aria-label={$t('close')}
                onclick={inspected ? dismiss : clearSelection}>✕</button
              >
            </div>
            {#if !me}<Button size="small" disabled={saving} onclick={() => save({ self: selected })}
                >{$t('people_graph.set')}</Button
              >{/if}
            {#if me && selected !== center}
              <button type="button" class="link" onclick={() => focus(selected)}>{$t('people_graph.explore')} →</button>
            {/if}
            <div class="modes section-tabs switches">
              <button type="button" aria-pressed={!analysis} onclick={() => (analysis = false)}
                >{$t('people_graph.album')}</button
              >
              <button type="button" aria-pressed={analysis} onclick={() => (analysis = true)}
                >{$t('people_graph.analysis')}</button
              >
            </div>
            {#if key}{@render connection(anchor, selected)}{/if}
            <div hidden={analysis} class="roll">
              {#key selected + ':' + anchor + ':' + (initial?.kind ?? '') + ':' + (initial?.from ?? '') + ':' + (pair?.facts.length ?? 0)}
                <Album facts={pair?.facts ?? []} {initial} {name} {hideNames} id={selected} />
              {/key}
            </div>
            {#if analysis}
              <div class="detail">
                {#if titles[selected]}<p>{titles[selected]}</p>{:else if hint}<p>
                    {$t('people_graph.suggest')} · {hint[0]} ({hint[1]})
                  </p>{/if}
                {#if key}
                  {#if pair?.facts.length}
                    <div class="summary">
                      {$t('people_graph.strength')}
                      {pair.score.toFixed(1)} · {pair.mutual}
                      {$t('people_graph.mutual')}
                    </div>
                    <div class="facts">
                      {#each pair.facts as f (f.kind + f.from)}
                        <button type="button" class="fact" class:time={f.kind === 'time'} onclick={() => panel(f)}>
                          <strong
                            >{$t(
                              f.kind === 'time'
                                ? 'people_graph.time'
                                : f.kind === 'near'
                                  ? 'people_graph.near'
                                  : 'people_graph.together',
                            )} · {f.count} ↗</strong
                          >
                          {#if f.other}<span
                              >{#if !hideNames}{name(f.from)} → {name(f.to)} ·
                              {/if}{f.gapSeconds}
                              {$t('people_graph.seconds')}</span
                            >{/if}
                          <span
                            >{f.events}
                            {$t('people_graph.events')} · {f.days ?? 1}
                            {$t('people_graph.days')}{#if f.nearbyDays}
                              · {f.nearbyDays} {$t('people_graph.nearby')}{/if}</span
                          >
                        </button>
                      {/each}
                    </div>{/if}
                  {#if !pair?.facts.length}<p>{$t('people_graph.none')}</p>{/if}
                  {#if (prefs[key] ?? '') === '' && pair}
                    <Button size="small" variant="outline" disabled={saving} onclick={() => save({ [key]: 'rejected' })}
                      >{$t('people_graph.reject')}</Button
                    >
                  {/if}
                {/if}
                <div class="row">
                  {#if me}<button
                      type="button"
                      disabled={saving}
                      class="link"
                      onclick={() => save({ self: selected === me ? '' : selected })}
                      >{selected === me ? $t('people_graph.unset') : $t('people_graph.set')}</button
                    >{/if}
                </div>
              </div>
            {/if}
          {:else if picking && picked.length > 0}
            {#if direct}
              {@render connection(picked[0], picked[1])}
            {:else if legs.length === 2}
              {@render connection(picked[0], picked[2])}
              {@render connection(picked[1], picked[2])}
              {#if legs.every((id) => (prefs[id] ?? '') === '')}
                <Button
                  size="small"
                  disabled={saving}
                  onclick={() => save({ [legs[0]]: 'confirmed', [legs[1]]: 'confirmed' })}
                  >{$t('people_graph.confirm_both')}</Button
                >
              {/if}
            {/if}
            {#key picked.join(':')}
              <Album
                facts={[]}
                {name}
                {hideNames}
                id={picked[0]}
                participants={picked.length > 1 ? picked : undefined}
                onUndo={() => togglePerson(picked.at(-1)!)}
              >
                {#snippet fallback()}
                  {#if picked.length === 3 && common.nodes.has(picked[2])}
                    <p class="summary">{$t('people_graph.separate_hint')}</p>
                    {#each picked.slice(0, 2) as other (other)}
                      {const link = $derived(graph.pairs.get(pairKey(other, picked[2])))}
                      {#if link}
                        <section class="leg">
                          {#if hideNames}<div class="ends">
                              <img src={getPeopleThumbnailUrl(people.get(other)!)} alt="" />↔<img
                                src={getPeopleThumbnailUrl(people.get(picked[2])!)}
                                alt=""
                              />
                            </div>{:else}<strong>{relationName(other)} · {relationName(picked[2])}</strong>{/if}
                          <Album
                            facts={link.facts}
                            initial={link.facts.find((f) => f.kind === 'together') ?? link.facts[0]}
                            {name}
                            {hideNames}
                            id={other}
                            evidenceOnly
                          />
                        </section>
                      {/if}
                    {/each}
                  {/if}
                {/snippet}
              </Album>
            {/key}
          {:else if !me}
            {@render directoryList()}
          {/if}
        </aside>
      {/if}
    </div>
  {/if}
</UserPageLayout>

<style>
  .workspace {
    display: grid;
    grid-template-columns: minmax(0, 1fr) clamp(320px, 31%, 560px);
    gap: 1rem;
    padding: 8px 0 28px;
  }
  .workspace.expanded {
    grid-template-columns: minmax(0, 1fr);
  }
  .graph-column {
    min-width: 0;
  }
  @media (min-width: 901px) {
    .workspace:not(.expanded) .orbit {
      max-height: clamp(260px, calc(100dvh - 402px), 66dvh);
    }
  }
  .row.selection {
    flex-wrap: nowrap;
    margin-bottom: 8px;
    padding: 6px 8px;
    border-radius: 14px;
    background: light-dark(#eef5ff, #202e44);
  }
  .selection strong,
  .restart {
    white-space: nowrap;
  }
  .restart {
    background: #3165c4;
    color: white;
    font-weight: 600;
    padding: 7px 12px;
    border-radius: 16px;
  }
  .restart:hover {
    background: #2351ac;
  }
  .lookup {
    margin: 10px 0;
    padding: 10px 14px;
    border-radius: 16px;
    border: 1px solid #8994a338;
  }
  .lookup {
    max-width: 32rem;
  }
  .chips {
    flex: 1;
    min-width: 0;
    max-height: 12dvh;
    overflow: auto;
  }
  .common {
    color: light-dark(#995100, #ffc16a);
    font-weight: 600;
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
  .inferred::before,
  .solid::before {
    content: '';
    display: inline-block;
    width: 1.8em;
    margin-right: 0.35em;
    vertical-align: middle;
    border-top: 2px dashed;
  }
  .solid::before {
    border-top-style: solid;
  }
  .time {
    color: light-dark(#7640ad, #d6b4ff);
  }
  .green {
    color: light-dark(#06725c, #65dcc0);
  }
  .orbit {
    overflow: hidden;
    touch-action: none;
    overscroll-behavior: contain;
    cursor: grab;
    user-select: none;
    position: relative;
    width: 100%;
    max-height: 66dvh;
    aspect-ratio: 1;
    margin: auto;
    container-type: size;
  }
  svg {
    width: 100%;
    height: 100%;
  }
  .node {
    cursor: pointer;
    position: absolute;
    transform: translate(-50%, -50%);
    aspect-ratio: 1;
    border-radius: 50%;
    box-shadow: 0 0 0 2px #8da7c3;
    background: light-dark(white, #172637);
    font-weight: 600;
  }
  .node img {
    pointer-events: none;
    width: 100%;
    height: 100%;
    border-radius: 50%;
    object-fit: cover;
  }
  .node span {
    pointer-events: none;
    position: absolute;
    left: 50%;
    top: calc(100% + 5px);
    transform: translateX(-50%);
    max-width: 13cqh;
    white-space: nowrap;
    text-overflow: ellipsis;
    overflow: hidden;
    font-size: clamp(9px, 2cqh, 14px);
    padding: 0 3px;
    background: light-dark(#f8fafc, #202634);
    border-radius: 4px;
  }
  .node.center {
    box-shadow:
      0 0 0 4px #558de5,
      0 0 0 13px #558de51f;
  }
  .node:hover,
  .node.inspected {
    box-shadow: 0 0 0 2px #558de5;
  }
  .orbit .node.chosen {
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
  input[type='search'] {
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
  aside.picking {
    --photo-height: 68dvh;
  }
  .chips button {
    display: flex;
    align-items: center;
    gap: 6px;
    background: #659de62b;
    border-radius: 18px;
    padding: 3px 10px 3px 3px;
  }
  .chips button:hover {
    background: #659de64a;
  }
  .chips button span {
    max-width: 9em;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .order,
  .chips b {
    background: #007d69;
    color: white;
    font-size: 12px;
    display: grid;
    place-items: center;
    width: 20px;
    height: 20px;
    border-radius: 50%;
    line-height: 1;
    flex-shrink: 0;
  }
  .order {
    position: absolute;
    top: 0;
    right: 0;
    transform: translate(20%, -20%);
    box-shadow: 0 0 0 2px white;
    pointer-events: none;
  }
  @media (prefers-reduced-motion: no-preference) {
    .order {
      animation: mark 160ms ease-out;
    }
    @keyframes mark {
      from {
        transform: translate(20%, -20%) scale(0.55);
      }
    }
  }
  .chips img {
    width: 26px;
    height: 26px;
    border-radius: 50%;
  }
  .world .node.dot.chosen {
    background: #0eb28b;
    box-shadow: 0 0 0 3px #18af90;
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

  .controls .modes {
    flex-wrap: wrap;
  }
  .world .node.dot {
    min-width: 3px;
    padding: 0;
    box-shadow: none;
    background: light-dark(#497ab3, #95c4ff);
  }
  .world .node.dot.self {
    background: #0eb28b;
    box-shadow: 0 0 0 2px #0eb28b66;
  }
  .world .node.dot:hover {
    box-shadow: 0 0 0 4px #18af9099;
  }
  .orbit .node.shared,
  .world .node.dot.shared {
    box-shadow:
      0 0 0 3px #e68719,
      0 0 0 7px #e6871926;
    z-index: 1;
  }
  .orbit .node.soft:not(:focus-visible) {
    filter: blur(2px);
    opacity: 0.28;
    z-index: 0;
  }
  .world .node.dot.chosen,
  .orbit .node.chosen {
    z-index: 3;
  }
  .node.tiny span {
    display: none;
  }
  .orbit:active {
    cursor: grabbing;
  }
  .hit {
    cursor: pointer;
  }
  .hit:focus:not(:focus-visible) {
    outline: none;
  }
  .hit:hover,
  .hit:focus {
    stroke: #5a97fc45;
  }
  .controls {
    padding: 10px 0;
  }
  .controls label,
  .modes {
    display: flex;
    align-items: center;
    gap: 7px;
  }
  .controls input {
    width: 110px;
    accent-color: #4278ce;
  }
  .modes {
    gap: 2px;
  }
  .tools {
    border-radius: 14px;
    padding: 4px;
    background: #8292ac16;
  }
  .tools {
    margin: 5px auto 12px;
    justify-content: center;
    gap: 2px;
  }
  .tools button {
    padding: 6px 10px;
    border-radius: 10px;
  }
  .tools button:hover {
    background: #396ac2;
    color: white;
  }
  .controls > span {
    margin-left: auto;
    opacity: 0.75;
  }
  .facts {
    display: grid;
    gap: 6px;
    overflow: auto;
    max-height: 29dvh;
  }
  .fact {
    padding: 8px 10px;
    border-radius: 10px;
    text-align: left;
    background: light-dark(#ffffffcf, #ffffff0d);
    display: grid;
    gap: 2px;
    font-size: 13px;
  }
  .fact:hover {
    background: #6198eb26;
  }
  .fact span,
  .summary {
    font-size: 12px;
    opacity: 0.82;
  }
  .node.center {
    z-index: 2;
  }
  @media (min-width: 901px) {
    .workspace {
      align-items: start;
    }
    aside {
      max-height: 80dvh;
      overflow: auto;
    }
    .directory {
      min-height: 165px;
    }
    .graph-column {
      position: sticky;
      top: 0;
    }
  }

  .profile {
    display: flex;
    align-items: center;
    gap: 12px;
  }
  .profile img {
    width: 42px;
    height: 42px;
    border-radius: 50%;
    object-fit: cover;
  }
  .profile div {
    display: grid;
    gap: 2px;
    min-width: 0;
  }
  .profile small {
    opacity: 0.72;
  }
  .dismiss {
    margin-left: auto;
    border-radius: 50%;
    width: 32px;
    height: 32px;
    background: #869ab520;
  }
  .switches button {
    flex: 1;
    font-weight: 500;
    font-size: 13px;
  }
  .connection,
  .ends {
    display: flex;
    align-items: center;
    gap: 6px;
    min-width: 0;
  }
  .connection {
    flex-shrink: 0;
    flex-wrap: wrap;
    padding-bottom: 8px;
    border-bottom: 1px solid #8994a338;
    font-size: 13px;
  }
  .ends {
    flex: 1 1 155px;
    font-weight: 600;
  }
  .ends img {
    width: 24px;
    height: 24px;
    border-radius: 50%;
  }
  .ends span {
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .leg {
    --photo-height: 20dvh;
    display: grid;
    gap: 6px;
    font-size: 13px;
    min-width: 0;
  }
  .roll {
    min-height: 0;
  }
  aside.showing {
    gap: 10px;
    overflow: auto;
    max-height: 81dvh;
  }
  @media (max-width: 900px) {
    aside.showing {
      scroll-margin-top: 100px;
      max-height: 78dvh;
    }
  }
</style>
