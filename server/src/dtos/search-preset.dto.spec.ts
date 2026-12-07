import { SearchPresetConditionsSchema, SearchPresetDto } from 'src/dtos/search-preset.dto.js';

/** 用合成登记检查客户端依赖的既有服务端边界，不连接数据库或真实图库。 */
describe('Saved search client contracts', () => {
  /** Web与原生客户端使用相同原子字段，显式null和EXIF上下界不能被转换器丢失。 */
  it('preserves location, null fields and distinct EXIF bounds', () => {
    const conditions = {
      country: 'Synthetic Country',
      state: 'Synthetic State',
      city: 'Synthetic City',
      rating: null,
      tagIds: null,
      takenAfter: '2026-03-08',
      takenBefore: '2026-11-01',
      exifConditions: [
        { field: 'iso', operator: 'gte', value: 400 },
        { field: 'iso', operator: 'lte', value: 1600 },
        { field: 'exposureTime', operator: 'lte', value: 0.008 },
      ],
    };
    expect(SearchPresetConditionsSchema.parse(conditions)).toEqual(conditions);
  });

  /** 缺省与null语义不同；服务端不得把未指定字段补成限制条件。 */
  it('keeps unspecified fields absent and trims the display name', () => {
    const result = SearchPresetDto.schema.parse({ name: '  Synthetic  ', conditions: { city: 'Synthetic City' } });
    expect(result).toEqual({ name: 'Synthetic', conditions: { city: 'Synthetic City' } });
    expect(Object.hasOwn(result.conditions, 'rating')).toBe(false);
    expect(Object.hasOwn(result.conditions, 'tagIds')).toBe(false);
  });

  /** 原子登记不能携带账户范围、分页或任意查询树来绕过正常搜索鉴权。 */
  it.each(['userId', 'page', 'cursor', 'filter'])('rejects injected %s conditions', (key) => {
    expect(SearchPresetConditionsSchema.safeParse({ city: 'Synthetic City', [key]: 'synthetic' }).success).toBe(false);
  });

  /** 空登记、非法日历日、重复EXIF槽位及非法数值都必须在写库前拒绝。 */
  it.each([
    {},
    { takenAfter: '2026-02-30' },
    { exifConditions: [{ field: 'iso', operator: 'gte', value: -1 }] },
    { exifConditions: [{ field: 'iso', operator: 'gte', value: Infinity }] },
    {
      exifConditions: [
        { field: 'iso', operator: 'gte', value: 400 },
        { field: 'iso', operator: 'gte', value: 800 },
      ],
    },
  ])('rejects invalid atomic conditions %#', (conditions) => {
    expect(SearchPresetConditionsSchema.safeParse(conditions).success).toBe(false);
  });

  /** 改名长度和媒体分类遵循现有API，不让客户端依赖未经验证的扩大契约。 */
  it('enforces names and accepts the existing screenshot category', () => {
    expect(SearchPresetDto.schema.safeParse({ name: ' ', conditions: { city: 'Synthetic City' } }).success).toBe(false);
    expect(
      SearchPresetDto.schema.safeParse({ name: 'x'.repeat(101), conditions: { city: 'Synthetic City' } }).success,
    ).toBe(false);
    expect(SearchPresetConditionsSchema.parse({ mediaCategory: 'steam-screenshot' })).toEqual({
      mediaCategory: 'steam-screenshot',
    });
  });
});
