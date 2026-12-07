import type { Kysely } from 'kysely';
import request from 'supertest';
import { SearchController } from 'src/controllers/search.controller.js';
import { AlbumUserRole, AssetVisibility } from 'src/enum.js';
import { AccessRepository } from 'src/repositories/access.repository.js';
import { AlbumRepository } from 'src/repositories/album.repository.js';
import { SearchRepository } from 'src/repositories/search.repository.js';
import type { DB } from 'src/schema/index.js';
import { SearchService } from 'src/services/search.service.js';
import { AssetExifFactory } from 'test/factories/asset-exif.factory.js';
import { AuthFactory } from 'test/factories/auth.factory.js';
import { UserFactory } from 'test/factories/user.factory.js';
import { mediumFactory } from 'test/medium.factory.js';
import { controllerSetup, getKyselyDB, newTestService, type ControllerContext, type ServiceMocks } from 'test/utils.js';

/** 实际HTTP/服务/SQL验证基础筛选与EXIF文本共同作用；只写隔离PG中的合成资产行，不创建媒体文件。 */
describe('Native search filter HTTP integration', () => {
  let db: Kysely<DB>;
  let app: ControllerContext;
  let mocks: ServiceMocks;
  let matchingId: string;
  let trashedId: string;
  let lowIsoId: string;
  let wrongLensId: string;
  const owner = UserFactory.create({ email: 'owner@native-search.invalid' });
  const other = UserFactory.create({ email: 'other@native-search.invalid' });
  const auth = AuthFactory.from(owner).session().build();

  /** 真实查询仓库连接新测试库，其他无关服务用既有替身；认证夹具只提供合成身份。 */
  beforeAll(async () => {
    db = await getKyselyDB();
    await db
      .insertInto('cluster_group')
      .values([{ id: owner.clusterGroupId }, { id: other.clusterGroupId }])
      .execute();
    await db
      .insertInto('user')
      .values([owner, other].map(({ metadata: _, ...user }) => user))
      .execute();
    const base = {
      ownerId: owner.id,
      visibility: AssetVisibility.Archive,
      city: 'Synthetic Target',
      iso: 800,
      lensModel: 'Synthetic Lens',
      isFavorite: true,
      rating: null,
      deletedAt: null,
    };
    // 每个反例只改变一个条件；预期ID由写入夹具确定，而不是根据查询实现计算。
    const cases = [
      base,
      { ...base, visibility: AssetVisibility.Timeline },
      { ...base, city: 'Synthetic Other' },
      { ...base, ownerId: other.id },
      { ...base, iso: 100 },
      { ...base, isFavorite: false },
      { ...base, rating: 5 },
      { ...base, deletedAt: new Date('2026-01-01T00:00:00Z') },
      { ...base, lensModel: 'Synthetic Other Lens' },
    ];
    for (const [index, item] of cases.entries()) {
      const { city, iso, rating, lensModel, ...assetFields } = item;
      const asset = mediumFactory.assetInsert({
        ...assetFields,
        originalPath: `/synthetic/native-search/${index}.jpg`,
        originalFileName: `synthetic-${index}.jpg`,
      });
      await db.insertInto('asset').values(asset).execute();
      await db
        .insertInto('asset_exif')
        .values(AssetExifFactory.create({ assetId: asset.id, city, iso, rating, lensModel, description: '合成查询' }))
        .execute();
      if (index === 0) matchingId = asset.id;
      if (item.deletedAt) trashedId = asset.id;
      if (item.iso === 100) lowIsoId = asset.id;
      if (index === 8) wrongLensId = asset.id;
    }
    // 两个本人同名相簿含相同成员，另一个同名相簿属于他人；真实目录发现与权限仓库参与查询。
    for (const userId of [owner.id, owner.id, other.id]) {
      const album = await db
        .insertInto('album')
        .values({ albumName: 'Synthetic Album' })
        .returning('id')
        .executeTakeFirstOrThrow();
      await db.insertInto('album_user').values({ albumId: album.id, userId, role: AlbumUserRole.Owner }).execute();
      await db
        .insertInto('album_asset')
        .values([matchingId, lowIsoId, wrongLensId].map((assetId) => ({ albumId: album.id, assetId })))
        .execute();
    }
    const fixture = newTestService(SearchService, {
      search: new SearchRepository(db),
      album: new AlbumRepository(db),
      access: new AccessRepository(db),
    });
    mocks = fixture.mocks;
    mocks.partner.getAll.mockResolvedValue([]);
    app = await controllerSetup(SearchController, [{ provide: SearchService, useValue: fixture.sut }]);
  });

  /** 每项请求使用同一非提权合成账号，不复用前一用例的认证调用状态。 */
  beforeEach(() => {
    app.reset();
    app.authenticate.mockResolvedValue(auth);
  });

  /** 回收本用例HTTP应用和独立测试库连接，不操作生产资源。 */
  afterAll(async () => {
    await app?.close();
    await db?.destroy();
  });

  /** 归档/城市/收藏/未评分与ISO必须同时生效，不能返回任一反例或另一账号资产。 */
  it('returns only the synthetic asset matching every selected condition', async () => {
    const response = await request(app.getHttpServer())
      .post('/search/smart')
      .send({
        query: 'ISO >= 400',
        size: 2,
        page: 1,
        visibility: AssetVisibility.Archive,
        city: 'Synthetic Target',
        isFavorite: true,
        rating: null,
        withExif: true,
        lensModel: 'Synthetic Lens',
      })
      .expect(200);
    expect(response.body.assets.items.map((asset: { id: string }) => asset.id)).toEqual([matchingId]);
    expect(response.body.assets.nextPage).toBeNull();
    expect(response.body.assets.nextCursor).toBeNull();
    expect(mocks.machineLearning.encodeText).not.toHaveBeenCalled();
  });

  /** 用户明确包含回收站时两个匹配记录均返回，不能用一概排除掩盖范围语义。 */
  it('includes the matching trashed record when explicitly requested', async () => {
    const response = await request(app.getHttpServer())
      .post('/search/smart')
      .send({
        query: 'ISO >= 400',
        size: 10,
        page: 1,
        visibility: AssetVisibility.Archive,
        city: 'Synthetic Target',
        isFavorite: true,
        rating: null,
        withDeleted: true,
        lensModel: 'Synthetic Lens',
      })
      .expect(200);
    expect(response.body.assets.items.map((asset: { id: string }) => asset.id).sort()).toEqual(
      [matchingId, trashedId].sort(),
    );
    expect(mocks.machineLearning.encodeText).not.toHaveBeenCalled();
  });

  /** 回收时间范围只返回真实匹配的已回收记录，日期不能在EXIF转换中丢失。 */
  it('keeps explicit trash date bounds in the actual SQL result', async () => {
    const response = await request(app.getHttpServer())
      .post('/search/smart')
      .send({
        query: 'ISO >= 400',
        size: 10,
        page: 1,
        visibility: AssetVisibility.Archive,
        city: 'Synthetic Target',
        isFavorite: true,
        rating: null,
        withDeleted: false,
        lensModel: 'Synthetic Lens',
        trashedAfter: '2025-12-31T00:00:00Z',
        trashedBefore: '2026-01-02T00:00:00Z',
      })
      .expect(200);
    expect(response.body.assets.items.map((asset: { id: string }) => asset.id)).toEqual([trashedId]);
    expect(mocks.machineLearning.encodeText).not.toHaveBeenCalled();
  });

  /** 普通中文查询也保留镜头条件；未选择ISO时低ISO资产可返回，错误镜头仍被排除。 */
  it('keeps the lens filter on Chinese metadata search without inventing an ISO condition', async () => {
    const response = await request(app.getHttpServer())
      .post('/search/smart')
      .send({
        query: '合成查询',
        size: 10,
        page: 1,
        visibility: AssetVisibility.Archive,
        city: 'Synthetic Target',
        isFavorite: true,
        rating: null,
        lensModel: 'Synthetic Lens',
      })
      .expect(200);
    expect(response.body.assets.items.map((asset: { id: string }) => asset.id).sort()).toEqual(
      [matchingId, lowIsoId].sort(),
    );
    expect(mocks.machineLearning.encodeText).not.toHaveBeenCalled();
  });

  /** query选择实际Fork分支；withDeleted决定第二个预期资产，页码只能取自前次响应。 */
  it.each([
    { query: 'ISO >= 400', withDeleted: true },
    { query: '合成查询', withDeleted: false },
    { query: '合成查询 ISO >= 400', withDeleted: true },
  ])('preserves complete nonduplicated pages for $query', async ({ query, withDeleted }) => {
    const conditions = {
      query,
      size: 1,
      visibility: AssetVisibility.Archive,
      city: 'Synthetic Target',
      isFavorite: true,
      rating: null,
      lensModel: 'Synthetic Lens',
      withDeleted,
      withExif: true,
    };
    const first = await request(app.getHttpServer())
      .post('/search/smart')
      .send({ ...conditions, page: 1 })
      .expect(200);
    expect(first.body.assets.items).toHaveLength(1);
    expect(first.body.assets.nextPage).toBe('2');
    expect(first.body.assets.nextCursor).toBeNull();

    // 使用服务端返回的页码，保持同一条件；终页必须明确停止，不能根据数组长度猜页。
    const last = await request(app.getHttpServer())
      .post('/search/smart')
      .send({ ...conditions, page: Number(first.body.assets.nextPage) })
      .expect(200);
    expect(last.body.assets.items).toHaveLength(1);
    expect(last.body.assets.nextPage).toBeNull();
    expect(last.body.assets.nextCursor).toBeNull();
    const ids = [...first.body.assets.items, ...last.body.assets.items].map((asset: { id: string }) => asset.id);
    expect(new Set(ids).size).toBe(2);
    expect(ids.sort()).toEqual([matchingId, withDeleted ? trashedId : lowIsoId].sort());

    // 相同条件重取首屏必须稳定；随机展示分支也不能每次重排导致跨页漏项。
    const repeated = await request(app.getHttpServer())
      .post('/search/smart')
      .send({ ...conditions, page: 1 })
      .expect(200);
    expect(repeated.body.assets.items.map((asset: { id: string }) => asset.id)).toEqual(
      first.body.assets.items.map((asset: { id: string }) => asset.id),
    );
    expect(repeated.body.assets.nextPage).toBe('2');
    expect(mocks.machineLearning.encodeText).not.toHaveBeenCalled();
  });

  /** structured选择平铺或结构化目录命中；同名相簿并集不能让资产重复，也不能丢掉镜头筛选。 */
  it.each([false, true])('keeps directory-result pages complete with structured=%s', async (structured) => {
    const conditions = {
      query: 'Synthetic Album',
      size: 1,
      ...(structured
        ? {
            filter: {
              visibility: { eq: AssetVisibility.Archive },
              lensModel: { eq: 'Synthetic Lens' },
              trashedAt: { eq: null },
            },
          }
        : { visibility: AssetVisibility.Archive, lensModel: 'Synthetic Lens' }),
    };
    const first = await request(app.getHttpServer())
      .post('/search/smart')
      .send({ ...conditions, page: 1 })
      .expect(200);
    expect(first.body.assets.items).toHaveLength(1);
    expect(first.body.assets.nextPage).toBe('2');
    expect(first.body.assets.nextCursor).toBeNull();
    const last = await request(app.getHttpServer())
      .post('/search/smart')
      .send({ ...conditions, page: Number(first.body.assets.nextPage) })
      .expect(200);
    expect(last.body.assets.items).toHaveLength(1);
    expect(last.body.assets.nextPage).toBeNull();
    expect(last.body.assets.nextCursor).toBeNull();
    const ids = [...first.body.assets.items, ...last.body.assets.items].map((asset: { id: string }) => asset.id);
    expect(new Set(ids).size).toBe(2);
    expect(ids.sort()).toEqual([matchingId, lowIsoId].sort());
    expect(mocks.machineLearning.encodeText).not.toHaveBeenCalled();
  });

  /** 即使ISO表达式已被消费，非提权会话请求锁定范围也必须从公开HTTP返回401。 */
  it('rejects locked scope after EXIF parsing without invoking machine learning', async () => {
    await request(app.getHttpServer())
      .post('/search/smart')
      .send({
        query: 'ISO >= 400',
        size: 2,
        page: 1,
        visibility: AssetVisibility.Locked,
      })
      .expect(401);
    expect(mocks.machineLearning.encodeText).not.toHaveBeenCalled();
  });
});
