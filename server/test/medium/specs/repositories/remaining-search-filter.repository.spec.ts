import type { Kysely } from 'kysely';
import request from 'supertest';
import { ForkSearchController } from 'src/controllers/fork-search.controller.js';
import { SearchController } from 'src/controllers/search.controller.js';
import type { SearchFilter } from 'src/dtos/search.dto.js';
import { AssetType, AssetVisibility } from 'src/enum.js';
import { AccessRepository } from 'src/repositories/access.repository.js';
import { AlbumRepository } from 'src/repositories/album.repository.js';
import { LoggingRepository } from 'src/repositories/logging.repository.js';
import { SearchRepository } from 'src/repositories/search.repository.js';
import { TagRepository } from 'src/repositories/tag.repository.js';
import type { DB } from 'src/schema/index.js';
import { SearchService } from 'src/services/search.service.js';
import { AssetExifFactory } from 'test/factories/asset-exif.factory.js';
import { AuthFactory } from 'test/factories/auth.factory.js';
import { UserFactory } from 'test/factories/user.factory.js';
import { mediumFactory } from 'test/medium.factory.js';
import { controllerSetup, getKyselyDB, newTestService, type ControllerContext, type ServiceMocks } from 'test/utils.js';

/** 合成媒体的分类证据；尺寸用于asset行，EXIF尺寸仅在全景导出夹具中显式覆盖。 */
interface MediaFixture {
  type: AssetType;
  width: number;
  height: number;
  make: string;
  model: string;
  originalFileName?: string;
  projectionType?: string;
  exifImageWidth?: number;
  exifImageHeight?: number;
}

/** 每个业务组合共享双入口分页断言；expected为独立指定的正确媒体，excluded只违反媒体条件。 */
interface FilterScenario {
  name: string;
  filter: SearchFilter;
  expected: MediaFixture[];
  excluded: MediaFixture[];
  untagged?: boolean;
}

const image: MediaFixture = {
  type: AssetType.Image,
  width: 1179,
  height: 2556,
  make: 'Synthetic Camera',
  model: 'Synthetic Model A',
};
const phone: MediaFixture = { ...image, type: AssetType.Video, width: 1920, height: 1080, make: 'Apple' };
const switchImage: MediaFixture = { ...image, width: 1280, height: 720, make: 'Nintendo co., ltd' };
const panorama: MediaFixture = { ...image, width: 4000, height: 2000 };
const scenarios: FilterScenario[] = [
  {
    name: 'phone-video-1080p',
    filter: { isPhoneVideo: { eq: true }, resolution: { eq: '1080p' } },
    expected: [phone, { ...phone, width: 1080, height: 1920, model: 'Synthetic Model B' }, phone],
    excluded: [
      { ...phone, make: 'Other Camera' },
      { ...phone, width: 3840, height: 2160 },
    ],
  },
  {
    name: 'phone-screenshot',
    filter: { isScreenshot: { eq: true } },
    expected: [image, { ...image, model: 'Synthetic Model B' }, image],
    excluded: [
      { ...image, width: 2556, height: 1179 },
      { ...image, type: AssetType.Video },
    ],
  },
  {
    name: 'delta-screenshot',
    filter: { isDeltaScreenshot: { eq: true } },
    expected: [
      { ...image, width: 1680, height: 1120 },
      { ...image, width: 1680, height: 1120, model: 'Synthetic Model B' },
      { ...image, width: 1680, height: 1120 },
    ],
    excluded: [
      { ...image, width: 1120, height: 1680 },
      { ...image, width: 1680, height: 1119 },
    ],
  },
  {
    name: 'steam-screenshot-2k',
    filter: { isSteamScreenshot: { eq: true }, resolution: { eq: '2k' } },
    expected: [
      { ...image, width: 2560, height: 1440 },
      { ...image, width: 2560, height: 1440, model: 'Synthetic Model B' },
      { ...image, width: 2560, height: 1440 },
    ],
    excluded: [
      { ...image, width: 1440, height: 2560 },
      { ...image, width: 2560, height: 1439 },
    ],
  },
  {
    name: 'switch-screenshot-720p',
    filter: { isSwitchScreenshot: { eq: true }, resolution: { eq: '720p' } },
    expected: [switchImage, { ...switchImage, model: 'Synthetic Model B' }, switchImage],
    excluded: [
      { ...switchImage, make: 'Other Console' },
      { ...switchImage, width: 1920, height: 1080 },
    ],
  },
  {
    name: '3ds-screenshot',
    filter: { isNintendo3dsScreenshot: { eq: true } },
    expected: [
      { ...image, width: 400, height: 240 },
      { ...image, width: 400, height: 240, model: 'Synthetic Model B' },
      { ...image, width: 400, height: 240 },
    ],
    excluded: [
      { ...image, width: 240, height: 400 },
      { ...image, width: 400, height: 239 },
    ],
  },
  {
    name: 'panorama',
    filter: { isPanorama: { eq: true } },
    expected: [
      { ...panorama, originalFileName: 'synthetic.insp' },
      { ...panorama, projectionType: 'EQUIRECTANGULAR', model: 'Synthetic Model B' },
      {
        ...panorama,
        make: 'Arashi Vision',
        model: 'Insta360 X5',
        exifImageWidth: 11_904,
        exifImageHeight: 5952,
      },
    ],
    excluded: [panorama, { ...panorama, projectionType: 'FISHEYE' }],
  },
  {
    name: 'resolution-4k',
    filter: { resolution: { eq: '4k' } },
    expected: [
      { ...image, width: 3840, height: 2160 },
      { ...image, width: 2160, height: 3840, model: 'Synthetic Model B' },
      { ...image, type: AssetType.Video, width: 4096, height: 2160 },
    ],
    excluded: [
      { ...image, width: 3840, height: 2159 },
      { ...image, width: 4095, height: 2160 },
    ],
  },
  {
    name: 'untagged-device-models',
    filter: { isScreenshot: { eq: true } },
    expected: [image, { ...image, model: 'Synthetic Model B' }, image],
    excluded: [{ ...image, width: 2556, height: 1179 }],
    untagged: true,
  },
];

