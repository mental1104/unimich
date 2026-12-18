<script lang="ts">
  import { eventManager } from '#lib/managers/event-manager.svelte.ts';
  import { featureFlagsManager } from '#lib/managers/feature-flags-manager.svelte.ts';
  import { Route } from '#lib/route.ts';
  import type { PhotoEditProject } from '#lib/services/photo-edit-advice.service.ts';
  import { handleSetPrimaryAsset } from '#lib/services/stack.service.ts';
  import { getAssetMediaUrl, getAssetPlaybackUrl } from '#lib/utils.ts';
  import {
    AssetMediaSize,
    AssetTypeEnum,
    deleteAssets,
    type AssetResponseDto,
    type StackResponseDto,
  } from '@immich/sdk';
  import { toastManager } from '@immich/ui';
  import { locale, t } from 'svelte-i18n';
  import { SvelteSet } from 'svelte/reactivity';
  import { detachVersion, historyFor, tips, versionTree, type Revision } from './version-tree';

  let {
    stack,
    assets,
    current,
    select,
    detached,
    crop,
  }: {
    stack: StackResponseDto;
    assets: AssetResponseDto[];
    current: string;
    crop?: () => void;
    detached: (stack: StackResponseDto | undefined, next: AssetResponseDto, removed: AssetResponseDto) => void;
    select: (asset: AssetResponseDto) => void;
  } = $props();
  let projects = $state.raw<PhotoEditProject[]>([]);
  let failed = $state(false),
    busy = $state(false),
    enabled = $state(false),
    saving = $state(false);
  let parents = $state.raw(new Map<string, string>());
  let confirming = $state('');
  let trash = $state(false);
  $effect(() => {
    if (confirming !== current) confirming = '';
  });
  let removalFailed = $state(false);
  async function remove(node: Revision) {
    if (saving || busy || failed || confirming !== node.asset.id || assets.length !== stack.assets.length) return;
    const next = node.parent?.asset ?? node.children.at(0)?.asset ?? assets.find((a) => a.id !== node.asset.id);
    if (!next) return;
    saving = true;
    removalFailed = false;
    try {
      const updated = await detachVersion(stack, tree, node);
      detached(updated, next, node.asset);
      if (trash) {
        if (!featureFlagsManager.value.trash) {
          toastManager.danger($t('version_picker.trashFailed'));
          return;
        }
        try {
          await deleteAssets({ assetBulkDeleteDto: { ids: [node.asset.id], force: false } });
          eventManager.emit('AssetsDelete', [node.asset.id]);
          toastManager.primary($t('version_picker.trashed'));
        } catch {
          toastManager.danger($t('version_picker.trashFailed'));
        }
      }
    } catch {
      removalFailed = true;
    } finally {
      saving = false;
      confirming = '';
    }
  }
  let refresh = $state(0);
  $effect(() => {
    const controller = new AbortController();
    const signal = controller.signal;
    void refresh;
    busy = true;
    failed = false;
    enabled = false;
    projects = [];
    parents = new Map();
    void historyFor(stack.id, assets, signal)
      .then((result) => {
        if (signal.aborted) return;
        parents = result.parents;
        projects = result.projects;
        failed = result.failed;
        enabled = result.enabled;
      })
      .catch(() => {
        if (!signal.aborted) failed = true;
      })
      .finally(() => {
        if (!signal.aborted) busy = false;
      });
    return () => controller.abort();
  });
  const tree = $derived(versionTree(assets, projects, parents));
  const active = $derived(tree.nodes.get(current));
  const ancestors = $derived.by(() => {
    const set = new SvelteSet<string>();
    let node = active;
    while (node) {
      set.add(node.asset.id);
      node = node.parent;
    }
    return set;
  });
  const storageKey = $derived('immich.version-later.' + assets[0]?.ownerId + '.' + stack.id);
  let later = $derived.by(() => {
    try {
      return localStorage.getItem(storageKey)?.split(',') ?? [];
    } catch {
      return [];
    }
  });
  function defer(id: string) {
    later = later.includes(id) ? later.filter((item) => item !== id) : [...later, id];
    try {
      localStorage.setItem(storageKey, later.join(','));
    } catch {
      /* 本次会话仍有效 */
    }
  }
  async function promote(asset: AssetResponseDto) {
    if (saving || asset.id === stack.primaryAssetId) return;
    saving = true;
    try {
      await handleSetPrimaryAsset(stack, asset);
    } finally {
      saving = false;
    }
  }
  function ratio(w: number, h: number) {
    for (const [a, b] of [
      [1, 1],
      [3, 2],
      [4, 3],
      [5, 4],
      [16, 9],
      [2, 3],
      [3, 4],
      [4, 5],
      [9, 16],
    ])
      if (Math.abs(w - (h * a) / b) <= 1) return a + ':' + b;
    return (w / h).toFixed(2) + ':1';
  }
  function name(node: Revision) {
    if (node.asset.type === AssetTypeEnum.Video) return node.asset.originalFileName;
    const { width, height } = node.asset;
    if (
      node.record?.note?.startsWith('Unimich crop ') ||
      (!node.record && node.asset.originalFileName === 'crop-' + node.asset.id + '.jpg')
    )
      return width && height ? $t('crop') + ' · ' + ratio(width, height) : $t('crop');
    return (
      node.record?.note ||
      node.record?.editor ||
      (node.children.length > 0 && !node.record ? $t('photo_edit_original') : node.asset.originalFileName)
    );
  }
  function editUrl(node: Revision) {
    return (
      Route.photoEditAdvice(node.project ?? node.asset.id) +
      '&fromVersion=' +
      (node.project ? node.asset.id : 'original')
    );
  }
  const button =
    'rounded-lg px-3 py-2 text-xs font-medium hover:bg-gray-400/15 aria-pressed:bg-blue-500/25 disabled:opacity-40';
  let dialog: HTMLDialogElement;
  let isOpen = $state(false);
  let picks = $state<string[]>([]);
  let branchId = $state('');
  const branch = $derived(tree.nodes.get(branchId));
  let mode = $state<'tree' | 'grid' | 'slide'>('tree');
  let atTips = $state(false);
  let zoom = $state(1),
    x = $state(0),
    y = $state(0),
    split = $state(50);
  const chosen = $derived(
    picks.flatMap((id) => {
      const node = tree.nodes.get(id);
      return node ? [node] : [];
    }),
  );
  function reset() {
    zoom = 1;
    x = 0;
    y = 0;
    split = 50;
  }
  function compare(nodes: Revision[]) {
    picks = nodes.slice(0, 4).map((n) => n.asset.id);
    reset();
    mode = 'grid';
    isOpen = true;
    if (!dialog.open) dialog.showModal();
  }
  let offset = $state(0);
  const candidates = $derived(branch ? (atTips ? tips(branch) : branch.children) : []);
  function branches(node: Revision, latest = false, start = 0) {
    offset = start;
    branchId = node.asset.id;
    atTips = latest;
    compare((latest ? tips(node) : node.children).slice(start, start + 4));
  }
  function pair(node: Revision) {
    branchId = '';
    if (node.parent) compare([node.parent, node]);
  }
  function openTree() {
    branchId = '';
    mode = 'tree';
    picks = [current];
    reset();
    isOpen = true;
    dialog.showModal();
  }
  function toggle(id: string) {
    if (picks.includes(id)) picks = picks.filter((item) => item !== id);
    else if (picks.length < 4) picks = [...picks, id];
    if (mode === 'slide' && picks.length !== 2) mode = 'grid';
  }
  function pan(element: HTMLElement) {
    let origin: { x: number; y: number } | undefined;
    element.addEventListener('pointerdown', (e) => {
      if (e.button !== 0) return;
      element.setPointerCapture(e.pointerId);
      origin = { x: e.clientX - x, y: e.clientY - y };
    });
    element.addEventListener('pointermove', (e) => {
      if (!origin || !element.hasPointerCapture(e.pointerId)) return;
      x = e.clientX - origin.x;
      y = e.clientY - origin.y;
    });
    element.addEventListener('lostpointercapture', () => (origin = undefined));
  }
  function isolate(element: HTMLDialogElement) {
    // 翻页会移除当前焦点按钮，Escape 可能落在 body 上。
    const escape = (event: KeyboardEvent) => {
      if (event.key !== 'Escape' || !element.open || event.isComposing) return;
      event.preventDefault();
      event.stopImmediatePropagation();
      if (!event.repeat) element.close();
    };
    window.addEventListener('keydown', escape, true);
    element.addEventListener('keydown', (e) => e.stopPropagation());
    element.addEventListener('keyup', (e) => e.stopPropagation());
    element.addEventListener('wheel', (e) => e.stopPropagation(), { passive: true });
    return { destroy: () => window.removeEventListener('keydown', escape, true) };
  }
