import type { Kysely } from 'kysely';
import { SearchRepository } from 'src/repositories/search.repository.js';
import type { DB } from 'src/schema/index.js';
import { down, up } from 'src/schema/migrations/1795684800000-ForkQueryEmbeddingCache.js';
import { TextEmbeddingCache } from 'src/utils/text-embedding-cache.js';
import { getKyselyDB } from 'test/utils.js';

/** 使用独立测试库验证真实 vector 存取、重复刷新和迁移回退。 */
describe('Text embedding cache persistence', () => {
  let db: Kysely<DB>;
  let repository: SearchRepository;
  const request = { modelName: 'synthetic-model', query: 'synthetic snow', language: 'zh-CN' };

  /** 夹具从临时模板创建专用数据库，绝不连接正式图库。 */
  beforeAll(async () => {
    db = await getKyselyDB();
    repository = new SearchRepository(db);
  });

  /** 结束连接，让测试容器由既有测试设施回收。 */
  afterAll(async () => {
    await db?.destroy();
  });

  /** 重复刷新只保留一行；旧快照不会倒退访问时间，重启后返回同一向量。 */
  it('upserts idempotently and restores the vector after restart', async () => {
    const cache = new TextEmbeddingCache(100, 'test-r1');
    cache.set(request, '[0.1,0.2,0.3]');
    const rows = cache.snapshot();
    rows[0].lastUsedAt = new Date('2026-01-02T00:00:00Z');
    await repository.saveTextEmbeddingCache(rows);
    await repository.saveTextEmbeddingCache(rows);
    await repository.saveTextEmbeddingCache([{ ...rows[0], lastUsedAt: new Date('2026-01-01T00:00:00Z') }]);
    const restored = await repository.getTextEmbeddingCache('test-r1', 100);
    expect(restored).toHaveLength(1);
    expect(restored[0].lastUsedAt).toEqual(new Date('2026-01-02T00:00:00Z'));
    const restarted = new TextEmbeddingCache(100, 'test-r1');
    restarted.restore(restored);
    expect(restarted.get(request)).toBe('[0.1,0.2,0.3]');
    expect(await repository.getTextEmbeddingCache('different-revision', 100)).toEqual([]);
  });

  /** 可重建缓存支持单独删除和重新创建，不依赖照片或用户表。 */
  it('reverts and reapplies only the independent cache table', async () => {
    const before = await db
      .selectFrom('asset')
      .select(({ fn }) => fn.countAll().as('count'))
      .executeTakeFirstOrThrow();
    await down(db);
    await up(db);
    expect(await repository.getTextEmbeddingCache('test-r1', 100)).toEqual([]);
    expect(
      await db
        .selectFrom('asset')
        .select(({ fn }) => fn.countAll().as('count'))
        .executeTakeFirstOrThrow(),
    ).toEqual(before);
  });
});
