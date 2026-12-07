import { MetadataSearchDto, SmartSearchDto } from 'src/dtos/search.dto.js';

/** 评分缺省/null/0的API边界用于客户端编码与界面能力选择，不能凭Schema描述猜测。 */
describe('native rating search contracts', () => {
  /** metadata结构化过滤保留具体0和未评分null，不把任一值变成缺省。 */
  it.each([null, 0, 1, 5])('preserves structured rating %s', (rating) => {
    const parsed = MetadataSearchDto.schema.parse({ filter: { rating: { eq: rating } } });
    expect(parsed.filter?.rating).toEqual({ eq: rating });
  });

  /** 旧式smart确实接受显式null及1–5，客户端应保留它们并继续用原页码。 */
  it.each([null, 1, 5])('preserves legacy smart rating %s', (rating) => {
    const parsed = SmartSearchDto.schema.parse({ query: 'synthetic', rating, page: 1, size: 60 });
    expect(parsed.rating).toBe(rating);
    expect(parsed.page).toBe(1);
  });

  /** smart旧式范围不包含0；缺省也不能自动变成显式null而筛掉已评分照片。 */
  it('rejects legacy zero while preserving unspecified rating', () => {
    expect(SmartSearchDto.schema.safeParse({ query: 'synthetic', rating: 0 }).success).toBe(false);
    const parsed = SmartSearchDto.schema.parse({ query: 'synthetic' });
    expect(Object.hasOwn(parsed, 'rating')).toBe(false);
  });
});

/** 验证新增的可选全景条件不会改变旧请求，且不能绕过结构化字段校验。 */
describe('panorama search request validation', () => {
  /** 旧客户端省略新字段时继续使用原默认值，显式 false 也不被丢弃。 */
  it('accepts old requests and optional boolean panorama values', () => {
    expect(MetadataSearchDto.schema.parse({})).toEqual({ size: 250 });
    expect(MetadataSearchDto.schema.parse({ isPanorama: false }).isPanorama).toBe(false);
    expect(MetadataSearchDto.schema.safeParse({ isPanorama: 'true' }).success).toBe(false);
  });

  /** 平铺与结构化条件分别允许；混用时继续遵守现有互斥规则。 */
  it('supports structured panorama filters and rejects mixed request shapes', () => {
    expect(MetadataSearchDto.schema.safeParse({ filter: { isPanorama: { eq: true } } }).success).toBe(true);
    expect(MetadataSearchDto.schema.safeParse({ isPanorama: true, filter: { type: { eq: 'IMAGE' } } }).success).toBe(
      false,
    );
  });
});

describe('media category request validation', () => {
  it.each(['isPhoneVideo', 'isScreenshot'] as const)('accepts optional %s in either search shape', (field) => {
    expect(MetadataSearchDto.schema.parse({ [field]: false })[field]).toBe(false);
    expect(MetadataSearchDto.schema.safeParse({ [field]: 'true' }).success).toBe(false);
    expect(MetadataSearchDto.schema.safeParse({ filter: { [field]: { eq: true } } }).success).toBe(true);
    expect(MetadataSearchDto.schema.safeParse({ [field]: true, filter: { type: { eq: 'IMAGE' } } }).success).toBe(
      false,
    );
  });
});
