import { Kysely } from 'kysely';
import { AssetFileType, AssetType, AssetVisibility } from 'src/enum.js';
import { AssetRepository } from 'src/repositories/asset.repository.js';
import { LoggingRepository } from 'src/repositories/logging.repository.js';
import { MemoryRepository } from 'src/repositories/memory.repository.js';
import { SearchRepository } from 'src/repositories/search.repository.js';
import { DB } from 'src/schema/index.js';
import { BaseService } from 'src/services/base.service.js';
import { newMediumService } from 'test/medium.factory.js';
import { getKyselyDB } from 'test/utils.js';

let db: Kysely<DB>;

/** 创建隔离测试库，所有评级和成员关系均为合成数据。 */
beforeAll(async () => {
  db = await getKyselyDB();
});

/** 关闭本测试文件的连接，不接触生产数据库。 */
afterAll(async () => {
  await db.destroy();
});

/** @returns 独立所有者及覆盖缺EXIF、未评级、拒绝、1–5星的合成照片和真实仓储。 */
async function setup() {
  const { ctx } = newMediumService(BaseService, { database: db, real: [], mock: [LoggingRepository] });
  const { user } = await ctx.newUser();
  const assets: { id: string; rating: number | null | undefined }[] = [];
  for (const rating of [undefined, null, -1, 1, 2, 3, 4, 5]) {
    const { asset } = await ctx.newAsset({ ownerId: user.id, localDateTime: '2024-06-13T10:00:00.000Z' });
    if (rating !== undefined) await ctx.newExif({ assetId: asset.id, rating, city: 'Test City' });
    await ctx.newAssetFile({ assetId: asset.id, type: AssetFileType.Preview, path: `/preview/${asset.id}.jpg` });
    await ctx.newJobStatus({ assetId: asset.id });
    assets.push({ id: asset.id, rating });
  }
  return {
    ctx,
    user,
    assets,
    allowed: assets
      .filter((asset) => asset.rating === undefined || asset.rating === null || asset.rating >= 3)
      .map((asset) => asset.id),
    search: new SearchRepository(db),
    memory: new MemoryRepository(db),
    asset: new AssetRepository(db),
  };
}

/** 推荐过滤必须先于随机抽样和limit；即使池中有大量低星资产也返回完整的可用结果。 */
it('filters both legacy and structured random results before sampling', async () => {
  const { user, allowed, search } = await setup();
  const options = { userIds: [user.id], type: AssetType.Image, visibility: AssetVisibility.Timeline };
  const legacy = await search.searchRandom(100, options);
  const structured = await search.searchRandomV3(100, {}, { userIds: [user.id], lockedOwnerId: user.id });
  expect(legacy.map((asset) => asset.id).sort()).toEqual(allowed.toSorted());
  expect(structured.map((asset) => asset.id).sort()).toEqual(allowed.toSorted());
});

/** 稳定随机分页不得在取页之后丢弃低星记录，也不能重复资产或提前结束。 */
it('fills stable random pages without exposing low ratings', async () => {
  const { user, allowed, search } = await setup();
  const ids: string[] = [];
  for (let page = 1; page <= 3; page++) {
    const result = await search.searchRandomPage({ page, size: 2 }, { userIds: [user.id] }, 'rating-test');
    expect(result.hasNextPage).toBe(page < 3);
    ids.push(...result.items.map((asset) => asset.id));
  }
  expect(ids.toSorted()).toEqual(allowed.toSorted());
  const structured = await search.searchRandomPageV3(
    { take: 100 },
    {},
    { userIds: [user.id], lockedOwnerId: user.id },
    'rating-test',
  );
  expect(structured.items.map((asset) => asset.id).sort()).toEqual(allowed.toSorted());
});

/** 同一批低星照片仍能被管理查询读回，后续全库评级不能失去入口。 */
it('keeps low rated assets in management reads and metadata search', async () => {
  const { user, assets, search, asset } = await setup();
  const result = await search.searchMetadata({ page: 1, size: 100 }, { userIds: [user.id] });
  expect(result.items.map((item) => item.id).sort()).toEqual(assets.map((item) => item.id).sort());
  expect(await asset.getByIds(assets.map((item) => item.id))).toHaveLength(8);
});

