import {
  getBaseUrl,
  type AlbumResponseDto,
  type AssetResponseDto,
  type MetadataSearchDto,
  type SmartSearchDto,
} from '@immich/sdk';

type Terms = MetadataSearchDto & Pick<SmartSearchDto, 'query' | 'queryAssetId' | 'language'>;
export class UnifiedSearchError extends Error {
  constructor(readonly status: number) {
    super(`Unified search failed: ${status}`);
    this.name = 'UnifiedSearchError';
  }
}

export type UnifiedResponse = {
  speech?: Record<string, SpeechMatches>;
  concepts?: string[];
  unindexed?: string[];
  candidates?: boolean;
  albums: { items: AlbumResponseDto[] };
  assets: { items: AssetResponseDto[]; nextCursor?: string | null };
  phase: 'text' | 'semantic';
  semanticStatus: 'pending' | 'ready' | 'disabled' | 'failed';
};

// 旧URL和已保存规则中的文字模式统一为文字查询；数值、日期和其他筛选原样保留。
export function unifiedTextQuery(terms: Terms): Terms | undefined {
  if (terms.queryAssetId) return;
  const result = { ...terms, ...(terms.filter && { filter: { ...terms.filter } }) };
  let text = result.query;
  for (const key of ['description', 'originalFileName', 'originalPath', 'ocr'] as const) {
    const legacy = (result as Record<string, unknown>)[key];
    if (typeof legacy === 'string' && legacy.trim()) {
      if (text && text.trim() !== legacy.trim()) throw new Error('Multiple distinct legacy text queries');
      text ??= legacy;
      delete (result as Record<string, unknown>)[key];
    }
    const condition = result.filter?.[key] as { like?: string; matches?: string } | undefined;
    const value = key === 'ocr' ? condition?.matches : condition?.like;
    if (!value || (text && text.trim() !== value.trim())) continue;
    {
      text ??= value;
      const rest = { ...condition };
      if (key === 'ocr') delete rest.matches;
      else delete rest.like;
      if (Object.keys(rest).length > 0) (result.filter as Record<string, unknown>)[key] = rest;
      else delete result.filter?.[key];
    }
  }
  if (!text?.trim()) return;
  delete result.page;
  delete result.cursor;
  return { ...result, query: text.trim(), size: 100 };
}

// 自定义Fork端点不改官方SDK契约；所有请求可取消，游标只在当前搜索实例中使用。
export async function fetchUnifiedSearch(
  terms: Terms,
  cursor: string | undefined,
  signal: AbortSignal,
  retrySemantic = false,
  candidates = false,
): Promise<UnifiedResponse> {
  const response = await fetch(`${getBaseUrl()}/fork/search/unified`, {
    method: 'POST',
    credentials: 'include',
    signal,
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ ...terms, unifiedCursor: cursor, retrySemantic, candidates }),
  });
  if (!response.ok) throw new UnifiedSearchError(response.status);
  return response.json();
}

// 离开搜索时释放临时结果；网络失败由TTL兜底，不影响已显示照片。
export async function cancelUnifiedSearch(cursor: string): Promise<void> {
  await fetch(`${getBaseUrl()}/fork/search/unified`, {
    method: 'DELETE',
    credentials: 'include',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ unifiedCursor: cursor }),
    signal: AbortSignal.timeout(1000),
  });
}

export async function semanticFeedback(assetId: string, term: string, action: string) {
  const response = await fetch(getBaseUrl() + '/fork/search/feedback', {
    method: 'PUT',
    credentials: 'include',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ assetId, term, action }),
  });
  if (!response.ok) throw new UnifiedSearchError(response.status);
}

export type SpeechMatches = {
  total: number;
  cues: { ordinal: number; startMs: number; endMs: number; text: string }[];
};
export async function fetchSpeechMatches(id: string, terms: Terms, after: number): Promise<SpeechMatches> {
  const response = await fetch(getBaseUrl() + '/fork/search/transcript/' + encodeURIComponent(id) + '?after=' + after, {
    method: 'POST',
    credentials: 'include',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(terms),
  });
  if (!response.ok) throw new UnifiedSearchError(response.status);
  return response.json();
}