</script>

{#snippet thumbnail(node: Revision)}
  <img
    class="size-12 shrink-0 rounded-md object-cover"
    alt=""
    loading="lazy"
    src={getAssetMediaUrl({ id: node.asset.id, size: AssetMediaSize.Thumbnail, cacheKey: node.asset.thumbhash })}
  />
{/snippet}
{#snippet row(node: Revision, wide: boolean)}
  {const id = $derived(node.asset.id)}
  <div
    class={[
      'rounded-xl p-1',
      current === id ? 'bg-blue-500/15' : 'hover:bg-gray-400/10',
      wide && 'w-52 border border-white/15',
    ]}
  >
    <button
      type="button"
      class="flex w-full items-center gap-2 p-1 text-start"
      aria-pressed={current === id}
      title={node.asset.originalFileName}
      onclick={() => {
        select(node.asset);
        if (wide) dialog.close();
      }}
    >
      {@render thumbnail(node)}
      <span class="min-w-0 grow text-xs">
        <strong class="block truncate text-sm">{name(node)}</strong>
        <span class="block truncate opacity-70"
          >{node.asset.type === AssetTypeEnum.Video
            ? new Date(node.asset.createdAt).toLocaleString($locale ?? undefined) +
              (node.asset.duration
                ? ' · ' +
                  new Date(node.asset.duration).toISOString().slice(node.asset.duration >= 3600000 ? 11 : 14, 19)
                : '')
            : node.record
              ? new Date(node.record.createdAt).toLocaleString($locale ?? undefined, {
                  month: 'short',
                  day: 'numeric',
                  hour: '2-digit',
                  minute: '2-digit',
                })
              : node.rebased
                ? $t('version_picker.rebased')
                : node.children.length > 0
                  ? node.asset.originalFileName
                  : $t('version_picker.unlinked')}</span
        >
        {#if node.asset.width && node.asset.height}<span class="block tabular-nums opacity-80"
            >{node.asset.width} × {node.asset.height}</span
          >{/if}
        {#if current === id}<span class="me-2 font-medium text-primary">{$t('version_picker.current')}</span>{/if}
        {#if stack.primaryAssetId === id}<span class="font-medium text-amber-600 dark:text-amber-400"
            >★ {$t('version_picker.primary')}</span
          >{/if}
        {#if later.includes(id)}
          · {$t('version_picker.later')}{/if}
      </span></button
    >
    {#if wide}<button
        class={button}
        type="button"
        disabled={!picks.includes(id) && picks.length >= 4}
        aria-pressed={picks.includes(id)}
        onclick={() => toggle(id)}>{picks.includes(id) ? '✓' : '＋'} {$t('version_picker.picker')}</button
      >{/if}
    {#if node.children.length > 1}<button
        type="button"
        class="{button} text-blue-500"
        data-testid="branch-compare"
        onclick={() => branches(node)}>{$t('version_picker.branch')} · {node.children.length} ↗</button
      >{/if}
  </div>
{/snippet}
{#snippet limb(node: Revision, wide: boolean)}
  <li class:wide class:highlight={ancestors.has(node.asset.id)}>
    {#if node.parent}<button
        class="edge"
        type="button"
        title={$t('version_picker.path')}
        aria-label={$t('version_picker.path')}
        onclick={() => pair(node)}
      ></button>{/if}
    {@render row(node, wide)}
    {#if node.children.length}<ul class:wide>
        {#each node.children as child (child.asset.id)}{@render limb(child, wide)}{/each}
      </ul>{/if}
  </li>
{/snippet}

<section class="space-y-3 overflow-x-auto px-3 py-4 dark:text-immich-dark-fg">
  <div class="flex items-center justify-between">
    <button type="button" class={button} onclick={openTree}>{$t('version_picker.tree')} ↗</button>
    <button
      type="button"
      class="{button} bg-primary text-white"
      onclick={() => {
        branchId = '';
        compare(active ? [active] : []);
      }}>{$t('version_picker.picker')} · {assets.length}</button
    >
  </div>
  {#if busy}<p role="status">{$t('loading')}</p>
  {:else}
    {#if failed}<button type="button" class={button} onclick={() => refresh++}
        >{$t('version_picker.failed')} · {$t('retry')}</button
      >{/if}
    <ul class="space-y-1">
      {#each tree.roots as root (root.asset.id)}{@render limb(root, false)}{/each}
    </ul>
  {/if}
  {#if active}
    <div class="sticky bottom-0 flex flex-wrap items-center gap-1 border-t bg-light py-3 dark:bg-immich-dark-bg">
      <button
        type="button"
        class="{button} bg-primary/10 text-primary"
        disabled={saving || stack.primaryAssetId === active.asset.id}
        onclick={() => promote(active.asset)}>{$t('version_picker.set')}</button
      >
      {#if crop}<button type="button" class={button} onclick={crop}>{$t('crop_as_version')} ↗</button>{/if}
      {#if enabled}<a class={button} href={editUrl(active)}>{$t('version_picker.edit')} ↗</a>{/if}
      <button class={button} type="button" title={$t('version_picker.local')} onclick={() => defer(active.asset.id)}
        >{$t(later.includes(current) ? 'version_picker.restore' : 'version_picker.later')}</button
      >
      {#if !busy && !failed && assets.length === stack.assets.length}
        {#if confirming === active.asset.id}
          {const target = $derived(active)}
          <div role="alert" class="w-full space-y-2 text-sm">
            <p class="break-all">
              {target.asset.originalFileName} · {$t(trash ? 'version_picker.trashHint' : 'version_picker.detachHint')}
            </p>
            {#if target.children.length}
              <p>
                {target.children.length}
                {$t(target.parent ? 'version_picker.reparent' : 'version_picker.newRoots')}
                {target.parent?.asset.originalFileName ?? ''}
              </p>
            {/if}
            <button type="button" class={button} disabled={saving} onclick={() => (confirming = '')}
              >{$t('cancel')}</button
            >
            <button
              type="button"
              class="{button} text-red-500"
              data-testid="confirm-detach"
              disabled={saving}
              onclick={() => remove(target)}>{$t(trash ? 'version_picker.trash' : 'confirm')}</button
            >
          </div>
        {:else}
          <button
            type="button"
            class="{button} text-red-500"
            data-testid="detach-version"
            disabled={saving}
            onclick={() => {
              trash = false;
              confirming = current;
              removalFailed = false;
            }}>{$t('version_picker.detach')}</button
          >
          {#if featureFlagsManager.value.trash && (active.parent || active.record)}
            <button
              type="button"
              class="{button} text-red-500"
              data-testid="trash-version"
              disabled={saving}
              onclick={() => {
                trash = true;
                confirming = current;
                removalFailed = false;
              }}>{$t('version_picker.trash')}</button
            >
          {/if}
        {/if}
      {/if}
      {#if removalFailed}<p role="alert">{$t('version_picker.removeFailed')}</p>{/if}
    </div>
  {/if}
</section>

<dialog
  bind:this={dialog}
  onclose={() => (isOpen = false)}
  use:isolate
  class="fixed inset-0 m-auto h-[94dvh] max-h-none w-[96vw] max-w-none rounded-2xl bg-[#121419] text-white backdrop:bg-black/70"
  aria-label={$t('version_picker.picker')}
>
  {#if isOpen}
    <div class="flex h-full flex-col">
      <header class="flex flex-wrap items-center gap-1 border-b border-white/10 p-3">
        <button type="button" class={button} aria-pressed={mode === 'tree'} onclick={() => (mode = 'tree')}
          >{$t('version_picker.tree')}</button
        >
        <button type="button" class={button} aria-pressed={mode === 'grid'} onclick={() => (mode = 'grid')}
          >{$t('version_picker.grid')} · {chosen.length}/4</button
        >
        <button
          type="button"
          class={button}
          disabled={chosen.length !== 2}
          aria-pressed={mode === 'slide'}
          onclick={() => (mode = 'slide')}>{$t('version_picker.slide')}</button
        >
        {#if branch && mode !== 'tree'}
          {#if candidates.length > 4}
            <button
              type="button"
              class={button}
              disabled={offset === 0}
              onclick={() => branch && branches(branch, atTips, offset - 4)}>{$t('previous')}</button
            >
            <span class="text-xs">{offset + 1}–{Math.min(offset + 4, candidates.length)} / {candidates.length}</span>
            <button
              type="button"
              class={button}
              disabled={offset + 4 >= candidates.length}
              onclick={() => branch && branches(branch, atTips, offset + 4)}>{$t('next')}</button
            >
          {/if}
          <span class="mx-2 h-5 w-px bg-white/20"></span>
          <button class={button} type="button" aria-pressed={!atTips} onclick={() => branches(branch)}
            >{$t('version_picker.base')}</button
          >
          <button class={button} type="button" aria-pressed={atTips} onclick={() => branches(branch, true)}
            >{$t('version_picker.tips')}</button
          >
          <button
            class={button}
            type="button"
            disabled={picks.length >= 4 && !picks.includes(branchId)}
            aria-pressed={picks.includes(branchId)}
            onclick={() => toggle(branchId)}>{$t('version_picker.reference')}</button
          >
        {/if}
        <div class="grow"></div>
        <button
          type="button"
          class="size-9 rounded-full bg-white/10 text-xl"
          aria-label={$t('close')}
          onclick={() => dialog.close()}>×</button
        >
      </header>
      {#if mode === 'tree'}
        <div class="min-h-0 grow overflow-auto p-8">
          <ul class="space-y-5">
            {#each tree.roots as root (root.asset.id)}{@render limb(root, true)}{/each}
          </ul>
        </div>
      {:else}
        <div class="flex flex-wrap items-center justify-center gap-3 p-2 text-xs text-white/75">
          <span>{$t('version_picker.hint')}</span>
          <label class="flex items-center gap-2"
            >{$t('version_picker.zoom')}<input type="range" min="1" max="5" step="0.1" bind:value={zoom} /></label
          >
          <button class={button} type="button" onclick={reset}>{Math.round(zoom * 100)}% ↺</button>
        </div>
        <div
          class={[
            'relative grid min-h-0 grow gap-1 overflow-hidden',
            mode === 'grid' && chosen.length > 1 && 'grid-cols-2',
            mode === 'grid' && chosen.length > 2 && 'grid-rows-2',
          ]}
        >
          {#each chosen as node, i (node.asset.id)}
            <div
              class={['min-h-0 overflow-hidden bg-black', mode === 'slide' ? 'absolute inset-0' : 'relative']}
              style:clip-path={mode === 'slide' && i === 1 ? 'inset(0 0 0 ' + split + '%)' : undefined}
            >
              {#if node.asset.type === AssetTypeEnum.Video && mode === 'grid'}
                <video
                  controls
                  muted
                  playsinline
                  preload="metadata"
                  class="size-full object-contain"
                  aria-label={node.asset.originalFileName}
                  poster={getAssetMediaUrl({
                    id: node.asset.id,
                    size: AssetMediaSize.Preview,
                    cacheKey: node.asset.thumbhash,
                  })}
                  src={getAssetPlaybackUrl({ id: node.asset.id })}
                ></video>
              {:else}
                <div use:pan class="size-full cursor-grab touch-none overflow-hidden active:cursor-grabbing">
                  <img
                    class="pointer-events-none size-full object-contain"
                    alt={node.asset.originalFileName}
                    style:transform={'translate(' + x + 'px,' + y + 'px) scale(' + zoom + ')'}
                    src={getAssetMediaUrl({
                      id: node.asset.id,
                      size: AssetMediaSize.Preview,
                      cacheKey: node.asset.thumbhash,
                    })}
                  />
                </div>
              {/if}
              <div
                class={[
                  'absolute top-3 flex max-w-[95%] flex-wrap items-center rounded-xl bg-black/70 p-1 text-xs',
                  mode === 'slide' && i === 1 ? 'right-3' : 'left-3',
                ]}
              >
                <button
                  type="button"
                  class="{button} max-w-48 truncate"
                  title={$t('version_picker.open')}
                  onclick={() => {
                    select(node.asset);
                    dialog.close();
                  }}>{name(node)} ↗</button
                >
                <button
                  type="button"
                  class={button}
                  disabled={saving || stack.primaryAssetId === node.asset.id}
                  onclick={() => promote(node.asset)}
                  >{stack.primaryAssetId === node.asset.id
                    ? '★ ' + $t('version_picker.primary')
                    : $t('version_picker.set')}</button
                >
              </div>
            </div>
          {/each}
          {#if mode === 'slide'}<div
              class="pointer-events-none absolute inset-y-0 w-px bg-white"
              style:left={split + '%'}
            ></div>{/if}
        </div>
        {#if mode === 'slide'}<input
            aria-label={$t('version_picker.split')}
            class="mx-3 my-2"
            type="range"
            bind:value={split}
          />{/if}
        <div class="flex shrink-0 gap-2 overflow-x-auto p-3">
          {#each tree.nodes.values() as node (node.asset.id)}
            <button
              class="flex shrink-0 items-center gap-2 rounded-lg border-2 border-transparent p-1 text-xs disabled:opacity-40 aria-pressed:border-blue-400 aria-pressed:bg-blue-400/10"
              type="button"
              disabled={picks.length >= 4 && !picks.includes(node.asset.id)}
              aria-pressed={picks.includes(node.asset.id)}
              onclick={() => toggle(node.asset.id)}
            >
              {@render thumbnail(node)}
              <span class="max-w-32 truncate">{name(node)}</span>
            </button>
          {/each}
        </div>
      {/if}
    </div>
  {/if}
</dialog>

<style>
  li {
    min-width: 175px;
    position: relative;
    --line: #909aaf;
  }
  li.highlight {
    --line: #598af6;
  }
  li > ul {
    margin-inline-start: 12px;
    border-inline-start: 1px solid var(--line);
    padding-inline-start: 15px;
  }
  .edge {
    position: absolute;
    inset-inline-start: -16px;
    top: 23px;
    width: 16px;
    height: 20px;
    cursor: pointer;
    background: linear-gradient(var(--line), var(--line)) center/100% 2px no-repeat;
  }
  .edge:hover {
    --line: #26a69a;
  }
  li.wide {
    display: flex;
    align-items: center;
    width: max-content;
    padding: 8px 0;
  }
  li.wide > ul {
    margin-inline-start: 28px;
    padding-inline-start: 28px;
  }
  .wide > .edge {
    width: 29px;
    inset-inline-start: -29px;
    top: calc(50% - 10px);
  }
  li.wide > ul:before {
    content: '';
    position: absolute;
    left: 208px;
    top: 50%;
    width: 28px;
    height: 2px;
    background: var(--line);
  }
</style>
