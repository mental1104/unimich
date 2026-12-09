-- 原 FUTO 1.18.1 表的编译声明；只供 sqlc 使用，不执行 DDL 或更改原迁移。
CREATE TYPE public.futo_backups_configuration_key_enum AS ENUM (
 'encryption-key','onboarded-key','telemetry','skipped-onboarding-extra-config',
 'ignored-immich-database-dump-warning','restic-o-rest-connections','session-secret',
 'state-path','throttle','support-mode','restore-awaiting-continue','installation-id'
);
CREATE TABLE public.futo_backups_config (
 key public.futo_backups_configuration_key_enum PRIMARY KEY,
 value jsonb NOT NULL
);
CREATE TABLE public.futo_backups_repositories (
 id uuid PRIMARY KEY,
 "remoteId" text NOT NULL,
 "backendId" uuid NOT NULL,
 "retentionPolicy" jsonb,
 "siteCode" text,
 "storageClusterCode" text,
 name text
);
CREATE TABLE public.futo_backups_backends (
 id uuid DEFAULT gen_random_uuid() PRIMARY KEY,
 configuration jsonb NOT NULL
);
-- 外键约束由原 FUTO 迁移提供；此声明只供 sqlc 推导读取类型。
CREATE TABLE public.futo_backups_integrations_immich_config (
 "repositoryId" uuid PRIMARY KEY,
 "scheduleId" uuid NOT NULL,
 configuration jsonb NOT NULL
);
CREATE TABLE public.futo_backups_repository_path (
 "repositoryId" uuid NOT NULL,
 path text NOT NULL,
 PRIMARY KEY ("repositoryId",path)
);
CREATE TYPE public.futo_backups_last_backup_status_enum AS ENUM('incomplete','complete','warn','failed','cancelled');
CREATE TABLE public.futo_backups_local_metrics (
 "repositoryId" uuid PRIMARY KEY,
 "sizeBytes" bigint NOT NULL DEFAULT 0,
 "lastBackup" timestamptz,
 "lastBackupStatus" public.futo_backups_last_backup_status_enum,
 "lastBackupDuration" integer
);
CREATE TABLE public.futo_backups_schedule (
 id uuid PRIMARY KEY,
 name text NOT NULL,
 paused boolean NOT NULL DEFAULT false,
 cron text NOT NULL,
 ordering uuid[] NOT NULL DEFAULT '{}',
 "lastRun" timestamptz,
 "lastFinished" timestamptz
);
CREATE TABLE public.futo_backups_repository_schedule (
 "scheduleId" uuid NOT NULL,
 "repositoryId" uuid NOT NULL,
 PRIMARY KEY("scheduleId","repositoryId")
);
CREATE TYPE public.futo_backups_job_name_enum AS ENUM ('repository-backup','repository-prune','repository-restore','repository-restore-from-point','repository-snapshot-forget','repository-sync-metrics');
CREATE TYPE public.futo_backups_job_status_enum AS ENUM ('queued','running','complete','warn','failed','cancelled','incomplete');
CREATE TABLE public.futo_backups_jobs (
 id uuid PRIMARY KEY,
 sequence bigint GENERATED ALWAYS AS IDENTITY,
 name public.futo_backups_job_name_enum NOT NULL,
 data jsonb NOT NULL,
 "repositoryId" text NOT NULL,
 status public.futo_backups_job_status_enum NOT NULL,
 outcome jsonb,
 "logFilePath" text NOT NULL,
 "queuedAt" timestamptz NOT NULL DEFAULT now(),
 start timestamptz,
 "end" timestamptz
);
