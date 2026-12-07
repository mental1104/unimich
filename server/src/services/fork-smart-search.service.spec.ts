import { BadRequestException } from '@nestjs/common';
import { ForkSmartSearchDto } from 'src/dtos/fork-smart-search.dto.js';
import { SearchService } from 'src/services/search.service.js';
import { AssetFactory } from 'test/factories/asset.factory.js';
import { AuthFactory } from 'test/factories/auth.factory.js';
import { getForAsset } from 'test/mappers.js';
import { newTestService, type ServiceMocks } from 'test/utils.js';

/** 验证新入口启用续页但不改变官方入口，并拒绝复用已改变条件的令牌。 */
describe('Fork smart search service', () => {
  let sut: SearchService;
  let mocks: ServiceMocks;
  const auth = AuthFactory.create();

  /** 每项测试独立配置合成排名页，不访问模型或数据库。 */
  beforeEach(() => {
    ({ sut, mocks } = newTestService(SearchService));
    mocks.partner.getAll.mockResolvedValue([]);
    mocks.album.searchIdsByText.mockResolvedValue([]);
    mocks.machineLearning.encodeText.mockResolvedValue('[1,0]');
    // 排名返回行不携带人物关联，本夹具明确为空，避免将完整资产的可空人物映射冒充查询行类型。
    mocks.search.searchSmartV3.mockResolvedValue({
      hasNextPage: true,
      items: [{ ...getForAsset(AssetFactory.create()), faces: [] }],
    });
  });

  /** 只有Fork路径返回绑定token；官方V3继续保持单页结果和原仓库参数。 */
  it('paginates the Fork route while leaving the official route without rank cursors', async () => {
    const dto = ForkSmartSearchDto.schema.parse({ query: 'synthetic', size: 1, filter: { rating: { eq: 0 } } });
    const first = await sut.searchForkSmart(auth, dto);
    expect(first.assets.nextCursor).toEqual(expect.any(String));
    expect(first.assets.nextPage).toBeNull();
    mocks.search.searchSmartV3.mockResolvedValueOnce({ hasNextPage: false, items: [] });
    const last = await sut.searchForkSmart(auth, { ...dto, cursor: first.assets.nextCursor! });
    expect(last.assets.nextCursor).toBeNull();
    expect(mocks.search.searchSmartV3).toHaveBeenLastCalledWith(
      { take: 1, skip: 1 },
      expect.objectContaining({ filter: expect.objectContaining({ rating: { eq: 0 }, trashedAt: { eq: null } }) }),
      expect.anything(),
    );
    const official = await sut.searchSmart(auth, { query: 'synthetic', size: 1, filter: { rating: { eq: 0 } } });
    expect(official.assets.nextCursor).toBeNull();
    expect(official.assets.nextPage).toBeNull();
    expect(mocks.search.searchSmartV3).toHaveBeenLastCalledWith({ take: 1 }, expect.anything(), expect.anything());
  });

  /** change是请求中单一变化；旧token不能接续另一组查询、过滤或页面大小。 */
  it.each([{ query: 'changed' }, { size: 2 }, { filter: { rating: { eq: 5 } } }])(
    'rejects changed continuation request %j',
    async (change) => {
      const dto = ForkSmartSearchDto.schema.parse({ query: 'synthetic', size: 1 });
      const first = await sut.searchForkSmart(auth, dto);
      const calls = mocks.search.searchSmartV3.mock.calls.length;
      await expect(sut.searchForkSmart(auth, { ...dto, ...change, cursor: first.assets.nextCursor! })).rejects.toThrow(
        BadRequestException,
      );
      expect(mocks.search.searchSmartV3).toHaveBeenCalledTimes(calls);
    },
  );

  /** 未启用模型时仍明确报错，不能把查询失败伪装成终页。 */
  it('rejects vector search when machine learning is disabled', async () => {
    mocks.systemMetadata.get.mockResolvedValue({ machineLearning: { enabled: false } });
    await expect(sut.searchForkSmart(auth, ForkSmartSearchDto.schema.parse({ query: 'synthetic' }))).rejects.toThrow(
      new BadRequestException('Smart search is not enabled'),
    );
    expect(mocks.search.searchSmartV3).not.toHaveBeenCalled();
  });

  /** 当前账号和模型是分页上下文的一部分；重新鉴权仍需重新验证游标。 */
  it('rejects another account and a changed configured model', async () => {
    const dto = ForkSmartSearchDto.schema.parse({ query: 'synthetic', size: 1 });
    const first = await sut.searchForkSmart(auth, dto);
    await expect(
      sut.searchForkSmart(AuthFactory.create(), { ...dto, cursor: first.assets.nextCursor! }),
    ).rejects.toThrow(BadRequestException);
    mocks.systemMetadata.get.mockResolvedValue({ machineLearning: { clip: { modelName: 'synthetic-changed-model' } } });
    await expect(sut.searchForkSmart(auth, { ...dto, cursor: first.assets.nextCursor! })).rejects.toThrow(
      BadRequestException,
    );
    expect(mocks.search.searchSmartV3).toHaveBeenCalledTimes(1);
  });
});
