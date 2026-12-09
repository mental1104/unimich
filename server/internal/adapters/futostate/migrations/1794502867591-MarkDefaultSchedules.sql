-- FUTO Holdings, Inc. — @futo-org/backups-orchestrator-api 1.18.1
-- Source First License 1.1; see runtime/notices/futo-backups/LICENSE.
-- Modified packaging: original up SQL embedded for native Go execution; original migration name retained.
UPDATE "futo_backups_schedule" SET "cron" = '@daily' WHERE "cron" = '0 3 * * *';
UPDATE "futo_backups_schedule" SET "cron" = '@weekly' WHERE "cron" = '0 3 * * 0';
UPDATE "futo_backups_schedule" SET "cron" = '@monthly' WHERE "cron" = '0 3 1 * *';
