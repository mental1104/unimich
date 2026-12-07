import { buildHybridQuery } from 'src/utils/hybrid-search.js';

/** 字面匹配计划不得改变向量输入，也不能把否定对象和通配符当作正向证据。 */
describe('Hybrid query planning', () => {
  /** 完整名称保留、大小写统一，词去重并限制 SQL 条件规模。 */
  it('normalizes literal terms and bounds their count', () => {
    expect(buildHybridQuery('  ＰＯＫＥＭＯＮ Pokemon  ')).toEqual({ query: 'pokemon pokemon', terms: ['pokemon'] });
    expect(buildHybridQuery('雪').terms).toEqual(['雪']);
    expect(buildHybridQuery('one two three four five six seven eight nine ten').terms).toHaveLength(8);
    expect(buildHybridQuery('雪山的照片').terms).toContain('雪山');
    expect(buildHybridQuery('雪山的照片').terms).not.toContain('照片');
  });

  /** 没有可靠否定解析时沿用语义检索，避免把“没有积雪”当作必须提升积雪照片。 */
  it.each(['没有积雪的山', 'mountain without snow', 'no snow', 'x'.repeat(257)])(
    'does not boost negated or oversized input',
    (query) => {
      expect(buildHybridQuery(query).terms).toEqual([]);
    },
  );
});
