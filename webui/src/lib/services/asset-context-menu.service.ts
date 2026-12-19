import { assetMultiSelectManager } from '#lib/managers/asset-multi-select-manager.svelte.ts';
import { authManager } from '#lib/managers/auth-manager.svelte.ts';
import { featureFlagsManager } from '#lib/managers/feature-flags-manager.svelte.ts';
import type { TimelineAsset } from '#lib/managers/timeline-manager/types.ts';
import { getAlbumAssetActions, isAlbumEditor } from '#lib/services/album.service.ts';
import { getAssetActions, getAssetBulkActions, toggleFavoriteAssets } from '#lib/services/asset.service.ts';
import { downloadArchive } from '#lib/utils/asset-utils.ts';
import { navigate } from '#lib/utils/navigation.ts';
import { toTimelineAsset } from '#lib/utils/timeline-util.ts';
import { AssetTypeEnum, AssetVisibility, type AlbumResponseDto, type AssetResponseDto } from '@immich/sdk';
import { menuManager, type ActionItem } from '@immich/ui';
import {
  mdiAccountBoxOutline,
  mdiDeleteOutline,
  mdiDownload,
  mdiHeart,
  mdiHeartOutline,
  mdiImageOutline,
  mdiStarOutline,
} from '@mdi/js';
import type { MessageFormatter } from 'svelte-i18n';

export type AssetMenuItem =
  | ActionItem
  | {
      title: string;
      icon: string;
      $if: () => boolean;
      assetIds: string[];
      currentRating?: number | null;
      isCurrent?: () => boolean;
    };

type TrashAction = (assets: TimelineAsset[]) => Promise<void>;

function trashItem($t: MessageFormatter, assets: TimelineAsset[], onTrash: TrashAction): ActionItem {
  return {
    title: $t('control_bottom_app_bar_trash_from_immich'),
    icon: mdiDeleteOutline,
    $if: () => featureFlagsManager.value.trash && assets.every((asset) => asset.ownerId === authManager.user.id),
    onAction: () => onTrash(assets),
  };
}

/**
为时间线中右键点中的单张资产生成菜单，不读取或修改全局多选集合。
@param $t 当前语言的格式化器。
@param asset 通过权限检查读取的完整单张资产，不能用叠放成员或已选集合替换。
@param onTrash 将命中资产移入回收站。
@param album 当前相簿；首页省略，只有相簿编辑者可设置其封面。
@param onSetCover 智能相簿详情页提供，使用右键命中的单张资产设置封面。
@param onSetPortrait 仅人物详情页提供，使用右键命中的照片设置当前人物头像。
@returns 当前账号可执行的单张操作；未登录、分享链接、锁定或已删除资产返回空数组。
*/
export function getAssetContextMenuActions(
  $t: MessageFormatter,
  asset: AssetResponseDto,
  onTrash: TrashAction,
  album?: AlbumResponseDto,
  onSetPortrait?: (assetId: string) => Promise<void>,
  onSetCover?: (assetId: string) => Promise<void>,
): AssetMenuItem[] {
  if (
    !authManager.authenticated ||
    authManager.isSharedLink ||
    asset.isTrashed ||
    asset.visibility === AssetVisibility.Locked
  ) {
    return [];
  }
  const actions = getAssetActions($t, asset, album);
  const items: AssetMenuItem[] = [
    {
      title: $t('open'),
      icon: mdiImageOutline,
      onAction: () => navigate({ targetRoute: 'current', assetId: asset.id }),
    },
    actions.ViewInTimeline,
  ];
  if (onSetPortrait && asset.type === AssetTypeEnum.Image && !asset.isOffline) {
    items.push({
      title: $t('set_as_featured_photo'),
      icon: mdiAccountBoxOutline,
      onAction: () => onSetPortrait(asset.id),
    });
  }
  if (album && isAlbumEditor(album)) {
    items.push(getAlbumAssetActions($t, album, asset).SetCover);
  } else if (!album && onSetCover) {
    items.push({ title: $t('set_as_album_cover'), icon: mdiImageOutline, onAction: () => onSetCover(asset.id) });
  }
  items.push(
    actions.Favorite,
    actions.Unfavorite,
    {
      title: $t('rate_asset'),
      icon: mdiStarOutline,
      // 评分展示偏好只控制信息面板；右键明确编辑评分不应受该显示开关影响。
      $if: () => asset.ownerId === authManager.user.id,
      assetIds: [asset.id],
      currentRating: asset.exifInfo?.rating ?? null,
    },
    actions.AddToAlbum,
    actions.Download,
    actions.Share,
    {
      ...actions.Tag,
      // 右键显式添加标签不受侧栏/标签展示偏好限制，仍要求照片归当前账号所有。
      $if: () => asset.ownerId === authManager.user.id,
    },
    actions.RemoveFromAlbum,
    trashItem($t, [toTimelineAsset(asset)], onTrash),
  );
  return items.filter((item) => item.$if?.() ?? true);
}

