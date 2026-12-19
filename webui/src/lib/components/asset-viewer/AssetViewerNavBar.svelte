<script lang="ts">
  import ActionMenuItem from '#lib/components/ActionMenuItem.svelte';
  import LoadingDots from '#lib/components/LoadingDots.svelte';
  import ArchiveAction from '#lib/components/asset-viewer/actions/ArchiveAction.svelte';
  import DeleteAction from '#lib/components/asset-viewer/actions/DeleteAction.svelte';
  import RestoreAction from '#lib/components/asset-viewer/actions/RestoreAction.svelte';
  import SetVisibilityAction from '#lib/components/asset-viewer/actions/SetVisibilityAction.svelte';
  import type { OnAction, PreAction } from '#lib/components/asset-viewer/actions/action.ts';
  import ButtonContextMenu from '#lib/components/shared-components/context-menu/ButtonContextMenu.svelte';
  import MenuOption from '#lib/components/shared-components/context-menu/MenuOption.svelte';
  import { assetViewerManager } from '#lib/managers/asset-viewer-manager.svelte.ts';
  import { authManager } from '#lib/managers/auth-manager.svelte.ts';
  import { featureFlagsManager } from '#lib/managers/feature-flags-manager.svelte.ts';
  import { languageManager } from '#lib/managers/language-manager.svelte.ts';
  import { getAlbumAssetActions } from '#lib/services/album.service.ts';
  import { getGlobalActions } from '#lib/services/app.service.ts';
  import { getAssetActions } from '#lib/services/asset.service.ts';
  import { getPersonAssetActions } from '#lib/services/person.service.ts';
  import { getStackActions } from '#lib/services/stack.service.ts';
  import { getSharedLink, withoutIcons } from '#lib/utils.ts';
  import type { OnUndoDelete } from '#lib/utils/actions.ts';
  import { toTimelineAsset } from '#lib/utils/timeline-util.ts';
  import {
    AssetTypeEnum,
    AssetVisibility,
    type AlbumResponseDto,
    type AssetResponseDto,
    type PersonResponseDto,
    type StackResponseDto,
  } from '@immich/sdk';
  import { ActionButton, CommandPaletteDefaultProvider, Icon, IconButton, Tooltip, type ActionItem } from '@immich/ui';
  import {
    mdiArrowLeft,
    mdiArrowRight,
    mdiCrosshairs,
    mdiCrosshairsGps,
    mdiDeleteForeverOutline,
    mdiDeleteOutline,
    mdiDotsVertical,
    mdiGrid,
    mdiPaletteOutline,
    mdiRulerSquare,
    mdiSourceBranch,
    mdiVideoOutline,
  } from '@mdi/js';
  import { t } from 'svelte-i18n';
  import FramingDialog from './FramingDialog.svelte';
  import type { PhotoReviewSession } from './photo-review.svelte.ts';

  interface Props {
    review: PhotoReviewSession;
    asset: AssetResponseDto;
    album?: AlbumResponseDto;
    person?: PersonResponseDto | null;
    stack?: StackResponseDto;
    preAction: PreAction;
    onAction: OnAction;
    onUndoDelete?: OnUndoDelete;
    onClose?: () => void;
    isPlayingOriginalVideo: boolean;
    setPlayOriginalVideo: (value: boolean) => void;
    versionsOpen?: boolean;
    onNikon?: () => void;
    onVersions?: () => void;
    canReview: boolean;
    reviewId: string;
  }

  let {
    review,
    asset,
    album,
    person = null,
    stack,
    preAction,
    onAction,
    onUndoDelete = undefined,
    onClose,
    isPlayingOriginalVideo = false,
    setPlayOriginalVideo,
    onNikon,
    onVersions,
    versionsOpen,
    canReview,
    reviewId = $bindable(),
  }: Props = $props();

  let deletion = $state<ReturnType<typeof DeleteAction>>();
  const permanent = $derived(asset.isTrashed || !featureFlagsManager.value.trash);
  const isOwner = $derived(authManager.authenticated && asset.ownerId === authManager.user.id);
  const isLocked = $derived(asset.visibility === AssetVisibility.Locked);

  const { Cast } = $derived(getGlobalActions($t));

  const Close: ActionItem = $derived({
    title: $t('go_back'),
    icon: languageManager.rtl ? mdiArrowRight : mdiArrowLeft,
    $if: () => !!onClose && !assetViewerManager.isFaceEditMode && !assetViewerManager.isEditFacesPanelOpen,
    onAction: () => onClose?.(),
    shortcuts: [{ key: 'Escape' }],
  });

  const PlayOriginalVideo: ActionItem = $derived({
    title: isPlayingOriginalVideo ? $t('play_transcoded_video') : $t('play_original_video'),
    icon: mdiVideoOutline,
    $if: () => asset.type === AssetTypeEnum.Video,
    onAction: () => setPlayOriginalVideo(!isPlayingOriginalVideo),
  });

  const Actions = $derived(getAssetActions($t, { ...asset, stackPrimaryAssetId: stack?.primaryAssetId }, album));
  const StackActions = $derived(getStackActions($t, stack, asset));
  const sharedLink = getSharedLink();
  $effect(() => {
    if (!canReview || asset.id !== reviewId) reviewId = '';
  });
