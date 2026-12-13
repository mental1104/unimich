import AlbumGroupModal from '#lib/modals/AlbumGroupModal.svelte';
import { getAlbumCategoriesQuery } from '#lib/queries/album-category.query.ts';
import { getAllAlbumsQuery } from '#lib/queries/album.query.ts';
import { queryClient } from '#lib/queries/client.ts';
import { getSearchCatalogQuery } from '#lib/queries/search-preset.query.ts';
import { isAlbumEditor } from '#lib/services/album.service.ts';
import { smartEntries } from '#lib/utils/album-directory.ts';
import { handleError } from '#lib/utils/handle-error.ts';
import type { AlbumResponseDto } from '@immich/sdk';
import { menuManager, modalManager, type ActionItem } from '@immich/ui';
import { mdiFolderMoveOutline, mdiRenameOutline, mdiTrashCanOutline } from '@mdi/js';
import type { MessageFormatter } from 'svelte-i18n';

export type GroupTarget =
  | { action: 'create'; category: string }
  | { action: 'rename' | 'delete' | 'move'; name: string }
  | { action: 'album'; id: string };

// 始终读取完整目录，搜索和所有权筛选不能把整组操作缩小成当前屏幕上的几张卡片。
export async function manageAlbumGroup($t: MessageFormatter, target: GroupTarget) {
  try {
    const [regular, catalog, directory] = await Promise.all([
      queryClient.fetchQuery({ ...getAllAlbumsQuery(), staleTime: 0 }),
      queryClient.fetchQuery(getSearchCatalogQuery()),
      queryClient.fetchQuery(getAlbumCategoriesQuery()),
    ]);
    const albums = [...regular, ...smartEntries(catalog)];
    const members =
      target.action === 'create'
        ? []
        : albums.filter((item) =>
            target.action === 'album' ? item.id === target.id : item.customGroupName?.trim() === target.name,
          );
    const folderNames = catalog.folders.map((item) => item.name.trim());
    if (
      target.action !== 'create' &&
      members.length === 0 &&
      (target.action === 'album' || !folderNames.includes(target.name))
    )
      throw new Error('Album group changed');
    const names = [...new Set([...albums.map((item) => item.customGroupName?.trim() || ''), ...folderNames])];
    return await modalManager.show(AlbumGroupModal, { target, members, names, directory, folders: catalog.folders });
  } catch (error) {
    handleError(error, $t('error_loading_albums'));
  }
}

export function moveAlbumAction($t: MessageFormatter, album: AlbumResponseDto | string): ActionItem {
  return {
    title: $t('album_move_category'),
    icon: mdiFolderMoveOutline,
    $if: () => typeof album === 'string' || isAlbumEditor(album),
    onAction: async () => {
      await manageAlbumGroup($t, { action: 'album', id: typeof album === 'string' ? 'smart:' + album : album.id });
    },
  };
}

export function showGroupMenu(
  event: MouseEvent,
  $t: MessageFormatter,
  name: string,
  done: (result: { group: string | null; category: string }) => void,
) {
  if (!name) return;
  event.preventDefault();
  event.stopPropagation();
  const run = async (action: 'rename' | 'delete' | 'move') => {
    const result = await manageAlbumGroup($t, { action, name });
    if (result) done(result);
  };
  void menuManager.show({
    target: event.currentTarget as HTMLElement,
    items: [
      { title: $t('rename'), icon: mdiRenameOutline, onAction: () => run('rename') },
      { title: $t('album_move_category'), icon: mdiFolderMoveOutline, onAction: () => run('move') },
      { title: $t('delete'), icon: mdiTrashCanOutline, onAction: () => run('delete') },
    ],
  });
}
