import { TextEmbeddingCache } from 'src/utils/text-embedding-cache.js';

/** 验证缓存作用域、容量和持久化恢复，不依赖真实模型。 */
describe(TextEmbeddingCache.name, () => {
  const request = { modelName: 'model', query: 'snow', language: 'en' };

  /** 相同文字在模型、语言或制品世代变化后必须重新编码。 */
  it('isolates model, language, revision and ambiguous concatenations', () => {
    const cache = new TextEmbeddingCache(10, 'r1');
    cache.set(request, '[1,0]');
    expect(cache.get(request)).toBe('[1,0]');
    expect(cache.get({ ...request, language: 'zh' })).toBeUndefined();
    expect(cache.get({ ...request, modelName: 'other' })).toBeUndefined();
    cache.set({ modelName: 'ab', query: 'c' }, '[0,1]');
    expect(cache.get({ modelName: 'a', query: 'bc' })).toBeUndefined();
    const changed = new TextEmbeddingCache(10, 'r2');
    changed.restore(cache.snapshot());
    expect(changed.get(request)).toBeUndefined();
    expect(JSON.stringify(cache.snapshot())).not.toContain('snow');
  });

  /** 访问会刷新淘汰顺序；重启只恢复容量内最近的记录。 */
  it('evicts the least recently used query and restores persisted vectors', () => {
    const cache = new TextEmbeddingCache(2, 'r1');
    cache.set(request, '[1,0]');
    cache.set({ ...request, query: 'cat' }, '[0,1]');
    cache.get(request);
    cache.set({ ...request, query: 'dog' }, '[1,1]');
    expect(cache.get({ ...request, query: 'cat' })).toBeUndefined();
    const restarted = new TextEmbeddingCache(2, 'r1');
    restarted.restore(cache.snapshot());
    expect(restarted.get(request)).toBe('[1,0]');
    restarted.set(request, '[2,0]');
    restarted.restore(cache.snapshot());
    expect(restarted.get(request)).toBe('[2,0]');
  });

  /** 修改快照和访问内存不会互相污染时间或向量字段。 */
  it('returns independent snapshot records', () => {
    const cache = new TextEmbeddingCache(2, 'r1');
    cache.set(request, '[1,0]');
    const snapshot = cache.snapshot();
    snapshot[0].lastUsedAt.setFullYear(2000);
    snapshot[0].embedding = '[0,0]';
    expect(cache.get(request)).toBe('[1,0]');
    expect(cache.snapshot()[0].lastUsedAt.getFullYear()).not.toBe(2000);
  });
});
