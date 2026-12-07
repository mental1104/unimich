import { Kysely, sql } from 'kysely';
import { randomUUID } from 'node:crypto';
import { AssetRepository } from 'src/repositories/asset.repository.js';
import type { DB } from 'src/schema/index.js';
import { getKyselyConfig } from 'src/utils/database.js';

const url = process.env.IMMICH_TEST_POSTGRES_URL;

/** 独立测试 schema 验证内部复用候选边界，不向客户端提供跨账号上传预检。 */
describe.skipIf(!url)('shared upload storage candidates (PostgreSQL)', () => {
  let db: Kysely<DB>;
  let repository: AssetRepository;
  const schema = `storage_reuse_${randomUUID().replaceAll('-', '')}`;
  const owners = [randomUUID(), randomUUID(), randomUUID()];
  const checksum = Buffer.alloc(20, 7);

  /** 创建最小合成表；所有对象都在随机 schema 中，不修改已有图库表。 */
  beforeAll(async () => {
    db = new Kysely<DB>(getKyselyConfig({ connectionType: 'url', url: url! }));
    await db.schema.createSchema(schema).execute();
    await sql`CREATE TABLE ${sql.table(`${schema}.user`)} (id uuid PRIMARY KEY, "deletedAt" timestamptz)`.execute(db);
    await sql`CREATE TABLE ${sql.table(`${schema}.asset`)} (
      id uuid PRIMARY KEY, "ownerId" uuid NOT NULL, "originalPath" text NOT NULL,
      checksum bytea NOT NULL, "contentChecksum" bytea, "backupChecksum" bytea,
      "isOffline" boolean NOT NULL DEFAULT false, "deletedAt" timestamptz
    )`.execute(db);
    for (const [index, id] of owners.entries()) {
      await sql`INSERT INTO ${sql.table(`${schema}.user`)} (id, "deletedAt")
        VALUES (${id}, ${index === 2 ? new Date() : null})`.execute(db);
    }
    repository = new AssetRepository(db.withSchema(schema));
  });

  /** 仅清空本例 schema 内的资产样本。 */
  beforeEach(async () => {
    await sql`DELETE FROM ${sql.table(`${schema}.asset`)}`.execute(db);
  });

  /** 结束连接并仅回收本文件创建的随机 schema。 */
  afterAll(async () => {
    await db?.schema.dropSchema(schema).cascade().ifExists().execute();
    await db?.destroy();
  });

  /** 活跃完整原片可跨所有者作为内部候选，垃圾箱、离线、虚拟备份和删除账号必须排除。 */
  it('only returns active physical originals while accepting either canonical content digest', async () => {
    const rows = [
      { path: 'eligible-original', owner: 0, content: false, offline: false, deleted: false, virtual: false },
      { path: 'eligible-content', owner: 1, content: true, offline: false, deleted: false, virtual: false },
      { path: 'offline', owner: 0, content: false, offline: true, deleted: false, virtual: false },
      { path: 'trashed', owner: 0, content: false, offline: false, deleted: true, virtual: false },
      { path: 'virtual', owner: 0, content: false, offline: false, deleted: false, virtual: true },
      { path: 'deleted-owner', owner: 2, content: false, offline: false, deleted: false, virtual: false },
    ];
    for (const row of rows) {
      await sql`INSERT INTO ${sql.table(`${schema}.asset`)}
        (id, "ownerId", "originalPath", checksum, "contentChecksum", "backupChecksum", "isOffline", "deletedAt")
        VALUES (${randomUUID()}, ${owners[row.owner]}, ${row.path}, ${row.content ? Buffer.alloc(20, 9) : checksum},
          ${row.content ? checksum : null}, ${row.virtual ? checksum : null}, ${row.offline}, ${row.deleted ? new Date() : null})`.execute(
        db,
      );
    }
    const paths = (await repository.findStorageReuseCandidates(checksum)).map((row) => row.originalPath).sort();
    expect(paths).toEqual(['eligible-content', 'eligible-original']);
    expect(await repository.findStorageReuseCandidates(Buffer.alloc(20, 8))).toEqual([]);
    const count = await sql<{ count: string }>`SELECT count(*) FROM ${sql.table(`${schema}.asset`)}`.execute(db);
    expect(Number(count.rows[0].count)).toBe(rows.length);
  });

  /** 无论账号数或每个账号的副本数多少，候选集合保持有界且仅包含已登记路径。 */
  it('bounds candidates across owners without modifying any stored row', async () => {
    const allowed = new Set<string>();
    for (let index = 0; index < 8; index++) {
      const path = `eligible-${index}`;
      allowed.add(path);
      await sql`INSERT INTO ${sql.table(`${schema}.asset`)} (id, "ownerId", "originalPath", checksum)
        VALUES (${randomUUID()}, ${owners[index % 2]}, ${path}, ${checksum})`.execute(db);
    }
    const result = await repository.findStorageReuseCandidates(checksum);
    expect(result).toHaveLength(3);
    expect(result.every((row) => allowed.has(row.originalPath))).toBe(true);
    const count = await sql<{ count: string }>`SELECT count(*) FROM ${sql.table(`${schema}.asset`)}`.execute(db);
    expect(Number(count.rows[0].count)).toBe(8);
  });
});
