import { QueryType } from '#lib/constants.ts';
import { getDefaultSearchMode, normalizeLegacyDescriptionSearch } from '#lib/utils/search-mode.ts';

/** @param initial 原有搜索模式。@returns 只实现测试所需读写合同的隔离本地存储。 */
const storage = (initial?: string) => {
  const values = new Map(initial ? [['searchQueryType', initial]] : []);
  return {
    getItem: (key: string) => values.get(key) ?? null,
    setItem: (key: string, value: string) => values.set(key, value),
  };
};

/** 使用合成浏览器偏好验证迁移只有一次，不清空用户的其他偏好。 */
describe('getDefaultSearchMode', () => {
  /** 旧描述偏好自动转入智能模式，解决输入普通名词却走备注字段的问题。 */
  it('migrates a remembered legacy description preference', () => {
    const state = storage('description');
    expect(getDefaultSearchMode(state)).toBe(QueryType.SMART);
    expect(state.getItem('searchQueryType')).toBe(QueryType.SMART);
  });

  /** 迁移后的明确文字字段选择仍能保留，不能每次重置都被覆盖。 */
  it('keeps an explicit note-text choice after migration', () => {
    const state = storage('description');
    getDefaultSearchMode(state);
    state.setItem('searchQueryType', 'description');
    expect(getDefaultSearchMode(state)).toBe(QueryType.DESCRIPTION);
  });

  /** 文件名、目录和 OCR 的既有明确偏好不受此次迁移影响。 */
  it.each(['metadata', 'fullPath', 'ocr'])('keeps the existing %s preference', (mode) => {
    expect(getDefaultSearchMode(storage(mode))).toBe(mode);
  });

  /** 未设置或无效值都以智能搜图为默认。 */
  it.each([undefined, 'invalid'])('defaults to smart search for %s', (mode) => {
    expect(getDefaultSearchMode(storage(mode))).toBe(QueryType.SMART);
  });
});

/** 验证旧链接进入语义检索，同时保留明确的文字字段条件和其他筛选。 */
describe('normalizeLegacyDescriptionSearch', () => {
  /** 直接复现用户发来的网址，并检查日期和筛选不会丢失或原地改写。 */
  it.each(['女人', '食物'])('normalizes the legacy %s link without losing filters', (term) => {
    const input = { description: term, takenAfter: '2022-01-01', filter: { isFavorite: { eq: true } } };
    expect(normalizeLegacyDescriptionSearch(input)).toEqual({
      query: term,
      takenAfter: '2022-01-01',
      filter: input.filter,
    });
    expect(input.description).toBe(term);
  });

  /** 新的备注文字入口使用结构化字段，不应被当作旧语义入口处理。 */
  it('preserves explicit note-text filters', () => {
    expect(normalizeLegacyDescriptionSearch({ filter: { description: { like: '食物' } } })).toBeUndefined();
  });

  /** 智能、以图搜图和空描述不改变既有含义。 */
  it('leaves explicit semantic and empty queries unchanged', () => {
    expect(normalizeLegacyDescriptionSearch({ query: '女人', description: 'notes' })).toBeUndefined();
    expect(normalizeLegacyDescriptionSearch({ queryAssetId: 'synthetic', description: 'notes' })).toBeUndefined();
    expect(normalizeLegacyDescriptionSearch({ description: ' ' })).toBeUndefined();
  });
});
