import { Column, Index, PrimaryColumn, Table, type Timestamp } from '@immich/sql-tools';

/** 可丢弃的查询向量快照；向量维数由缓存作用域绑定，不建立近邻索引。 */
@Table('fork_query_embedding_cache')
@Index({ name: 'fork_query_embedding_cache_lastUsedAt_idx', columns: ['lastUsedAt'] })
export class ForkQueryEmbeddingCacheTable {
  @PrimaryColumn({ type: 'character varying', length: 64 })
  cacheKey!: string;
  @Column({ type: 'text' })
  cacheRevision!: string;
  @Column({ type: 'text' })
  modelName!: string;
  @Column({ type: 'text', nullable: true })
  language!: string | null;
  // 与官方 smart_search 一样由显式迁移管理 vector；缓存允许不同模型的动态维数。
  @Column({ type: 'vector', synchronize: false })
  embedding!: string;
  @Column({ type: 'timestamp with time zone' })
  lastUsedAt!: Timestamp;
}
