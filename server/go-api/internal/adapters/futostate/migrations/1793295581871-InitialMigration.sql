-- FUTO Holdings, Inc. — @futo-org/backups-orchestrator-api 1.18.1
-- Source First License 1.1; see runtime/notices/futo-backups/LICENSE.
-- Modified packaging: original up SQL embedded for native Go execution; original migration name retained.
CREATE TYPE "futo_backups_job_name_enum" AS ENUM ('repository-backup','repository-prune','repository-restore','repository-restore-from-point','repository-snapshot-forget','repository-sync-metrics');
CREATE TYPE "futo_backups_job_status_enum" AS ENUM ('queued','running','complete','warn','failed','cancelled','incomplete');
CREATE TYPE "futo_backups_configuration_key_enum" AS ENUM ('encryption-key','onboarded-key','telemetry','skipped-onboarding-extra-config','ignored-immich-database-dump-warning','restic-o-rest-connections','session-secret','state-path','throttle','support-mode','restore-awaiting-continue');
CREATE TYPE "futo_backups_last_backup_status_enum" AS ENUM ('incomplete','complete','warn','failed','cancelled');
CREATE TABLE "futo_backups_backends" (
  "id" uuid NOT NULL DEFAULT gen_random_uuid(),
  "configuration" jsonb NOT NULL,
  CONSTRAINT "futo_backups_backends_pkey" PRIMARY KEY ("id")
);
CREATE TABLE "futo_backups_config" (
  "key" futo_backups_configuration_key_enum NOT NULL,
  "value" jsonb NOT NULL,
  CONSTRAINT "futo_backups_config_pkey" PRIMARY KEY ("key")
);
CREATE TABLE "futo_backups_jobs" (
  "id" uuid NOT NULL DEFAULT gen_random_uuid(),
  "sequence" bigint NOT NULL GENERATED ALWAYS AS IDENTITY,
  "name" futo_backups_job_name_enum NOT NULL,
  "data" jsonb NOT NULL,
  "repositoryId" text NOT NULL,
  "status" futo_backups_job_status_enum NOT NULL,
  "outcome" jsonb,
  "logFilePath" text NOT NULL,
  "queuedAt" timestamp with time zone NOT NULL DEFAULT now(),
  "start" timestamp with time zone,
  "end" timestamp with time zone,
  CONSTRAINT "futo_backups_jobs_sequence_uq" UNIQUE ("sequence"),
  CONSTRAINT "futo_backups_jobs_pkey" PRIMARY KEY ("id")
);
CREATE INDEX "futo_backups_jobs_repository_name_history_idx" ON "futo_backups_jobs" ("repositoryId", "name", "queuedAt", "sequence");
CREATE INDEX "futo_backups_jobs_repository_history_idx" ON "futo_backups_jobs" ("repositoryId", "queuedAt", "sequence");
CREATE INDEX "futo_backups_jobs_status_sequence_idx" ON "futo_backups_jobs" ("status", "sequence");
CREATE TABLE "futo_backups_repositories" (
  "id" uuid NOT NULL DEFAULT gen_random_uuid(),
  "remoteId" text NOT NULL,
  "backendId" uuid NOT NULL,
  "retentionPolicy" jsonb,
  "siteCode" text,
  "storageClusterCode" text,
  CONSTRAINT "futo_backups_repositories_backendId_fkey" FOREIGN KEY ("backendId") REFERENCES "futo_backups_backends" ("id") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "futo_backups_repositories_pkey" PRIMARY KEY ("id")
);
CREATE INDEX "futo_backups_repositories_backendId_idx" ON "futo_backups_repositories" ("backendId");
CREATE TABLE "futo_backups_schedule" (
  "id" uuid NOT NULL DEFAULT gen_random_uuid(),
  "name" text NOT NULL,
  "paused" boolean NOT NULL DEFAULT false,
  "cron" text NOT NULL,
  "ordering" uuid[] NOT NULL DEFAULT '{}'::uuid[],
  "lastRun" timestamp with time zone,
  "lastFinished" timestamp with time zone,
  CONSTRAINT "futo_backups_schedule_pkey" PRIMARY KEY ("id")
);
CREATE TABLE "futo_backups_integrations_immich_config" (
  "repositoryId" uuid NOT NULL,
  "scheduleId" uuid NOT NULL,
  "configuration" jsonb NOT NULL,
  CONSTRAINT "futo_backups_integrations_immich_config_repositoryId_fkey" FOREIGN KEY ("repositoryId") REFERENCES "futo_backups_repositories" ("id") ON UPDATE CASCADE ON DELETE CASCADE,
  CONSTRAINT "futo_backups_integrations_immich_config_scheduleId_fkey" FOREIGN KEY ("scheduleId") REFERENCES "futo_backups_schedule" ("id") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "futo_backups_integrations_immich_config_pkey" PRIMARY KEY ("repositoryId")
);
CREATE INDEX "futo_backups_integrations_immich_config_scheduleId_idx" ON "futo_backups_integrations_immich_config" ("scheduleId");
CREATE TABLE "futo_backups_local_metrics" (
  "repositoryId" uuid NOT NULL,
  "sizeBytes" bigint NOT NULL DEFAULT 0,
  "lastBackup" timestamp with time zone,
  "lastBackupStatus" futo_backups_last_backup_status_enum,
  "lastBackupDuration" integer,
  CONSTRAINT "futo_backups_local_metrics_repositoryId_fkey" FOREIGN KEY ("repositoryId") REFERENCES "futo_backups_repositories" ("id") ON UPDATE CASCADE ON DELETE CASCADE,
  CONSTRAINT "futo_backups_local_metrics_pkey" PRIMARY KEY ("repositoryId")
);
CREATE TABLE "futo_backups_repository_path" (
  "repositoryId" uuid NOT NULL,
  "path" text NOT NULL,
  CONSTRAINT "futo_backups_repository_path_repositoryId_fkey" FOREIGN KEY ("repositoryId") REFERENCES "futo_backups_repositories" ("id") ON UPDATE CASCADE ON DELETE CASCADE,
  CONSTRAINT "futo_backups_repository_path_pkey" PRIMARY KEY ("repositoryId", "path")
);
CREATE INDEX "futo_backups_repository_path_repositoryId_idx" ON "futo_backups_repository_path" ("repositoryId");
CREATE TABLE "futo_backups_repository_schedule" (
  "scheduleId" uuid NOT NULL,
  "repositoryId" uuid NOT NULL,
  CONSTRAINT "futo_backups_repository_schedule_scheduleId_fkey" FOREIGN KEY ("scheduleId") REFERENCES "futo_backups_schedule" ("id") ON UPDATE CASCADE ON DELETE CASCADE,
  CONSTRAINT "futo_backups_repository_schedule_repositoryId_fkey" FOREIGN KEY ("repositoryId") REFERENCES "futo_backups_repositories" ("id") ON UPDATE CASCADE ON DELETE CASCADE,
  CONSTRAINT "futo_backups_repository_schedule_pkey" PRIMARY KEY ("scheduleId", "repositoryId")
);
CREATE INDEX "futo_backups_repository_schedule_scheduleId_idx" ON "futo_backups_repository_schedule" ("scheduleId");
CREATE INDEX "futo_backups_repository_schedule_repositoryId_idx" ON "futo_backups_repository_schedule" ("repositoryId");