/** 公开HTTP入口接真实筛选SQL；认证和ML仅用合成替身，不启动生产应用或读取媒体文件。 */
describe('Remaining search filters HTTP integration', () => {
  let db: Kysely<DB>;
  let app: ControllerContext;
  let mocks: ServiceMocks;
  let selectedTagIds: string[];
  const expectedIds = new Map<string, string[]>();
  const owner = UserFactory.create({ email: 'owner@remaining-filter.invalid' });
  const other = UserFactory.create({ email: 'other@remaining-filter.invalid' });
  const queryVector = JSON.stringify([1, ...Array.from({ length: 511 }, () => 0)]);
  const matchingVector = JSON.stringify([1, 0.2, ...Array.from({ length: 510 }, () => 0)]);

  /** 创建真实标签闭包、合成资产和固定向量；更近/更新的反例使分页后再过滤无法蒙混通过。 */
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
    const tags = new TagRepository(db, LoggingRepository.create());
    const root = await tags.create({ userId: owner.id, value: 'Synthetic Root' });
    const child = await tags.create({ userId: owner.id, value: 'Synthetic Root/Child', parentId: root.id });
    const grandchild = await tags.create({
      userId: owner.id,
      value: 'Synthetic Root/Child/Grandchild',
      parentId: child.id,
    });
    const sibling = await tags.create({ userId: owner.id, value: 'Synthetic Root/Sibling', parentId: root.id });
    const alternative = await tags.create({ userId: owner.id, value: 'Synthetic Alternative' });
    selectedTagIds = [child.id, alternative.id];

    for (const scenario of scenarios) {
      const ids: string[] = [];
      const selected = scenario.expected[0];
      const validTags = scenario.untagged ? [] : [grandchild.id];
      // 每个反例只改变账号、型号、标签或媒体证据；祖先和兄弟不是选中标签的后代。
      const rows = [
        ...scenario.expected.map((media, index) => ({
          media,
          ownerId: owner.id,
          tagIds: scenario.untagged
            ? []
            : index === 2
              ? [alternative.id]
              : index === 1
                ? [child.id, grandchild.id]
                : validTags,
          matches: true,
        })),
        { media: selected, ownerId: other.id, tagIds: validTags, matches: false },
        { media: { ...selected, model: 'Excluded Model' }, ownerId: owner.id, tagIds: validTags, matches: false },
        { media: selected, ownerId: owner.id, tagIds: [root.id], matches: false },
        { media: selected, ownerId: owner.id, tagIds: [sibling.id], matches: false },
        ...scenario.excluded.map((media) => ({ media, ownerId: owner.id, tagIds: validTags, matches: false })),
      ];
      for (const [index, { media, ownerId, tagIds, matches }] of rows.entries()) {
        const { make, model, projectionType, exifImageWidth, exifImageHeight, originalFileName, ...dimensions } = media;
        const asset = mediumFactory.assetInsert({
          ...dimensions,
          ownerId,
          visibility: AssetVisibility.Timeline,
          originalPath: `/synthetic/remaining-filter/${scenario.name}/${index}.jpg`,
          originalFileName: originalFileName ?? `${index}.jpg`,
          fileCreatedAt: new Date(matches ? '2020-01-01T00:00:00Z' : '2030-01-01T00:00:00Z'),
        });
        await db.insertInto('asset').values(asset).execute();
        await db
          .insertInto('asset_exif')
          .values(
            AssetExifFactory.create({
              assetId: asset.id,
              city: scenario.name,
              make,
              model,
              projectionType: projectionType ?? null,
              exifImageWidth: exifImageWidth ?? media.width,
              exifImageHeight: exifImageHeight ?? media.height,
            }),
          )
          .execute();
        await db
          .insertInto('smart_search')
          .values({ assetId: asset.id, embedding: matches ? matchingVector : queryVector })
          .execute();
        if (tagIds.length > 0)
          await db
            .insertInto('tag_asset')
            .values(tagIds.map((tagId) => ({ assetId: asset.id, tagId })))
            .execute();
        if (matches) ids.push(asset.id);
      }
      expectedIds.set(scenario.name, ids);
    }
    const fixture = newTestService(SearchService, {
      search: new SearchRepository(db),
      album: new AlbumRepository(db),
      access: new AccessRepository(db),
    });
    mocks = fixture.mocks;
    mocks.partner.getAll.mockResolvedValue([]);
    mocks.machineLearning.encodeText.mockResolvedValue(queryVector);
    app = await controllerSetup(
      [SearchController, ForkSearchController],
      [{ provide: SearchService, useValue: fixture.sut }],
    );
  });

  /** 每项以同一非提权账号开始，保留数据库夹具但清理HTTP及ML调用记录。 */
  beforeEach(() => {
    app.reset();
    app.authenticate.mockResolvedValue(AuthFactory.from(owner).session().build());
    mocks.machineLearning.encodeText.mockClear();
  });

  /** 只回收本应用和独立测试库连接；容器由原globalSetup管理。 */
  afterAll(async () => {
    await app?.close();
    await db?.destroy();
  });

  describe.each(['/search/metadata', '/fork/search/smart'])('%s', (route) => {
    /** scenario决定媒体组合；HTTP条件沿用Web映射，首屏和续屏必须组成三个独立预期ID。 */
    it.each(scenarios)('filters $name before pagination with tags and device models', async (scenario) => {
      const ranked = route === '/fork/search/smart';
      const filter: SearchFilter = {
        ...scenario.filter,
        city: { eq: scenario.name },
        visibility: { eq: AssetVisibility.Timeline },
        trashedAt: { eq: null },
        model: { in: [...new Set(scenario.expected.map(({ model }) => model))] },
        ...(scenario.untagged ? { hasTags: { eq: false } } : { tagIds: { any: selectedTagIds } }),
      };
      // 各组合使用不同英文查询避免前项缓存；同一查询的续页应复用服务既有向量缓存。
      const body = { size: 2, filter, ...(ranked && { query: `synthetic ranking ${scenario.name}` }) };
      const first = await request(app.getHttpServer()).post(route).send(body).expect(200);
      expect(first.body.assets.items).toHaveLength(2);
      expect(first.body.assets.nextPage).toBeNull();
      expect(first.body.assets.nextCursor).toEqual(expect.any(String));
      const last = await request(app.getHttpServer())
        .post(route)
        .send({ ...body, cursor: first.body.assets.nextCursor })
        .expect(200);
      expect(last.body.assets.items).toHaveLength(1);
      expect(last.body.assets.nextPage).toBeNull();
      expect(last.body.assets.nextCursor).toBeNull();
      const ids = [...first.body.assets.items, ...last.body.assets.items].map((asset: { id: string }) => asset.id);
      expect(new Set(ids).size).toBe(3);
      expect(ids.toSorted()).toEqual(expectedIds.get(scenario.name)?.toSorted());
      if (ranked) {
        expect(ids).toEqual(expectedIds.get(scenario.name)?.toSorted());
        expect(mocks.machineLearning.encodeText).toHaveBeenCalledTimes(1);
      } else {
        expect(mocks.machineLearning.encodeText).not.toHaveBeenCalled();
      }
    });
  });
});
