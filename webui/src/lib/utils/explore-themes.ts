import type { AlbumResponseDto } from '@immich/sdk';

// 仅识别这批带快照说明的固定主题，避免同名个人相册或后建的分组自动进入探索。
const themes = ['山川与雪山', '江河湖海', '城市夜色', '建筑与古迹', '花草植物', '动物与飞鸟', '人像照片', '美食与餐桌'];

export function isExploreTheme(album: AlbumResponseDto) {
  return (
    album.customGroupName === '内容主题' &&
    themes.includes(album.albumName) &&
    album.description?.startsWith('2026-11-22 按画面主题自动归类') &&
    album.description.endsWith('本次快照不会自动更新。')
  );
}

export function exploreThemes(albums: AlbumResponseDto[]) {
  const snapshots = albums.filter((album) => isExploreTheme(album));
  return themes.flatMap((name) => {
    const album = snapshots.find((item) => item.albumName === name);
    return album ? [album] : [];
  });
}

export const themeGroups = [
  { id: 'all', name: 'all' },
  { id: 'night', name: '城市夜色' },
  { id: 'portrait', name: '人像照片' },
  { id: 'mountains', name: '山川' },
  { id: 'snow', name: '雪山' },
  { id: 'plants', name: '花草植物' },
  { id: 'water', name: '江河湖海' },
  { id: 'animals', name: '动物与飞鸟' },
  { id: 'architecture', name: '建筑与古迹' },
  { id: 'food', name: '美食与餐桌' },
] as const;
