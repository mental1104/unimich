import { Kysely, sql } from 'kysely';

/** @param db 目标库。@returns 新建一级文件夹，旧规则留在未分组；不修改原片或已有迁移。 */
export async function up(db: Kysely<any>): Promise<void> {
  await sql`CREATE TABLE "fork_search_preset_folder" (
    "id" uuid NOT NULL PRIMARY KEY,
    "userId" uuid NOT NULL REFERENCES "user" ("id") ON UPDATE CASCADE ON DELETE CASCADE,
    "name" text NOT NULL,
    CONSTRAINT "fork_search_preset_folder_userId_name_uq" UNIQUE ("userId", "name")
  );
  ALTER TABLE "fork_search_preset" ADD COLUMN "folderId" uuid REFERENCES "fork_search_preset_folder" ("id") ON UPDATE CASCADE ON DELETE SET NULL;
  CREATE INDEX "fork_search_preset_folderId_idx" ON "fork_search_preset" ("folderId");`.execute(db);
}

/** @param db 回退库。@returns 仅移除分组信息，保留所有已保存搜索及条件。 */
export async function down(db: Kysely<any>): Promise<void> {
  await sql`ALTER TABLE "fork_search_preset" DROP COLUMN "folderId";
  DROP TABLE "fork_search_preset_folder";`.execute(db);
}
