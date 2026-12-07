import type { Kysely } from 'kysely';
import { AssetVisibility } from 'src/enum.js';
import { SearchRepository } from 'src/repositories/search.repository.js';
import type { DB } from 'src/schema/index.js';
import { AssetExifFactory } from 'test/factories/asset-exif.factory.js';
import { UserFactory } from 'test/factories/user.factory.js';
import { mediumFactory } from 'test/medium.factory.js';
import { getKyselyDB } from 'test/utils.js';

/** 真正 PostgreSQL 上验证字面证据优先、双查询入口、权限过滤和跨层分页；全部为合成数据。 */
describe('Hybrid search repository', () => {
  let db: Kysely<DB>;
  let repository: SearchRepository;
  const owner = UserFactory.create({ email: 'hybrid-owner@synthetic.invalid' });
  const other = UserFactory.create({ email: 'hybrid-other@synthetic.invalid' });
  const near = JSON.stringify([1, ...Array.from({ length: 511 }, () => 0)]);
  const far = JSON.stringify([-1, ...Array.from({ length: 511 }, () => 0)]);
  const ids: string[] = [];
  const query = 'synthetic needle';
  const scope = { userIds: [owner.id], lockedOwnerId: owner.id, viewingUserId: owner.id };

  /** 每组 fixture 可单独违反所有权、锁定、删除或地点过滤；首个备注命中刻意没有向量。 */
  beforeAll(async () => {
    vi.stubEnv('IMMICH_FORK_HYBRID_SEARCH', 'true');
    db = await getKyselyDB();
    repository = new SearchRepository(db);
    await db
      .insertInto('cluster_group')
      .values([{ id: owner.clusterGroupId }, { id: other.clusterGroupId }])
      .execute();
    await db
      .insertInto('user')
      .values([owner, other].map(({ metadata: _, ...user }) => user))
      .execute();
    for (let index = 0; index < 12; index++) {
      const asset = mediumFactory.assetInsert({
        ownerId: index === 6 ? other.id : owner.id,
        visibility: index === 7 ? AssetVisibility.Locked : AssetVisibility.Timeline,
        deletedAt: index === 8 ? new Date('2026-01-01') : null,
        originalPath: `/synthetic/hybrid/${index}.jpg`,
        originalFileName: index === 3 ? query + '.jpg' : `${index}.jpg`,
      });
      ids.push(asset.id);
      await db.insertInto('asset').values(asset).execute();
      await db
        .insertInto('asset_exif')
        .values(
          AssetExifFactory.create({
            assetId: asset.id,
            city: index === 9 ? 'Elsewhere' : 'Fixture City',
            description: index === 0 ? query : index === 4 ? 'synthetic' : '',
          }),
        )
        .execute();
      if (index !== 0)
        await db
          .insertInto('smart_search')
          .values({ assetId: asset.id, embedding: index < 5 ? far : near })
          .execute();
      if ([1, 6, 7, 8, 9].includes(index))
        await db.insertInto('ocr_search').values({ assetId: asset.id, text: query }).execute();
    }
    const group = await db
      .insertInto('person_group')
      .values({ clusterGroupId: owner.clusterGroupId })
      .returning('id')
      .executeTakeFirstOrThrow();
    await db.insertInto('person').values({ ownerId: owner.id, personGroupId: group.id, name: query }).execute();
    await db.insertInto('asset_face').values({ assetId: ids[2], personGroupId: group.id }).execute();
    // 同一张本人资产上的另一用户私有人名不得借混合搜索暴露。
    await db
      .insertInto('person')
      .values({ ownerId: other.id, personGroupId: group.id, name: 'private alias' })
      .execute();
    await db.insertInto('asset_face').values({ assetId: ids[10], personGroupId: group.id, isVisible: false }).execute();
  });

  /** 不触碰生产；既有夹具管理测试库，退出后恢复测试环境变量。 */
  afterAll(async () => {
    await db?.destroy();
    vi.unstubAllEnvs();
  });

  /** @param kind 原平铺入口或结构化入口。@param skip 零起始跳过数。@param take 页大小。@param textQuery 参考图测试不提供文字。@returns 相同权限与地点筛选下的真实仓库结果。 */
  const search = (kind: 'legacy' | 'v3', skip = 0, take = 100, textQuery: string | undefined = query) =>
    kind === 'legacy'
      ? repository.searchSmart(
          { page: skip / take + 1, size: take },
          {
            userIds: [owner.id],
            viewingUserId: owner.id,
            embedding: near,
            textQuery,
            city: 'Fixture City',
            visibility: 'not-locked',
          },
        )
      : repository.searchSmartV3(
          { skip, take },
          {
            embedding: near,
            textQuery,
            filter: {
              city: { eq: 'Fixture City' },
              visibility: { eq: AssetVisibility.Timeline },
              trashedAt: { eq: null },
            },
          },
          scope,
        );

  /** 人工名称和备注同层优先于 OCR，OCR 再先于文件名、部分词、纯向量；权限筛选对全部渠道有效。 */
  it.each(['legacy', 'v3'] as const)('orders explicit evidence before the closest vector on %s', async (kind) => {
    const result = await search(kind);
    const actual = result.items.map((asset) => asset.id);
    expect(new Set(actual.slice(0, 2))).toEqual(new Set([ids[0], ids[2]]));
    expect(actual.slice(2, 5)).toEqual([ids[1], ids[3], ids[4]]);
    expect(actual).toHaveLength(8);
    for (const excluded of ids.slice(6, 10)) expect(actual).not.toContain(excluded);
    expect(result.hasNextPage).toBe(false);
  });

  /** 跨明确/语义边界翻页不得漏项、重复；同一数据下改变页大小不改变总排名。 */
  it.each(['legacy', 'v3'] as const)('keeps stable complete pagination on %s', async (kind) => {
    const whole = await search(kind);
    const pages = [];
    for (let skip = 0; skip < whole.items.length; skip += 2) {
      const page = await search(kind, skip, 2);
      expect(page.hasNextPage).toBe(skip + 2 < whole.items.length);
      pages.push(...page.items.map((asset) => asset.id));
    }
    expect(pages).toEqual(whole.items.map((asset) => asset.id));
    const empty = await search(kind, 100, 2);
    expect(empty.items).toEqual([]);
  });

  /** 不提供文本或关闭开关时恢复旧向量排序，且没有向量的照片不会进入该路径。 */
  it('preserves reference-image search and the rollback switch', async () => {
    const pure = await repository.searchSmartV3(
      { take: 100 },
      {
        embedding: near,
        filter: { city: { eq: 'Fixture City' }, visibility: { eq: AssetVisibility.Timeline }, trashedAt: { eq: null } },
      },
      scope,
    );
    expect(pure.items[0].id).toBe([...ids.slice(5, 6), ...ids.slice(10)].toSorted()[0]);
    expect(pure.items.map((asset) => asset.id)).not.toContain(ids[0]);
    vi.stubEnv('IMMICH_FORK_HYBRID_SEARCH', 'false');
    try {
      const disabled = await search('v3');
      expect(disabled.items).toEqual(pure.items);
    } finally {
      vi.stubEnv('IMMICH_FORK_HYBRID_SEARCH', 'true');
    }
  });

  /** 匹配当前用户实际可见人名，不借共享的 personGroupId 搜索另一人的命名。 */
  it('ignores another users private person alias', async () => {
    const result = await search('v3', 0, 100, 'private alias');
    expect(result.items[0].id).not.toBe(ids[2]);
  });

  /** 明确命中超过旧候选池大小后仍必须全部先于向量结果。 */
  it('does not truncate explicit matches at 256 candidates', async () => {
    const assets = Array.from({ length: 270 }, (_, index) =>
      mediumFactory.assetInsert({
        ownerId: owner.id,
        originalPath: `/synthetic/many/${index}.jpg`,
        originalFileName: `${index}.jpg`,
        visibility: AssetVisibility.Timeline,
      }),
    );
    await db.insertInto('asset').values(assets).execute();
    await db
      .insertInto('ocr_search')
      .values(assets.map((asset) => ({ assetId: asset.id, text: 'manyliteral' })))
      .execute();
    const result = await repository.searchSmartV3(
      { skip: 260, take: 12 },
      { embedding: near, textQuery: 'manyliteral' },
      scope,
    );
    const expected = assets
      .map((asset) => asset.id)
      .toSorted()
      .slice(260);
    expect(result.items.slice(0, 10).map((asset) => asset.id)).toEqual(expected);
    expect(result.items).toHaveLength(12);
    expect(new Set(result.items.map((asset) => asset.id)).size).toBe(12);
  });
});
