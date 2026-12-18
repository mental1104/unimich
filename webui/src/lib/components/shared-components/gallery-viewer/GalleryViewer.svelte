<script lang="ts">
  import { shortcuts, type ShortcutOptions } from '#lib/actions/shortcut.ts';
  import type { AssetCursor } from '#lib/components/asset-viewer/AssetViewer.svelte';
  import type { Action } from '#lib/components/asset-viewer/actions/action.ts';
  import Thumbnail from '#lib/components/assets/thumbnail/Thumbnail.svelte';
  import TimelineAssetContextMenu from '#lib/components/timeline/TimelineAssetContextMenu.svelte';
  import { AssetAction } from '#lib/constants.ts';
  import Portal from '#lib/elements/Portal.svelte';
  import type { AssetMultiSelectManager } from '#lib/managers/asset-multi-select-manager.svelte.ts';
  import { assetViewerManager } from '#lib/managers/asset-viewer-manager.svelte.ts';
  import { authManager } from '#lib/managers/auth-manager.svelte.ts';
  import { featureFlagsManager } from '#lib/managers/feature-flags-manager.svelte.ts';
  import type { TimelineAsset, Viewport } from '#lib/managers/timeline-manager/types.ts';
  import AssetDeleteConfirmModal from '#lib/modals/AssetDeleteConfirmModal.svelte';
  import ShortcutsModal from '#lib/modals/ShortcutsModal.svelte';
  import { Route } from '#lib/route.ts';
  import { keyboardManager } from '#lib/stores/keyboard-manager.svelte.ts';
  import { mediaQueryManager } from '#lib/stores/media-query-manager.svelte.ts';
  import { showDeleteModal } from '#lib/stores/preferences.store.ts';
  import { handlePromiseError } from '#lib/utils.ts';
  import { deleteAssets } from '#lib/utils/actions.ts';
  import { getNextAsset, getPreviousAsset, navigateToAsset } from '#lib/utils/asset-utils.ts';
  import { moveFocus } from '#lib/utils/focus-util.ts';
  import { handleError } from '#lib/utils/handle-error.ts';
  import { getJustifiedLayoutFromAssets } from '#lib/utils/layout-utils.ts';
  import { closeGallery, navigate } from '#lib/utils/navigation.ts';
  import { isTimelineAsset, toTimelineAsset } from '#lib/utils/timeline-util.ts';
  import { TUNABLES } from '#lib/utils/tunables.ts';
  import { type AssetResponseDto } from '@immich/sdk';
  import { modalManager } from '@immich/ui';
  import { debounce } from 'lodash-es';
  import { t } from 'svelte-i18n';
  import { goto } from '$app/navigation';

  const {
    TIMELINE: { INTERSECTION_EXPAND_TOP, INTERSECTION_EXPAND_BOTTOM },
  } = TUNABLES;

  /** 媒体网格与查看器的输入；默认使用整页滚动，内部容器可显式提供 scrollTop。 */
  type Props = {
    overlay?: import('svelte').Snippet<[AssetResponseDto]>;
    onAssetClick?: (asset: AssetResponseDto) => void;
    assets: AssetResponseDto[];
    /** 已保存搜索沿用首页目标行高，禁止少量照片被拉高填满整行。 */
    matchTimelineSize?: boolean;
    square?: boolean;
    viewerAssets?: AssetResponseDto[];
    initialPlacement?: string;
    withStacked?: boolean;
    stackAssetIds?: ReadonlySet<string>;
    onSetCover?: (assetId: string) => Promise<void>;
    onContextTrash?: (ids: string[]) => void;
    onViewerAction?: (action: Action) => void;
    assetInteraction: AssetMultiSelectManager;
    showArchiveIcon?: boolean;
    viewport: Viewport;
    /** 内部滚动容器的偏移；未提供时沿用整页滚动位置。 */
    scrollTop?: number;
    onEndReached?: (() => void) | undefined;
    showAssetName?: boolean;
    onReload?: (() => void) | undefined;
    pageHeaderOffset?: number;
    slidingWindowOffset?: number;
    arrowNavigation?: boolean;
    allowDeletion?: boolean;
    /** 普通私有浏览页显式启用右键与修饰键选择；共享查看器默认关闭。 */
    enableAssetContextMenu?: boolean;
  };

  let {
    assets = $bindable(),
    onAssetClick,
    matchTimelineSize = false,
    square = false,
    viewerAssets,
    initialPlacement,
    withStacked = false,
    stackAssetIds,
    onSetCover,
    onContextTrash,
    onViewerAction,
    assetInteraction,
    showArchiveIcon = false,
    viewport,
    scrollTop,
    onEndReached = undefined,
    overlay,
    showAssetName = false,
    onReload = undefined,
    slidingWindowOffset = 0,
    pageHeaderOffset = 0,
    arrowNavigation = true,
    allowDeletion = true,
    enableAssetContextMenu = false,
  }: Props = $props();
  let assetContextMenu = $state<ReturnType<typeof TimelineAssetContextMenu>>();

  const navigationAssets = $derived(viewerAssets ?? assets);

  const geometry = $derived(
    getJustifiedLayoutFromAssets(assets, {
      square,
      spacing: 2,
      // 首页基准为桌面235px、手机100px；该模式不允许为了凑满一行而放大。
      heightTolerance: matchTimelineSize ? 0 : 0.5,
      rowHeight: (matchTimelineSize ? mediaQueryManager.maxMd : Math.floor(viewport.width) < 850) ? 100 : 235,
      rowWidth: Math.floor(viewport.width),
    }),
  );

  const getStyle = (index: number) => {
    return `top: ${geometry.getTop(index)}px; left: ${geometry.getLeft(index)}px; width: ${geometry.getWidth(index)}px; height: ${geometry.getHeight(index)}px;`;
  };

  const isInOrNearViewport = (index: number) => {
    const window = slidingWindow;
    const top = geometry.getTop(index);
    return top + pageHeaderOffset < window.bottom && top + geometry.getHeight(index) > window.top;
  };

  let lastAssetMouseEvent: TimelineAsset | null = $state(null);
  let documentScrollTop = $state(0);

  let slidingWindow = $derived.by(() => {
    const top = (scrollTop ?? documentScrollTop) - slidingWindowOffset - INTERSECTION_EXPAND_TOP;
    const bottom = top + viewport.height + slidingWindowOffset + INTERSECTION_EXPAND_BOTTOM;
    return {
      top,
      bottom,
    };
  });

  const updateCurrentAsset = (asset: AssetResponseDto) => {
    const index = assets.findIndex((oldAsset) => oldAsset.id === asset.id);
    if (index !== -1) assets[index] = asset;
  };

  /** 无参数；同步整页滚动位置，仅供未显式指定内部偏移的调用方使用。 */
  const updateSlidingWindow = () => (documentScrollTop = document.scrollingElement?.scrollTop ?? 0);

  const debouncedOnEndReached = debounce(() => onEndReached?.(), 750, { maxWait: 100, leading: true });

  let lastEndReachedHeight = 0;
  $effect(() => {
    if (geometry.containerHeight - slidingWindow.bottom > viewport.height) {
      return;
    }

    const contentHeight = geometry.containerHeight;
    if (lastEndReachedHeight !== contentHeight) {
      debouncedOnEndReached();
      lastEndReachedHeight = contentHeight;
    }
  });

  const selectAllAssets = () => {
    assetInteraction.selectAssets(assets.map((a) => toTimelineAsset(a)));
  };

  const handleSelectAssets = (asset: TimelineAsset) => {
    if (!asset) {
      return;
    }
    const deselect = assetInteraction.hasSelectedAsset(asset.id);

    // Select/deselect already loaded assets
    if (deselect) {
      for (const candidate of assetInteraction.candidates) {
        assetInteraction.removeAssetFromMultiselectGroup(candidate.id);
      }
      assetInteraction.removeAssetFromMultiselectGroup(asset.id);
    } else {
      for (const candidate of assetInteraction.candidates) {
        assetInteraction.selectAsset(candidate);
      }
      assetInteraction.selectAsset(asset);
    }

    assetInteraction.clearCandidates();
    assetInteraction.setAssetSelectionStart(deselect ? null : asset);
  };

  const handleSelectAssetCandidates = (asset: TimelineAsset | null) => {
    if (asset) {
      selectAssetCandidates(asset);
    }
    lastAssetMouseEvent = asset;
  };

  const selectAssetCandidates = (endAsset: TimelineAsset) => {
    if (!keyboardManager.shift) {
      return;
    }

    const startAsset = assetInteraction.startAsset;
    if (!startAsset) {
      return;
    }

    let start = assets.findIndex((a) => a.id === startAsset.id);
    let end = assets.findIndex((a) => a.id === endAsset.id);

    if (start < 0 || end < 0) {
      assetInteraction.clearCandidates();
      return;
    }

    if (start > end) {
      [start, end] = [end, start];
    }

    assetInteraction.setAssetSelectionCandidates(assets.slice(start, end + 1).map((a) => toTimelineAsset(a)));
  };

  const onSelectStart = (event: Event) => {
    if (assetInteraction.selectionActive && keyboardManager.shift) {
      event.preventDefault();
    }
  };

  const onDelete = () => {
    const hasTrashedAsset = assetInteraction.assets.some((asset) => asset.isTrashed);
    handlePromiseError(trashOrDelete(hasTrashedAsset));
  };

  const trashOrDelete = async (force: boolean = false) => {
    const forceOrNoTrash = force || !featureFlagsManager.value.trash;
    const selectedAssets = assetInteraction.assets;

    if ($showDeleteModal && forceOrNoTrash) {
      const confirmed = await modalManager.show(AssetDeleteConfirmModal, { size: selectedAssets.length });
      if (!confirmed) {
        return;
      }
    }

    await deleteAssets(
      forceOrNoTrash,
      (assetIds) => (assets = assets.filter((asset) => !assetIds.includes(asset.id))),
      selectedAssets,
      onReload,
    );

    assetInteraction.clear();
  };

  const focusNextAsset = () => moveFocus((element) => element.dataset.thumbnailFocusContainer !== undefined, 'next');
  const focusPreviousAsset = () =>
    moveFocus((element) => element.dataset.thumbnailFocusContainer !== undefined, 'previous');

  let isShortcutModalOpen = false;

  const handleOpenShortcutModal = async () => {
    if (isShortcutModalOpen) {
      return;
    }

    isShortcutModalOpen = true;
    await modalManager.show(ShortcutsModal, {});
    isShortcutModalOpen = false;
  };

  const shortcutList = $derived(
    (() => {
      if (assetViewerManager.isViewing) {
        return [];
      }

      const shortcuts: ShortcutOptions[] = [
        { shortcut: { key: '?', shift: true }, onShortcut: handleOpenShortcutModal },
        { shortcut: { key: '/' }, onShortcut: () => goto(Route.explore()) },
        { shortcut: { key: 'A', ctrl: true }, onShortcut: () => selectAllAssets() },
        ...(arrowNavigation
          ? [
              { shortcut: { key: 'ArrowRight' }, preventDefault: false, onShortcut: focusNextAsset },
              { shortcut: { key: 'ArrowLeft' }, preventDefault: false, onShortcut: focusPreviousAsset },
            ]
          : []),
      ];

      if (assetInteraction.selectionActive) {
        shortcuts.push(
          { shortcut: { key: 'Escape' }, onShortcut: () => assetInteraction.clear() },
          { shortcut: { key: 'D', ctrl: true }, onShortcut: () => assetInteraction.clear() },
        );
        if (allowDeletion) {
          shortcuts.push(
            { shortcut: { key: 'Delete' }, onShortcut: onDelete },
            { shortcut: { key: 'Delete', shift: true }, onShortcut: () => trashOrDelete(true) },
          );
        }
      }

      return shortcuts;
    })(),
  );

  const handleRandom = async (): Promise<{ id: string } | undefined> => {
    if (navigationAssets.length === 0) {
      return;
    }
    try {
      const randomIndex = Math.floor(Math.random() * navigationAssets.length);
      const asset = navigationAssets[randomIndex];

      await navigateToAsset(asset);
      return asset;
    } catch (error) {
      handleError(error, $t('errors.cannot_navigate_next_asset'));
      return;
    }
  };

  const handleAction = async (action: Action) => {
    switch (action.type) {
      case AssetAction.ARCHIVE:
      case AssetAction.DELETE:
      case AssetAction.TRASH: {
        const nextAsset = assetCursor.nextAsset ?? assetCursor.previousAsset;
        // 探索封面可能在尚未加载的分页中，不能误删当前页末项。
        const index = assets.findIndex((currentAsset) => currentAsset.id === action.asset.id);
        if (index !== -1) assets.splice(index, 1);
        if (assets.length === 0 && index !== -1) {
          return await goto(Route.photos());
        }
        if (nextAsset) {
          await navigateToAsset(nextAsset);
        } else if (index === -1) {
          await navigate({ targetRoute: 'current', assetId: null });
        }
        onViewerAction?.(action);
        break;
      }
      // no default
    }
  };

  const assetMouseEventHandler = (asset: TimelineAsset | null) => {
    if (assetInteraction.selectionActive) {
      handleSelectAssetCandidates(asset);
    }
  };

  $effect(() => {
    const visibleAssetIds = new Set(assets.map(({ id }) => id));
    if (lastAssetMouseEvent && !visibleAssetIds.has(lastAssetMouseEvent.id)) {
      lastAssetMouseEvent = null;
    }
    if (assetInteraction.startAsset && !visibleAssetIds.has(assetInteraction.startAsset.id)) {
      assetInteraction.setAssetSelectionStart(null);
      assetInteraction.clearCandidates();
    }
  });

  $effect(() => {
    if (!lastAssetMouseEvent) {
      assetInteraction.clearCandidates();
    }
  });

  $effect(() => {
    if (!keyboardManager.shift) {
      assetInteraction.clearCandidates();
    }
  });

  $effect(() => {
    if (keyboardManager.shift && lastAssetMouseEvent) {
      selectAssetCandidates(lastAssetMouseEvent);
    }
  });

  const assetCursor = $derived<AssetCursor>({
    current: assetViewerManager.asset!,
    nextAsset: getNextAsset(navigationAssets, assetViewerManager.asset),
    previousAsset: getPreviousAsset(navigationAssets, assetViewerManager.asset),
  });
