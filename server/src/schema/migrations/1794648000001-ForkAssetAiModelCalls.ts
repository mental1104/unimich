import { Kysely, sql } from 'kysely';

/**
保存模型提交与终态计量，记录范围独立于结果的更新和任务重试。
@param db 目标 Immich 数据库的迁移事务。
*/
export async function up(db: Kysely<any>): Promise<void> {
  await sql`CREATE TABLE "fork_asset_ai_model_call" (
    "id" uuid PRIMARY KEY,
    "ownerId" uuid NOT NULL REFERENCES "user" ("id") ON UPDATE CASCADE ON DELETE CASCADE,
    "profile" text NOT NULL CHECK ("profile" IN ('photo', 'video', 'group')),
    "provider" text NOT NULL,
    "modelId" text NOT NULL,
    "startedAt" timestamptz NOT NULL DEFAULT now(),
    "finishedAt" timestamptz,
    "outcome" text,
    "inputTokens" integer,
    "outputTokens" integer,
    CONSTRAINT "fork_asset_ai_model_call_terminal_chk" CHECK (("finishedAt" IS NULL) = ("outcome" IS NULL))
  )`.execute(db);
  await sql`CREATE INDEX "fork_asset_ai_model_call_ownerId_profile_idx"
    ON "fork_asset_ai_model_call" ("ownerId", "profile")`.execute(db);
}

/**
移除模型调用计量，评审结果与待处理任务由原迁移管理。
@param db 目标 Immich 数据库的迁移事务。
*/
export async function down(db: Kysely<any>): Promise<void> {
  await sql`DROP TABLE "fork_asset_ai_model_call"`.execute(db);
}
