import { LRUMap } from 'mnemonist';
import { createHash } from 'node:crypto';

/** 编码请求的完整作用域；保留原始文字和语言语义，不做模糊归并。 */
export interface TextEmbeddingRequest {
  modelName: string;
  language?: string;
  query: string;
}

/** 后台快照字段；不保存查询明文或照片结果，访问时间只用于恢复及有界保留。 */
export interface TextEmbeddingCacheEntry {
  cacheKey: string;
  cacheRevision: string;
  modelName: string;
  language: string | null;
  embedding: string;
  lastUsedAt: Date;
}

/** 纯内存 LRU；查询路径不访问数据库，恢复和快照由服务生命周期负责。 */
export class TextEmbeddingCache {
  private readonly entries: LRUMap<string, TextEmbeddingCacheEntry>;

  /** @param capacity 最多保留的查询数。@param revision 编码规则及模型制品的缓存世代。 */
  constructor(
    public readonly capacity: number,
    public readonly revision: string,
  ) {
    this.entries = new LRUMap(capacity);
  }

  /** @param request 编码的完整作用域。@returns 绑定模型世代、语言和原文的无歧义摘要。 */
  private key(request: TextEmbeddingRequest): string {
    return createHash('sha256')
      .update(JSON.stringify([this.revision, request.modelName, request.language ?? null, request.query]))
      .digest('hex');
  }

  /** @param request 当前作用域。@returns 命中时返回向量并更新内存访问时间，否则返回 undefined。 */
  get(request: TextEmbeddingRequest): string | undefined {
    const key = this.key(request);
    const entry = this.entries.get(key);
    if (!entry) {
      return;
    }
    this.entries.set(key, { ...entry, lastUsedAt: new Date() });
    return entry.embedding;
  }

  /** @param request 当前作用域。@param embedding 实际编码结果；仅更新内存，不访问数据库。 */
  set(request: TextEmbeddingRequest, embedding: string): void {
    const cacheKey = this.key(request);
    this.entries.set(cacheKey, {
      cacheKey,
      cacheRevision: this.revision,
      modelName: request.modelName,
      language: request.language ?? null,
      embedding,
      lastUsedAt: new Date(),
    });
  }

  /** @param rows 启动时的持久记录；忽略旧世代，且不覆盖已计算的新值。 */
  restore(rows: readonly TextEmbeddingCacheEntry[]): void {
    for (const row of [...rows].sort((left, right) => left.lastUsedAt.getTime() - right.lastUsedAt.getTime())) {
      if (row.cacheRevision === this.revision && !this.entries.has(row.cacheKey)) {
        this.entries.set(row.cacheKey, { ...row, lastUsedAt: new Date(row.lastUsedAt) });
      }
    }
  }

  /** @returns 独立快照；后续查询不会修改正在落库的时间字段。 */
  snapshot(): TextEmbeddingCacheEntry[] {
    const rows: TextEmbeddingCacheEntry[] = [];
    this.entries.forEach((row) => {
      rows.push({ ...row, lastUsedAt: new Date(row.lastUsedAt) });
    });
    return rows;
  }
}
