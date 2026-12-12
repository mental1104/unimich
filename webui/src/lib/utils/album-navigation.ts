import { Route } from '#lib/route.ts';

/** 在两类相簿详情和目录间只传递分组条件，详情 ID 和其他查询参数不回流。 */
export function withAlbumScope(target: string, from: { searchParams: Pick<URLSearchParams, 'get'> }) {
  const scope = new URLSearchParams();
  for (const key of ['category', 'folderId', 'group']) {
    const value = from.searchParams.get(key);
    if (value !== null) scope.set(key, value);
  }
  return scope.toString() === '' ? target : target + (target.includes('?') ? '&' : '?') + scope;
}

export function albumScope(category: string | null, group: string | null, folderId?: string) {
  const params = new URLSearchParams();
  if (category !== null) params.set('category', category || 'default');
  if (group === '') params.set('folderId', 'ungrouped');
  else if (folderId) params.set('folderId', folderId);
  else if (group) params.set('group', group);
  return Route.albums() + (params.toString() === '' ? '' : '?' + params);
}
