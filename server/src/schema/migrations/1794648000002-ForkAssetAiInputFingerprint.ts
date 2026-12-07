import { Kysely, sql } from 'kysely';

/**
在 AI 评审结果表建立指纹索引，支持跨资产复用相同模型输入。
@param db 目标数据库的迁移事务。
*/
export async function up(db: Kysely<any>): Promise<void> {
  await sql`CREATE INDEX "fork_asset_ai_analysis_inputFingerprint_idx"
    ON "fork_asset_ai_analysis" ("inputFingerprint")`.execute(db);
}

/**
移除指纹索引，保留已保存结果。
@param db 目标数据库的迁移事务。
*/
export async function down(db: Kysely<any>): Promise<void> {
  await sql`DROP INDEX "fork_asset_ai_analysis_inputFingerprint_idx"`.execute(db);
}
