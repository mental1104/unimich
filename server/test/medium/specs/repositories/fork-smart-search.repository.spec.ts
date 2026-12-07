import { ForbiddenException, UnauthorizedException } from '@nestjs/common';
import type { Kysely } from 'kysely';
import request from 'supertest';
import { ForkSearchController } from 'src/controllers/fork-search.controller.js';
import { SearchController } from 'src/controllers/search.controller.js';
import { defaults } from 'src/dtos/config.dto.js';
import { AlbumUserRole, AssetVisibility, Permission } from 'src/enum.js';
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

/** 真实HTTP/DTO/服务/PG向量查询；只用合成身份和固定512维向量，ML编码器为确定性替身。 */
describe('Fork smart search HTTP integration', () => {
  let db: Kysely<DB>;
  let app: ControllerContext;
  let mocks: ServiceMocks;
  let otherAssetId: string;
  const owner = UserFactory.create({ email: 'owner@fork-smart.invalid' });
  const other = UserFactory.create({ email: 'other@fork-smart.invalid' });
  const auth = AuthFactory.from(owner).session().build();
  const expectedIds: string[] = [];
  const embedding = JSON.stringify([1, ...Array.from({ length: 511 }, () => 0)]);
  const filter = {
    visibility: { eq: AssetVisibility.Timeline },
    city: { eq: 'Synthetic Rank City' },
    iso: { gte: 400 },
    rating: { eq: 0 },
    lensModel: { eq: 'Synthetic Lens' },
  };

  /** 独立库写入三条同分正确记录和逐一违反筛选的更近反例；无文件或生产数据。 */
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
      city: 'Synthetic Rank City',
      iso: 800,
      rating: 0,
      lensModel: 'Synthetic Lens',
      visibility: AssetVisibility.Timeline,
      deletedAt: null,
    };
    const cases = [
      base,
      base,
      base,
      { ...base, ownerId: other.id },
      { ...base, iso: 100 },
      { ...base, rating: 5 },
      { ...base, city: 'Synthetic Other City' },
      { ...base, lensModel: 'Other Lens' },
      { ...base, deletedAt: new Date('2026-01-01T00:00:00Z') },
      { ...base, visibility: AssetVisibility.Locked },
    ];
    const albumMembers: string[] = [];
    for (const [index, item] of cases.entries()) {
      const { city, iso, rating, lensModel, ...fields } = item;
      const asset = mediumFactory.assetInsert({
        ...fields,
        originalPath: `/synthetic/fork-smart/${index}.jpg`,
        originalFileName: `${index}.jpg`,
      });
      await db.insertInto('asset').values(asset).execute();
      await db
        .insertInto('asset_exif')
        .values(AssetExifFactory.create({ assetId: asset.id, city, iso, rating, lensModel, description: '合成查询' }))
        .execute();
      await db.insertInto('smart_search').values({ assetId: asset.id, embedding }).execute();
      if (index < 3) expectedIds.push(asset.id);
      if (index === 3) otherAssetId = asset.id;
      if (index < 3 || index === 7) albumMembers.push(asset.id);
    }
    const album = await db
      .insertInto('album')
      .values({ albumName: 'Synthetic Rank Album' })
      .returning('id')
      .executeTakeFirstOrThrow();
    await db
      .insertInto('album_user')
      .values({ albumId: album.id, userId: owner.id, role: AlbumUserRole.Owner })
      .execute();
    await db
      .insertInto('album_asset')
      .values(albumMembers.map((assetId) => ({ albumId: album.id, assetId })))
      .execute();
    const fixture = newTestService(SearchService, {
      search: new SearchRepository(db),
      album: new AlbumRepository(db),
      access: new AccessRepository(db),
    });
    mocks = fixture.mocks;
    mocks.partner.getAll.mockResolvedValue([]);
    mocks.machineLearning.encodeText.mockResolvedValue(embedding);
    app = await controllerSetup(
      [ForkSearchController, SearchController],
      [{ provide: SearchService, useValue: fixture.sut }],
    );
  });

  /** 每项请求提供同一合成账号并清理调用历史，不影响测试库内容。 */
  beforeEach(() => {
    app.reset();
    app.authenticate.mockResolvedValue(auth);
    mocks.machineLearning.encodeText.mockClear();
  });

  /** 关闭本用例应用与独立库连接，数据库容器由既有测试夹具回收。 */
  afterAll(async () => {
    await app?.close();
    await db?.destroy();
  });

  /** query选择向量/中文/EXIF实际分支；每次仅使用上页响应的独立Fork游标。 */
  it('paginates Chinese hybrid search with the production multilingual switches and reuses the vector cache', async () => {
    vi.stubEnv('IMMICH_FORK_MULTILINGUAL_SMART_SEARCH', 'true');
    vi.stubEnv('IMMICH_FORK_HYBRID_SEARCH', 'true');
    const fixture = newTestService(SearchService, {
      search: new SearchRepository(db),
      album: new AlbumRepository(db),
      access: new AccessRepository(db),
    });
    vi.spyOn(fixture.sut, 'getConfig').mockResolvedValue({
      ...defaults,
      machineLearning: {
        ...defaults.machineLearning,
        clip: { ...defaults.machineLearning.clip, modelName: 'nllb-clip-base-siglip__v1' },
      },
    });
    fixture.mocks.partner.getAll.mockResolvedValue([]);
    fixture.mocks.machineLearning.encodeText.mockResolvedValue(embedding);
    const multilingual = await controllerSetup(
      [ForkSearchController, SearchController],
      [{ provide: SearchService, useValue: fixture.sut }],
    );
    multilingual.authenticate.mockResolvedValue(auth);
    try {
      const body = { query: '合成查询', filter, size: 2 };
      const first = await request(multilingual.getHttpServer()).post('/fork/search/smart').send(body).expect(200);
      const last = await request(multilingual.getHttpServer())
        .post('/fork/search/smart')
        .send({ ...body, cursor: first.body.assets.nextCursor })
        .expect(200);
      expect(first.body.assets.items).toHaveLength(2);
      expect(last.body.assets.items).toHaveLength(1);
      expect(last.body.assets.nextCursor).toBeNull();
      expect(
        [...first.body.assets.items, ...last.body.assets.items].map((asset: { id: string }) => asset.id).toSorted(),
      ).toEqual(expectedIds.toSorted());
      expect(fixture.mocks.machineLearning.encodeText).toHaveBeenCalledExactlyOnceWith('合成查询', {
        modelName: 'nllb-clip-base-siglip__v1',
        language: undefined,
      });
    } finally {
      await multilingual.close();
      vi.unstubAllEnvs();
    }
  });

  /** query选择向量/中文/EXIF实际分支；每次仅使用上页响应的独立Fork游标。 */
  it.each(['synthetic ranking', '合成查询', '合成查询 ISO >= 400', 'ISO >= 400', 'Synthetic Rank Album'])(
    'returns complete filtered cursor pages for %s',
    async (query) => {
      const body = { query, filter, size: 2 };
      const first = await request(app.getHttpServer()).post('/fork/search/smart').send(body).expect(200);
      expect(first.headers['cache-control']).toBe('no-store');
      expect(first.body.assets.items).toHaveLength(2);
      expect(first.body.assets.nextPage).toBeNull();
      expect(first.body.assets.nextCursor).toEqual(expect.any(String));
      const last = await request(app.getHttpServer())
        .post('/fork/search/smart')
        .send({ ...body, cursor: first.body.assets.nextCursor })
        .expect(200);
      expect(last.body.assets.items).toHaveLength(1);
      expect(last.body.assets.nextCursor).toBeNull();
      expect(last.body.assets.nextPage).toBeNull();
      const ids = [...first.body.assets.items, ...last.body.assets.items].map((asset: { id: string }) => asset.id);
      expect(new Set(ids).size).toBe(3);
      expect(ids.toSorted()).toEqual(expectedIds.toSorted());
      if (query === 'synthetic ranking') {
        expect(ids).toEqual(expectedIds.toSorted());
      } else {
        expect(mocks.machineLearning.encodeText).not.toHaveBeenCalled();
      }
      const repeated = await request(app.getHttpServer())
        .post('/fork/search/smart')
        .send({ ...body, cursor: first.body.assets.nextCursor })
        .expect(200);
      expect(repeated.body.assets.items.map((asset: { id: string }) => asset.id)).toEqual(
        last.body.assets.items.map((asset: { id: string }) => asset.id),
      );
      expect(app.authenticate).toHaveBeenCalledWith(
        expect.objectContaining({
          metadata: expect.objectContaining({ permission: Permission.AssetRead, sharedLinkRoute: false }),
        }),
      );
    },
  );

  /** 同一DTO条件下官方路径仍无排名游标；不能为新客户端悄悄改变官方契约。 */
  it('keeps the official structured smart route without pagination tokens', async () => {
    const response = await request(app.getHttpServer())
      .post('/search/smart')
      .send({ query: 'synthetic ranking', size: 2, filter: { ...filter, trashedAt: { eq: null } } })
      .expect(200);
    expect(response.body.assets.items).toHaveLength(2);
    expect(response.body.assets.nextPage).toBeNull();
    expect(response.body.assets.nextCursor).toBeNull();
  });

  /** 已登录账号切换、条件变化、旧式页码或损坏token均须明确拒绝，不能重复首屏。 */
  it('rejects altered requests and another account continuation', async () => {
    const body = { query: 'synthetic ranking', size: 2, filter };
    const first = await request(app.getHttpServer()).post('/fork/search/smart').send(body).expect(200);
    const cursor = first.body.assets.nextCursor;
    await request(app.getHttpServer())
      .post('/fork/search/smart')
      .send({ ...body, cursor, size: 1 })
      .expect(400);
    await request(app.getHttpServer())
      .post('/fork/search/smart')
      .send({ ...body, cursor: 'invalid' })
      .expect(400);
    await request(app.getHttpServer())
      .post('/fork/search/smart')
      .send({ ...body, page: 2 })
      .expect(400);
    app.authenticate.mockResolvedValue(AuthFactory.from(other).session().build());
    await request(app.getHttpServer())
      .post('/fork/search/smart')
      .send({ ...body, cursor })
      .expect(400);
  });

  /** 参考图只允许本人可读资产；实际权限SQL拒绝另一账号的参考向量。 */
  it('reads only an authorized reference asset without invoking text encoding', async () => {
    const first = await request(app.getHttpServer())
      .post('/fork/search/smart')
      .send({ queryAssetId: expectedIds[0], filter, size: 2 })
      .expect(200);
    expect(first.body.assets.items).toHaveLength(2);
    expect(first.body.assets.nextCursor).toEqual(expect.any(String));
    await request(app.getHttpServer())
      .post('/fork/search/smart')
      .send({ queryAssetId: otherAssetId, filter, size: 2 })
      .expect(400);
    expect(mocks.machineLearning.encodeText).not.toHaveBeenCalled();
  });

  /** 新路由同样执行既有锁定范围提权策略，不因分页扩展泄露锁定资产。 */
  it('rejects locked search without elevated permission', async () => {
    await request(app.getHttpServer())
      .post('/fork/search/smart')
      .send({ query: 'synthetic ranking', filter: { visibility: { eq: AssetVisibility.Locked } } })
      .expect(401);
  });

  /** status选择真实守卫接收的鉴权失败；错误必须保持401/403，不能变成空结果。 */
  it.each([401, 403])('preserves authentication failure %i', async (status) => {
    app.authenticate.mockRejectedValue(status === 401 ? new UnauthorizedException() : new ForbiddenException());
    await request(app.getHttpServer()).post('/fork/search/smart').send({ query: 'synthetic ranking' }).expect(status);
    expect(mocks.machineLearning.encodeText).not.toHaveBeenCalled();
  });
});
