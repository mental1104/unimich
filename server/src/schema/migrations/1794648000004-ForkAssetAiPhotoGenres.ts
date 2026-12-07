import { Kysely, sql } from 'kysely';

/**
为照片题材数组建立 GIN 索引，支持后续图库按题材筛选。
@param db 当前迁移事务。
*/
export async function up(db: Kysely<any>): Promise<void> {
  await sql`CREATE INDEX "fork_asset_ai_analysis_photo_genres_idx"
    ON "fork_asset_ai_analysis" USING gin ((result -> 'genres')) WHERE "analysisProfile" = 'photo'`.execute(db);
}

/**
移除照片题材索引，保留照片评审数据。
@param db 当前迁移事务。
*/
export async function down(db: Kysely<any>): Promise<void> {
  await sql`DROP INDEX "fork_asset_ai_analysis_photo_genres_idx"`.execute(db);
}
