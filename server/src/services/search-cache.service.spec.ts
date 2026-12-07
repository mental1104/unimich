import { afterEach, beforeEach, vi } from 'vitest';
import { SearchService } from 'src/services/search.service.js';
import { TextEmbeddingCache } from 'src/utils/text-embedding-cache.js';
import { authStub } from 'test/fixtures/auth.stub.js';
import { ServiceMocks, newTestService } from 'test/utils.js';

/** 通过真实搜索入口验证后台持久化不会混入查询路径。 */
describe('SearchService text embedding snapshots', () => {
  let sut: SearchService;
  let mocks: ServiceMocks;

  /** 启用可选缓存并准备不返回照片的查询替身。 */
  beforeEach(() => {
    vi.useFakeTimers();
    vi.stubEnv('IMMICH_FORK_TEXT_EMBEDDING_CACHE_PERSISTENCE', 'true');
    vi.stubEnv('IMMICH_FORK_TEXT_EMBEDDING_CACHE_REVISION', 'test-r1');
    ({ sut, mocks } = newTestService(SearchService));
    mocks.partner.getAll.mockResolvedValue([]);
    mocks.album.searchIdsByText.mockResolvedValue([]);
    mocks.search.searchSmart.mockResolvedValue({ hasNextPage: false, items: [] });
    mocks.machineLearning.encodeText.mockResolvedValue('[1,2,3]');
    mocks.search.getTextEmbeddingCache.mockResolvedValue([]);
    mocks.search.saveTextEmbeddingCache.mockResolvedValue();
  });

  /** 每例释放定时器并恢复环境，避免污染其他服务用例。 */
  afterEach(async () => {
    await sut.stopEmbeddingCache();
    vi.useRealTimers();
    vi.unstubAllEnvs();
  });

  /** 未命中只调用编码器，命中只访问内存；写库由五分钟定时器触发。 */
  it('keeps database reads and writes out of the query path', async () => {
    await sut.restoreEmbeddingCache();
    mocks.search.getTextEmbeddingCache.mockClear();
    await sut.searchSmart(authStub.user1, { query: 'snow', size: 100 });
    await sut.searchSmart(authStub.user1, { query: 'snow', size: 100 });
    expect(mocks.machineLearning.encodeText).toHaveBeenCalledTimes(1);
    expect(mocks.search.getTextEmbeddingCache).not.toHaveBeenCalled();
    expect(mocks.search.saveTextEmbeddingCache).not.toHaveBeenCalled();
    await vi.advanceTimersByTimeAsync(300_000);
    expect(mocks.search.saveTextEmbeddingCache).toHaveBeenCalledTimes(1);
    expect(mocks.search.saveTextEmbeddingCache.mock.calls[0][0]).toHaveLength(1);
  });

  /** 首次保存后新服务实例恢复缓存，同一查询无需再次调用模型。 */
  it('restores saved vectors across service instances', async () => {
    await sut.searchSmart(authStub.user1, { query: 'snow', size: 100 });
    await sut.flushEmbeddingCache();
    const rows = mocks.search.saveTextEmbeddingCache.mock.calls[0][0];
    await sut.stopEmbeddingCache();
    ({ sut, mocks } = newTestService(SearchService));
    mocks.search.getTextEmbeddingCache.mockResolvedValue([...rows]);
    mocks.partner.getAll.mockResolvedValue([]);
    mocks.album.searchIdsByText.mockResolvedValue([]);
    mocks.search.searchSmart.mockResolvedValue({ hasNextPage: false, items: [] });
    mocks.search.saveTextEmbeddingCache.mockResolvedValue();
    await sut.restoreEmbeddingCache();
    await sut.searchSmart(authStub.user1, { query: 'snow', size: 100 });
    expect(mocks.machineLearning.encodeText).not.toHaveBeenCalled();
  });

  /** 数据库读写失败时，搜索结果仍由编码器和内存正常产生。 */
  it('degrades to memory cache when persistence fails', async () => {
    mocks.search.getTextEmbeddingCache.mockRejectedValue(new Error('offline'));
    mocks.search.saveTextEmbeddingCache.mockRejectedValue(new Error('offline'));
    await sut.restoreEmbeddingCache();
    await sut.searchSmart(authStub.user1, { query: 'snow', size: 100 });
    await expect(sut.flushEmbeddingCache()).resolves.toBeUndefined();
    await sut.searchSmart(authStub.user1, { query: 'snow', size: 100 });
    expect(mocks.machineLearning.encodeText).toHaveBeenCalledTimes(1);
  });

  /** 旧模型世代的记录不得命中现行查询。 */
  it('ignores an incompatible persisted revision', async () => {
    const old = new TextEmbeddingCache(100, 'old');
    old.set({ modelName: 'ViT-B-32__openai', query: 'snow' }, '[1,2,3]');
    mocks.search.getTextEmbeddingCache.mockResolvedValue(old.snapshot());
    await sut.restoreEmbeddingCache();
    await sut.searchSmart(authStub.user1, { query: 'snow', size: 100 });
    expect(mocks.machineLearning.encodeText).toHaveBeenCalledTimes(1);
  });

  /** 慢写库期间的多个刷新请求共享同一任务，避免定时器叠加数据库写入。 */
  it('coalesces overlapping snapshot writes', async () => {
    await sut.searchSmart(authStub.user1, { query: 'snow', size: 100 });
    const { promise, resolve: finish } = Promise.withResolvers<void>();
    mocks.search.saveTextEmbeddingCache.mockReturnValue(promise);
    const first = sut.flushEmbeddingCache();
    const second = sut.flushEmbeddingCache();
    expect(mocks.search.saveTextEmbeddingCache).toHaveBeenCalledTimes(1);
    finish();
    await Promise.all([first, second]);
    mocks.search.saveTextEmbeddingCache.mockResolvedValue();
  });

  /** 缺少显式启用时沿用内存缓存，不依赖新表已经存在。 */
  it('does not touch persistence when disabled', async () => {
    vi.stubEnv('IMMICH_FORK_TEXT_EMBEDDING_CACHE_PERSISTENCE', 'false');
    ({ sut, mocks } = newTestService(SearchService));
    await sut.restoreEmbeddingCache();
    await sut.flushEmbeddingCache();
    await sut.stopEmbeddingCache();
    expect(mocks.search.getTextEmbeddingCache).not.toHaveBeenCalled();
    expect(mocks.search.saveTextEmbeddingCache).not.toHaveBeenCalled();
  });
});
