<script lang="ts">
  import { getAssetMediaUrl } from '#lib/utils.ts';
  import { AssetMediaSize, type AssetResponseDto } from '@immich/sdk';
  import { Icon } from '@immich/ui';
  import {
    mdiCheckCircle,
    mdiChevronLeft,
    mdiChevronRight,
    mdiClose,
    mdiCompareHorizontal,
    mdiFolderPlusOutline,
    mdiPaletteOutline,
    mdiRestore,
    mdiStar,
    mdiStarOutline,
  } from '@mdi/js';
  import { onMount, tick } from 'svelte';
  import { t } from 'svelte-i18n';
  import { SvelteSet } from 'svelte/reactivity';
  import { cloudCatalog, importRecipes, type CatalogItem } from './catalog.ts';
  import { embeddedPreview } from './decode-container.ts';
  import { decodeNef } from './decode.ts';
  import { isRecipe, recipes, type Recipe } from './recipe.ts';
  import { createRenderer } from './render.ts';
  import {
    SourceCheckError,
    commit,
    defaults,
    filename,
    jpeg,
    loadSettings,
    original,
    restore,
    saveSettings,
    upload,
  } from './studio.ts';
  import { cameraSample, toneCurve } from './tone.ts';

  let { asset, onclose, onsaved }: { asset: AssetResponseDto; onclose: () => void; onsaved: (id: string) => void } =
    $props();
  const controller = new AbortController();
  const { signal } = controller;
  let dialog: HTMLDialogElement;
  let preview: HTMLCanvasElement;
  let files: HTMLInputElement;
  let folder: HTMLInputElement;
  let image = $state.raw<ImageData>();
  let renderer = $state.raw<ReturnType<typeof createRenderer>>();
  let thumb = $state.raw<ReturnType<typeof createRenderer>>();
  let digest = '';
  let fatal = $state(false);
  let busy = $state(false);
  let pending = $state('');
  let progress = $state('');
  let message = $state('');
  let warning = $state('');
  let compare = $state(false);
  let active = $state.raw(recipes[0]);
  let strength = $state(100);
  let exposure = $state(0);
  let temperature = $state(0);

  let enhanced = $state(true);
  let matching = $state(true);
  let curve = $state.raw<number[]>();
  const baseline = $derived({ ...defaults, ...(matching && curve && { tone: curve }) });
  const settings = $derived({
    ...(enhanced && { development: 2 as const }),
    recipe: active,
    adjustments: { ...baseline, strength: strength / 100, exposure, temperature },
  });
  let library = $state.raw<Recipe[]>([]);
  let cloud = $state.raw<CatalogItem[]>([]);
  let offline = $state(false);
  let syncing = $state(false);
  let favorites = $state.raw<string[]>([]);
  let tools = $state(false);
  let search = $state('');
  let compactControl = $state('strength');
  let group = $state('all');
  let grid = $state<HTMLDivElement>();

  const favoriteKey = $derived('unimich:nikon:stars:' + asset.ownerId);
  const storageKey = $derived('unimich:nikon:1:' + asset.ownerId);
  const names = $derived<Record<string, string>>({
    original: $t('nef.original'),
    portrait: $t('nef.portrait'),
    meadow: $t('nef.meadow'),
    dusk: $t('nef.dusk'),
    chrome: $t('nef.chrome'),
    cinema: $t('nef.cinema'),
    mono: $t('nef.mono'),
    silver: $t('nef.silver'),
  });
  const shades = $derived<Record<string, string>>({
    BleachBypass: $t('nef.shades.BleachBypass'),
    Bu: $t('nef.shades.Bu'),
    Gn: $t('nef.shades.Gn'),
    TealOr: $t('nef.shades.TealOr'),
    Ye: $t('nef.shades.Ye'),
    CyBu: $t('nef.shades.CyBu'),
    Cy: $t('nef.shades.Cy'),
    GnCy: $t('nef.shades.GnCy'),
    RdCy: $t('nef.shades.RdCy'),
    T: $t('nef.shades.T'),
    YeCy: $t('nef.shades.YeCy'),
    YeGn: $t('nef.shades.YeGn'),
    negative: $t('nef.shades.negative'),
  });
  function name(recipe: Recipe) {
    if (recipe.format === 'builtin') return names[recipe.id];
    if (byId.get(recipe.id)?.collection !== 'grading') return recipe.name;
    const parts = recipe.name.split('_');
    const shade = shades[parts.at(-2) ?? ''];
    if (!shade) return recipe.name;
    return [shade, parts[0] === 'Negative' ? shades.negative : '', parts.at(-1)].filter(Boolean).join(' ');
  }

  const byId = $derived(new Map(cloud.map((v) => [v.recipe.id, v])));
  const local = $derived(library.filter((r) => !byId.has(r.id)));
  const all = $derived([...recipes, ...local, ...cloud.map((v) => v.recipe)]);
  const groups = $derived({
    all: $t('nef.all'),
    favorites: $t('nef.favorites'),
    builtin: $t('nef.builtins'),
    creators: $t('nef.creators'),
    grading: $t('nef.grading'),
    third: $t('nef.third'),
    classic: 'NikonPC',
    local: $t('nef.local'),
  });
  function member(r: Recipe, key: string) {
    if (key === 'all') return true;
    if (key === 'favorites') return favorites.includes(r.id);
    return key === (byId.get(r.id)?.collection ?? (r.format === 'builtin' ? 'builtin' : 'local'));
  }
  const collections = $derived(
    Object.entries(groups).map(([id, label]) => ({ id, label, count: all.filter((r) => member(r, id)).length })),
  );
  const list = $derived(
    all.filter(
      (r) =>
        member(r, group) &&
        (name(r) + ' ' + (byId.get(r.id)?.path ?? '')).toLowerCase().includes(search.trim().toLowerCase()),
    ),
  );
  const current = $derived(list.findIndex((r) => r.id === active.id));
  function toggleStar() {
    favorites = favorites.includes(active.id) ? favorites.filter((id) => id !== active.id) : [...favorites, active.id];
    try {
      localStorage.setItem(favoriteKey, JSON.stringify(favorites));
    } catch {
      warning = $t('nef.storage');
    }
  }
  function resetList(next = 'all') {
    group = next;
    search = '';
    if (grid) grid.scrollTop = 0;
  }
  async function reveal(focus = false) {
    await tick();
    const selected = grid?.querySelector<HTMLButtonElement>('button[aria-pressed=true]');
    if (focus) selected?.focus({ preventScroll: true });
    selected?.scrollIntoView({ block: 'nearest', inline: 'nearest' });
  }
  function move(offset: number) {
    if (!image || busy || pending || fatal || tools || list.length === 0) return;
    const item = list[current < 0 ? (offset > 0 ? 0 : list.length - 1) : current + offset];
    if (item) {
      choose(item);
      void reveal(grid?.contains(document.activeElement));
    }
  }
  async function syncCloud() {
    if (syncing) return;
    syncing = true;
    try {
      cloud = await cloudCatalog(signal);
      offline = false;
      if (group === 'local' && local.length === 0) resetList();
      if (active.id !== 'original') void reveal();
    } catch {
      offline = true;
    } finally {
      syncing = false;
    }
  }
  function choose(recipe: Recipe) {
    compare = false;
    message = '';
    active = recipe;
  }
  function reset() {
    choose(recipes[0]);
    strength = 100;
    exposure = temperature = 0;
    matching = true;
    resetList();
  }
  function store(imported: Recipe[]) {
    library = imported;
    try {
      if (imported.length === 0) localStorage.removeItem(storageKey);
      else localStorage.setItem(storageKey, JSON.stringify(imported));
    } catch {
      warning = $t('nef.storage');
    }
  }
  async function load(source: FileList) {
    if (progress || busy || pending) return;
    progress = '…';
    warning = message = '';
    try {
      const result = await importRecipes(source, signal, (done, total) => {
        progress = done + ' / ' + total;
      });
      if (signal.aborted) return;
      const known = new SvelteSet(all.map((r) => r.id));
      const added: Recipe[] = [];
      for (const r of result.recipes) {
        if (known.has(r.id) || library.length + added.length >= 400) continue;
        known.add(r.id);
        added.push(r);
      }
      if (added.length > 0) {
        store([...added, ...library]);
        tools = false;
        resetList('local');
        choose(added[0]);
      }
      const skipped = result.recipes.length - added.length + result.failed;
      message =
        added.length > 0 || result.recipes.length > 0
          ? $t('nef.imported', { values: { added: added.length, skipped } })
          : $t('nef.failed');
    } catch {
      message = $t('nef.failed');
    } finally {
      progress = '';
      files.value = folder.value = '';
    }
  }

  async function start() {
    void syncCloud();
    try {
      const stored: unknown = JSON.parse(localStorage.getItem(favoriteKey) ?? '[]');
      if (Array.isArray(stored)) favorites = stored.filter((v) => typeof v === 'string').slice(0, 800);
    } catch {
      warning = $t('nef.storage');
    }
    try {
      const cached: unknown = JSON.parse(localStorage.getItem(storageKey) ?? '[]');
      if (Array.isArray(cached)) library = cached.filter((v) => isRecipe(v) && v.format !== 'builtin').slice(0, 400);
    } catch {
      warning = $t('nef.storage');
    }
    try {
      const metadata = loadSettings(asset, signal).catch(() => {
        warning = $t('nef.metadata');
        return undefined;
      });
      const source = await original(asset, signal);
      digest = source.digest;
      const sample = cameraSample(embeddedPreview(source.bytes));
      const value = await metadata;
      const saved = restore(value, digest);
      // 保留旧参数所用的显影方式，避免重新打开时预览与先前导出不一致。
      enhanced = !saved || saved.development === 2;
      const [decoded, reference] = await Promise.all([decodeNef(source.bytes, signal, enhanced), sample]);
      if (signal.aborted) return;
      curve = saved?.adjustments.tone ?? (reference ? toneCurve(decoded, reference) : undefined);
      if (saved) {
        matching = !!saved.adjustments.tone;
        active = saved.recipe;
        strength = Math.round(saved.adjustments.strength * 100);
        exposure = saved.adjustments.exposure;
        temperature = saved.adjustments.temperature;
        if (active.format !== 'builtin' && library.every((r) => r.id !== active.id))
          library = [active, ...library].slice(0, 400);
        void reveal();
        message = $t('nef.restored');
      } else if (value) warning = $t('nef.metadata');
      renderer = createRenderer(preview, decoded, { maxEdge: 1600 });
      thumb = createRenderer(thumbCanvas, decoded, { maxEdge: 168, cpu: true });
      image = decoded;
    } catch {
      fatal = true;
    }
  }

  $effect(() => {
    const draw = renderer;
    if (!draw) return;
    const { recipe, adjustments } = compare ? { recipe: recipes[0], adjustments: baseline } : settings;
    const frame = requestAnimationFrame(() => {
      try {
        draw.render(recipe, adjustments);
      } catch {
        fatal = true;
      }
    });
    return () => cancelAnimationFrame(frame);
  });

  // 复用一张小图做分页色卡，不为每款配方保留原片或 GPU 上下文。

  function swatch(node: HTMLCanvasElement, recipe: Recipe) {
    let frame = 0;
    const observer = new IntersectionObserver(
      ([entry]) => {
        if (!entry.isIntersecting) {
          cancelAnimationFrame(frame);
          return;
        }
        frame = requestAnimationFrame(() => {
          if (!thumb) return;
          thumb.render(recipe, baseline);
          node.width = thumbCanvas.width;
          node.height = thumbCanvas.height;
          node.getContext('2d')?.drawImage(thumbCanvas, 0, 0);
          observer.disconnect();
        });
      },
      { root: grid, rootMargin: '70px' },
    );
    observer.observe(node);
    return {
      destroy() {
        observer.disconnect();
        cancelAnimationFrame(frame);
      },
    };
  }
  let thumbCanvas: HTMLCanvasElement;

  async function output(kind: 'download' | 'save' | 'stack') {
    if (!image || busy || progress || fatal || (pending && kind !== 'stack')) return;
    busy = true;
    message = '';
    let uploading = false;
    try {
      if (kind === 'save') {
        await saveSettings(asset, digest, settings, signal);
        message = $t('nef.saved');
        return;
      }
      if (!pending) {
        await new Promise<void>((resolve) => requestAnimationFrame(() => requestAnimationFrame(() => resolve())));
        signal.throwIfAborted();
        const file = await jpeg(image, settings);
        signal.throwIfAborted();
        if (kind === 'download') {
          const link = document.createElement('a');
          link.download = filename(asset);
          link.href = URL.createObjectURL(file);
          link.click();
          setTimeout(() => URL.revokeObjectURL(link.href), 30_000);
          return;
        }
        if (file.size > 32 * 1024 * 1024) {
          message = $t('nef.large');
          return;
        }
        uploading = true;
        pending = await upload(asset, file, settings, signal);
      }
      await commit(asset, pending, signal);
      pending = '';
      message = $t('nef.stacked');
      onsaved(asset.id);
    } catch (error) {
      if (error instanceof SourceCheckError && !pending) {
        message = $t('nef.source_check_failed');
      } else {
        message = pending ? $t('nef.pending') : uploading ? $t('nef.unknown') : $t('nef.error');
      }
    } finally {
      busy = false;
    }
  }

  onMount(() => {
    thumbCanvas = document.createElement('canvas');
    folder.setAttribute('webkitdirectory', '');
    dialog.showModal();
    // 保存时会禁用焦点按钮，焦点可暂时落到 body，防止快捷键传给底层查看器。
    const keys = (event: KeyboardEvent) => {
      event.stopPropagation();
      if (
        event.target instanceof HTMLInputElement ||
        event.target instanceof HTMLSelectElement ||
        event.metaKey ||
        event.ctrlKey ||
        event.altKey ||
        event.isComposing
      )
        return;
      if (event.type === 'keydown' && ['ArrowRight', 'ArrowLeft'].includes(event.key)) {
        event.preventDefault();
        move(event.key === 'ArrowRight' ? 1 : -1);
      }
    };
    const guard = (event: KeyboardEvent) => {
      if (!dialog.open) return;
      if (event.key === 'Escape' && event.type === 'keydown' && !event.isComposing) {
        event.stopImmediatePropagation();
        event.preventDefault();
        if (tools) tools = false;
        else if (!busy) onclose();
      } else if (!(event.target instanceof Node && dialog.contains(event.target))) {
        event.stopImmediatePropagation();
      }
    };
    addEventListener('keydown', guard, { capture: true });
    addEventListener('keyup', guard, { capture: true });
    dialog.addEventListener('keydown', keys);
    dialog.addEventListener('keyup', keys);
    void start();
    return () => {
      controller.abort();
      removeEventListener('keydown', guard, { capture: true });
      removeEventListener('keyup', guard, { capture: true });
      dialog.removeEventListener('keydown', keys);
      dialog.removeEventListener('keyup', keys);
      dialog.close();
      thumb?.dispose();
      renderer?.dispose();
      thumbCanvas.width = preview.width = 0;
    };
  });
