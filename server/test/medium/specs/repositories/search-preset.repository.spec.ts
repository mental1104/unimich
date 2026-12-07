import type { Kysely } from 'kysely';
import request from 'supertest';
import { SearchPresetController } from 'src/controllers/search-preset.controller.js';
import { SearchPresetRepository } from 'src/repositories/search-preset.repository.js';
import type { DB } from 'src/schema/index.js';
import { SearchPresetService } from 'src/services/search-preset.service.js';
import { AuthFactory } from 'test/factories/auth.factory.js';
import { UserFactory } from 'test/factories/user.factory.js';
import { controllerSetup, getKyselyDB, type ControllerContext } from 'test/utils.js';

/** 用真实PG和HTTP/DTO边界验证登记持久化、输入约束与账号隔离；认证身份由独立夹具注入。 */
describe('Search preset HTTP integration', () => {
  let db: Kysely<DB>;
  let app: ControllerContext;
  const first = UserFactory.create({ email: 'first@presets.invalid' });
  const second = UserFactory.create({ email: 'second@presets.invalid' });
  const auth = AuthFactory.from(first).session().build();

  /** 创建隔离测试库和真实登记服务，避免把JSON只保存在控制器替身中。 */
  beforeAll(async () => {
    db = await getKyselyDB();
    await db
      .insertInto('cluster_group')
      .values([{ id: first.clusterGroupId }, { id: second.clusterGroupId }])
      .execute();
    // UserFactory的metadata是读取关系，不是user列；只写实体字段。
    await db
      .insertInto('user')
      .values([first, second].map(({ metadata: _, ...user }) => user))
      .execute();
    app = await controllerSetup(SearchPresetController, [
      { provide: SearchPresetService, useValue: new SearchPresetService(new SearchPresetRepository(db)) },
    ]);
  });
  /** 每个用例从第一个账号发起，跨账号场景显式切换身份。 */
  beforeEach(() => {
    app.reset();
    app.authenticate.mockResolvedValue(auth);
  });
  /** 关闭HTTP应用与测试库连接。 */
  afterAll(async () => {
    await app?.close();
    await db?.destroy();
  });

  /** 只保存勾选条件，重新创建仓库仍能读取；另一账号无法读写其ID。 */
  it('persists selected conditions without exposing them to another account', async () => {
    const conditions = {
      country: 'Synthetic Country',
      state: 'Synthetic State',
      city: 'Synthetic City',
      mediaType: 'video',
      rating: null,
      tagIds: null,
      takenAfter: '2026-03-08',
      exifConditions: [
        { field: 'iso', operator: 'gte', value: 800 },
        { field: 'iso', operator: 'lte', value: 1600 },
      ],
    };
    const created = await request(app.getHttpServer())
      .post('/fork/search-presets')
      .send({ name: '  Low light  ', conditions, userId: second.id })
      .expect(201);
    const id = created.body.id as string;
    expect(created.body).toEqual({ id, name: 'Low light', conditions });
    await request(app.getHttpServer())
      .get('/fork/search-presets')
      .expect(200, [{ id, name: 'Low light', conditions }]);
    expect(await new SearchPresetRepository(db).getAll(first.id)).toEqual([{ id, name: 'Low light', conditions }]);
    app.authenticate.mockResolvedValue(AuthFactory.from(second).session().build());
    await request(app.getHttpServer()).get('/fork/search-presets').expect(200, []);
    await request(app.getHttpServer())
      .patch(`/fork/search-presets/${id}`)
      .send({ name: 'Stolen', conditions })
      .expect(404);
    await request(app.getHttpServer()).delete(`/fork/search-presets/${id}`).expect(404);
    app.authenticate.mockResolvedValue(auth);
    await request(app.getHttpServer())
      .patch(`/fork/search-presets/${id}`)
      .send({ name: 'Updated', conditions: { isFavorite: true } })
      .expect(200);
    expect(await new SearchPresetRepository(db).getAll(first.id)).toEqual([
      { id, name: 'Updated', conditions: { isFavorite: true } },
    ]);
    await request(app.getHttpServer()).delete(`/fork/search-presets/${id}`).expect(204);
    await request(app.getHttpServer()).get('/fork/search-presets').expect(200, []);
  });

  /** 不允许空条件、任意查询树、用户范围、无效日期或非法数值进入登记表。 */
  it('rejects non-atomic or malformed conditions and duplicate names', async () => {
    const server = app.getHttpServer();
    for (const conditions of [
      {},
      { userIds: [second.id] },
      { filter: { or: [] } },
      { takenAfter: 'tomorrow' },
      { exifConditions: [{ field: 'iso', operator: 'gte', value: -1 }] },
    ]) {
      await request(server).post('/fork/search-presets').send({ name: 'Invalid', conditions }).expect(400);
    }
    await request(server)
      .post('/fork/search-presets')
      .send({ name: 'Duplicate', conditions: { rating: null } })
      .expect(201);
    await request(server)
      .post('/fork/search-presets')
      .send({ name: 'Duplicate', conditions: { isFavorite: true } })
      .expect(409);
    // 改名冲突必须保留原记录的名称及全部条件，客户端才能安全保留草稿再读取。
    const other = await request(server)
      .post('/fork/search-presets')
      .send({ name: 'Other', conditions: { city: 'Synthetic City', rating: null } })
      .expect(201);
    await request(server)
      .patch(`/fork/search-presets/${other.body.id}`)
      .send({ name: 'Duplicate', conditions: { isFavorite: true } })
      .expect(409);
    const list = await request(server).get('/fork/search-presets').expect(200);
    expect(list.body).toContainEqual(other.body);
    await request(server)
      .patch('/fork/search-presets/invalid')
      .send({ name: 'Invalid', conditions: { isFavorite: true } })
      .expect(400);
  });
  /** 目录持久化真实分组，文件夹不能跨账号引用；删除后规则完整回到未分组。 */
  it('organizes rules in owned one-level folders and preserves rules on folder deletion', async () => {
    const server = app.getHttpServer();
    const folder = await request(server).post('/fork/search-presets/folders').send({ name: ' Travel ' }).expect(201);
    const folderId = folder.body.id as string;
    expect(folder.body.name).toBe('Travel');
    await request(server).post('/fork/search-presets/folders').send({ name: 'Travel' }).expect(409);
    await request(server).post('/fork/search-presets/folders').send({ name: 'Nested', parentId: folderId }).expect(400);
    const conditions = { city: 'Kyoto', isFavorite: true };
    const rule = await request(server)
      .post('/fork/search-presets')
      .send({ name: 'Travel favorites', conditions, folderId })
      .expect(201);
    const id = rule.body.id as string;
    const createdCatalog = await request(server).get('/fork/search-presets/catalog').expect(200);
    expect(createdCatalog.body).toMatchObject({
      folders: [{ id: folderId, name: 'Travel' }],
      presets: expect.arrayContaining([{ id, name: 'Travel favorites', conditions, folderId }]),
    });
    // 新仓库读取同一个真实库，证明分组不是进程内缓存或浏览器本地状态。
    const reloaded = await new SearchPresetRepository(db).getCatalog(first.id);
    expect(reloaded.presets.find((item) => item.id === id)?.folderId).toBe(folderId);
    app.authenticate.mockResolvedValue(AuthFactory.from(second).session().build());
    await request(server).get('/fork/search-presets/catalog').expect(200, { folders: [], presets: [] });
    await request(server)
      .post('/fork/search-presets')
      .send({ name: 'Foreign folder', conditions, folderId })
      .expect(404);
    await request(server)
      .patch('/fork/search-presets/folders/' + folderId)
      .send({ name: 'Stolen' })
      .expect(404);
    await request(server)
      .delete('/fork/search-presets/folders/' + folderId)
      .expect(404);
    app.authenticate.mockResolvedValue(auth);
    await request(server)
      .patch('/fork/search-presets/folders/' + folderId)
      .send({ name: 'Trips' })
      .expect(200);
    await request(server)
      .delete('/fork/search-presets/folders/' + folderId)
      .expect(204);
    const response = await request(server).get('/fork/search-presets/catalog').expect(200);
    const catalog = response.body;
    expect(catalog.folders).toEqual([]);
    expect(catalog.presets.find((item: { id: string }) => item.id === id)).toEqual({
      id,
      name: 'Travel favorites',
      conditions,
      folderId: null,
    });
    // 旧登记弹框没有folderId时更新名称，不应意外解除分组；显式null才移回未分组。
    const next = await request(server).post('/fork/search-presets/folders').send({ name: 'Equipment' }).expect(201);
    await request(server)
      .patch('/fork/search-presets/' + id)
      .send({ name: 'Travel favorites', conditions, folderId: next.body.id })
      .expect(200);
    await request(server)
      .patch('/fork/search-presets/' + id)
      .send({ name: 'Renamed', conditions })
      .expect(200);
    const renamed = await new SearchPresetRepository(db).getCatalog(first.id);
    expect(renamed.presets.find((item) => item.id === id)?.folderId).toBe(next.body.id);
    await request(server)
      .patch('/fork/search-presets/' + id)
      .send({ name: 'Renamed', conditions, folderId: null })
      .expect(200);
    const ungrouped = await new SearchPresetRepository(db).getCatalog(first.id);
    expect(ungrouped.presets.find((item) => item.id === id)?.folderId).toBeNull();
  });
  /** 排序只更新位置，不覆盖JSON；跨账号和过期/跨组锚点必须整体拒绝。 */
  it('persists atomic moves, isolates owners and serializes concurrent moves', async () => {
    const server = app.getHttpServer();
    const folderA = (await request(server).post('/fork/search-presets/folders').send({ name: 'Move A' }).expect(201))
      .body.id;
    const folderB = (await request(server).post('/fork/search-presets/folders').send({ name: 'Move B' }).expect(201))
      .body.id;
    const rules = [];
    for (const name of ['Move one', 'Move two', 'Move three']) {
      const response = await request(server)
        .post('/fork/search-presets')
        .send({ name, folderId: folderA, conditions: { model: name } })
        .expect(201);
      rules.push(response.body as { id: string; name: string; conditions: { model: string } });
    }
    const [one, two, three] = rules;
    await request(server)
      .patch('/fork/search-presets/' + three.id + '/position')
      .send({ folderId: folderA, beforeId: one.id })
      .expect(204);
    let catalog = await new SearchPresetRepository(db).getCatalog(first.id);
    expect(catalog.presets.filter((rule) => rule.folderId === folderA).map((rule) => rule.id)).toEqual([
      three.id,
      one.id,
      two.id,
    ]);
    await request(server)
      .patch('/fork/search-presets/' + one.id + '/position')
      .send({ folderId: folderB, beforeId: null })
      .expect(204);
    // 锚点不在目标组，或同一请求夹带条件时，原目录必须保持原样。
    const before = await new SearchPresetRepository(db).getCatalog(first.id);
    await request(server)
      .patch('/fork/search-presets/' + two.id + '/position')
      .send({ folderId: folderB, beforeId: three.id })
      .expect(404);
    await request(server)
      .patch('/fork/search-presets/' + two.id + '/position')
      .send({ folderId: null, beforeId: null, conditions: { isFavorite: true } })
      .expect(400);
    app.authenticate.mockResolvedValue(AuthFactory.from(second).session().build());
    await request(server)
      .patch('/fork/search-presets/' + one.id + '/position')
      .send({ folderId: null, beforeId: null })
      .expect(404);
    const outsider = (
      await request(server)
        .post('/fork/search-presets')
        .send({ name: 'Outsider', conditions: { isFavorite: true } })
        .expect(201)
    ).body;
    await request(server)
      .patch('/fork/search-presets/' + outsider.id + '/position')
      .send({ folderId: folderA, beforeId: null })
      .expect(404);
    expect(await new SearchPresetRepository(db).getCatalog(first.id)).toEqual(before);
    app.authenticate.mockResolvedValue(auth);
    await Promise.all([
      request(server)
        .patch('/fork/search-presets/' + three.id + '/position')
        .send({ folderId: folderB, beforeId: null })
        .expect(204),
      request(server)
        .patch('/fork/search-presets/' + two.id + '/position')
        .send({ folderId: null, beforeId: null })
        .expect(204),
    ]);
    catalog = await new SearchPresetRepository(db).getCatalog(first.id);
    for (const rule of rules)
      expect(catalog.presets.find((item) => item.id === rule.id)?.conditions).toEqual(rule.conditions);
    expect(catalog.presets.filter((rule) => rule.folderId === folderB).map((rule) => rule.id)).toEqual([
      one.id,
      three.id,
    ]);
    expect(catalog.presets.find((rule) => rule.id === two.id)?.folderId).toBeNull();
  });
});
