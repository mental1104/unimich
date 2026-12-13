<script lang="ts">
  import Portal from '#lib/elements/Portal.svelte';
  import { assetCacheManager } from '#lib/managers/AssetCacheManager.svelte.ts';
  import { assetMultiSelectManager } from '#lib/managers/asset-multi-select-manager.svelte.ts';
  import { authManager } from '#lib/managers/auth-manager.svelte.ts';
  import type { TimelineAsset } from '#lib/managers/timeline-manager/types.ts';
  import {
    getAssetBulkContextMenuActions,
    getAssetContextMenuActions,
  } from '#lib/services/asset-context-menu.service.ts';
  import { deleteAssets, type OnDelete, type OnUndoDelete } from '#lib/utils/actions.ts';
  import { handleError } from '#lib/utils/handle-error.ts';
  import type { AlbumResponseDto } from '@immich/sdk';
  import { menuManager } from '@immich/ui';
  import { onDestroy } from 'svelte';
  import { t } from 'svelte-i18n';

  /** 时间线与图库共用的右键入口；album只表示当前相簿，不推断其他相簿归属。 */
  interface Props {
    onAssetDelete: OnDelete;
    onUndoDelete?: OnUndoDelete | undefined;
    album?: AlbumResponseDto;
    onSetCover?: (assetId: string) => Promise<void>;
    onSetPortrait?: (assetId: string) => Promise<void>;
  }
  let { album, onSetCover, onSetPortrait, onAssetDelete, onUndoDelete }: Props = $props();

  // 只移入回收站，成功后仅移除本次命中的选择，保留右键目标之外的勾选。
  const onTrash = (assets: TimelineAsset[]) =>
    deleteAssets(
      false,
      (ids) => {
        for (const id of ids) assetMultiSelectManager.removeAssetFromMultiselectGroup(id);
        if (assetMultiSelectManager.assets.length === 0) assetMultiSelectManager.clear();
        onAssetDelete(ids);
      },
      assets,
      onUndoDelete,
    );
  let anchor: HTMLDivElement | undefined = $state();
  let pending: AbortController | undefined;

  // 从加载照片到菜单关闭，Escape 只应取消本次菜单操作。
  export function isActive() {
    return pending !== undefined;
  }

  // 离开页面或进入专用选择器后，尚未完成的读取不能再弹出旧照片菜单。
  onDestroy(() => pending?.abort());

  /**
  在鼠标位置打开菜单；命中多选集合时操作整组，其他情况操作单张，不改变既有选择。
  @param event 当前缩略图的contextmenu事件；触摸长按保留原行为。
  @param asset 右键命中的单张时间线资产快照。
  @returns 菜单关闭或读取被取消时完成；读取失败显示现有错误提示。
  */
  export async function show(event: MouseEvent, asset: TimelineAsset): Promise<void> {
    if (
      !anchor ||
      !authManager.authenticated ||
      authManager.isSharedLink ||
      (event instanceof PointerEvent && event.pointerType === 'touch')
    )
      return;
    event.preventDefault();
    event.stopPropagation();
    pending?.abort();
    const request = new AbortController();
    pending = request;
    const rect = (event.currentTarget as HTMLElement).getBoundingClientRect();
    const x = event.clientX || rect.left;
    const y = event.clientY || rect.top;
    // 读取期间点别处、滚动或按Escape就取消展示，避免慢请求稍后重新打开菜单。
    const cancel = () => request.abort();
    document.addEventListener('pointerdown', cancel, { capture: true, signal: request.signal });
    // 只响应用户滚动手势；缩略图获得焦点导致的自动滚动不能取消这次右键。
    document.addEventListener('wheel', cancel, { capture: true, passive: true, signal: request.signal });
    document.addEventListener(
      'keydown',
      (event) => {
        if (event.key === 'Escape') cancel();
      },
      { signal: request.signal },
    );
    try {
      const bulk = assetMultiSelectManager.assets.length > 1 && assetMultiSelectManager.hasSelectedAsset(asset.id);
      // 批量只使用当前选择快照；单张继续读取完整资产以沿用现有权限和菜单。
      const items = bulk
        ? getAssetBulkContextMenuActions($t, onTrash, album)
        : getAssetContextMenuActions(
            $t,
            await assetCacheManager.getAsset({ id: asset.id }),
            onTrash,
            album,
            onSetPortrait,
            onSetCover,
          );
      if (request.signal.aborted || !anchor.isConnected) return;
      request.abort();
      if (items.length === 0) return;
      anchor.style.left = `${x}px`;
      anchor.style.top = `${y}px`;
      await menuManager.show({ target: anchor, items, 'aria-label': $t('actions') });
    } catch (error) {
      if (!request.signal.aborted) handleError(error, $t('error_retrieving_asset_information'));
    } finally {
      request.abort();
      if (pending === request) pending = undefined;
    }
  }
</script>

<Portal><div bind:this={anchor} class="pointer-events-none fixed size-0"></div></Portal>
