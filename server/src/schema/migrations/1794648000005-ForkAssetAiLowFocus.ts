import { Kysely, sql } from 'kysely';

/**
为低对焦分的照片按保留分和资产键排列，避免列表扫描所有 JSON 结果。
@param db 当前迁移事务；只改变独立评审结果表的索引。
*/
export async function up(db: Kysely<any>): Promise<void> {
  await sql`CREATE INDEX "fork_asset_ai_analysis_low_focus_idx"
    ON "fork_asset_ai_analysis" ("keeperScore" DESC NULLS LAST, "assetId")
    WHERE "analysisProfile" = 'photo' AND result #>> '{focus,score}' IN ('1', '2')`.execute(db);
}

/**
移除低对焦分筛选索引，保留所有评审结果。
@param db 当前迁移事务。
*/
export async function down(db: Kysely<any>): Promise<void> {
  await sql`DROP INDEX "fork_asset_ai_analysis_low_focus_idx"`.execute(db);
}
