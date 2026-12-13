import { authManager } from '#lib/managers/auth-manager.svelte.ts';
import { decodeRatings, encodeRatings } from '#lib/utils/browse-ratings.ts';

type Scope =
  | 'photos'
  | 'videos'
  | 'favorites'
  | 'pending'
  | 'random'
  | 'map'
  | 'albums'
  | 'people'
  | `album:${string}`
  | `person:${string}`;
type Option = 'sort' | 'ratings' | 'media' | 'favorites' | 'sceneStacks' | 'albumFilter' | 'flat' | 'hideNames';

// 在首次请求之前读取，仅在用户操作时写入，避免链接参数或临时选择模式覆盖偏好。
export function browsePreferences(scope: Scope) {
  const prefix = authManager.authenticated ? `immich.browse.${authManager.user.id}.${scope}.` : undefined;
  function read(option: Option) {
    try {
      if (!prefix) return null;
      const value = localStorage.getItem(prefix + option);
      return value ?? (option === 'sceneStacks' ? localStorage.getItem('immich.scene-stacks') : null);
    } catch {
      return null;
    }
  }

  function save(option: Option, value: string) {
    try {
      if (prefix) localStorage.setItem(prefix + option, value);
    } catch {
      // 禁用存储或配额已满时仍允许本次切换。
    }
  }

  return {
    read,
    save,
    ratings: (override?: string | null) => decodeRatings(override ?? read('ratings')),
    saveRatings(next: (number | null)[]) {
      save('ratings', next.length > 0 ? encodeRatings(next) : 'all');
      return next;
    },
  };
}
