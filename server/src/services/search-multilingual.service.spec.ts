import { afterEach, vi } from 'vitest';
import { defaults } from 'src/dtos/config.dto.js';
import { AssetType } from 'src/enum.js';
import { SearchService } from 'src/services/search.service.js';
import { authStub } from 'test/fixtures/auth.stub.js';
import { newTestService } from 'test/utils.js';

/** @param enabled 是否显式启用。@param modelName 当前图片索引的模型。@returns 真实服务及最小查询替身。 */
const setup = (enabled: boolean, modelName: string) => {
  vi.stubEnv('IMMICH_FORK_MULTILINGUAL_SMART_SEARCH', String(enabled));
  const result = newTestService(SearchService);
  vi.spyOn(result.sut, 'getConfig').mockResolvedValue({
    ...defaults,
    machineLearning: {
      ...defaults.machineLearning,
      clip: { ...defaults.machineLearning.clip, modelName },
    },
  });
  result.mocks.partner.getAll.mockResolvedValue([]);
  result.mocks.album.searchIdsByText.mockResolvedValue([]);
  result.mocks.search.searchSmart.mockResolvedValue({ hasNextPage: false, items: [] });
  result.mocks.search.searchSmartV3.mockResolvedValue({ hasNextPage: false, items: [] });
  result.mocks.search.searchRandomPageV3.mockResolvedValue({ hasNextPage: false, items: [] });
  result.mocks.machineLearning.encodeText.mockResolvedValue('[1,0]');
  return result;
};

/** 验证中文真正进入多语言编码器，且旧模型及关闭开关时保留既有分流。 */
describe('SearchService multilingual dispatch', () => {
  /** 恢复每例的开关，避免改变其他搜索测试的默认语义。 */
  afterEach(() => vi.unstubAllEnvs());

  /** 相同中文词即使能命中相册，也应使用原始中文向量，第二次命中内存缓存。 */
  it('encodes Chinese directly instead of taking album or metadata shortcuts', async () => {
    const { sut, mocks } = setup(true, 'nllb-clip-base-siglip__v1');
    await sut.searchSmart(authStub.user1, { query: '雪山', size: 10 });
    await sut.searchSmart(authStub.user1, { query: '雪山', size: 10 });
    expect(mocks.album.searchIdsByText).not.toHaveBeenCalled();
    expect(mocks.search.searchRandomPageV3).not.toHaveBeenCalled();
    expect(mocks.machineLearning.encodeText).toHaveBeenCalledExactlyOnceWith('雪山', {
      modelName: 'nllb-clip-base-siglip__v1',
      language: undefined,
    });
    expect(mocks.search.searchSmart).toHaveBeenCalledTimes(2);
    expect(mocks.search.searchSmart).toHaveBeenCalledWith(
      expect.anything(),
      expect.objectContaining({ textQuery: '雪山', viewingUserId: authStub.user1.user.id }),
    );
  });

  /** 英文使用同一模型和相同权限查询链路，无需新增语言分流 API。 */
  it('uses the same model for English', async () => {
    const { sut, mocks } = setup(true, 'nllb-clip-base-siglip__v1');
    await sut.searchSmart(authStub.user1, { query: 'snow-covered mountain', size: 10 });
    expect(mocks.machineLearning.encodeText).toHaveBeenCalledWith('snow-covered mountain', {
      modelName: 'nllb-clip-base-siglip__v1',
      language: undefined,
    });
    expect(mocks.album.searchIdsByText).not.toHaveBeenCalled();
  });

  /** 结构化筛选仍复用原向量查询和权限边界，不能因中文而丢失筛选。 */
  it('keeps structured filters on the vector query', async () => {
    const { sut, mocks } = setup(true, 'nllb-clip-base-siglip__v1');
    await sut.searchSmart(authStub.user1, { query: '汽车展览', size: 10, filter: { type: { eq: AssetType.Image } } });
    expect(mocks.search.searchSmartV3).toHaveBeenCalled();
    expect(mocks.search.searchSmartV3).toHaveBeenCalledWith(
      expect.anything(),
      expect.objectContaining({
        textQuery: '汽车展览',
        filter: expect.objectContaining({ type: { eq: AssetType.Image } }),
      }),
      expect.objectContaining({ viewingUserId: authStub.user1.user.id }),
    );
    expect(mocks.machineLearning.encodeText).toHaveBeenCalledWith('汽车展览', expect.anything());
    expect(mocks.search.searchRandomPageV3).not.toHaveBeenCalled();
  });

  /** 未启用或仍为旧模型时，中文仍沿用已发布的描述字段检索。 */
  it.each([
    [false, 'nllb-clip-base-siglip__v1'],
    [true, 'ViT-B-32__openai'],
  ])('keeps legacy Chinese fallback when enabled=%s model=%s', async (enabled, modelName) => {
    const { sut, mocks } = setup(enabled, modelName);
    await sut.searchSmart(authStub.user1, { query: '汽车展览', size: 10 });
    expect(mocks.search.searchRandomPageV3).toHaveBeenCalled();
    expect(mocks.machineLearning.encodeText).not.toHaveBeenCalled();
  });
});
