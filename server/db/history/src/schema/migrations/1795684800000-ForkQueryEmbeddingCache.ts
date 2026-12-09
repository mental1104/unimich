import { Kysely, sql } from 'kysely';
import type { DB } from 'src/schema/index.js';

/** @param db 目标库。@returns 仅创建可重算缓存，不修改照片或照片向量。 */
export async function up(db: Kysely<DB>): Promise<void> {
  await sql`CREATE TABLE "fork_query_embedding_cache" (
    "cacheKey" character varying(64) NOT NULL PRIMARY KEY,
    "cacheRevision" text NOT NULL,
    "modelName" text NOT NULL,
    "language" text,
    "embedding" vector NOT NULL,
    "lastUsedAt" timestamp with time zone NOT NULL
  )`.execute(db);
  await sql`CREATE INDEX "fork_query_embedding_cache_lastUsedAt_idx"
    ON "fork_query_embedding_cache" ("lastUsedAt")`.execute(db);
}

/** @param db 回退库。@returns 删除派生文字缓存，保留原照片和全部照片向量。 */
export async function down(db: Kysely<DB>): Promise<void> {
  await sql`DROP TABLE "fork_query_embedding_cache"`.execute(db);
}