</script>

<svelte:document onselectstart={onSelectStart} use:shortcuts={shortcutList} onscroll={() => updateSlidingWindow()} />

{#if enableAssetContextMenu && authManager.authenticated && !authManager.isSharedLink}
  <TimelineAssetContextMenu
    bind:this={assetContextMenu}
    {onSetCover}
    onAssetDelete={onContextTrash ?? ((ids) => (assets = assets.filter((asset) => !ids.includes(asset.id))))}
    onUndoDelete={onReload}
  />
{/if}

{#if assets.length > 0}
  <div
    style:position="relative"
    style:height={geometry.containerHeight + 'px'}
    style:width={geometry.containerWidth + 'px'}
  >
    {#each assets as asset, index (asset.id + '-' + index)}
      {#if isInOrNearViewport(index)}
        <div class="absolute" style:overflow="clip" style={getStyle(index)}>
          {const currentAsset = $derived(toTimelineAsset(asset))}
          <Thumbnail
            enableModifierSelection={enableAssetContextMenu}
            onContextMenu={enableAssetContextMenu
              ? (event, asset) => void assetContextMenu?.show(event, asset)
              : undefined}
            onClick={() => {
              if (onAssetClick) {
                onAssetClick(asset);
                return;
              }
              if (assetInteraction.selectionActive) {
                handleSelectAssets(currentAsset);
                return;
              }
              void navigateToAsset(asset);
            }}
            onSelect={() => (onAssetClick ? onAssetClick(asset) : handleSelectAssets(currentAsset))}
            onPreview={assetInteraction.selectionActive ? () => void navigateToAsset(asset) : undefined}
            onMouseEvent={() => assetMouseEventHandler(currentAsset)}
            {showArchiveIcon}
            asset={currentAsset}
            selected={assetInteraction.hasSelectedAsset(currentAsset.id)}
            selectionCandidate={assetInteraction.hasSelectionCandidate(currentAsset.id)}
            thumbnailWidth={geometry.getWidth(index)}
            thumbnailHeight={geometry.getHeight(index)}
          />
          {@render overlay?.(asset)}
          {#if showAssetName && !isTimelineAsset(asset)}
            <div
              class="absolute bottom-0 w-full overflow-clip bg-slate-50/75 bg-linear-to-t p-1 text-center font-mono text-xs font-semibold text-ellipsis whitespace-pre-wrap dark:bg-slate-800/75"
            >
              {asset.originalFileName}
            </div>
          {/if}
        </div>
      {/if}
    {/each}
  </div>
{/if}

<!-- Overlay Asset Viewer -->
{#if assetViewerManager.isViewing}
  <Portal target="body">
    {#await import('#lib/components/asset-viewer/AssetViewer.svelte') then { default: AssetViewer }}
      <AssetViewer
        cursor={assetCursor}
        initialPortrait={initialPlacement ? { bucket: initialPlacement } : undefined}
        {withStacked}
        {stackAssetIds}
        onAction={handleAction}
        onRandom={handleRandom}
        onAssetChange={updateCurrentAsset}
        onClose={() => {
          assetViewerManager.showAssetViewer(false);
          handlePromiseError(closeGallery());
        }}
      />
    {/await}
  </Portal>
{/if}
