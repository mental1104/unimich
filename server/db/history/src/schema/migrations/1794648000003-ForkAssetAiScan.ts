import { Kysely, sql } from 'kysely';

/**
创建全量评审分页检查点。任务状态与结果仍存放在现有表。
@param db 当前迁移事务。
*/
export async function up(db: Kysely<any>): Promise<void> {
  await sql`CREATE TABLE "fork_asset_ai_scan" (
    "ownerId" uuid NOT NULL REFERENCES "user" ("id") ON UPDATE CASCADE ON DELETE CASCADE,
    "taskName" text NOT NULL,
    "revision" text NOT NULL,
    "afterId" uuid NOT NULL,
    PRIMARY KEY ("ownerId", "taskName")
  )`.execute(db);
}

/**
移除全量游标，已完成的评审和任务状态仍可复用。
@param db 当前迁移事务。
*/
export async function down(db: Kysely<any>): Promise<void> {
  await sql`DROP TABLE "fork_asset_ai_scan"`.execute(db);
}
