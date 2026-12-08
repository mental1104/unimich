import { createHash } from 'node:crypto';
import { createReadStream } from 'node:fs';
import { readFile, rm } from 'node:fs/promises';
import { resolve, basename, sep } from 'node:path';
import { sql, type Kysely } from 'kysely';
import type { DB } from 'src/schema/index.js';
import { materializeIphoneBackupImage } from 'src/utils/iphone-backup-image.js';

/** 服务端查询的不可变内容版本；不得把它作为客户端存在探测或公开回执。 */
export interface GlobalContentOriginal {
  path: string;
  state: string;
  kind: string;
  objectSHA256: Buffer;
  versionSHA256: Buffer;
  recovery: Buffer | null;
}

/**
 * 为 action 固定完整原片版本；任何完整性或恢复错误均使任务失败，绝不回退读取代表文件的其他元数据。
 * @param original 已由资产 ID 查询的内部内容版本。
 * @param action 在 Promise 完成前消费只读原片；不得重命名、删除或修改内容对象。
 * @returns action 结果；图像临时文件在成功和失败后均清理。
 */
export async function withGlobalContentOriginal<T>(original: GlobalContentOriginal, action: (path: string) => Promise<T>): Promise<T> {
  if (original.state !== 'ready') throw new Error('Content object unavailable');
  const hash = createHash('sha256');
  for await (const chunk of createReadStream(original.path)) hash.update(chunk);
  if (!hash.digest().equals(original.objectSHA256)) throw new Error('Content object integrity failure');
  if (original.kind === 'whole-file') {
    if (!original.objectSHA256.equals(original.versionSHA256)) throw new Error('Content version integrity failure');
    return action(original.path);
  }
  if (original.kind !== 'image-body' || !original.recovery) throw new Error('Invalid content recovery');
  const restored = await materializeIphoneBackupImage(original.path, original.recovery);
  try {
    if (!createHash('sha256').update(await readFile(restored.path)).digest().equals(original.versionSHA256)) throw new Error('Content version integrity failure');
    return await action(restored.path);
  } finally { await restored.cleanup(); }
}

/**
 * 恢复并回收最多一百个无引用对象，和 Go 上传使用相同指纹锁；两阶段状态防止崩溃后复用已删除文件。
 * @param db 已完成内容迁移的内部数据库；不接受用户指定连接或路径。
 * @param root 独立内容根目录，派生文件删除队列不得调用此函数删除任意文件。
 * @returns 本轮完成的物理回收数量；失败保留 deleting 状态，下一轮或重启继续。
 */
export async function collectGlobalContent(db: Kysely<DB>, root: string): Promise<number> {
  const rows = await db.selectFrom('fork_content_object as content').selectAll('content')
    .where((eb) => eb.not(eb.exists(eb.selectFrom('fork_asset_version').select('id').whereRef('contentId', '=', 'content.id'))))
    .orderBy('createdAt').limit(100).execute();
  let collected = 0;
  for (const object of rows) {
    const key = `fork-content:${object.fingerprintVersion}:${object.kind}:${object.fingerprint}`;
    const path = resolve(object.path);
    if (!path.startsWith(resolve(root) + sep) || resolve(root, basename(path)) !== path || !/^[a-f0-9]{48}\.content(?:\.[a-z0-9]+)?$/.test(basename(path))) throw new Error('Invalid content collection path');
    const marked = await db.transaction().execute(async (tx) => {
      await sql`SELECT pg_advisory_xact_lock(hashtextextended(${key},0))`.execute(tx);
      return tx.updateTable('fork_content_object').set({ state: 'deleting' }).where('id', '=', object.id)
        .where((eb) => eb.not(eb.exists(eb.selectFrom('fork_asset_version').select('id').where('contentId', '=', object.id))))
        .returning('id').executeTakeFirst();
    });
    if (!marked) continue;
    await db.transaction().execute(async (tx) => {
      await sql`SELECT pg_advisory_xact_lock(hashtextextended(${key},0))`.execute(tx);
      await rm(path, { force: true });
      const deleted = await tx.deleteFrom('fork_content_object').where('id', '=', object.id).where('state', '=', 'deleting')
        .where((eb) => eb.not(eb.exists(eb.selectFrom('fork_asset_version').select('id').where('contentId', '=', object.id))))
        .executeTakeFirst();
      collected += Number(deleted.numDeletedRows);
    });
  }
  return collected;
}
