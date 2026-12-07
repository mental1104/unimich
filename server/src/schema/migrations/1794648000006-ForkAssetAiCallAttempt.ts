import { Kysely, sql } from 'kysely';

/**
为新模型调用保存单件资产或分组种子的尝试。历史用量没有可靠关联，保留为空。
@param db 目标 Immich 数据库的迁移事务。
*/
export async function up(db: Kysely<any>): Promise<void> {
  await sql`ALTER TABLE "fork_asset_ai_model_call"
    ADD COLUMN "assetId" uuid REFERENCES "asset" ("id") ON UPDATE CASCADE ON DELETE SET NULL,
    ADD COLUMN "taskGeneration" integer,
    ADD COLUMN "taskAttempt" integer,
    ADD CONSTRAINT "fork_asset_ai_model_call_attempt_chk" CHECK (
      ("assetId" IS NULL AND "taskGeneration" IS NULL AND "taskAttempt" IS NULL)
      OR ("taskGeneration" IS NOT NULL AND "taskGeneration" > 0 AND "taskAttempt" IS NOT NULL AND "taskAttempt" > 0)
    )`.execute(db);
  await sql`CREATE INDEX "fork_asset_ai_model_call_assetId_idx"
    ON "fork_asset_ai_model_call" ("assetId")`.execute(db);
}

/**
撤销尝试关联。已有调用总量和用量继续可读，但移除的关联需从回退前的备份恢复。
@param db 目标 Immich 数据库的迁移事务。
*/
export async function down(db: Kysely<any>): Promise<void> {
  await sql`ALTER TABLE "fork_asset_ai_model_call" DROP CONSTRAINT "fork_asset_ai_model_call_attempt_chk",
    DROP COLUMN "taskAttempt", DROP COLUMN "taskGeneration", DROP COLUMN "assetId"`.execute(db);
}