/** 修改已存回忆中照片的评级后，下次列表和详情读取都隐藏它，数据库成员关系仍保留。 */
it('applies current ratings to saved memories without deleting membership', async () => {
  const { user, assets, allowed, memory } = await setup();
  const { ctx } = newMediumService(BaseService, { database: db, real: [], mock: [LoggingRepository] });
  const { memory: saved } = await ctx.newMemory({ ownerId: user.id, isSaved: true });
  await memory.addAssetIds(
    saved.id,
    assets.map((item) => item.id),
  );
  expect((await memory.get(saved.id))!.assets.map((item) => item.id).sort()).toEqual(allowed.toSorted());
  const downgraded = assets.find((item) => item.rating === 5)!;
  await ctx.newExif({ assetId: downgraded.id, rating: 2 });
  const expected = allowed.filter((id) => id !== downgraded.id).toSorted();
  expect((await memory.get(saved.id))!.assets.map((item) => item.id).sort()).toEqual(expected);
  const listed = await memory.search(user.id, { id: saved.id });
  expect(listed[0].assets.map((item) => item.id).sort()).toEqual(expected);
  expect(await db.selectFrom('memory_asset').selectAll().where('memoriesId', '=', saved.id).execute()).toHaveLength(8);
});

/** 往年今日新候选和探索页卡片同样使用推荐范围，城市封面不得挑中低星照片。 */
it('filters new memories and discovery cards', async () => {
  const { user, allowed, asset, search } = await setup();
  const memories = await asset.getByDayOfYear([user.id], { year: 2025, month: 6, day: 13 });
  expect(memories.flatMap((memory) => memory.assets.map((item) => item.id)).sort()).toEqual(allowed.toSorted());
  const recent = await asset.getRecentlyCreatedAssetIds(user.id, 100);
  expect(recent.items.map((item) => item.data).sort()).toEqual(allowed.toSorted());
  const cities = await asset.getAssetIdByCity(user.id, { minAssetsPerField: 1, maxFields: 10 });
  expect(cities.items).toHaveLength(1);
  expect(allowed).toContain(cities.items[0].data);
  const cityPhotos = await search.getAssetsByCity([user.id]);
  expect(cityPhotos).toHaveLength(1);
  expect(allowed).toContain(cityPhotos[0].id);
});

/** 生日回忆按评级取候选，不能由人物关联绕开推荐规则。 */
it('filters birthday memory candidates by the current rating', async () => {
  const { ctx, user, assets, allowed, memory } = await setup();
  const { person } = await ctx.newPerson({ ownerId: user.id, birthDate: '1990-06-13' });
  for (const asset of assets) await ctx.newAssetFace({ assetId: asset.id, personGroupId: person.personGroupId });
  const result = await memory.getPersonAssetsByDate(
    user.id,
    person.personGroupId,
    { year: 2024, month: 6, day: 13 },
    100,
  );
  expect(result.map((asset) => asset.id).sort()).toEqual(allowed.toSorted());
});

/** 新筛选必须与用户、可见性和删除条件相交，不能把其他用户或隐藏照片加入推荐。 */
it('preserves ownership and visibility constraints', async () => {
  const { ctx, user, allowed, search } = await setup();
  const { user: other } = await ctx.newUser();
  await ctx.newAsset({ ownerId: other.id });
  await ctx.newAsset({ ownerId: user.id, visibility: AssetVisibility.Locked });
  await ctx.newAsset({ ownerId: user.id, deletedAt: new Date() });
  const result = await search.searchRandomV3(
    100,
    { filter: { visibility: { eq: AssetVisibility.Timeline }, trashedAt: { eq: null } } },
    { userIds: [user.id], lockedOwnerId: user.id },
  );
  expect(result.map((asset) => asset.id).sort()).toEqual(allowed.toSorted());
});
