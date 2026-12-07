import { Kysely, sql } from 'kysely';

/** @param db 目标库。@returns 旧规则保留原名称顺序，仅新增可持久化的显示顺序。 */
export async function up(db: Kysely<any>): Promise<void> {
  await sql`ALTER TABLE "fork_search_preset" ADD COLUMN "sortOrder" integer NOT NULL DEFAULT 0;`.execute(db);
}

/** @param db 回退库。@returns 移除自定义排序，分组及全部条件保持不变。 */
export async function down(db: Kysely<any>): Promise<void> {
  await sql`ALTER TABLE "fork_search_preset" DROP COLUMN "sortOrder";`.execute(db);
}
