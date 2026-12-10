import { getBaseUrl } from '@immich/sdk';
import { queryOptions } from '@tanstack/svelte-query';

/** 独立于官方 SDK 的 Fork 评审快照查询键。 */
export const mediaAiReviewKey = 'media-ai-review';

/** 读索引的实体种类，与 Fork 端点的可分页分类对应。 */
export type MediaAiCatalogProfile = 'photo' | 'video' | 'group';

/** 三项照片评分可单独排序，互不混合。 */
export type MediaAiCatalogSort = 'technical' | 'aesthetic' | 'keeper';

/** 列表只读取评分投影和组摘要，不包含模型证据正文。 */
export interface MediaAiCatalogPage {
  capturedAt: string;
  revision: string;
  scoreSorting?: boolean;
  videoFiltering?: boolean;
  nextBefore: number | null;
  items: {
    id: string;
    at: string;
    summary: string | null;
    technical: number | null;
    aesthetic: number | null;
    keeper: number | null;
    relation: string | null;
    accepted: 0 | 1 | null;
    members: number | null;
  }[];
}

/** 一个分数及其可回看证据，分数为空时保留解释。 */
export interface MediaAiDimension {
  score: number | null;
  reason: string;
  evidence: string[];
  issues: string[];
  suggestions: string[];
}

/** 按分类读取的完整评审。照片、视频和分组各保留原始证据字段。 */
export type MediaAiCatalogDetail =
  | {
      kind: 'review';
      profile: 'photo';
      id: string;
      summary: string;
      result: {
        observations: string[];
        inferences: string[];
        technical: MediaAiDimension;
        aesthetic: MediaAiDimension;
        keeper: MediaAiDimension;
        focus: MediaAiDimension;
        composition: MediaAiDimension;
        exposure: MediaAiDimension;
        lightColor: MediaAiDimension;
        editing: { crop: string; tonalRecovery: string; color: string; localAdjustments: string[] };
      };
    }
  | {
      kind: 'review';
      profile: 'video';
      id: string;
      summary: string;
      result: {
        observations: string[];
        inferences: string[];
        segments: {
          index: number;
          action: string;
          motion: string;
          editingValue: MediaAiDimension;
          highlightFrameIndices: number[];
        }[];
      };
      inputManifest: {
        segments: { startMs: number; endMs: number; frameIndices?: number[] }[];
        frames: { timestampMs: number }[];
      };
    }
  | {
      kind: 'group';
      id: string;
      relation: string;
      accepted: boolean;
      reason: string | null;
      members: {
        id: string;
        rank: number | null;
        aiRecommendation: string | null;
        selectionReason: string | null;
        comparisonEvidence: string[] | null;
        userDecision: string | null;
      }[];
    };

/** 单次读取的游标绑定索引版本；筛选键由用户选项提供。 */
interface MediaAiCatalogPageOptions {
  before?: number;
  revision?: string;
  filter?: string;
  sort?: MediaAiCatalogSort;
}

/** 查询出错时保留 HTTP 状态，界面可区分换版和暂时不可用。 */
export class MediaAiCatalogError extends Error {
  /** @param status 同源评审接口的 HTTP 状态码。 */
  constructor(readonly status: number) {
    super('Could not read media review index');
  }
}

/** @param userId 登录账号，仅用于隔离网页查询缓存。@returns 此账号分页与详情共用的缓存前缀。 */
export function mediaAiCatalogKey(userId: string) {
  return [mediaAiReviewKey, userId, 'catalog'] as const;
}

/**
@param pathname 相对 Fork API 的只读路由。
@param params 版本或游标等可选查询参数，空值不发送。
@param signal 切页、切分类或离开时取消当前读取。
@returns 已有索引的 JSON；404 表示未配置索引或详情已不存在。
*/
async function readMediaAiCatalog<T>(
  pathname: string,
  params: Record<string, string | number | undefined>,
  signal: AbortSignal,
): Promise<T | null> {
  const search = new URLSearchParams();
  for (const [key, value] of Object.entries(params)) if (value !== undefined) search.set(key, String(value));
  const response = await fetch(`${getBaseUrl()}/fork/media-ai-review/catalog/${pathname}?${search}`, {
    signal,
  });
  if (response.status === 404) return null;
  if (!response.ok) throw new MediaAiCatalogError(response.status);
  return response.json();
}

/** @param userId 登录账号。@param profile 媒体分类。@param options 当前页的快照和筛选。@returns 有界列表查询。 */
export function getMediaAiCatalogQuery(
  userId: string,
  profile: MediaAiCatalogProfile,
  options: MediaAiCatalogPageOptions = {},
) {
  return queryOptions({
    queryKey: [...mediaAiCatalogKey(userId), profile, 'page', options],
    queryFn: ({ signal }) => readMediaAiCatalog<MediaAiCatalogPage>(profile, { ...options }, signal),
    gcTime: 0,
  });
}

/** @param userId 登录账号。@param profile 媒体分类。@param id 资产或组标识。@param revision 列表绑定的索引版本。@returns 单项详情查询。 */
export function getMediaAiCatalogDetailQuery(
  userId: string,
  profile: MediaAiCatalogProfile,
  id?: string,
  revision?: string,
) {
  return queryOptions({
    queryKey: [...mediaAiCatalogKey(userId), profile, 'detail', id, revision],
    queryFn: ({ signal }) =>
      readMediaAiCatalog<MediaAiCatalogDetail>(`${profile}/${encodeURIComponent(id!)}`, { revision }, signal),
    enabled: id !== undefined,
    gcTime: 0,
  });
}

/** @returns 复用当前 Immich 实例 API 地址的私有快照地址。 */
export function mediaAiReviewSnapshotUrl() {
  return `${getBaseUrl()}/fork/media-ai-review/snapshot`;
}

/** @param userId 当前登录用户，防止切换账号后复用上一个账号的可用状态。 */
export function getMediaAiReviewQuery(userId: string) {
  return queryOptions({
    queryKey: [mediaAiReviewKey, userId],
    // 与网页使用同一个登录会话；接口未部署时安全地显示未配置状态。
    queryFn: async ({ signal }): Promise<boolean> => {
      const response = await fetch(`${getBaseUrl()}/fork/media-ai-review/available`, {
        signal,
      });
      if (response.status === 404) return false;
      if (!response.ok) throw new Error('Could not check media review snapshot');
      const body = await response.json();
      return body.available === true;
    },
    staleTime: 0,
  });
}
