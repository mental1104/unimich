<script lang="ts">
  import type { AssetResponseDto } from '@immich/sdk';
  import { Icon } from '@immich/ui';
  import {
    mdiChevronLeft,
    mdiChevronRight,
    mdiClose,
    mdiCompareHorizontal,
    mdiPaletteOutline,
    mdiRestore,
  } from '@mdi/js';
  import { onMount } from 'svelte';
  import { t } from 'svelte-i18n';
  import { SvelteSet } from 'svelte/reactivity';
  import { importRecipes } from './catalog.ts';
  import { decodeNef } from './decode.ts';
  import { isRecipe, recipes, type Recipe } from './recipe.ts';
  import { createRenderer } from './render.ts';
  import { commit, defaults, filename, jpeg, loadSettings, original, restore, saveSettings, upload } from './studio.ts';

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
  let settings = $derived({ recipe: active, adjustments: { strength: strength / 100, exposure, temperature } });
  let library = $state.raw<Recipe[]>([]);
  let search = $state('');
  let page = $state(0);
  const pageSize = 8;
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
  function name(recipe: Recipe) {
    return recipe.format === 'builtin' ? names[recipe.id] : recipe.name;
  }
  const list = $derived(
    [...recipes, ...library].filter((v) => name(v).toLowerCase().includes(search.trim().toLowerCase())),
  );
  const items = $derived(list.slice(page * pageSize, (page + 1) * pageSize));

  function choose(recipe: Recipe) {
    compare = false;
    message = '';
    active = recipe;
  }
  function reset() {
    choose(recipes[0]);
    strength = 100;
    exposure = temperature = page = 0;
    search = '';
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
  async function load(source: FileList | 'github') {
    if (progress || busy || pending) return;
    progress = '…';
    warning = message = '';
    try {
      const result = await importRecipes(source, signal, (done, total) => {
        progress = done + ' / ' + total;
      });
      if (signal.aborted) return;
      const known = new SvelteSet(library.map((r) => r.id));
      const added: Recipe[] = [];
      for (const r of result.recipes) {
        if (known.has(r.id) || known.size >= 400) continue;
        known.add(r.id);
        added.push(r);
      }
      if (added.length > 0) {
        store([...added, ...library]);
        page = 1;
        search = '';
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
      const [decoded, value] = await Promise.all([decodeNef(source.bytes, signal), metadata]);
      if (signal.aborted) return;
      const saved = restore(value, digest);
      if (saved) {
        active = saved.recipe;
        strength = Math.round(saved.adjustments.strength * 100);
        exposure = saved.adjustments.exposure;
        temperature = saved.adjustments.temperature;
        if (active.format !== 'builtin' && library.every((r) => r.id !== active.id))
          library = [active, ...library].slice(0, 400);
        page = Math.floor(list.findIndex((v) => v.id === active.id) / pageSize);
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
    const { recipe, adjustments } = compare ? { recipe: recipes[0], adjustments: defaults } : settings;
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
    const frame = requestAnimationFrame(() => {
      if (!thumb) return;
      thumb.render(recipe, defaults);
      node.width = thumbCanvas.width;
      node.height = thumbCanvas.height;
      node.getContext('2d')?.drawImage(thumbCanvas, 0, 0);
    });
    return { destroy: () => cancelAnimationFrame(frame) };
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
    } catch {
      message = pending ? $t('nef.pending') : uploading ? $t('nef.unknown') : $t('nef.error');
    } finally {
      busy = false;
    }
  }

  onMount(() => {
    thumbCanvas = document.createElement('canvas');
    folder.setAttribute('webkitdirectory', '');
    dialog.showModal();
    // 保存时会禁用焦点按钮，焦点可暂时落到 body，防止快捷键传给底层查看器。
    const keys = (event: KeyboardEvent) => event.stopPropagation();
    const guard = (event: KeyboardEvent) => {
      if (!dialog.open) return;
      if (event.key === 'Escape' && event.type === 'keydown' && !event.isComposing) {
        event.stopImmediatePropagation();
        event.preventDefault();
        if (!busy) onclose();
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
        {:else if !image}<p role="status">{$t('nef.loading')}</p>{/if}
      </div>
      {#if image && !fatal}
        <div class="caption">
          <span>{compare ? name(recipes[0]) : name(active)}</span>
          <small>{image.width} × {image.height}</small>
          <button
            type="button"
            aria-pressed={compare}
            disabled={busy || !!pending}
            onclick={() => (compare = !compare)}
          >
            <Icon icon={mdiCompareHorizontal} size="18" />{compare ? $t('nef.after') : $t('nef.before')}
          </button>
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
      <fieldset disabled={!image || fatal || busy || !!pending}>
        <div class="toolbar">
          <h3>{$t('nef.presets')} <small>{list.length}</small></h3>
          <button type="button" class="quiet" onclick={reset}
            ><Icon icon={mdiRestore} size="16" />{$t('nef.reset')}</button
          >
        </div>
        {#if library.length > 0}
          <div class="toolbar">
            <input
              type="search"
              aria-label={$t('nef.search')}
              placeholder={$t('nef.search')}
              bind:value={search}
              oninput={() => (page = 0)}
            />
            <button type="button" aria-label={$t('previous')} disabled={page === 0} onclick={() => page--}
              ><Icon icon={mdiChevronLeft} size="16" /></button
            >
            <small>{list.length > 0 ? page + 1 : 0}/{Math.ceil(list.length / pageSize)}</small>
            <button
              type="button"
              aria-label={$t('next')}
              disabled={(page + 1) * pageSize >= list.length}
              onclick={() => page++}><Icon icon={mdiChevronRight} size="16" /></button
            >
          </div>
        {/if}
        <div class="grid-list">
          {#if thumb}
            {#each items as recipe (recipe.id)}
              <button
                type="button"
                class="tile"
                title={name(recipe)}
                data-recipe={recipe.id}
                aria-pressed={active.id === recipe.id}
                onclick={() => choose(recipe)}
              >
                <canvas use:swatch={recipe}></canvas><span>{name(recipe)}</span>
              </button>
            {:else}<small>{$t('nef.empty')}</small>{/each}
          {/if}
        </div>
        <div
          class="sliders"
          oninput={() => {
            compare = false;
            message = '';
          }}
        >
          <label
            >{$t('nef.strength')}<output>{strength}%</output>
            <input type="range" min="0" max="100" bind:value={strength} disabled={active.id === 'original'} />
          </label>
          <label
            >{$t('nef.exposure')}<output>{exposure.toFixed(1)} EV</output>
            <input type="range" min="-3" max="3" step="0.1" bind:value={exposure} />
          </label>
          <label
            >{$t('nef.temperature')}<output>{temperature}</output>
            <input type="range" min="-100" max="100" bind:value={temperature} />
          </label>
        </div>
        <div class="imports">
          <button type="button" disabled={!!progress} onclick={() => files.click()}>{$t('nef.files')}</button>
          <button type="button" disabled={!!progress} onclick={() => folder.click()}>{$t('nef.folder')}</button>
          <button
            type="button"
            class="wide"
            disabled={!!progress}
            title={$t('nef.privacy')}
            onclick={() => load('github')}>{progress || $t('nef.catalog')}</button
          >
          {#if library.length > 0}
            <button
              type="button"
              class="wide quiet"
              disabled={!!progress}
              onclick={() => {
                if (confirm($t('nef.confirm'))) {
                  store([]);
                  reset();
                }
              }}>{$t('nef.clear')}</button
            >
          {/if}
        </div>
        <small>{$t('nef.approx')}</small>
      </fieldset>
      <footer>
        <div role="status">{busy ? $t('nef.busy') : message} {warning}</div>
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
            data-testid="nef-stack"
            class="wide primary"
            disabled={!image || fatal || busy || compare || !!progress}
            onclick={() => output('stack')}>{pending ? $t('nef.retry') : $t('nef.stack')}</button
          >
        </div>
        <small>{$t('nef.publish')}</small>
      </footer>
    </aside>
  </div>
</dialog>

<style>
  .nef-studio {
    --line: #343639;
    --accent: #f2c666;
    width: min(1500px, 96vw);
    height: min(960px, 94dvh);
    max-height: 100dvh;
    max-width: 100vw;
    padding: 0;
    margin: auto;
    border: 1px solid var(--line);
    border-radius: 18px;
    background: #1b1d20;
    color: #f4f4f4;
    color-scheme: dark;
    font-size: 14px;
    font-variant-numeric: tabular-nums;
    overflow: hidden;
    overscroll-behavior: contain;
  }
  .nef-studio[open] {
    display: grid;
    grid-template-rows: auto minmax(0, 1fr);
  }
  .nef-studio::backdrop {
    background: #06080bee;
  }
  header,
  .toolbar,
  .caption,
  h2,
  button {
    display: flex;
    align-items: center;
    gap: 8px;
  }
  header {
    padding: 10px 14px 10px 20px;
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
  .tile span,
  .caption span {
    min-width: 0;
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .filename {
    flex: 1;
    color: #b4b7bd;
  }
  button,
  input[type='search'] {
    background: #2b2d31;
    border: 1px solid transparent;
    border-radius: 9px;
    min-height: 34px;
    padding: 6px 10px;
  }
  button {
    justify-content: center;
    cursor: pointer;
    font-weight: 500;
    font-size: 13px;
  }
  button:disabled,
  fieldset:disabled {
    opacity: 0.5;
    cursor: default;
  }
  button.quiet {
    background: transparent;
    color: #c8cad0;
  }
  button:hover:enabled {
    background: #3a3d43;
  }
  button:focus-visible,
  input:focus-visible {
    outline: 2px solid var(--accent);
    outline-offset: 1px;
  }
  button[aria-pressed='true'] {
    color: var(--accent);
    border-color: var(--accent);
  }
  button.primary {
    background: var(--accent);
    color: #1c1810;
    font-weight: 650;
    min-height: 39px;
  }
  button.primary:hover:enabled {
    background: #ffda87;
  }
  .body {
    display: grid;
    grid-template-columns: minmax(0, 1fr) 364px;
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
  .frame p {
    text-align: center;
    max-width: 36ch;
    padding: 16px;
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
    padding: 10px 16px;
    background: #151618;
  }
  .caption small {
    margin-inline-end: auto;
    white-space: nowrap;
  }
  .caption button {
    flex-shrink: 0;
  }
  aside {
    display: flex;
    flex-direction: column;
    min-height: 0;
    border-inline-start: 1px solid var(--line);
    overflow: auto;
    overscroll-behavior: contain;
  }
  fieldset {
    padding: 10px 16px 16px;
    min-width: 0;
  }
  .toolbar {
    justify-content: space-between;
    margin-bottom: 10px;
  }
  input[type='search'] {
    min-width: 0;
    flex: 1;
  }
  small {
    font-size: 12px;
    color: #aeb2bb;
    line-height: 1.5;
  }
  .grid-list {
    display: grid;
    grid-template-columns: repeat(4, minmax(0, 1fr));
    gap: 6px;
    min-height: 150px;
    align-content: start;
  }
  .grid-list small {
    grid-column: 1/-1;
  }
  button.tile {
    display: block;
    padding: 2px 2px 4px;
    background: #26282d;
    min-width: 0;
  }
  .tile canvas {
    display: block;
    width: 100%;
    aspect-ratio: 1.35;
    object-fit: cover;
    border-radius: 6px;
  }
  .tile span {
    display: block;
    font-size: 12px;
    margin: 5px 2px 0;
  }
  .sliders {
    margin: 20px 0;
    display: grid;
    gap: 12px;
  }
  label {
    display: grid;
    grid-template-columns: 1fr auto;
    font-size: 13px;
    gap: 5px;
  }
  output {
    color: var(--accent);
  }
  input[type='range'] {
    grid-column: 1/-1;
    accent-color: var(--accent);
    cursor: pointer;
    width: 100%;
    height: 14px;
  }
  .actions,
  .imports {
    display: grid;
    grid-template-columns: 1fr 1fr;
    gap: 7px;
    margin-bottom: 8px;
  }
  .wide {
    grid-column: 1/-1;
  }
  footer {
    margin-top: auto;
    border-top: 1px solid var(--line);
    padding: 12px 16px 14px;
    background: #1b1d20;
  }
  [role='status']:not(:empty) {
    font-size: 13px;
    color: var(--accent);
    margin-bottom: 8px;
  }
  @media (max-width: 760px) {
    .nef-studio {
      width: 100vw;
      height: 100dvh;
      border: 0;
      border-radius: 0;
    }
    header {
      padding: 6px 12px;
    }
    .body {
      grid-template-columns: 100%;
      grid-template-rows: 42% minmax(0, 1fr);
    }
    .caption {
      padding: 5px 12px;
    }
    aside {
      border: 0;
    }
    fieldset {
      padding: 6px 12px 12px;
    }
    .grid-list {
      min-height: 0;
    }
    .sliders {
      margin: 14px 0;
    }
    footer {
      padding-bottom: max(12px, env(safe-area-inset-bottom));
    }
  }
</style>
