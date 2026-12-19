import { authManager } from '#lib/managers/auth-manager.svelte.ts';
import { queryClient } from '#lib/queries/client.ts';
import { getBaseUrl } from '@immich/sdk';
import { createQuery } from '@tanstack/svelte-query';

type Values = Record<string, string>;
function endpoint(user: string) {
  return getBaseUrl() + '/fork/browse-preferences/smart-hidden?userId=' + encodeURIComponent(user);
}

// 仅用于目录展示，整理、规则管理和分享仍读取完整目录。
export function smartVisibility() {
  return createQuery(
    () => {
      const user = authManager.authenticated && !authManager.isSharedLink ? authManager.user.id : '';
      return {
        queryKey: ['smart-hidden', user],
        enabled: Boolean(user),
        retry: false,
        staleTime: 10_000,
        gcTime: 0,
        queryFn: async ({ signal }): Promise<Values> => {
          const response = await fetch(endpoint(user), {
            credentials: 'include',
            signal: AbortSignal.any([signal, AbortSignal.timeout(5000)]),
          });
          if (!response.ok) throw new Error('Cannot read smart album visibility');
          return (await response.json()) ?? {};
        },
      };
    },
    () => queryClient,
  );
}

export async function setSmartHidden(ids: string[], hidden: boolean) {
  const user = authManager.user.id;
  const queryKey = ['smart-hidden', user];
  const patch = Object.fromEntries(ids.map((id) => [id, String(hidden)]));
  const response = await fetch(endpoint(user), {
    method: 'PATCH',
    credentials: 'include',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(patch),
  });
  if (!response.ok) throw new Error('Cannot save smart album visibility');
  await queryClient.cancelQueries({ queryKey });
  queryClient.setQueryData<Values>(queryKey, (previous) => ({ ...previous, ...patch }));
}