</script>

{#if reviewId && reviewId === asset.id && canReview}
  <FramingDialog id={reviewId} onclose={() => (reviewId = '')} ondetails={() => (reviewId = '')} />
{/if}

<CommandPaletteDefaultProvider name={$t('assets')} actions={withoutIcons([Close, Cast, ...Object.values(Actions)])} />

<div
  class="relative isolate flex h-16 place-items-center justify-between px-3 drop-shadow-[0_0_1px_rgba(0,0,0,0.4)] transition-transform duration-200"
>
  <div class="pointer-events-none absolute inset-x-0 top-0 -z-10 h-24 bg-black/40 mask-smoothstep-to-bottom"></div>
  <div class="dark flex max-w-[55%] shrink-0 items-center gap-1 overflow-x-auto pe-2 *:shrink-0">
    <ActionButton action={Close} />
    {#if onVersions}
      <button
        type="button"
        data-testid="viewer-versions"
        aria-expanded={versionsOpen}
        onclick={onVersions}
        class="flex h-10 cursor-pointer items-center gap-1.5 rounded-full bg-black/50 px-3 text-sm font-medium text-white hover:bg-black/70 aria-expanded:bg-primary"
      >
        <Icon icon={mdiSourceBranch} size="18" /><span class="max-sm:sr-only">{$t('version_picker.versions')}</span>
      </button>
    {/if}
    {#if onNikon}
      <button
        type="button"
        data-testid="viewer-nef"
        aria-haspopup="dialog"
        onclick={onNikon}
        class="flex h-10 cursor-pointer items-center gap-1.5 rounded-full bg-black/50 px-3 text-sm font-medium text-white hover:bg-black/70"
      >
        <Icon icon={mdiPaletteOutline} size="18" /><span class="max-sm:sr-only">{$t('nef.title')}</span>
      </button>
    {/if}
    {#if canReview && (!asset.isEdited || review.projection) && !asset.exifInfo?.projectionType}
      <button
        type="button"
        data-testid="viewer-thirds"
        aria-pressed={review.showThirds}
        title={$t('photoStudy.distances')}
        class="flex h-10 cursor-pointer items-center gap-1.5 rounded-full bg-black/50 px-3 text-sm font-medium text-white hover:bg-black/70 aria-pressed:bg-indigo-200 aria-pressed:text-indigo-950"
        onclick={() => (review.showThirds = !review.showThirds)}
      >
        <Icon icon={mdiRulerSquare} size="18" />
        <span class="max-sm:sr-only">{$t('photoStudy.compositionInfo')}</span>
      </button>
    {/if}
    {#if !review.focus.subject && (review.focus.boxes.length > 0 || review.focus.points.length > 0)}
      <IconButton
        data-testid="viewer-focus-toggle"
        icon={review.showFocus ? mdiCrosshairsGps : mdiCrosshairs}
        aria-pressed={review.showFocus}
        aria-label={$t(review.focusLabel)}
        title={$t(review.showFocus ? 'photo_review.hide_focus' : review.focusLabel)}
        color={review.showFocus ? 'primary' : 'secondary'}
        shape="round"
        variant={review.showFocus ? 'filled' : 'ghost'}
        onclick={() => (review.showFocus = !review.showFocus)}
      />
    {/if}
    {#if canReview}
      <IconButton
        icon={mdiGrid}
        aria-label={$t('composition_review.title')}
        title={$t('composition_review.title')}
        color="secondary"
        shape="round"
        variant="ghost"
        onclick={() => (reviewId = asset.id)}
      />
    {/if}
  </div>

  <div
    class="dark -m-1 flex items-center gap-2 overflow-x-auto p-1 *:shrink-0"
    data-testid="asset-viewer-navbar-actions"
  >
    {#if assetViewerManager.isImageLoading}
      <Tooltip text={$t('loading')}>
        {#snippet child({ props })}
          <div {...props} role="status" aria-label={$t('loading')}>
            <LoadingDots class="me-1" />
          </div>
        {/snippet}
      </Tooltip>
    {/if}
    {#if sharedLink}<ActionButton action={Cast} />{/if}
    {#if sharedLink}<ActionButton action={Actions.Share} />{/if}
    <ActionButton action={Actions.Offline} />
    <ActionButton action={Actions.ZoomIn} />
    <ActionButton action={Actions.ZoomOut} />
    <ActionButton action={Actions.PlayMotionPhoto} />
    <ActionButton action={Actions.StopMotionPhoto} />
    {#if sharedLink}<ActionButton action={Actions.Copy} />{/if}
    <ActionButton action={Actions.SharedLinkDownload} />

    <ActionButton action={Actions.Favorite} />
    <ActionButton action={Actions.Unfavorite} />
    <ActionButton action={Actions.Edit} />
    {#if !sharedLink}<ActionButton action={Actions.Share} />{/if}
    <ActionButton action={Actions.Info} />

    {#if isOwner}
      <DeleteAction bind:this={deletion} shortcutOnly={!sharedLink} {asset} {onAction} {preAction} {onUndoDelete} />
    {/if}

    {#if !sharedLink}
      <ButtonContextMenu direction="left" align="top-right" color="secondary" title={$t('more')} icon={mdiDotsVertical}>
        <ActionMenuItem action={Actions.Copy} /><ActionMenuItem action={Cast} />
        <ActionMenuItem action={Actions.PlaySlideshow} />

        <ActionMenuItem action={Actions.Download} />
        <ActionMenuItem action={Actions.DownloadOriginal} />

        {#if !isLocked && asset.isTrashed}
          <RestoreAction {asset} {onAction} />
        {/if}

        <ActionMenuItem action={Actions.AddToAlbum} />
        <ActionMenuItem action={Actions.RemoveFromAlbum} />

        <ActionMenuItem action={StackActions.AddUploads} />
        <ActionMenuItem action={StackActions.Unstack} />
        <ActionMenuItem action={StackActions.KeepThisDeleteOthers} />
        <ActionMenuItem action={StackActions.SetPrimaryAsset} />
        <ActionMenuItem action={StackActions.RemoveAsset} />

        {#if album}
          {const { SetCover } = $derived(getAlbumAssetActions($t, album, asset))}
          <ActionMenuItem action={SetCover} />
        {/if}
        {#if person}
          {const { SetFeaturedPhoto } = $derived(getPersonAssetActions($t, person, asset))}
          <ActionMenuItem action={SetFeaturedPhoto} />
        {/if}

        <ActionMenuItem action={Actions.SetProfilePicture} />

        {#if isOwner && !isLocked}
          <ArchiveAction {asset} {onAction} {preAction} />
        {/if}
        <ActionMenuItem action={Actions.ViewInTimeline} />
        <ActionMenuItem action={Actions.ViewSimilar} />

        {#if !asset.isTrashed && isOwner}
          <SetVisibilityAction asset={toTimelineAsset(asset)} {onAction} {preAction} />
        {/if}

        <ActionMenuItem action={PlayOriginalVideo} />

        {#if isOwner}
          <hr />
          <ActionMenuItem action={Actions.RefreshFacesJob} />
          <ActionMenuItem action={Actions.RefreshMetadataJob} />
          <ActionMenuItem action={Actions.RegenerateThumbnailJob} />
          <ActionMenuItem action={Actions.TranscodeVideoJob} />
          <hr />
          <MenuOption
            text={$t(permanent ? 'permanently_delete' : 'delete')}
            icon={permanent ? mdiDeleteForeverOutline : mdiDeleteOutline}
            textColor="text-red-700"
            onClick={() => void deletion?.trashOrDelete()}
          />
        {/if}
      </ButtonContextMenu>
    {/if}
  </div>
</div>
