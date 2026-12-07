import { Kysely, sql } from 'kysely';

/**
建立可独立回退的媒体评审、关系和成员表，原生资产只作为外键父级。
@param db Immich 当前迁移事务。
*/
export async function up(db: Kysely<any>): Promise<void> {
  await sql`CREATE TABLE "fork_asset_ai_analysis" (
    "assetId" uuid NOT NULL REFERENCES "asset" ("id") ON UPDATE CASCADE ON DELETE CASCADE,
    "analysisProfile" text NOT NULL,
    "sourceChecksum" text NOT NULL,
    "sourceRevision" text NOT NULL,
    "inputFingerprint" text NOT NULL,
    "schemaVersion" integer NOT NULL,
    "pipelineVersion" text NOT NULL,
    "provider" text NOT NULL,
    "modelId" text NOT NULL,
    "promptVersion" text NOT NULL,
    "inputManifest" jsonb NOT NULL,
    "summary" text NOT NULL,
    "sceneType" text NOT NULL,
    "tags" text[] NOT NULL,
    "technicalScore" smallint,
    "aestheticScore" smallint,
    "keeperScore" smallint,
    "recommendation" text NOT NULL,
    "confidence" real NOT NULL,
    "result" jsonb NOT NULL,
    "elapsedMs" integer NOT NULL,
    "inputTokens" integer,
    "outputTokens" integer,
    "analyzedAt" timestamptz NOT NULL,
    "createdAt" timestamptz NOT NULL DEFAULT now(),
    "updatedAt" timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT "fork_asset_ai_analysis_pkey" PRIMARY KEY ("assetId", "analysisProfile"),
    CONSTRAINT "fork_asset_ai_analysis_profile_chk" CHECK ("analysisProfile" IN ('photo', 'video')),
    CONSTRAINT "fork_asset_ai_analysis_scores_chk" CHECK (
      "technicalScore" BETWEEN 1 AND 5 AND "aestheticScore" BETWEEN 1 AND 5
        AND "keeperScore" BETWEEN 1 AND 5 AND "confidence" BETWEEN 0 AND 1
    )
  )`.execute(db);
  await sql`CREATE INDEX "fork_asset_ai_analysis_analysisProfile_sceneType_idx"
    ON "fork_asset_ai_analysis" ("analysisProfile", "sceneType")`.execute(db);
  await sql`CREATE INDEX "fork_asset_ai_analysis_analysisProfile_keeperScore_idx"
    ON "fork_asset_ai_analysis" ("analysisProfile", "keeperScore")`.execute(db);
  await sql`CREATE INDEX "fork_asset_ai_analysis_tags_idx"
    ON "fork_asset_ai_analysis" USING gin ("tags")`.execute(db);

  await sql`CREATE TABLE "fork_asset_ai_group" (
    "id" uuid PRIMARY KEY,
    "ownerId" uuid NOT NULL REFERENCES "user" ("id") ON UPDATE CASCADE ON DELETE CASCADE,
    "kind" text NOT NULL,
    "confidence" real NOT NULL,
    "algorithmVersion" text NOT NULL,
    "inputFingerprint" text NOT NULL,
    "basis" jsonb NOT NULL,
    "representativeAssetId" uuid REFERENCES "asset" ("id") ON UPDATE CASCADE ON DELETE SET NULL,
    "accepted" boolean NOT NULL,
    "createdAt" timestamptz NOT NULL DEFAULT now(),
    "updatedAt" timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT "fork_asset_ai_group_kind_chk" CHECK (
      "kind" IN ('exact_duplicate', 'visual_duplicate', 'burst_sequence', 'same_scene', 'same_subject')
    ),
    CONSTRAINT "fork_asset_ai_group_confidence_chk" CHECK ("confidence" BETWEEN 0 AND 1)
  )`.execute(db);
  await sql`CREATE INDEX "fork_asset_ai_group_ownerId_kind_idx"
    ON "fork_asset_ai_group" ("ownerId", "kind")`.execute(db);
  await sql`CREATE INDEX "fork_asset_ai_group_representativeAssetId_idx"
    ON "fork_asset_ai_group" ("representativeAssetId")`.execute(db);

  await sql`CREATE TABLE "fork_asset_ai_group_member" (
    "groupId" uuid NOT NULL REFERENCES "fork_asset_ai_group" ("id") ON UPDATE CASCADE ON DELETE CASCADE,
    "assetId" uuid NOT NULL REFERENCES "asset" ("id") ON UPDATE CASCADE ON DELETE CASCADE,
    "rank" integer,
    "role" text NOT NULL,
    "aiRecommendation" text,
    "selectionReason" text,
    "comparisonResult" jsonb,
    "userDecision" text,
    "reviewedAt" timestamptz,
    "active" boolean NOT NULL,
    CONSTRAINT "fork_asset_ai_group_member_pkey" PRIMARY KEY ("groupId", "assetId")
  )`.execute(db);
  await sql`CREATE INDEX "fork_asset_ai_group_member_assetId_idx"
    ON "fork_asset_ai_group_member" ("assetId")`.execute(db);
}

/**
删除该功能的结果和任务记录。调用方应先备份分析与人工决定。
@param db Immich 当前回退事务。
*/
export async function down(db: Kysely<any>): Promise<void> {
  await sql`DROP TABLE "fork_asset_ai_group_member", "fork_asset_ai_group", "fork_asset_ai_analysis"`.execute(db);
  await sql`DELETE FROM "fork_asset_task_status" WHERE "taskName" IN ('media-ai-photo', 'media-ai-video', 'media-ai-group')`.execute(db);
}
