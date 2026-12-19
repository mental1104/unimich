<script lang="ts">
  import { focusTrap } from '#lib/actions/focus-trap.ts';
  import { shortcuts } from '#lib/actions/shortcut.ts';
  import OnEvents from '#lib/components/OnEvents.svelte';
  import AssetViewerNavBar from '#lib/components/asset-viewer/AssetViewerNavBar.svelte';
  import PhotoAiPanel from '#lib/components/asset-viewer/PhotoAiPanel.svelte';
  import { preloadManager } from '#lib/components/asset-viewer/PreloadManager.svelte.ts';
  import NextAssetAction from '#lib/components/asset-viewer/actions/NextAssetAction.svelte';
  import PreviousAssetAction from '#lib/components/asset-viewer/actions/PreviousAssetAction.svelte';
  import type { Action, OnAction, PreAction } from '#lib/components/asset-viewer/actions/action.ts';
  import { AssetAction } from '#lib/constants.ts';
  import { activityManager } from '#lib/managers/activity-manager.svelte.ts';
  import { assetViewerManager } from '#lib/managers/asset-viewer-manager.svelte.ts';
  import { authManager } from '#lib/managers/auth-manager.svelte.ts';
  import { EditToolType, editManager } from '#lib/managers/edit/edit-manager.svelte.ts';
  import { eventManager } from '#lib/managers/event-manager.svelte.ts';
  import type { TimelineAsset } from '#lib/managers/timeline-manager/types.ts';
  import { getStackPhotoDetails } from '#lib/queries/asset.query.ts';
  import { versionLabel } from '#lib/queries/photo-versions.svelte.ts';
  import { versionFocusQuery } from '#lib/queries/version-focus.query.ts';
  import { showPhotoMenu } from '#lib/services/asset-context-menu.service.ts';
  import { getAssetActions, timelineAction } from '#lib/services/asset.service.ts';
  import { getPersonAssetActions } from '#lib/services/person.service.ts';
  import { faceManager } from '#lib/stores/face.svelte.ts';
  import { ocrManager } from '#lib/stores/ocr.svelte.ts';
  import { alwaysLoadOriginalVideo, autoPlayVideo } from '#lib/stores/preferences.store.ts';
  import { SlideshowNavigation, SlideshowState, slideshowStore } from '#lib/stores/slideshow.store.ts';
  import { getAssetPlaybackUrl, getSharedLink, handlePromiseError } from '#lib/utils.ts';
  import type { OnUndoDelete } from '#lib/utils/actions.ts';
  import { navigateToAsset } from '#lib/utils/asset-utils.ts';
  import { handleError } from '#lib/utils/handle-error.ts';
  import { InvocationTracker } from '#lib/utils/invocationTracker.ts';
  import { takeMediaReviewDraft } from '#lib/utils/media-review-draft.ts';
  import { navigate } from '#lib/utils/navigation.ts';
  import { sameSource, type PhotoExif } from '#lib/utils/photo-review.ts';
  import { SlideshowHistory } from '#lib/utils/slideshow-history.ts';
  import { toTimelineAsset } from '#lib/utils/timeline-util.ts';
  import {
    AssetTypeEnum,
    AssetVisibility,
    getAssetInfo,
    getStack,
    type AlbumResponseDto,
    type AssetResponseDto,
    type PersonResponseDto,
    type StackResponseDto,
  } from '@immich/sdk';
  import { CommandPaletteDefaultProvider, Icon, IconButton, toastManager } from '@immich/ui';
  import { mdiChevronLeft, mdiSourceBranch } from '@mdi/js';
  import { createQuery } from '@tanstack/svelte-query';
  import { onDestroy, onMount, untrack } from 'svelte';
  import type { SwipeCustomEvent } from 'svelte-gestures';
  import { t } from 'svelte-i18n';
  import { fly } from 'svelte/transition';
  import { browser } from '$app/env';
  import { replaceState } from '$app/navigation';
  import { page } from '$app/state';
  import Thumbnail from '../assets/thumbnail/Thumbnail.svelte';
  import ActivityStatus from './ActivityStatus.svelte';
  import ActivityViewer from './ActivityViewer.svelte';
  import DetailPanel from './DetailPanel.svelte';
  import ImagePanoramaViewer from './ImagePanoramaViewer.svelte';
  import OcrButton from './OcrButton.svelte';
  import PhotoViewer from './PhotoViewer.svelte';
  import SlideshowBar from './SlideshowBar.svelte';
  import SlideshowMetadataOverlay from './SlideshowMetadataOverlay.svelte';
  import VersionPicker from './VersionPicker.svelte';
  import VideoViewer from './VideoWrapperViewer.svelte';
  import EditorPanel from './editor/EditorPanel.svelte';
  import CropArea from './editor/transform-tool/CropArea.svelte';
  import { canDevelop } from './nikon/access.ts';
  import { PhotoReviewSession, type PortraitContext } from './photo-review.svelte.ts';
  import { hasSavedParent } from './version-tree';
  import X5InspViewer from './x5/X5InspViewer.svelte';
  import { isX5InspAsset, type X5InspFallback } from './x5/x5-insp';
  import { isPanoramaImage } from './x5/x5-jpg';

  export type AssetCursor = {
    current: AssetResponseDto;
    nextAsset?: AssetResponseDto;
    previousAsset?: AssetResponseDto;
  };

  interface Props {
    cursor: AssetCursor;
    initialPortrait?: PortraitContext;
    showNavigation?: boolean;
    withStacked?: boolean;
    stackAssetIds?: ReadonlySet<string>;
    isShared?: boolean;
    album?: AlbumResponseDto;
    person?: PersonResponseDto;
    onAssetChange?: (asset: AssetResponseDto) => void;
    preAction?: PreAction;
    onAction?: OnAction;
    onUndoDelete?: OnUndoDelete;
    onClose?: (assetId: string) => void;
    onRandom?: () => Promise<{ id: string } | undefined>;
    onNavigate?: (order: 'previous' | 'next') => Promise<boolean>;
    canPrevious?: boolean;
    canNext?: boolean;
  }

  let {
    cursor,
    initialPortrait,
    showNavigation = true,
    withStacked = false,
    stackAssetIds,
    isShared = false,
    album,
    person,
    onAssetChange,
    preAction,
    onAction,
    onUndoDelete,
    onClose,
    onRandom,
    onNavigate,
    canPrevious,
    canNext,
  }: Props = $props();

  const {
    restartProgress: restartSlideshowProgress,
    stopProgress: stopSlideshowProgress,
    slideshowNavigation,
    slideshowState,
    slideshowRepeat,
    slideshowAutoplay,
  } = slideshowStore;
  const stackThumbnailSize = 60;
  const stackSelectedThumbnailSize = 65;

  let previewStackedAsset: AssetResponseDto | undefined = $state();
  let stack: StackResponseDto | undefined = $state();
  const versions = versionLabel(() => stack?.id);
  const visibleStackAssets = $derived(stack?.assets.filter(({ id }) => !stackAssetIds || stackAssetIds.has(id)) ?? []);

  // 搜索结果限制底部缩略图。版本页只对自己的已验证版本堆叠展示完整分支。
  let linkedStack = $state.raw<StackResponseDto>();
  const verified = $derived(versions.matched || (!!stack && linkedStack === stack));
  const versionAssets = $derived(verified && stack ? stack.assets : visibleStackAssets);
  $effect(() => {
    const group = stack;
    if (
      (!showTree && !restoreId) ||
      !group ||
      verified ||
      !stackAssetIds ||
      visibleStackAssets.length === group.assets.length ||
      group.assets.length > 16 ||
      group.assets.some((a) => !(a.ownerId === authManager.user.id && !a.isTrashed && a.type === asset.type))
    )
      return;
    const controller = new AbortController();
    void hasSavedParent(group, controller.signal).then((ok) => {
      if (ok && !controller.signal.aborted) linkedStack = group;
    });
    return () => controller.abort();
  });

  // 画廊传入的是派生游标，直接修改其成员不会触发重绘。切换版本只改变本地选中项，翻到下一张时跟随新游标。
  const entryId = $derived(cursor.current.id);
  let selection = $state.raw<{ entry: string; item: AssetResponseDto }>();
  const selected = $derived(selection?.entry === entryId ? selection.item : cursor.current);
  $effect.pre(() => {
    if (selection && selection.entry !== entryId) selection = undefined;
  });
  function setSelected(item: AssetResponseDto) {
    selection = { entry: entryId, item };
  }
  const asset = $derived(previewStackedAsset ?? selected);
  function selectVersion(item: AssetResponseDto) {
    previewStackedAsset = undefined;
    setSelected(item);
    restoreId = undefined;
    if (showTree && matchMedia('(max-width: 959px)').matches) versionsOpen = false;
    rememberVersion();
  }
  // 仅随当前照片切换重置，刷新详情、悬停叠放缩略图或退出编辑均不重播。
  const currentId = $derived(selected.id);
  let motionPreview = $state<string>();
  $effect.pre(() => {
    const id = currentId;
    untrack(() => {
      assetViewerManager.isPlayingMotionPhoto = false;
      motionPreview =
        $autoPlayVideo && $slideshowState === SlideshowState.None && !assetViewerManager.isShowEditor ? id : undefined;
    });
  });

  function playPreview(video: HTMLVideoElement, id: string) {
    let active = true;
    const finish = () => {
      if (active && motionPreview === id) motionPreview = undefined;
    };
    video.addEventListener('ended', finish);
    video.addEventListener('error', finish);
    void video.play().catch(finish);
    return {
      destroy() {
        video.removeEventListener('ended', finish);
        video.removeEventListener('error', finish);
        finish();
        active = false;
        video.pause();
      },
    };
  }

  const sharedLink = getSharedLink();
  const canReadMetadata = $derived(
    asset.hasMetadata && (!authManager.isSharedLink || sharedLink?.showMetadata !== false),
  );
  // 评分等更新事件和组内版本只有基础 EXIF。仅为同一原片保留已有详情。
  const needsDetails = $derived(
    asset.type === AssetTypeEnum.Image &&
      versionAssets.some((item) => item.id === asset.id) &&
      (!previewStackedAsset || assetViewerManager.isShowDetailPanel) &&
      $slideshowState === SlideshowState.None &&
      authManager.authenticated &&
      !authManager.isSharedLink &&
      asset.hasMetadata &&
      !!asset.checksum &&
      assetViewerManager.asset?.id !== asset.id,
  );
  const stackedDetails = createQuery(() => ({
    ...getStackPhotoDetails(authManager.authenticated ? authManager.user.id : '', asset.id, asset.checksum),
    enabled: needsDetails,
  }));
  const photoExif = $derived.by((): PhotoExif | undefined => {
    if (!canReadMetadata) return;
    const detail = needsDetails
      ? stackedDetails.data
      : authManager.authenticated && authManager.user.id === asset.ownerId && !authManager.isSharedLink
        ? assetViewerManager.asset
        : undefined;
    if (sameSource(asset, detail)) return { ...detail?.exifInfo, ...asset.exifInfo };
    return asset.exifInfo;
  });
  const review = new PhotoReviewSession(
    () => asset,
    () => photoExif,
    untrack(() => initialPortrait),
    () => (ownPhoto && canReadMetadata ? projection.data : undefined),
  );
  $effect(() => {
    // 只在用户收起侧栏时结束本轮对比，切图或遇到缺失元数据的照片不中断。
    if (!assetViewerManager.isShowDetailPanel) {
      untrack(() => {
        if (review.focusZoomState === assetViewerManager.zoomState) assetViewerManager.resetZoomState();
        review.resetDetails();
      });
    }
  });
  $effect(() => {
    const pin = review.reference;
    if (
      pin &&
      (authManager.isSharedLink ||
        !authManager.authenticated ||
        authManager.user.id !== pin.ownerId ||
        (pin.id === asset.id && (!asset.hasMetadata || asset.checksum !== pin.checksum)))
    ) {
      review.reference = undefined;
    }
  });
  const nextAsset = $derived(cursor.nextAsset);
  const previousAsset = $derived(cursor.previousAsset);
  let fullscreenElement = $state<Element>();

  let isPlayingOriginalVideo = $state($alwaysLoadOriginalVideo);
  let detailTab = $state<'info' | 'shoot'>('info');
  let versionsOpen = $state(false);
  let developing = $state('');
  let reviewId = $state('');
  const ownPhoto = $derived(
    authManager.authenticated &&
      !authManager.isSharedLink &&
      !sharedLink &&
      asset.ownerId === authManager.user.id &&
      asset.type === AssetTypeEnum.Image &&
      !asset.isTrashed,
  );
  const projection = createQuery(() =>
    versionFocusQuery(
      { ...asset, exifInfo: photoExif },
      ownPhoto && canReadMetadata && !previewStackedAsset,
      verified,
      false,
      stack,
    ),
  );
  const canDevelopNef = $derived(ownPhoto && !previewStackedAsset && canDevelop(asset));
  $effect(() => {
    if (
      !canDevelopNef ||
      developing !== asset.id ||
      assetViewerManager.isShowEditor ||
      $slideshowState !== SlideshowState.None
    )
      developing = '';
  });
  const canReview = $derived(ownPhoto && asset.visibility === AssetVisibility.Timeline && review.hasCaptureExposure);
  const canCropVersion = $derived(
    canReview && !asset.isEdited && !asset.livePhotoVideoId && photoExif?.exifImageWidth && photoExif.exifImageHeight,
  );
  const ownVideoStack = $derived(
    asset.type === AssetTypeEnum.Video &&
      authManager.authenticated &&
      !authManager.isSharedLink &&
      !sharedLink &&
      asset.ownerId === authManager.user.id &&
      !asset.isTrashed &&
      !!(asset.stack || stack),
  );
  const showVersions = $derived((ownPhoto || ownVideoStack) && canReadMetadata);
  const canPick = $derived(
    showVersions &&
      !!stack &&
      versionAssets.some((item) => item.id === currentId) &&
      versionAssets.length > 1 &&
      versionAssets.every(
        (item) => item.ownerId === authManager.user.id && item.type === asset.type && !item.isTrashed,
      ),
  );
  const showTree = $derived(
    versionsOpen && showVersions && !assetViewerManager.isShowEditor && $slideshowState === SlideshowState.None,
  );
  function openVersions() {
    previewStackedAsset = undefined;
    versionsOpen = !versionsOpen;
    rememberVersion();
  }
  let restoreId = $state<string>();
  function rememberVersion() {
    if (!browser || !showVersions) return;
    const url = new URL(location.href);
    const value = currentId === entryId && !versionsOpen ? '' : [entryId, currentId, Number(versionsOpen)].join(':');
    try {
      if (value) sessionStorage.setItem('viewer.version.' + entryId, value);
      else sessionStorage.removeItem('viewer.version.' + entryId);
    } catch {
      /* 隐私模式仍可通过地址恢复 */
    }
    if (value) url.searchParams.set('photoVersion', value);
    else url.searchParams.delete('photoVersion');
    if (url.href !== location.href) handlePromiseError(replaceState(url, page.state));
  }
  $effect(() => {
    const entry = entryId;
    untrack(() => {
      restoreId = undefined;
      if (!showVersions) return;
      let saved = new URL(location.href).searchParams.get('photoVersion');
      if (!saved?.startsWith(entry + ':')) {
        try {
          saved = sessionStorage.getItem('viewer.version.' + entry);
        } catch {
          return;
        }
      }
      const [source, target, open] = saved?.split(':') ?? [];
      if (source !== entry || !target) return;
      versionsOpen = open === '1';
      if (target !== entry) {
        restoreId = target;
        if (!versionsOpen) handlePromiseError(refreshVersion(entry, false));
      }
    });
  });
  $effect(() => {
    if (!restoreId || !canPick || !stack?.assets.some((a) => a.id === entryId)) return;
    const item = versionAssets.find((a) => a.id === restoreId);
    if (item)
      untrack(() => {
        restoreId = undefined;
        setSelected(item);
        rememberVersion();
      });
  });
  let isPhotoAiOpen = $state(false);
  let reviewDraft = $state<{ assetId: string; quote: string }>();
  let slideshowStartAssetId = $state<string>();
  let x5FallbackAssetId = $state<string>();

  const setPlayOriginalVideo = (value: boolean) => {
    isPlayingOriginalVideo = value;
  };

  let stackRevision = 0;
  const refreshStack = async () => {
    if (authManager.isSharedLink || !withStacked) {
      return;
    }

    if (asset.stack && (asset.stack.id !== stack?.id || asset.stack.assetCount !== stack.assets.length)) {
      const revision = ++stackRevision;
      const result = await getStack({ id: asset.stack.id });
      if (revision !== stackRevision || asset.stack?.id !== result.id) return;
      stack = result;
    }

    if (stack?.assets.every(({ id }) => id !== asset.id)) {
      stack = undefined;
    }
  };

  const onAssetUpdate = (updatedAsset: AssetResponseDto) => {
    if (asset.id === updatedAsset.id) {
      setSelected(updatedAsset);
    }
  };

  const onAssetsUndoArchive = async (assets: TimelineAsset[]) => {
    if (assets.length === 0) {
      return;
    }
    const restoredAsset = assets[0];
    await assetViewerManager.setAssetId(restoredAsset.id);
    await navigate({ targetRoute: 'current', assetId: restoredAsset.id });
  };

  const onStackCreate = (createdStack: StackResponseDto) => {
    if (createdStack.assets.map((a) => a.id).includes(asset.id)) {
      stack = createdStack;
    }
  };

  const onStackUpdate = (updatedStack: StackResponseDto) => {
    if (stack?.id !== updatedStack.id) {
      return;
    }

    stack = updatedStack;
    if (updatedStack.assets.every((a) => a.id !== currentId)) {
      stack = undefined;
    }
  };

  const onPersonThumbnailReady = async ({ id: personId }: { id: string }) => {
    if (person && person.id !== personId) {
      return;
    }
    faceManager.clear();
    await faceManager.getAssetFaces(asset.id);
  };

  onMount(() => {
    syncAssetViewerOpenClass(true);
    const slideshowStateUnsubscribe = slideshowState.subscribe((value) => {
      if (value === SlideshowState.PlaySlideshow) {
        slideshowHistory.reset();
        slideshowHistory.queue(toTimelineAsset(asset));
        handlePromiseError(handlePlaySlideshow());
      } else if (value === SlideshowState.StopSlideshow) {
        handlePromiseError(handleStopSlideshow());
      }
    });

    const slideshowNavigationUnsubscribe = slideshowNavigation.subscribe((value) => {
      if (value !== SlideshowNavigation.Shuffle) {
        return;
      }

      slideshowHistory.reset();
      slideshowHistory.queue(toTimelineAsset(asset));
    });

    return () => {
      slideshowStateUnsubscribe();
      slideshowNavigationUnsubscribe();
    };
  });

  onDestroy(() => {
    activityManager.reset();
    assetViewerManager.isPlayingMotionPhoto = false;
    assetViewerManager.resetPanelState();
    syncAssetViewerOpenClass(false);
    preloadManager.destroy();
  });

  const closeViewer = () => {
    onClose?.(asset.id);
  };

  // 入口照片可能早于第一次裁切，不能以缩略图开关或旧游标的 stack 判断是否有版本。
  async function refreshVersion(id: string, saved = true) {
    if (assetViewerManager.isShowEditor || currentId !== id || !showVersions) return;
    const revision = ++stackRevision;
    const fresh = await getAssetInfo({ id }, { cache: 'no-store' });
    if (revision !== stackRevision || currentId !== id || fresh.id !== id || !showVersions) return;
    if (fresh.stack) {
      const result = await getStack({ id: fresh.stack.id }, { cache: 'no-store' });
      const previous = stack;
      if (revision !== stackRevision || currentId !== id || result.assets.every((a) => a.id !== id)) return;
      if (
        !previous ||
        previous.id !== result.id ||
        previous.primaryAssetId !== result.primaryAssetId ||
        result.assets.length !== previous.assets.length ||
        result.assets.some((a, i) => a.id !== previous.assets[i].id || a.updatedAt !== previous.assets[i].updatedAt)
      )
        stack = result;
    } else {
      stack = undefined;
    }
    if (saved) {
      setSelected(fresh);
      onAssetChange?.(fresh);
    }
  }
  $effect(() => {
    if (!showTree) return;
    const entry = entryId;
    untrack(() => handlePromiseError(refreshVersion(selection?.entry === entry ? selection.item.id : entry, false)));
  });
  // 裁切提交早于后台尺寸提取。只在查看缺少尺寸的版本时有限重试，切图立即取消。
  $effect(() => {
    const item = selection?.item;
    if (
      !item ||
      !showVersions ||
      currentId !== item.id ||
      (item.width && item.height) ||
      !stack?.assets.some((a) => a.id === item.id) ||
      item.originalFileName !== 'crop-' + item.id + '.jpg'
    )
      return;
    const controller = new AbortController();
    const delays = [750, 1500, 3000, 6000, 12_000];
    let timer: ReturnType<typeof setTimeout>;
    const targetItem = item;
    function schedule() {
      const delay = delays.shift();
      if (delay && !controller.signal.aborted) timer = setTimeout(() => void update(targetItem), delay);
    }
    async function update(target: AssetResponseDto) {
      try {
        const fresh = await getAssetInfo({ id: target.id }, { cache: 'no-store', signal: controller.signal });
        if (controller.signal.aborted || fresh.id !== target.id || fresh.checksum !== target.checksum) return;
        if (fresh.width && fresh.height && stack) {
          stack.assets = stack.assets.map((a) =>
            a.id === fresh.id ? { ...a, width: fresh.width, height: fresh.height } : a,
          );
          setSelected({ ...target, ...fresh, stack: target.stack });
          return;
        }
      } catch {
        if (controller.signal.aborted) return;
      }
      schedule();
    }
    schedule();
    return () => {
      clearTimeout(timer);
      controller.abort();
    };
  });
  let pendingCrop: string | undefined;
  function editsApplied(id: string, childId?: string) {
    if (id !== currentId) return;
    if (!childId) {
      handlePromiseError(refreshVersion(id));
      return;
    }
    if (assetViewerManager.isShowEditor) {
      pendingCrop = childId;
      return;
    }
    openCrop(childId);
  }
  function openCrop(childId: string, editorClosing = false) {
    restoreId = childId;
    if (versionsOpen && showTree && !editorClosing) handlePromiseError(refreshVersion(currentId, false));
    versionsOpen = true;
  }
  const closeEditor = async () => {
    if (pendingCrop) {
      const child = pendingCrop;
      pendingCrop = undefined;
      assetViewerManager.closeEditor();
      openCrop(child, true);
      return;
    }
    if (editManager.hasAppliedEdits) {
      const refreshedAsset = await getAssetInfo({ id: asset.id }, { cache: 'no-store' });
      if (refreshedAsset.id !== currentId) return;
      setSelected(refreshedAsset);
      onAssetChange?.(refreshedAsset);
      assetViewerManager.setAsset(refreshedAsset);
    }
    assetViewerManager.closeEditor();
  };

  const tracker = new InvocationTracker();
  const navigateAsset = (order?: 'previous' | 'next') => {
    if (!order) {
      if ($slideshowState === SlideshowState.PlaySlideshow) {
        order = $slideshowNavigation === SlideshowNavigation.AscendingOrder ? 'previous' : 'next';
      } else {
        return;
      }
    }

    preloadManager.cancelBeforeNavigation(order);

    if (tracker.isActive()) {
      return;
    }

    void tracker.invoke(async () => {
      const isShuffle =
        $slideshowState === SlideshowState.PlaySlideshow && $slideshowNavigation === SlideshowNavigation.Shuffle;

      let hasNext: boolean;

      if (isShuffle) {
        hasNext = order === 'previous' ? slideshowHistory.previous() : slideshowHistory.next();
        if (!hasNext) {
          const asset = await onRandom?.();
          if (asset) {
            slideshowHistory.queue(asset);
            hasNext = true;
          }
        }
      } else {
        hasNext = onNavigate
          ? await onNavigate(order)
          : order === 'previous'
            ? await navigateToAsset(cursor.previousAsset)
            : await navigateToAsset(cursor.nextAsset);
      }

      if ($slideshowState !== SlideshowState.PlaySlideshow) {
        return;
      }

      if (hasNext) {
        $restartSlideshowProgress = true;
        return;
      }

      if ($slideshowRepeat && slideshowStartAssetId) {
        await assetViewerManager.setAssetId(slideshowStartAssetId);
        $restartSlideshowProgress = true;
        return;
      }

      await handleStopSlideshow();
    }, $t('error_while_navigating'));
  };

  const navigateStack = (direction: 'previous' | 'next') => {
    if (!stack || !withStacked || assetViewerManager.isShowEditor) {
      return;
    }
    const assets = visibleStackAssets;
    const currentIndex = assets.findIndex(({ id }) => id === asset.id);
    if (currentIndex === -1) {
      return;
    }
    const nextIndex = direction === 'previous' ? currentIndex - 1 : currentIndex + 1;
    if (nextIndex < 0 || nextIndex >= assets.length) {
      return;
    }
    selectVersion(assets[nextIndex]);
  };

  /** Slide show mode */

  let assetViewerHtmlElement = $state<HTMLElement>();

  const slideshowHistory = new SlideshowHistory((asset) => {
    handlePromiseError(assetViewerManager.setAssetId(asset.id).then(() => ($restartSlideshowProgress = true)));
  });

  const handleVideoStarted = () => {
    if ($slideshowState === SlideshowState.PlaySlideshow) {
      $stopSlideshowProgress = true;
    }
  };

  const handlePlaySlideshow = async () => {
    slideshowStartAssetId = asset.id;
    if (!$slideshowAutoplay) {
      $slideshowState = SlideshowState.PauseSlideshow;
    }
    try {
      await assetViewerHtmlElement?.requestFullscreen?.();
    } catch (error) {
      handleError(error, $t('errors.unable_to_enter_fullscreen'));
      $slideshowState = SlideshowState.StopSlideshow;
    }
  };

  const handleStopSlideshow = async () => {
    try {
      if (document.fullscreenElement) {
        await document.exitFullscreen();
      }
    } catch (error) {
      handleError(error, $t('errors.unable_to_exit_fullscreen'));
    } finally {
      $stopSlideshowProgress = true;
      $slideshowState = SlideshowState.None;
    }
  };

  const handleStackedAssetMouseEvent = (isMouseOver: boolean, stackedAsset: AssetResponseDto) => {
    previewStackedAsset = isMouseOver ? stackedAsset : undefined;
  };

  const handlePreAction = (action: Action) => {
    preAction?.(action);
  };

  const handleAction = (action: Action) => {
    switch (action.type) {
      case AssetAction.DELETE:
      case AssetAction.TRASH: {
        eventManager.emit('AssetsDelete', [asset.id]);
        break;
      }
      case AssetAction.RATING: {
        setSelected({
          ...asset,
          exifInfo: {
            ...asset.exifInfo,
            rating: action.rating,
          },
        });
        break;
      }
      // no default
    }

    onAction?.(action);
  };

  let isFullScreen = $derived(!!fullscreenElement);

  $effect(() => {
    if (album && !album.isActivityEnabled && activityManager.commentCount === 0) {
      assetViewerManager.closeActivityPanel();
    }
  });
  $effect(() => {
    if (album && isShared && asset.id) {
      handlePromiseError(activityManager.init(album.id, asset.id));
    }
  });

  const syncAssetViewerOpenClass = (isOpen: boolean) => {
    if (browser) {
      document.body.classList.toggle('asset-viewer-open', isOpen);
    }
  };

  const refresh = async () => {
    await refreshStack();
    ocrManager.clear();
    faceManager.clear();
    if (!sharedLink) {
      await ocrManager.getAssetOcr(asset.id);
      await faceManager.getAssetFaces(asset.id);
    }
  };

  $effect(() => {
    // eslint-disable-next-line @typescript-eslint/no-unused-expressions
    asset;
    untrack(() => handlePromiseError(refresh()));
  });

  let lastCursor = $state<AssetCursor>();

  $effect(() => {
    if (cursor.current.id === lastCursor?.current.id) {
      return;
    }
    if (lastCursor) {
      preloadManager.updateAfterNavigation(lastCursor, cursor, sharedLink);
    }
    if (!lastCursor) {
      preloadManager.initializePreloads(cursor, sharedLink);
    }
    lastCursor = cursor;
  });

  /** 大图右键定位当前显示的版本，保留人物页头像操作。 */
  function photoContext(node: HTMLElement) {
    const handler = (event: MouseEvent) => {
      if (
        (event instanceof PointerEvent && event.pointerType === 'touch') ||
        !authManager.authenticated ||
        sharedLink ||
        assetViewerManager.isShowEditor ||
        assetViewerManager.isFaceEditMode ||
        asset.type !== AssetTypeEnum.Image ||
        asset.isTrashed ||
        asset.visibility === 'locked'
      )
        return;
      const items =
        person && !previewStackedAsset && !asset.isOffline
          ? [getPersonAssetActions($t, person, asset).SetFeaturedPhoto]
          : [];
      const locate = timelineAction($t, asset);
      if (locate.$if()) items.push(locate);
      if (items.length > 0) void showPhotoMenu(event, items, $t('actions'));
    };
    node.addEventListener('contextmenu', handler, { capture: true });
    return {
      destroy() {
        node.removeEventListener('contextmenu', handler, { capture: true });
      },
    };
  }
  const viewerKind = $derived.by(() => {
    if (previewStackedAsset) {
      return previewStackedAsset.type === AssetTypeEnum.Image ? 'PhotoViewer' : 'StackVideoViewer';
    }
    if (asset.type === AssetTypeEnum.Video) {
      return 'VideoViewer';
    }
    if (assetViewerManager.isPlayingMotionPhoto && asset.livePhotoVideoId) {
      return 'LiveVideoViewer';
    }
    if (isX5InspAsset(asset)) {
      return x5FallbackAssetId === asset.id ? 'PhotoViewer' : 'X5InspViewer';
    }
    if (isPanoramaImage(asset)) {
      return 'ImagePanaramaViewer';
    }
    if (assetViewerManager.isShowEditor && editManager.selectedTool?.type === EditToolType.Transform) {
      return 'CropArea';
    }
    return 'PhotoViewer';
  });

  /**
  将当前 X5 INSP 资源的增强预览失败降级为普通照片预览。
  @param fallback 失败资源 ID 与稳定原因码；过期资源的失败结果会被忽略。
  副作用：记录当前资源的降级状态，并显示短暂提示；不修改服务端数据。
  */
  const handleX5Fallback = (fallback: X5InspFallback): void => {
    if (fallback.assetId !== asset.id) {
      return;
    }

    x5FallbackAssetId = fallback.assetId;
    toastManager.info('360-degree preview unavailable; using standard photo viewer.');
  };

  const showActivityStatus = $derived(
    $slideshowState === SlideshowState.None &&
      isShared &&
      ((album && album.isActivityEnabled) || activityManager.commentCount > 0) &&
      !activityManager.isLoading,
  );
  const showOcrButton = $derived(
    $slideshowState === SlideshowState.None &&
      asset.type === AssetTypeEnum.Image &&
      !assetViewerManager.isShowEditor &&
      ocrManager.hasOcrData,
  );
  const { Tag, TagPeople } = $derived(getAssetActions($t, asset));
  const showDetailPanel = $derived(
    canReadMetadata &&
      $slideshowState === SlideshowState.None &&
      assetViewerManager.isShowDetailPanel &&
      !assetViewerManager.isShowEditor,
  );
  const showActivityPanel = $derived(
    isShared && album && assetViewerManager.isShowActivityPanel && authManager.authenticated,
  );
  const canOpenPhotoAi = $derived(authManager.authenticated && !sharedLink && asset.type === AssetTypeEnum.Image);
  const canOpenWorkbench = $derived(
    authManager.authenticated &&
      asset.ownerId === authManager.user.id &&
      !asset.isTrashed &&
      (asset.visibility === AssetVisibility.Timeline || asset.visibility === AssetVisibility.Archive),
  );
  const showPhotoAiPanel = $derived(
    isPhotoAiOpen &&
      canOpenPhotoAi &&
      $slideshowState === SlideshowState.None &&
      !assetViewerManager.isShowEditor &&
      !showDetailPanel &&
      !showActivityPanel,
  );

  $effect(() => {
    if (showDetailPanel) isPhotoAiOpen = false;
  });

  // 从审阅台显式进入时打开聊天并预填评语，用户仍可修改和决定是否发送。
  $effect(() => {
    const id = asset.id;
    if (!canOpenPhotoAi || page.url.searchParams.get('review') !== 'ask') return;
    const quote = takeMediaReviewDraft(authManager.user.id, id, 'ask');
    if (quote === undefined) return;
    reviewDraft = { assetId: id, quote };
    isPhotoAiOpen = true;
  });

  const onSwipe = (event: SwipeCustomEvent) => {
    if (assetViewerManager.zoom > 1) {
      return;
    }

    if (ocrManager.showOverlay) {
      return;
    }

    if (event.detail.direction === 'left') {
      navigateAsset('next');
    } else if (event.detail.direction === 'right') {
      navigateAsset('previous');
    }
  };
