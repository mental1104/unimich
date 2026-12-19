import type { SearchPresetConditions } from '#lib/utils/search-presets.ts';
import { getBaseUrl } from '@immich/sdk';
import { queryOptions } from '@tanstack/svelte-query';

export type Draft = {
  name: string;
  tagId: string;
  conditions: SearchPresetConditions;
  history: boolean;
  autoTag?: boolean;
  exclusive?: boolean;
};
export type Rule = Draft & {
  dagNode?: 'enrichment';
  id: string;
  enabled: boolean;
  checked: string | null;
  failures: number;
  matches: number;
  tagged: number;
  created: string;
};
export type Preview = { count: number; existing: number; samples: string[]; revision: string };
export type RuleProgress = { total: number; enabled: number; failed: number; due: number; last: string | null };

async function request<T>(path: string, init: RequestInit = {}): Promise<T> {
  const response = await fetch(getBaseUrl() + path, { credentials: 'include', cache: 'no-store', ...init });
  if (!response.ok)
    throw new Error(
      response.status === 409
        ? '规则重名或匹配结果已变化，请检查名称并重新预览。'
        : response.status === 400
          ? '请检查条件和目标标签。'
          : '操作失败，请稍后重试。',
    );
  return response.status === 204 ? (undefined as T) : response.json();
}
const base = '/fork/tag-rules';
export const getRulesQuery = () =>
  queryOptions({
    queryKey: ['tag-rules'],
    queryFn: ({ signal }) => request<Rule[]>(base, { signal }),
    gcTime: 0,
    retry: false,
    refetchInterval: 15_000,
  });
export const getRuleProgressQuery = () =>
  queryOptions({
    queryKey: ['tag-rule-progress'],
    queryFn: ({ signal }) => request<RuleProgress>('/admin' + base, { signal }),
    retry: false,
  });
export const submitRule = (draft: Draft, preview?: string) =>
  request<Preview>(base + (preview ? '' : '/preview'), {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ ...draft, preview }),
  });
export const changeRule = (id: string, action: 'pause' | 'resume' | 'retry' | 'delete') =>
  request<void>(base + '/' + id + (action === 'delete' ? '' : '/' + action), {
    method: action === 'delete' ? 'DELETE' : 'POST',
  });
export const ruleMatches = (id: string, after = '', pending = false) =>
  request<string[]>(base + '/' + id + '/matches?after=' + encodeURIComponent(after) + (pending ? '&pending=true' : ''));