</script>

<dialog
  bind:this={dialog}
  class="nef-studio"
  aria-label={$t('nef.title')}
  oncancel={(event) => {
    event.preventDefault();
    if (!busy) onclose();
  }}
>
  <header>
    <h2><Icon icon={mdiPaletteOutline} size="20" />{$t('nef.title')}</h2>
    <span class="filename">{asset.originalFileName}</span>
    <button type="button" class="quiet" aria-label={$t('close')} disabled={busy} onclick={onclose}
      ><Icon icon={mdiClose} /></button
    >
  </header>
  <div class="body">
    <section class="stage" aria-label={$t('nef.title')}>
      <div class="frame">
        <canvas bind:this={preview} data-testid="nef-preview" class:visible={image && !fatal}></canvas>
        {#if fatal}<p role="alert">{$t('nef.unavailable')}</p>
        {:else if !image}<img
            alt=""
            class="loading"
            src={getAssetMediaUrl({
              id: asset.id,
              cacheKey: asset.thumbhash,
              size: AssetMediaSize.Preview,
              edited: false,
            })}
          />
          <p role="status">{$t('nef.loading')}</p>{/if}
      </div>
      {#if image && !fatal}
        <div class="caption">
          <div class="label">
            <strong>{compare ? $t('nef.before_label') : name(active)}</strong>
            <small
              >{byId.get(active.id)?.author || active.format.replace('builtin', 'NEF')} · {image.width} × {image.height}</small
            >
          </div>
          <button
            type="button"
            class="quiet star"
            aria-label={$t('nef.star')}
            aria-pressed={favorites.includes(active.id)}
            onclick={toggleStar}
            disabled={busy || !!pending || compare}
            ><Icon icon={favorites.includes(active.id) ? mdiStar : mdiStarOutline} size="20" /></button
          >
          <button
            type="button"
            class="compare"
            aria-pressed={compare}
            disabled={busy || !!pending}
            onclick={() => (compare = !compare)}
            ><Icon icon={mdiCompareHorizontal} size="18" />{compare ? $t('nef.after') : $t('nef.before')}</button
          >
        </div>
      {/if}
    </section>
    <aside>
      <input
        hidden
        type="file"
        bind:this={files}
        multiple
        accept=".np3,.ncp"
        onchange={() => {
          if (files.files) void load(files.files);
        }}
      />
      <input
        hidden
        type="file"
        bind:this={folder}
        multiple
        onchange={() => {
          if (folder.files) void load(folder.files);
        }}
      />
      <fieldset disabled={!image || fatal || busy || !!pending || !!progress}>
        <div class="toolbar">
          <h3>{$t('nef.presets')} <small>{list.length}</small></h3>
          <button type="button" class="quiet" aria-expanded={tools} onclick={() => (tools = !tools)}
            ><Icon icon={mdiFolderPlusOutline} size="17" />{tools ? $t('nef.back') : $t('nef.manage')}</button
          >
          <button
            type="button"
            class="quiet"
            onclick={() => {
              tools = false;
              reset();
            }}><Icon icon={mdiRestore} size="16" />{$t('nef.reset')}</button
          >
        </div>
        {#if tools}
          <div class="manage">
            <strong>{$t('nef.cloud')} · {cloud.length}</strong>
            <p>{$t('nef.cloud_hint')}</p>
            <a href="https://github.com/shouryan01/Nikon-Recipes" target="_blank" rel="noreferrer">Nikon-Recipes ↗</a>
            <div class="imports">
              <button type="button" onclick={() => files.click()}>{$t('nef.files')}</button>
              <button type="button" onclick={() => folder.click()}>{$t('nef.folder')}</button>
              {#if library.length > 0}
                <button
                  type="button"
                  class="quiet"
                  onclick={() => {
                    if (confirm($t('nef.confirm'))) {
                      store([]);
                      resetList();
                    }
                  }}>{$t('nef.clear')}</button
                >
              {/if}
            </div>
            <small>{$t('nef.approx')}</small>
            <small>{$t('nef.publish')}</small>
          </div>
        {:else}
          <div class="filters">
            <select aria-label={$t('nef.group')} value={group} onchange={(e) => resetList(e.currentTarget.value)}>
              {#each collections as g (g.id)}
                <option value={g.id}>{g.label} · {g.count}</option>
              {/each}
            </select>
            <input
              type="search"
              aria-label={$t('nef.search')}
              placeholder={$t('nef.search')}
              bind:value={search}
              oninput={() => {
                if (grid) grid.scrollTop = 0;
              }}
            />
            <button
              type="button"
              aria-label={$t('previous')}
              disabled={current === 0 || list.length === 0}
              onclick={() => move(-1)}><Icon icon={mdiChevronLeft} size="19" /></button
            >
            <button type="button" aria-label={$t('next')} disabled={current === list.length - 1} onclick={() => move(1)}
              ><Icon icon={mdiChevronRight} size="19" /></button
            >
          </div>
          <div class="grid-list" bind:this={grid}>
            {#if thumb}
              {#key matching}
                {#each list as recipe, i (recipe.id)}
                  <button
                    type="button"
                    class="tile"
                    title={byId.get(recipe.id)?.path ?? name(recipe)}
                    data-recipe={recipe.id}
                    tabindex={i === Math.max(0, current) ? 0 : -1}
                    aria-pressed={active.id === recipe.id}
                    onclick={() => choose(recipe)}
                  >
                    <canvas use:swatch={recipe}></canvas>
                    {#if active.id === recipe.id}<i><Icon icon={mdiCheckCircle} size="18" /></i>{/if}
                    <span>{name(recipe)}</span>
                  </button>
                {:else}
                  <div class="empty">
                    {group === 'favorites' && !search ? $t('nef.no_stars') : $t('nef.empty')}<button
                      type="button"
                      onclick={() => resetList()}>{$t('nef.all')}</button
                    >
                  </div>
                {/each}
              {/key}
            {/if}
          </div>
          <div
            class="sliders"
            data-focus={compactControl}
            oninput={() => {
              compare = false;
              message = '';
            }}
          >
            <div class="row">
              {#if curve}<label class="match"><input type="checkbox" bind:checked={matching} />{$t('nef.match')}</label
                >{:else}<small>RAW · sRGB</small>{/if}
              {#if offline}<button type="button" class="quiet" onclick={syncCloud}>{$t('nef.retry_cloud')}</button>
              {:else}<small>{syncing ? '…' : $t('nef.cloud') + ' · ' + cloud.length}</small>{/if}
            </div>
            <div class="tabs">
              {#each [['strength', $t('nef.strength')], ['exposure', $t('nef.exposure')], ['temperature', $t('nef.temperature')]] as tab (tab[0])}
                <button type="button" aria-pressed={compactControl === tab[0]} onclick={() => (compactControl = tab[0])}
                  >{tab[1]}</button
                >
              {/each}
            </div>
            <label class="strength"
              >{$t('nef.strength')}<input
                type="range"
                min="0"
                max="100"
                bind:value={strength}
                disabled={active.id === 'original'}
              /><output>{strength}%</output></label
            >
            <label class="exposure"
              >{$t('nef.exposure')}<input type="range" min="-3" max="3" step="0.1" bind:value={exposure} /><output
                >{exposure.toFixed(1)} EV</output
              ></label
            >
            <label class="temperature"
              >{$t('nef.temperature')}<input type="range" min="-100" max="100" bind:value={temperature} /><output
                >{temperature}</output
              ></label
            >
          </div>
        {/if}
      </fieldset>
      <footer>
        {#if busy || progress || message || warning}<div role="status">
            {busy ? $t('nef.busy') : progress || message}
            {warning}
          </div>{/if}
        <div class="actions">
          <button
            type="button"
            data-testid="nef-save"
            disabled={!image || fatal || busy || compare || !!pending || !!progress}
            onclick={() => output('save')}>{$t('nef.save')}</button
          >
          <button
            type="button"
            data-testid="nef-download"
            disabled={!image || fatal || busy || compare || !!pending || !!progress}
            onclick={() => output('download')}>{$t('nef.download')}</button
          >
          <button
            type="button"
            title={$t('nef.publish')}
            aria-label={pending ? $t('nef.retry') : $t('nef.stack')}
            data-testid="nef-stack"
            class="primary"
            disabled={!image || fatal || busy || compare || !!progress}
            onclick={() => output('stack')}>{pending ? $t('nef.retry') : $t('nef.new_version')}</button
          >
        </div>
      </footer>
    </aside>
  </div>
</dialog>

<style>
  .nef-studio {
    --line: #373a40;
    --accent: #f6ca70;
    width: min(1640px, 98vw);
    height: min(1100px, 97dvh);
    max-width: 100vw;
    max-height: 100dvh;
    margin: auto;
    border: 1px solid var(--line);
    border-radius: 16px;
    padding: 0;
    background: #1b1d20;
    color: #f3f4f6;
    font-size: 14px;
    color-scheme: dark;
    overflow: hidden;
    overscroll-behavior: contain;
    font-variant-numeric: tabular-nums;
  }
  .nef-studio[open] {
    display: grid;
    grid-template-rows: auto minmax(0, 1fr);
  }
  .nef-studio::backdrop {
    background: #090a0bf5;
  }
  header,
  h2,
  button,
  .toolbar,
  .caption,
  .row,
  .filters,
  .match {
    display: flex;
    align-items: center;
    gap: 7px;
  }
  header {
    padding: 7px 14px 7px 18px;
    border-bottom: 1px solid var(--line);
    gap: 16px;
  }
  h2,
  h3 {
    font-weight: 600;
    white-space: nowrap;
  }
  h2 {
    color: var(--accent);
    font-size: 16px;
  }
  .filename,
  .label {
    flex: 1;
    min-width: 0;
  }
  .filename,
  .label small {
    display: block;
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .filename {
    color: #bec0c5;
  }
  small {
    font-size: 12px;
    color: #b2b6c0;
    line-height: 1.4;
  }
  button,
  input[type='search'],
  select {
    background: #2b2e33;
    border: 1px solid transparent;
    border-radius: 9px;
    min-height: 36px;
    padding: 6px 10px;
    font-size: 13px;
    min-width: 0;
  }
  button {
    justify-content: center;
    cursor: pointer;
    font-weight: 500;
  }
  button:disabled,
  fieldset:disabled {
    opacity: 0.52;
    cursor: default;
  }
  button.quiet {
    background: transparent;
    color: #d0d3db;
  }
  button:hover:enabled {
    background: #3c4149;
  }
  button:focus-visible,
  input:focus-visible,
  select:focus-visible {
    outline: 2px solid var(--accent);
    outline-offset: -2px;
  }
  button[aria-pressed='true'] {
    color: var(--accent);
    border-color: var(--accent);
  }
  button.primary {
    background: var(--accent);
    color: #211806;
    font-weight: 650;
  }
  button.primary:hover:enabled {
    background: #ffdf9b;
  }
  .body {
    display: grid;
    grid-template-columns: minmax(0, 1fr) clamp(368px, 31vw, 454px);
    min-height: 0;
  }
  .stage {
    min-height: 0;
    background: #101113;
    display: grid;
    grid-template-rows: minmax(0, 1fr) auto;
  }
  .frame {
    position: relative;
    display: grid;
    place-items: center;
    min-height: 0;
  }
  .frame .loading {
    position: absolute;
    inset: 0;
    width: 100%;
    height: 100%;
    object-fit: contain;
    opacity: 0.8;
  }
  .frame p[role='status'] {
    position: absolute;
    bottom: 12px;
    padding: 7px 14px;
    border-radius: 18px;
    background: #101114dd;
    color: white;
  }
  .frame p {
    text-align: center;
    max-width: 40ch;
    padding: 14px;
    color: #c8cad0;
  }
  .frame canvas {
    position: absolute;
    inset: 0;
    width: 100%;
    height: 100%;
    object-fit: contain;
    visibility: hidden;
  }
  .frame canvas.visible {
    visibility: visible;
  }
  .caption {
    padding: 8px 16px;
    background: #151618;
  }
  .label strong {
    font-weight: 550;
    overflow-wrap: anywhere;
  }
  .star,
  .compare {
    flex-shrink: 0;
  }
  aside {
    display: grid;
    grid-template-rows: minmax(0, 1fr) auto;
    min-height: 0;
    min-width: 0;
    border-inline-start: 1px solid var(--line);
  }
  fieldset {
    display: flex;
    flex-direction: column;
    min-height: 0;
    min-width: 0;
    margin: 0;
    padding: 0 14px;
    overflow: auto;
  }
  .toolbar {
    padding: 6px 0 4px;
    justify-content: space-between;
  }
  .toolbar h3 {
    margin-inline-end: auto;
  }
  .toolbar small {
    margin-inline-start: 4px;
  }
  .filters {
    margin-bottom: 10px;
  }
  .filters button {
    padding: 5px;
    width: 34px;
    flex-shrink: 0;
  }
  select {
    width: 39%;
    padding-inline: 5px;
    text-overflow: ellipsis;
  }
  input[type='search'] {
    flex: 1;
  }
  .grid-list {
    display: grid;
    grid-template-columns: repeat(3, minmax(0, 1fr));
    grid-auto-rows: min-content;
    flex: 1;
    min-height: 114px;
    align-content: start;
    gap: 8px;
    overflow: auto;
    overscroll-behavior: contain;
    scrollbar-width: thin;
    padding: 1px 3px 5px 0;
  }
  button.tile {
    display: flex;
    position: relative;
    flex-direction: column;
    background: #26292e;
    justify-content: flex-start;
    gap: 0;
    padding: 2px 2px 4px;
    overflow: hidden;
  }
  .tile canvas {
    display: block;
    width: 100%;
    aspect-ratio: 1.62;
    object-fit: cover;
    border-radius: 6px;
    background: #363940;
  }
  .tile i {
    position: absolute;
    right: 5px;
    top: 5px;
    background: #151515bd;
    border-radius: 50%;
  }
  .tile span {
    display: block;
    max-width: 100%;
    overflow-wrap: anywhere;
    text-align: center;
    text-wrap: balance;
    line-height: 1.24;
    font-size: 12px;
    margin: 5px 0 1px;
  }
  .tile[aria-pressed='true'] {
    box-shadow: inset 0 0 0 1px var(--accent);
    background: #493c26;
  }
  .empty {
    grid-column: 1/-1;
    margin: auto;
    text-align: center;
    padding: 15px;
    color: #b8bdc4;
  }
  .empty button {
    margin: 10px auto 0;
  }
  .sliders {
    border-top: 1px solid var(--line);
    padding: 8px 0;
    display: grid;
    gap: 2px;
  }
  .row {
    justify-content: space-between;
    min-height: 32px;
  }
  .sliders label {
    font-size: 13px;
  }
  label:not(.match) {
    display: grid;
    grid-template-columns: auto 1fr 57px;
    align-items: center;
    gap: 12px;
    min-height: 38px;
  }
  input[type='checkbox'] {
    width: 16px;
    height: 16px;
  }
  input {
    accent-color: var(--accent);
  }
  input[type='range'] {
    width: 100%;
    min-width: 0;
    height: 30px;
    cursor: pointer;
  }
  output {
    color: var(--accent);
    text-align: end;
    white-space: nowrap;
  }
  .manage {
    overflow: auto;
    display: grid;
    gap: 12px;
    padding: 14px 0;
  }
  .manage a {
    color: var(--accent);
  }
  .imports {
    display: flex;
    flex-wrap: wrap;
    gap: 6px;
  }
  footer {
    padding: 12px 14px;
    border-top: 1px solid var(--line);
  }
  .actions {
    display: grid;
    grid-template-columns: 1fr 1.1fr 1.1fr;
    gap: 7px;
  }
  .actions button {
    min-height: 42px;
    padding-inline: 5px;
  }
  [role='status'] {
    color: var(--accent);
    font-size: 13px;
    margin-bottom: 8px;
    max-height: 52px;
    overflow: auto;
  }
  @media (max-width: 1100px) {
    .nef-studio {
      width: 100vw;
      height: 100dvh;
      border: 0;
      border-radius: 0;
    }
    .body {
      grid-template-columns: minmax(0, 1fr) 350px;
    }
  }
  @media (max-width: 740px) and (orientation: portrait), (max-width: 620px) {
    .body {
      grid-template-columns: 100%;
      grid-template-rows: 42% minmax(0, 1fr);
    }
    aside {
      border: 0;
    }
    .caption {
      padding: 5px 11px;
    }
    header {
      padding: 4px 10px;
    }
    fieldset {
      padding: 0 11px;
    }
    .toolbar {
      padding: 2px 0;
    }
    .filters {
      gap: 5px;
      margin-bottom: 6px;
    }
    .grid-list {
      gap: 5px;
      min-height: 99px;
    }
    .sliders {
      padding: 4px 0;
    }
    .row {
      min-height: 30px;
    }
    label:not(.match) {
      min-height: 32px;
    }
    footer {
      padding: 8px 10px max(8px, env(safe-area-inset-bottom));
    }
  }
  @media (max-height: 590px) and (min-width: 621px) {
    .body {
      grid-template-columns: minmax(0, 1fr) 334px;
    }
    header {
      padding: 2px 8px;
    }
    fieldset {
      padding-inline: 10px;
    }
    .toolbar {
      padding: 1px 0;
    }
    .grid-list {
      min-height: 110px;
    }
    .sliders {
      padding-block: 4px;
    }
    label:not(.match) {
      min-height: 31px;
    }
    footer,
    .caption {
      padding: 5px 8px;
    }
    .label small {
      display: none;
    }
  }
  @media (max-width: 360px) {
    .toolbar button,
    .actions button {
      font-size: 12px;
      padding-inline: 4px;
    }
    .compare {
      padding-inline: 6px;
    }
    .caption small {
      display: none;
    }
    .filters select {
      width: 40%;
    }
  }

  .tabs {
    display: none;
  }
  @media (max-height: 715px) and (orientation: portrait) and (max-width: 740px), (max-height: 470px) {
    .tabs {
      display: flex;
      gap: 3px;
    }
    .tabs button {
      flex: 1;
      min-height: 27px;
      padding: 2px;
      font-size: 12px;
    }
    .sliders[data-focus='strength'] label:is(.temperature, .exposure),
    .sliders[data-focus='temperature'] label:is(.strength, .exposure),
    .sliders[data-focus='exposure'] label:is(.temperature, .strength) {
      display: none;
    }
    .sliders {
      padding: 2px 0;
    }
    .toolbar button,
    .filters button,
    .filters input,
    .filters select {
      min-height: 30px;
      padding-block: 3px;
    }
    .toolbar {
      padding-block: 1px;
    }
    .filters {
      margin-bottom: 4px;
    }
    .grid-list {
      display: flex;
      min-height: 76px;
      align-items: stretch;
      gap: 5px;
      overflow-x: auto;
      scroll-snap-type: x proximity;
      padding-bottom: 2px;
    }
    .grid-list .tile {
      flex: none;
      width: 30%;
      scroll-snap-align: start;
    }
    .tile canvas {
      height: clamp(36px, calc(100% - 34px), 110px);
      aspect-ratio: auto;
    }
    .tile span {
      font-size: 11px;
      margin-top: 2px;
      line-height: 1.15;
    }
    .actions button {
      min-height: 35px;
    }
    .row {
      min-height: 24px;
    }
    footer {
      padding-block: 5px max(5px, env(safe-area-inset-bottom));
    }
  }
  @media (max-height: 620px) and (orientation: portrait) {
    .body {
      grid-template-rows: 39% minmax(0, 1fr);
    }
  }
</style>
