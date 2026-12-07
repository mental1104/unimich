import { Injectable } from '@nestjs/common';
import type { Kysely } from 'kysely';
import { InjectKysely } from 'nestjs-kysely';
import { randomUUID } from 'node:crypto';
import type { SearchPresetDto, SearchPresetFolderDto, SearchPresetPositionDto } from 'src/dtos/search-preset.dto.js';
import type { DB } from 'src/schema/index.js';

/** 只在当前用户的Fork登记表中读写，名称唯一性最终由数据库约束裁决。 */
@Injectable()
export class SearchPresetRepository {
  /** @param db 当前数据库连接，所有方法必须显式限定用户。 */
  constructor(@InjectKysely() private readonly db: Kysely<DB>) {}

  /** @param userId 认证账号。@returns 该账号全部登记项，不含内部用户字段。 */
  getAll(userId: string) {
    return this.db
      .selectFrom('fork_search_preset')
      .select(['id', 'name', 'conditions'])
      .where('userId', '=', userId)
      .orderBy('name')
      .execute();
  }
  /** @param userId 当前账号。@returns 包含文件夹位置的完整规则目录；不暴露用户字段。 */
  async getCatalog(userId: string) {
    const [presets, folders] = await Promise.all([
      this.db
        .selectFrom('fork_search_preset')
        .select(['id', 'name', 'conditions', 'folderId'])
        .where('userId', '=', userId)
        .orderBy('sortOrder')
        .orderBy('name')
        .orderBy('id')
        .execute(),
      this.db
        .selectFrom('fork_search_preset_folder')
        .select(['id', 'name'])
        .where('userId', '=', userId)
        .orderBy('name')
        .execute(),
    ]);
    return { presets, folders };
  }
  /** @param userId 当前账号。@param id 被移动规则。@param dto 目标组及插入锚点。@returns 是否成功；不存在/跨账号/过期锚点返回false，且不修改任何规则。 */
  async move(userId: string, id: string, dto: SearchPresetPositionDto): Promise<boolean> {
    return this.db.transaction().execute(async (tx) => {
      // 同账号移动串行化，避免两个拖拽交错写入序号；权限、锚点检查和更新在同一事务内完成。
      const owner = await tx.selectFrom('user').select('id').where('id', '=', userId).forUpdate().executeTakeFirst();
      if (!owner) return false;
      const rules = await tx
        .selectFrom('fork_search_preset')
        .select(['id', 'folderId'])
        .where('userId', '=', userId)
        .orderBy('sortOrder')
        .orderBy('name')
        .orderBy('id')
        .execute();
      if (!rules.some((rule) => rule.id === id)) return false;
      if (
        dto.folderId &&
        !(await tx
          .selectFrom('fork_search_preset_folder')
          .select('id')
          .where('id', '=', dto.folderId)
          .where('userId', '=', userId)
          .executeTakeFirst())
      )
        return false;
      const target = rules.filter((rule) => rule.folderId === dto.folderId && rule.id !== id);
      const index = dto.beforeId === null ? target.length : target.findIndex((rule) => rule.id === dto.beforeId);
      if (index < 0) return false;
      target.splice(index, 0, { id, folderId: dto.folderId });
      // 仅更新目标组的位置和归属，不覆盖可能同时编辑的名称或JSON条件。
      for (const [sortOrder, rule] of target.entries()) {
        await tx
          .updateTable('fork_search_preset')
          .set({ folderId: dto.folderId, sortOrder })
          .where('id', '=', rule.id)
          .where('userId', '=', userId)
          .execute();
      }
      return true;
    });
  }
  /** @param userId 当前账号。@param id 文件夹ID。@returns 只返回自有文件夹，否则为空。 */
  getFolder(userId: string, id: string) {
    return this.db
      .selectFrom('fork_search_preset_folder')
      .select('id')
      .where('userId', '=', userId)
      .where('id', '=', id)
      .executeTakeFirst();
  }
  /** @param userId 当前账号。@param dto 文件夹名称。@returns 新文件夹；重名抛唯一约束异常。 */
  createFolder(userId: string, dto: SearchPresetFolderDto) {
    return this.db
      .insertInto('fork_search_preset_folder')
      .values({ id: randomUUID(), userId, name: dto.name })
      .returning(['id', 'name'])
      .executeTakeFirstOrThrow();
  }
  /** @param userId 当前账号。@param id 自有文件夹ID。@param dto 新名称。@returns 更新项或空，重名抛异常。 */
  updateFolder(userId: string, id: string, dto: SearchPresetFolderDto) {
    return this.db
      .updateTable('fork_search_preset_folder')
      .set({ name: dto.name })
      .where('userId', '=', userId)
      .where('id', '=', id)
      .returning(['id', 'name'])
      .executeTakeFirst();
  }
  /** @param userId 当前账号。@param id 自有文件夹ID。@returns 是否删除；外键将规则归回未分组，规则与条件不删除。 */
  async deleteFolder(userId: string, id: string) {
    const result = await this.db
      .deleteFrom('fork_search_preset_folder')
      .where('userId', '=', userId)
      .where('id', '=', id)
      .executeTakeFirst();
    return result.numDeletedRows === 1n;
  }
  /** @param userId 认证账号。@param dto 已校验名称/条件。@returns 新登记项；重名返回空。 */
  create(userId: string, dto: SearchPresetDto) {
    return this.db
      .insertInto('fork_search_preset')
      .values({ id: randomUUID(), userId, ...dto })
      .onConflict((oc) => oc.columns(['userId', 'name']).doNothing())
      .returning(['id', 'name', 'conditions'])
      .executeTakeFirst();
  }
  /** @param userId 认证账号。@param id 自有登记项ID。@param dto 新名称/条件。@returns 修改结果；无权限返回空，重名抛唯一约束错误。 */
  update(userId: string, id: string, dto: SearchPresetDto) {
    return this.db
      .updateTable('fork_search_preset')
      .set(dto)
      .where('userId', '=', userId)
      .where('id', '=', id)
      .returning(['id', 'name', 'conditions'])
      .executeTakeFirst();
  }
  /** @param userId 认证账号。@param id 自有登记项ID。@returns 是否已删除。 */
  async delete(userId: string, id: string) {
    const result = await this.db
      .deleteFrom('fork_search_preset')
      .where('userId', '=', userId)
      .where('id', '=', id)
      .executeTakeFirst();
    return result.numDeletedRows === 1n;
  }
}
