import { Kysely, sql } from 'kysely';
import { createHash, randomUUID } from 'node:crypto';
import { AssetRepository } from 'src/repositories/asset.repository.js';
import { DB } from 'src/schema/index.js';
import { getKyselyConfig, isAssetChecksumConstraint } from 'src/utils/database.js';

const url = process.env.IMMICH_TEST_POSTGRES_URL;

/** 仅在显式测试数据库中建立独立 schema，验证真实 PostgreSQL 路径键与用户/库边界。 */
describe.skipIf(!url)('external upload path key reservations (PostgreSQL)', () => {
  let db: Kysely<DB>;
  let repository: AssetRepository;
  const schema = `upload_path_${randomUUID().replaceAll('-', '')}`;
  const ownerId = randomUUID();
  const libraryId = randomUUID();
  const oldPath = '/synthetic/old.jpg';
  const checksum = createHash('sha1').update(`path:${oldPath}`).digest();

  /** 真实索引复现生产故障，但所有数据和 DDL 都局限在测试库的随机 schema。 */
  beforeAll(async () => {
    db = new Kysely<DB>(getKyselyConfig({ connectionType: 'url', url: url! }));
    await db.schema.createSchema(schema).execute();
    await sql`CREATE TABLE ${sql.table(`${schema}.asset`)} (
      id uuid PRIMARY KEY, "ownerId" uuid NOT NULL, "libraryId" uuid NOT NULL,
      checksum bytea NOT NULL, "originalPath" text NOT NULL,
      "isOffline" boolean NOT NULL DEFAULT false, "deletedAt" timestamptz
    )`.execute(db);
    await sql`CREATE UNIQUE INDEX ${sql.id('asset_ownerId_libraryId_checksum_idx')}
      ON ${sql.table(`${schema}.asset`)} ("ownerId", "libraryId", checksum)`.execute(db);
    repository = new AssetRepository(db.withSchema(schema));
  });

  /** 只移除本用例创建的 schema，不访问实际资产或其他测试资料。 */
  afterAll(async () => {
    await db?.schema.dropSchema(schema).cascade().ifExists().execute();
    await db?.destroy();
  });

  /** 每例使用相同合成路径，独立清空本 schema 内的样本。 */
  beforeEach(async () => {
    await sql`DELETE FROM ${sql.table(`${schema}.asset`)}`.execute(db);
    await sql`INSERT INTO ${sql.table(`${schema}.asset`)} (id, "ownerId", "libraryId", checksum, "originalPath")
      VALUES (${randomUUID()}::uuid, ${ownerId}::uuid, ${libraryId}::uuid, ${checksum}, '/synthetic/renamed.jpg')`.execute(
      db,
    );
  });

  /** 文件改名但旧 checksum 保留时仍应跳过该键，不查询当前 originalPath。 */
  it('finds a stale path key after the original was renamed', async () => {
    expect(await repository.isUploadPathReserved(ownerId, libraryId, checksum)).toBe(true);
    expect(
      await repository.isUploadPathReserved(
        ownerId,
        libraryId,
        createHash('sha1').update('path:/synthetic/new.jpg').digest(),
      ),
    ).toBe(false);
  });

  /** 唯一索引没有离线/软删除过滤，分配新路径时也不能过滤掉这些占用。 */
  it('retains reservations for offline and soft-deleted rows', async () => {
    await sql`UPDATE ${sql.table(`${schema}.asset`)} SET "isOffline"=true, "deletedAt"=now()`.execute(db);
    expect(await repository.isUploadPathReserved(ownerId, libraryId, checksum)).toBe(true);
  });

  /** 其他用户和其他库的相同键不会被错当成本目标库占用。 */
  it('scopes path reservations to both owner and library', async () => {
    expect(await repository.isUploadPathReserved(randomUUID(), libraryId, checksum)).toBe(false);
    expect(await repository.isUploadPathReserved(ownerId, randomUUID(), checksum)).toBe(false);
  });

  /** 未跳过旧键会触发真实 23505，恢复谓词必须识别当前索引名。 */
  it('reproduces and recognizes the actual stale-key unique violation', async () => {
    let conflict: unknown;
    try {
      await sql`INSERT INTO ${sql.table(`${schema}.asset`)} (id, "ownerId", "libraryId", checksum, "originalPath")
        VALUES (${randomUUID()}::uuid, ${ownerId}::uuid, ${libraryId}::uuid, ${checksum}, ${oldPath})`.execute(db);
    } catch (error) {
      conflict = error;
    }
    expect(conflict).toMatchObject({ code: '23505', constraint_name: 'asset_ownerId_libraryId_checksum_idx' });
    expect(isAssetChecksumConstraint(conflict)).toBe(true);
  });
});