</script>

<CommandPaletteDefaultProvider name={$t('assets')} actions={[Tag, TagPeople]} />
<OnEvents
  {onAssetUpdate}
  {onAssetsUndoArchive}
  onAssetEditsApplied={editsApplied}
  {onStackCreate}
  onStackDelete={({ id }) => {
    if (stack?.id === id) closeViewer();
  }}
  {onStackUpdate}
  {onPersonThumbnailReady}
/>

<svelte:document
  bind:fullscreenElement
  use:shortcuts={[
    { shortcut: { key: 'ArrowUp' }, onShortcut: () => navigateStack('previous') },
    { shortcut: { key: 'ArrowDown' }, onShortcut: () => navigateStack('next') },
  ]}
></svelte:document>

<section
  id="immich-asset-viewer"
  class:tree-open={showTree}
  class="fixed inset-s-0 top-0 grid size-full grid-cols-4 grid-rows-[64px_1fr] overflow-hidden bg-black"
  use:focusTrap
  bind:this={assetViewerHtmlElement}
>
  {#if showTree}
    <aside
      data-testid="version-panel"
      aria-label={$t('version_picker.tree')}
      id="version-panel"
      class="version-drawer absolute inset-y-0 inset-s-0 z-10 overflow-y-auto overscroll-contain border-e border-black/10 bg-light dark:border-white/10 dark:bg-immich-dark-bg dark:text-immich-dark-fg"
    >
      <div
        class="sticky top-0 z-10 flex h-16 items-center gap-2 border-b border-black/10 bg-light ps-5 pe-3 dark:border-white/10 dark:bg-immich-dark-bg"
      >
        <Icon icon={mdiSourceBranch} size="20" />
        <h2 class="grow text-sm font-semibold">
          {$t('version_picker.versions')} · {canPick ? versionAssets.length : 1}
        </h2>
        <IconButton
          icon={mdiChevronLeft}
          aria-label={$t('close')}
          onclick={openVersions}
          shape="round"
          color="secondary"
          variant="ghost"
        />
      </div>

      {#if stack && canPick}
        {#key stack.id}
          <VersionPicker
            {stack}
            assets={versionAssets}
            crop={canCropVersion ? () => (reviewId = asset.id) : undefined}
            detached={(updated, next, removed) => {
              stackRevision++;
              if (!stack || stack.assets.every((a) => a.id !== removed.id)) return;
              const previous = stack;
              previewStackedAsset = undefined;
              stack = updated;
              if (currentId === removed.id)
                setSelected({
                  ...next,
                  stack: updated
                    ? {
                        id: updated.id,
                        primaryAssetId: updated.primaryAssetId,
                        assetCount: updated.assets.length,
                      }
                    : null,
                });
              rememberVersion();
              eventManager.emit('AssetUpdate', { ...removed, stack: null });
              if (updated) eventManager.emit('StackUpdate', updated);
              else eventManager.emit('StackDelete', previous);
            }}
            current={currentId}
            select={selectVersion}
          />
        {/key}
      {:else}
        <section class="space-y-3 p-5 text-sm dark:text-immich-dark-fg" data-testid="version-current">
          <h3 class="font-semibold break-all">{asset.originalFileName}</h3>
          <p class="text-pretty opacity-75">{$t('version_picker.single')}</p>
          {#if canCropVersion}
            <button
              type="button"
              class="cursor-pointer rounded-xl bg-primary px-4 py-2 text-white"
              onclick={() => (reviewId = asset.id)}>{$t('composition_review.title')} · {$t('crop_as_version')} ↗</button
            >
          {/if}
        </section>
      {/if}
    </aside>
  {/if}
  {#if developing === asset.id && canDevelopNef}
    {#key asset.checksum}
      {#await import('./nikon/NefStudio.svelte') then { default: NefStudio }}
        <NefStudio {asset} onclose={() => (developing = '')} onsaved={(id) => handlePromiseError(refreshVersion(id))} />
      {/await}
    {/key}
  {/if}
  <!-- Top navigation bar -->
  {#if $slideshowState === SlideshowState.None && !assetViewerManager.isShowEditor}
    <div class="col-span-4 col-start-1 row-span-1 row-start-1 transition-transform">
      <AssetViewerNavBar
        {asset}
        {review}
        {album}
        {person}
        {stack}
        preAction={handlePreAction}
        onAction={handleAction}
        {onUndoDelete}
        onClose={onClose ? () => onClose(stack?.primaryAssetId ?? asset.id) : undefined}
        {isPlayingOriginalVideo}
        {setPlayOriginalVideo}
        bind:reviewId
        {canReview}
        onNikon={canDevelopNef ? () => (developing = asset.id) : undefined}
        onVersions={showVersions ? openVersions : undefined}
        {versionsOpen}
      />
    </div>
  {/if}

  {#if $slideshowState !== SlideshowState.None}
    <div class="absolute inset-s-0 top-0 flex w-full justify-start">
      <SlideshowBar
        {isFullScreen}
        assetType={previewStackedAsset?.type ?? asset.type}
        onSetToFullScreen={() => assetViewerHtmlElement?.requestFullscreen?.()}
        onPrevious={() => navigateAsset('previous')}
        onNext={() => navigateAsset('next')}
        onClose={() => ($slideshowState = SlideshowState.StopSlideshow)}
      />
    </div>
  {/if}

  {#if $slideshowState === SlideshowState.None && showNavigation && !assetViewerManager.isShowEditor && !assetViewerManager.isFaceEditMode && (canPrevious ?? !!previousAsset)}
    <div class="col-span-1 col-start-1 row-span-full row-start-1 my-auto justify-self-start">
      <PreviousAssetAction onPreviousAsset={() => navigateAsset('previous')} />
    </div>
  {/if}

  <!-- Asset Viewer -->
  <div
    use:photoContext
    data-testid="viewer-content"
    class="relative z-[-1] col-span-4 col-start-1 row-span-full row-start-1"
  >
    {#if viewerKind === 'StackVideoViewer'}
      <VideoViewer
        asset={previewStackedAsset!}
        cacheKey={previewStackedAsset!.thumbhash}
        projectionType={previewStackedAsset!.exifInfo?.projectionType}
        loopVideo={true}
        onPreviousAsset={() => navigateAsset('previous')}
        onNextAsset={() => navigateAsset('next')}
        onClose={closeViewer}
        onVideoEnded={() => navigateAsset()}
        onVideoStarted={handleVideoStarted}
        playOriginalVideo={isPlayingOriginalVideo}
      />
    {:else if viewerKind === 'LiveVideoViewer'}
      <VideoViewer
        {asset}
        assetId={asset.livePhotoVideoId!}
        cacheKey={asset.thumbhash}
        projectionType={asset.exifInfo?.projectionType}
        loopVideo={$slideshowState !== SlideshowState.PlaySlideshow}
        onPreviousAsset={() => navigateAsset('previous')}
        onNextAsset={() => navigateAsset('next')}
        onVideoEnded={() => (assetViewerManager.isPlayingMotionPhoto = false)}
        playOriginalVideo={isPlayingOriginalVideo}
      />
    {:else if viewerKind === 'X5InspViewer'}
      <X5InspViewer {asset} onFallback={handleX5Fallback} />
    {:else if viewerKind === 'ImagePanaramaViewer'}
      <ImagePanoramaViewer {asset} />
    {:else if viewerKind === 'CropArea'}
      <CropArea {asset} />
    {:else if viewerKind === 'PhotoViewer'}
      <PhotoViewer showFaceRings={!!person} cursor={{ ...cursor, current: asset }} {sharedLink} {onSwipe} {review} />
      {#if motionPreview === asset.id && asset.livePhotoVideoId && !previewStackedAsset && !assetViewerManager.isShowEditor && assetViewerManager.zoom <= 1 && $slideshowState === SlideshowState.None}
        {#key asset.id}
          <video
            use:playPreview={asset.id}
            class="pointer-events-none absolute inset-0 size-full bg-black object-contain opacity-0"
            src={getAssetPlaybackUrl({ id: asset.livePhotoVideoId, cacheKey: asset.thumbhash })}
            muted
            playsinline
            onplaying={(event) => event.currentTarget.classList.remove('opacity-0')}
          ></video>
        {/key}
      {/if}
    {:else if viewerKind === 'VideoViewer'}
      <VideoViewer
        {asset}
        cacheKey={asset.thumbhash}
        projectionType={asset.exifInfo?.projectionType}
        loopVideo={$slideshowState !== SlideshowState.PlaySlideshow}
        extendedControls
        onPreviousAsset={() => navigateAsset('previous')}
        onNextAsset={() => navigateAsset('next')}
        onClose={closeViewer}
        onVideoEnded={() => navigateAsset()}
        onVideoStarted={handleVideoStarted}
        playOriginalVideo={isPlayingOriginalVideo}
      />
    {/if}

    {#if showActivityStatus}
      <div class="absolute inset-e-0 bottom-0 me-8 mb-20">
        <ActivityStatus numberOfComments={activityManager.commentCount} />
      </div>
    {/if}

    {#if showOcrButton}
      <div class="absolute inset-e-0 bottom-0 me-6 mb-6 drop-shadow-[0_0_1px_rgba(0,0,0,0.4)]">
        <OcrButton />
      </div>
    {/if}

    {#if $slideshowState !== SlideshowState.None}
      <SlideshowMetadataOverlay {asset} />
    {/if}
  </div>

  {#if $slideshowState === SlideshowState.None && showNavigation && !assetViewerManager.isShowEditor && !assetViewerManager.isFaceEditMode && (canNext ?? !!nextAsset)}
    <div
      class="col-span-1 col-start-4 row-span-full row-start-1 my-auto justify-self-end"
      style:margin-inline-end={showPhotoAiPanel ? 'var(--photo-ai-panel-width)' : undefined}
    >
      <NextAssetAction onNextAsset={() => navigateAsset('next')} />
    </div>
  {/if}

  {#if showDetailPanel || assetViewerManager.isShowEditor}
    <div
      transition:fly={{ duration: 150 }}
      data-testid="detail-panel"
      class={[
        'row-span-4 row-start-1 overflow-y-auto bg-light transition-all dark:border-l dark:border-s-immich-dark-gray',
        showDetailPanel ? 'w-[min(100vw,clamp(360px,26vw,400px))]' : 'w-100',
      ]}
      translate="yes"
    >
      {#if showDetailPanel}
        <DetailPanel
          {asset}
          currentAlbum={album}
          {review}
          {photoExif}
          bind:tab={detailTab}
          onVersions={showVersions ? openVersions : undefined}
          {versionsOpen}
        />
      {:else if assetViewerManager.isShowEditor}
        <EditorPanel {asset} onClose={closeEditor} />
      {/if}
    </div>
  {/if}

  {#if stack && versionAssets.length > 0 && withStacked && !showTree && !assetViewerManager.isShowEditor && $slideshowState === SlideshowState.None}
    {const stackedAssets = $derived(versionAssets)}
    <div
      id="stack-slideshow"
      data-testid="stack-slideshow"
      class="absolute bottom-0 col-span-4 col-start-1 w-fit max-w-full rounded-t-xl bg-black/70 px-2 pt-2 text-white"
    >
      <div class="flex items-center justify-center gap-2 px-1 pb-1 text-xs">
        <span class="shrink-0 font-semibold"
          >{$t(verified ? 'scene_ui.version_title' : 'scene_ui.group_title')} · {stackedAssets.length}</span
        >
        {#if canPick && canReadMetadata}<button
            type="button"
            data-testid="open-versions"
            class="shrink-0 rounded-full bg-white/15 px-3 py-1 font-medium hover:bg-white/30"
            onclick={openVersions}>{$t('version_picker.versions')} · {$t('version_picker.picker')} ↗</button
          >{/if}
        <span class="truncate text-white/80" title={asset.originalFileName}>{asset.originalFileName}</span>
      </div>
      <div class="no-wrap horizontal-scrollbar relative flex flex-row overflow-x-auto overflow-y-hidden">
        {#each stackedAssets as stackedAsset (stackedAsset.id)}
          <div
            class={['relative inline-block px-1 pb-2 transition-all']}
            style:bottom={stackedAsset.id === asset.id ? '0' : '-10px'}
          >
            <Thumbnail
              imageClass={stackedAsset.id === asset.id ? 'border-2 border-white' : 'brightness-70'}
              brokenAssetClass="text-xs"
              asset={toTimelineAsset(stackedAsset)}
              onContextMenu={(event, version) => {
                const locate = timelineAction($t, version);
                if (locate.$if()) void showPhotoMenu(event, [locate], $t('actions'));
              }}
              onClick={() => selectVersion(stackedAsset)}
              onMouseEvent={({ isMouseOver }) => handleStackedAssetMouseEvent(isMouseOver, stackedAsset)}
              readonly
              thumbnailSize={stackedAsset.id === asset.id ? stackSelectedThumbnailSize : stackThumbnailSize}
              showStackedIcon={false}
              disableLinkMouseOver
            />

            <div class="max-w-16 truncate text-center text-xs" title={stackedAsset.originalFileName}>
              {stackedAsset.originalFileName.match(/\.([a-zA-Z0-9]{1,8})$/)?.[1]?.toUpperCase() ??
                stackedAsset.originalFileName}
            </div>
            {#if stackedAsset.id === asset.id}
              <div class="flex w-full place-content-center place-items-center">
                <div class="mt-0.5 flex size-2 rounded-full bg-white"></div>
              </div>
            {/if}
          </div>
        {/each}
      </div>
    </div>
  {/if}

  {#if showActivityPanel && album}
    <div
      transition:fly={{ duration: 150 }}
      id="activity-panel"
      class="row-span-5 row-start-1 w-90 overflow-y-auto transition-all md:w-115 dark:border-l dark:border-s-immich-dark-gray"
      translate="yes"
    >
      <ActivityViewer
        disabled={!album.isActivityEnabled}
        albumUsers={album.albumUsers}
        albumId={album.id}
        assetId={asset.id}
      />
    </div>
  {/if}
  {#if showPhotoAiPanel}
    <PhotoAiPanel
      assetId={asset.id}
      fileName={asset.originalFileName}
      reviewQuote={reviewDraft?.assetId === asset.id ? reviewDraft.quote : undefined}
      {canOpenWorkbench}
      onClose={() => (isPhotoAiOpen = false)}
    />
  {/if}
</section>

<style>
  #immich-asset-viewer {
    --photo-ai-panel-width: min(420px, 42vw);
    contain: layout;
  }

  @media (max-width: 700px) {
    #immich-asset-viewer {
      --photo-ai-panel-width: min(420px, 90vw);
    }
  }

  .version-drawer {
    width: min(85vw, clamp(272px, 22vw, 344px));
  }
  @media (min-width: 960px) {
    #immich-asset-viewer.tree-open {
      padding-inline-start: clamp(272px, 22vw, 344px);
    }
  }
  .horizontal-scrollbar::-webkit-scrollbar {
    width: 8px;
    height: 10px;
  }

  /* Track */
  .horizontal-scrollbar::-webkit-scrollbar-track {
    background: #000000;
    border-radius: 16px;
  }

  /* Handle */
  .horizontal-scrollbar::-webkit-scrollbar-thumb {
    background: rgba(159, 159, 159, 0.408);
    border-radius: 16px;
  }

  /* Handle on hover */
  .horizontal-scrollbar::-webkit-scrollbar-thumb:hover {
    background: #adcbfa;
    border-radius: 16px;
  }
</style>
