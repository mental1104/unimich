import { BadRequestException, UnauthorizedException } from '@nestjs/common';
import { beforeEach, vitest } from 'vitest';
import { mapAsset } from 'src/dtos/asset-response.dto.js';
import { SearchSuggestionType } from 'src/dtos/search.dto.js';
import { AssetVisibility } from 'src/enum.js';
import { SearchService } from 'src/services/search.service.js';
import { AssetFactory } from 'test/factories/asset.factory.js';
import { AuthFactory } from 'test/factories/auth.factory.js';
import { authStub } from 'test/fixtures/auth.stub.js';
import { getForAsset } from 'test/mappers.js';
import { newUuid } from 'test/small.factory.js';
import { ServiceMocks, newTestService } from 'test/utils.js';

vitest.useFakeTimers();

describe(SearchService.name, () => {
  let sut: SearchService;
  let mocks: ServiceMocks;

  /** 默认没有匹配相簿；让普通智能搜索继续覆盖模型分支，专门的相簿用例可单独覆盖返回值。 */
  beforeEach(() => {
    ({ sut, mocks } = newTestService(SearchService));
    mocks.partner.getAll.mockResolvedValue([]);
    mocks.album.searchIdsByText.mockResolvedValue([]);
  });

  it('should work', () => {
    expect(sut).toBeDefined();
  });

  describe('searchPerson', () => {
    it('should pass options to search', async () => {
      const auth = AuthFactory.create();
      const name = 'foo';

      mocks.person.getByName.mockResolvedValue([]);

      await sut.searchPerson(auth, { name, withHidden: false });

      expect(mocks.person.getByName).toHaveBeenCalledWith(auth.user.id, name, { withHidden: false });

      await sut.searchPerson(auth, { name, withHidden: true });

      expect(mocks.person.getByName).toHaveBeenCalledWith(auth.user.id, name, { withHidden: true });
    });
  });

  describe('searchPlaces', () => {
    it('should search places', async () => {
      mocks.search.searchPlaces.mockResolvedValue([
        {
          id: 42,
          name: 'my place',
          latitude: 420,
          longitude: 69,
          admin1Code: null,
          admin1Name: null,
          admin2Code: null,
          admin2Name: null,
          alternateNames: null,
          countryCode: 'US',
          modificationDate: new Date(),
        },
      ]);

      await sut.searchPlaces({ name: 'place' });
      expect(mocks.search.searchPlaces).toHaveBeenCalledWith('place');
    });
  });

  describe('getExploreData', () => {
    it('should get recent assets and assets by city and tag', async () => {
      const auth = AuthFactory.create();
      const asset = AssetFactory.from()
        .exif({ latitude: 42, longitude: 69, city: 'city', state: 'state', country: 'country' })
        .build();
      mocks.asset.getAssetIdByCity.mockResolvedValue({
        fieldName: 'exifInfo.city',
        items: [{ value: 'city', data: asset.id }],
      });
      mocks.asset.getRecentlyCreatedAssetIds.mockResolvedValue({
        fieldName: 'createdAt',
        items: [{ value: asset.createdAt, data: asset.id }],
      });
      mocks.asset.getByIdsWithAllRelationsButStacks.mockResolvedValue([asset as never]);
      const expectedResponse = [
        { fieldName: 'exifInfo.city', items: [{ value: 'city', data: mapAsset(getForAsset(asset)) }] },
        {
          fieldName: 'createdAt',
          items: [{ value: asset.createdAt.toISOString(), data: mapAsset(getForAsset(asset)) }],
        },
      ];

      const result = await sut.getExploreData(auth);

      expect(result).toEqual(expectedResponse);
    });
  });

  describe('getSearchSuggestions', () => {
    it('should return search suggestions for country', async () => {
      mocks.search.getCountries.mockResolvedValue(['USA']);
      mocks.partner.getAll.mockResolvedValue([]);

      await expect(
        sut.getSearchSuggestions(authStub.user1, { includeNull: false, type: SearchSuggestionType.COUNTRY }),
      ).resolves.toEqual(['USA']);
      expect(mocks.search.getCountries).toHaveBeenCalledWith([authStub.user1.user.id]);
    });

    it('should return search suggestions for country (including null)', async () => {
      mocks.search.getCountries.mockResolvedValue(['USA']);
      mocks.partner.getAll.mockResolvedValue([]);

      await expect(
        sut.getSearchSuggestions(authStub.user1, { includeNull: true, type: SearchSuggestionType.COUNTRY }),
      ).resolves.toEqual(['USA', null]);
      expect(mocks.search.getCountries).toHaveBeenCalledWith([authStub.user1.user.id]);
    });

    it('should return search suggestions for state', async () => {
      mocks.search.getStates.mockResolvedValue(['California']);
      mocks.partner.getAll.mockResolvedValue([]);

      await expect(
        sut.getSearchSuggestions(authStub.user1, { includeNull: false, type: SearchSuggestionType.STATE }),
      ).resolves.toEqual(['California']);
      expect(mocks.search.getStates).toHaveBeenCalledWith([authStub.user1.user.id], expect.anything());
    });

    it('should return search suggestions for state (including null)', async () => {
      mocks.search.getStates.mockResolvedValue(['California']);
      mocks.partner.getAll.mockResolvedValue([]);

      await expect(
        sut.getSearchSuggestions(authStub.user1, { includeNull: true, type: SearchSuggestionType.STATE }),
      ).resolves.toEqual(['California', null]);
      expect(mocks.search.getStates).toHaveBeenCalledWith([authStub.user1.user.id], expect.anything());
    });

    it('should return search suggestions for city', async () => {
      mocks.search.getCities.mockResolvedValue(['Denver']);
      mocks.partner.getAll.mockResolvedValue([]);

      await expect(
        sut.getSearchSuggestions(authStub.user1, { includeNull: false, type: SearchSuggestionType.CITY }),
      ).resolves.toEqual(['Denver']);
      expect(mocks.search.getCities).toHaveBeenCalledWith([authStub.user1.user.id], expect.anything());
    });

    it('should return search suggestions for city (including null)', async () => {
      mocks.search.getCities.mockResolvedValue(['Denver']);
      mocks.partner.getAll.mockResolvedValue([]);

      await expect(
        sut.getSearchSuggestions(authStub.user1, { includeNull: true, type: SearchSuggestionType.CITY }),
      ).resolves.toEqual(['Denver', null]);
      expect(mocks.search.getCities).toHaveBeenCalledWith([authStub.user1.user.id], expect.anything());
    });

    it('should return search suggestions for camera make', async () => {
      mocks.search.getCameraMakes.mockResolvedValue(['Nikon']);
      mocks.partner.getAll.mockResolvedValue([]);

      await expect(
        sut.getSearchSuggestions(authStub.user1, { includeNull: false, type: SearchSuggestionType.CAMERA_MAKE }),
      ).resolves.toEqual(['Nikon']);
      expect(mocks.search.getCameraMakes).toHaveBeenCalledWith([authStub.user1.user.id], expect.anything());
    });

    it('should return search suggestions for camera make (including null)', async () => {
      mocks.search.getCameraMakes.mockResolvedValue(['Nikon']);
      mocks.partner.getAll.mockResolvedValue([]);

      await expect(
        sut.getSearchSuggestions(authStub.user1, { includeNull: true, type: SearchSuggestionType.CAMERA_MAKE }),
      ).resolves.toEqual(['Nikon', null]);
      expect(mocks.search.getCameraMakes).toHaveBeenCalledWith([authStub.user1.user.id], expect.anything());
    });

    it('should return search suggestions for camera model', async () => {
      mocks.search.getCameraModels.mockResolvedValue(['Fujifilm X100VI']);
      mocks.partner.getAll.mockResolvedValue([]);

      await expect(
        sut.getSearchSuggestions(authStub.user1, { includeNull: false, type: SearchSuggestionType.CAMERA_MODEL }),
      ).resolves.toEqual(['Fujifilm X100VI']);
      expect(mocks.search.getCameraModels).toHaveBeenCalledWith([authStub.user1.user.id], expect.anything());
    });

    it('should return search suggestions for camera model (including null)', async () => {
      mocks.search.getCameraModels.mockResolvedValue(['Fujifilm X100VI']);
      mocks.partner.getAll.mockResolvedValue([]);

      await expect(
        sut.getSearchSuggestions(authStub.user1, { includeNull: true, type: SearchSuggestionType.CAMERA_MODEL }),
      ).resolves.toEqual(['Fujifilm X100VI', null]);
      expect(mocks.search.getCameraModels).toHaveBeenCalledWith([authStub.user1.user.id], expect.anything());
    });

    it('should return search suggestions for camera lens model', async () => {
      mocks.search.getCameraLensModels.mockResolvedValue(['10-24mm']);
      mocks.partner.getAll.mockResolvedValue([]);

      await expect(
        sut.getSearchSuggestions(authStub.user1, { includeNull: false, type: SearchSuggestionType.CAMERA_LENS_MODEL }),
      ).resolves.toEqual(['10-24mm']);
      expect(mocks.search.getCameraLensModels).toHaveBeenCalledWith([authStub.user1.user.id], expect.anything());
    });

    it('should return search suggestions for camera lens model (including null)', async () => {
      mocks.search.getCameraLensModels.mockResolvedValue(['10-24mm']);
      mocks.partner.getAll.mockResolvedValue([]);

      await expect(
        sut.getSearchSuggestions(authStub.user1, { includeNull: true, type: SearchSuggestionType.CAMERA_LENS_MODEL }),
      ).resolves.toEqual(['10-24mm', null]);
      expect(mocks.search.getCameraLensModels).toHaveBeenCalledWith([authStub.user1.user.id], expect.anything());
    });
  });

  describe('new shape routing', () => {
    /** 中文与EXIF文本转换不能丢掉官方平铺镜头条件，两条分支都不需要向量推理。 */
    it.each(['ISO >= 400', '合成查询'])('preserves lens constraints on parsed smart paths %#', async (query) => {
      const auth = AuthFactory.create();
      mocks.search.searchMetadataV3.mockResolvedValue({ hasNextPage: false, items: [] });
      mocks.search.searchRandomPageV3.mockResolvedValue({ hasNextPage: false, items: [] });
      await sut.searchSmart(auth, { query, size: 10, page: 1, lensModel: 'Synthetic Lens' });
      const call = mocks.search.searchMetadataV3.mock.lastCall ?? mocks.search.searchRandomPageV3.mock.lastCall;
      expect(call?.[1].filter?.lensModel).toEqual({ eq: 'Synthetic Lens' });
      expect(mocks.search.searchMetadataV3.mock.calls.length + mocks.search.searchRandomPageV3.mock.calls.length).toBe(
        1,
      );
      expect(mocks.machineLearning.encodeText).not.toHaveBeenCalled();
    });

    /** 从文字提取EXIF时保留客户端已选的平铺约束；页码和账号范围也不能被重置。 */
    it('preserves selected legacy filters when extracting numeric EXIF text', async () => {
      const auth = AuthFactory.create();
      const personId = newUuid();
      const takenAfter = new Date('2026-03-08T00:00:00Z');
      mocks.search.searchMetadataV3.mockResolvedValue({ hasNextPage: true, items: [] });
      const result = await sut.searchSmart(auth, {
        query: 'ISO >= 400',
        size: 10,
        page: 2,
        visibility: AssetVisibility.Archive,
        isFavorite: true,
        country: 'Synthetic Country',
        state: 'Synthetic State',
        city: 'Synthetic City',
        make: 'Synthetic Make',
        model: 'Synthetic Model',
        personIds: [personId],
        takenAfter,
        rating: null,
      });
      expect(mocks.search.searchMetadataV3).toHaveBeenCalledWith(
        { take: 10, skip: 10 },
        expect.objectContaining({
          filter: expect.objectContaining({
            iso: { gte: 400 },
            visibility: { eq: AssetVisibility.Archive },
            isFavorite: { eq: true },
            country: { eq: 'Synthetic Country' },
            state: { eq: 'Synthetic State' },
            city: { eq: 'Synthetic City' },
            make: { eq: 'Synthetic Make' },
            model: { eq: 'Synthetic Model' },
            personIds: { any: [personId] },
            takenAt: { gte: takenAfter },
            rating: { eq: null },
            trashedAt: { eq: null },
          }),
        }),
        expect.objectContaining({ userIds: [auth.user.id] }),
      );
      expect(result.assets.nextPage).toBe('3');
      expect(result.assets.nextCursor).toBeNull();
      expect(mocks.machineLearning.encodeText).not.toHaveBeenCalled();
    });

    /** 显式包含回收站或离线搜索继续沿用旧式包含规则，不因转换额外排除数据。 */
    it.each([{ withDeleted: true }, { isOffline: true }])('preserves explicit trash inclusion %j', async (options) => {
      const auth = AuthFactory.create();
      mocks.search.searchMetadataV3.mockResolvedValue({ hasNextPage: false, items: [] });
      await sut.searchSmart(auth, { query: 'ISO >= 400', size: 10, ...options });
      const filter = mocks.search.searchMetadataV3.mock.lastCall?.[1].filter;
      expect(filter).toBeDefined();
      expect(filter?.trashedAt).toBeUndefined();
      if ('isOffline' in options) expect(filter?.isOffline).toEqual({ eq: true });
    });

    /** 旧式回收时间边界自动包含回收记录，即使withDeleted显式false也不能丢掉边界。 */
    it('preserves explicit trashed date bounds during EXIF conversion', async () => {
      const auth = AuthFactory.create();
      const after = new Date('2025-12-31T00:00:00Z');
      const before = new Date('2026-01-02T00:00:00Z');
      mocks.search.searchMetadataV3.mockResolvedValue({ hasNextPage: false, items: [] });
      await sut.searchSmart(auth, {
        query: 'ISO >= 400',
        size: 10,
        withDeleted: false,
        trashedAfter: after,
        trashedBefore: before,
      });
      expect(mocks.search.searchMetadataV3.mock.lastCall?.[1].filter?.trashedAt).toEqual({ gte: after, lte: before });
    });

    /** 平铺locked限制在EXIF转换后仍须触发二次认证，不能退化为普通未锁定搜索。 */
    it('requires elevated access for locked assets after EXIF extraction', async () => {
      const auth = AuthFactory.from().session().build();
      await expect(
        sut.searchSmart(auth, { query: 'ISO >= 400', size: 10, visibility: AssetVisibility.Locked }),
      ).rejects.toBeInstanceOf(UnauthorizedException);
      expect(mocks.search.searchMetadataV3).not.toHaveBeenCalled();
    });

    /** 已有结构化上界与其他条件保留，文本中增加的下界不能覆盖它们。 */
    it('combines extracted EXIF bounds with existing structured conditions', async () => {
      const auth = AuthFactory.create();
      mocks.search.searchMetadataV3.mockResolvedValue({ hasNextPage: false, items: [] });
      await sut.searchSmart(auth, {
        query: 'ISO >= 400',
        size: 10,
        filter: { iso: { lte: 1600 }, city: { eq: 'Synthetic City' } },
      });
      expect(mocks.search.searchMetadataV3).toHaveBeenCalledWith(
        expect.anything(),
        expect.objectContaining({
          filter: expect.objectContaining({ iso: { gte: 400, lte: 1600 }, city: { eq: 'Synthetic City' } }),
        }),
        expect.anything(),
      );
    });

    /** 普通文字和非法EXIF表达式继续走原分页，不因附带地点筛选而被升级为无分页V3。 */
    it.each(['synthetic', 'ISO > 1/0'])('keeps legacy paging without a valid EXIF expression: %s', async (query) => {
      const auth = AuthFactory.create();
      mocks.machineLearning.encodeText.mockResolvedValue('[1, 2, 3]');
      mocks.search.searchSmart.mockResolvedValue({ hasNextPage: true, items: [] });
      const result = await sut.searchSmart(auth, { query, city: 'Synthetic City', size: 10, page: 2 });
      expect(mocks.search.searchSmart).toHaveBeenCalledWith(
        { page: 2, size: 10 },
        expect.objectContaining({ city: 'Synthetic City' }),
      );
      expect(mocks.search.searchSmartV3).not.toHaveBeenCalled();
      expect(result.assets.nextPage).toBe('3');
    });

    /** 目录命中仍必须遵守锁定资产的二次认证，不能经随机相簿查询绕开。 */
    it('requires elevated access for locked assets after a directory match', async () => {
      mocks.album.searchIdsByText.mockResolvedValue([newUuid()]);
      const auth = AuthFactory.from().session().build();
      await expect(
        sut.searchMetadata(auth, { size: 10, description: 'Travel', visibility: AssetVisibility.Locked }),
      ).rejects.toBeInstanceOf(UnauthorizedException);
      await expect(
        sut.searchSmart(auth, { size: 10, query: 'Travel', visibility: AssetVisibility.Locked }),
      ).rejects.toBeInstanceOf(UnauthorizedException);
      expect(mocks.search.searchRandomPage).not.toHaveBeenCalled();
    });

    /** 已选相簿代表明确范围；目录同名不能扩展该范围。 */
    it('keeps explicit album restrictions and shared link boundaries', async () => {
      const auth = AuthFactory.create();
      const albumId = newUuid();
      mocks.access.album.checkOwnerAccess.mockResolvedValue(new Set([albumId]));
      mocks.search.searchMetadata.mockResolvedValue({ hasNextPage: false, items: [] });
      await sut.searchMetadata(auth, { size: 10, description: 'Travel', albumIds: [albumId] });
      mocks.search.searchMetadataV3.mockResolvedValue({ hasNextPage: false, items: [] });
      await sut.searchMetadata(auth, {
        size: 10,
        filter: { description: { like: 'Travel' }, albumIds: { any: [albumId] } },
      });
      expect(mocks.album.searchIdsByText).not.toHaveBeenCalled();
      await expect(
        sut.searchMetadata(AuthFactory.from().sharedLink().build(), { size: 10, description: 'Travel' }),
      ).rejects.toBeInstanceOf(BadRequestException);
      expect(mocks.album.searchIdsByText).not.toHaveBeenCalled();
    });

    /** 同字段中的其他运算符也是用户的显式约束，只消费实际命中的名称词。 */
    it('preserves a second text operator after consuming the directory keyword', async () => {
      const auth = AuthFactory.create();
      const albumId = newUuid();
      mocks.album.searchIdsByText.mockResolvedValue([albumId]);
      mocks.access.album.checkOwnerAccess.mockResolvedValue(new Set([albumId]));
      mocks.search.searchRandomPageV3.mockResolvedValue({ hasNextPage: false, items: [] });
      await sut.searchMetadata(auth, {
        size: 10,
        filter: { description: { like: 'Travel', eq: 'flower' }, originalFileName: { like: 'camera' } },
      });
      expect(mocks.search.searchRandomPageV3).toHaveBeenCalledWith(
        expect.anything(),
        expect.objectContaining({
          filter: expect.objectContaining({
            description: { eq: 'flower' },
            originalFileName: { like: 'camera' },
            albumIds: { any: [albumId] },
          }),
        }),
        expect.anything(),
        expect.any(String),
        true,
      );
    });

    /** 全景条件作为附加约束传递，不丢失现有用户归属和可见性保护。 */
    it('passes panorama filters through legacy and structured metadata search', async () => {
      const auth = AuthFactory.create();
      mocks.search.searchMetadata.mockResolvedValue({ hasNextPage: false, items: [] });
      await sut.searchMetadata(auth, { size: 1, isPanorama: true });
      expect(mocks.search.searchMetadata).toHaveBeenCalledWith(
        { page: 1, size: 1 },
        expect.objectContaining({ isPanorama: true, userIds: [auth.user.id], visibility: 'not-locked' }),
      );
      mocks.search.searchMetadataV3.mockResolvedValue({ hasNextPage: false, items: [] });
      await sut.searchMetadata(auth, { size: 1, filter: { isPanorama: { eq: true } } });
      expect(mocks.search.searchMetadataV3).toHaveBeenCalledWith(
        expect.anything(),
        expect.objectContaining({ filter: expect.objectContaining({ isPanorama: { eq: true } }) }),
        expect.objectContaining({ userIds: [auth.user.id] }),
      );
    });

    it('should route a filter request to the V3 search and a flat request to the legacy search', async () => {
      const auth = AuthFactory.create();

      mocks.search.searchMetadataV3.mockResolvedValue({ hasNextPage: false, items: [] });
      await sut.searchMetadata(auth, { size: 250, filter: {} });
      expect(mocks.search.searchMetadataV3).toHaveBeenCalled();
      expect(mocks.search.searchMetadata).not.toHaveBeenCalled();

      mocks.search.searchMetadata.mockResolvedValue({ hasNextPage: false, items: [] });
      await sut.searchMetadata(auth, { size: 250, city: 'Oslo' });
      expect(mocks.search.searchMetadata).toHaveBeenCalled();
    });

    it('should route statistics, random, and smart filter requests to their V3 search', async () => {
      const auth = AuthFactory.create();

      mocks.search.searchStatisticsV3.mockResolvedValue({ total: 0 });
      await expect(sut.searchStatistics(auth, { filter: {} })).resolves.toEqual({ total: 0 });

      mocks.search.searchRandomV3.mockResolvedValue([]);
      await expect(sut.searchRandom(auth, { size: 250, filter: {} })).resolves.toEqual([]);

      mocks.search.searchSmartV3.mockResolvedValue({ hasNextPage: false, items: [] });
      mocks.machineLearning.encodeText.mockResolvedValue('[1, 2, 3]');
      await sut.searchSmart(auth, { size: 100, filter: {}, query: 'test' });
      expect(mocks.search.searchSmartV3).toHaveBeenCalledWith(
        { take: 100 },
        expect.objectContaining({ embedding: '[1, 2, 3]' }),
        expect.objectContaining({ lockedOwnerId: expect.any(String) }),
      );
    });

    it('should reject an invalid cursor', async () => {
      await expect(sut.searchMetadata(AuthFactory.create(), { size: 250, cursor: '???' })).rejects.toThrowError(
        new BadRequestException('Invalid cursor'),
      );
    });

    it('should reject an unelevated session whose filter could match locked assets', async () => {
      const filter = { visibility: { in: [AssetVisibility.Locked, AssetVisibility.Timeline] } };
      await expect(sut.searchMetadata(AuthFactory.create(), { size: 250, filter })).rejects.toBeInstanceOf(
        UnauthorizedException,
      );
    });

    it('should reject a shared link whose filter is not confined to albums everywhere', async () => {
      const auth = AuthFactory.from().sharedLink().build();
      const albumId = newUuid();

      await expect(sut.searchMetadata(auth, { size: 250, filter: {} })).rejects.toThrowError(
        new BadRequestException('Shared link access is only allowed in combination with an albumIds filter'),
      );

      await expect(
        sut.searchMetadata(auth, {
          size: 250,
          filter: { or: [{ albumIds: { any: [albumId] } }, { city: { eq: 'Oslo' } }] },
        }),
      ).rejects.toThrowError(
        new BadRequestException('Shared link access is only allowed in combination with an albumIds filter'),
      );
    });

    it('should allow a shared link when every branch is confined to a covered album', async () => {
      const auth = AuthFactory.from().sharedLink().build();
      const albumId = newUuid();

      mocks.access.album.checkSharedLinkAccess.mockResolvedValue(new Set([albumId]));
      mocks.search.searchMetadataV3.mockResolvedValue({ hasNextPage: false, items: [] });

      await expect(
        sut.searchMetadata(auth, { size: 250, filter: { or: [{ albumIds: { any: [albumId] } }] } }),
      ).resolves.toBeDefined();
      expect(mocks.search.searchMetadataV3).toHaveBeenCalled();
    });
  });

  describe('searchSmart', () => {
    beforeEach(() => {
      mocks.search.searchSmart.mockResolvedValue({ hasNextPage: false, items: [] });
      mocks.machineLearning.encodeText.mockResolvedValue('[1, 2, 3]');
    });

    it('should raise a BadRequestException if machine learning is disabled', async () => {
      mocks.systemMetadata.get.mockResolvedValue({
        machineLearning: { enabled: false },
      });

      await expect(sut.searchSmart(authStub.user1, { size: 100, query: 'test' })).rejects.toThrowError(
        new BadRequestException('Smart search is not enabled'),
      );
    });

    it('should raise a BadRequestException if smart search is disabled', async () => {
      mocks.systemMetadata.get.mockResolvedValue({
        machineLearning: { clip: { enabled: false } },
      });

      await expect(sut.searchSmart(authStub.user1, { size: 100, query: 'test' })).rejects.toThrowError(
        new BadRequestException('Smart search is not enabled'),
      );
    });

    it('should work', async () => {
      await sut.searchSmart(authStub.user1, { size: 100, query: 'test' });

      expect(mocks.machineLearning.encodeText).toHaveBeenCalledWith(
        'test',
        expect.objectContaining({ modelName: expect.any(String) }),
      );
      expect(mocks.search.searchSmart).toHaveBeenCalledWith(
        { page: 1, size: 100 },
        {
          query: 'test',
          textQuery: 'test',
          size: 100,
          embedding: '[1, 2, 3]',
          userIds: [authStub.user1.user.id],
          viewingUserId: authStub.user1.user.id,
          visibility: 'not-locked',
        },
      );
    });

    it('should consider page and size parameters', async () => {
      await sut.searchSmart(authStub.user1, { query: 'test', page: 2, size: 50 });

      expect(mocks.machineLearning.encodeText).toHaveBeenCalledWith(
        'test',
        expect.objectContaining({ modelName: expect.any(String) }),
      );
      expect(mocks.search.searchSmart).toHaveBeenCalledWith(
        { page: 2, size: 50 },
        expect.objectContaining({ query: 'test', embedding: '[1, 2, 3]', userIds: [authStub.user1.user.id] }),
      );
    });

    it('should use clip model specified in config', async () => {
      mocks.systemMetadata.get.mockResolvedValue({
        machineLearning: { clip: { modelName: 'ViT-B-16-SigLIP__webli' } },
      });

      await sut.searchSmart(authStub.user1, { size: 100, query: 'test' });

      expect(mocks.machineLearning.encodeText).toHaveBeenCalledWith(
        'test',
        expect.objectContaining({ modelName: 'ViT-B-16-SigLIP__webli' }),
      );
    });

    it('should use language specified in request', async () => {
      await sut.searchSmart(authStub.user1, { size: 100, query: 'test', language: 'de' });

      expect(mocks.machineLearning.encodeText).toHaveBeenCalledWith(
        'test',
        expect.objectContaining({ language: 'de' }),
      );
    });
  });
});