/**
为当前多选集合生成批量菜单，复用已有批量权限和操作，不添加设置相簿封面等单张动作。
@param $t 当前语言格式化器。
@param onTrash 将选中资产移入回收站。
@param album 当前相簿；省略时不显示移出相簿操作。
@returns 绑定当前选择快照的可用批量动作；共享链接、未登录、锁定和垃圾箱场景返回空数组。
*/
export function getAssetBulkContextMenuActions(
  $t: MessageFormatter,
  onTrash: TrashAction,
  album?: AlbumResponseDto,
): AssetMenuItem[] {
  const selected = [...assetMultiSelectManager.assets];
  if (
    !authManager.authenticated ||
    authManager.isSharedLink ||
    selected.length < 2 ||
    selected.some((asset) => asset.isTrashed || asset.visibility === AssetVisibility.Locked)
  )
    return [];
  const ids = selected.map((asset) => asset.id);
  const signature = [...ids].sort().join(',');
  const allOwned = selected.every((asset) => asset.ownerId === authManager.user.id);
  const allFavorite = selected.every((asset) => asset.isFavorite);
  const actions = getAssetBulkActions($t, album);
  const items: AssetMenuItem[] = [
    {
      title: $t(allFavorite ? 'unfavorite' : 'to_favorite'),
      icon: allFavorite ? mdiHeart : mdiHeartOutline,
      $if: () => allOwned,
      onAction: () => toggleFavoriteAssets(selected, !allFavorite),
    },
    {
      title: $t('rate_asset'),
      icon: mdiStarOutline,
      $if: () => allOwned,
      assetIds: ids,
    },
    actions.AddToAlbum,
    { title: $t('download'), icon: mdiDownload, onAction: () => downloadArchive('immich', { assetIds: ids }) },
    actions.CreateSharedLink,
    { ...actions.Tag, title: $t('add_tag'), $if: () => allOwned },
    actions.Archive,
    actions.Unarchive,
    actions.RemoveFromAlbum,
    trashItem($t, selected, onTrash),
  ];
  // 子菜单和普通动作在提交时都要核对打开菜单时的选择快照。
  const isCurrent = () =>
    assetMultiSelectManager.assets
      .map((asset) => asset.id)
      .sort()
      .join(',') === signature;
  return items
    .filter((item) => item.$if?.() ?? true)
    .map((item): AssetMenuItem => {
      if ('assetIds' in item) return { ...item, isCurrent };
      return {
        ...item,
        onAction: (event) => {
          if (isCurrent()) return item.onAction(event);
        },
      };
    });
}

export async function showPhotoMenu(event: MouseEvent, items: ActionItem[], label: string) {
  if (event.type === 'contextmenu' && event instanceof PointerEvent && event.pointerType === 'touch') return;
  event.preventDefault();
  event.stopPropagation();
  const anchor = document.createElement('span');
  anchor.className = 'pointer-events-none fixed size-0';
  anchor.style.left = event.clientX + 'px';
  anchor.style.top = event.clientY + 'px';
  document.body.append(anchor);
  try {
    await menuManager.show({ target: anchor, items, 'aria-label': label });
  } finally {
    anchor.remove();
  }
}
