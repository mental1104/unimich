import { ForkSmartSearchDto } from 'src/dtos/fork-smart-search.dto.js';

/** Fork入口的结构化契约不能吞掉页码、未知字段或不完整查询。 */
describe('Fork smart search DTO', () => {
  /** 缺省首屏有明确大小与EXIF策略，结构化评分0保持原值。 */
  it('keeps zero rating and defaults without inventing a cursor', () => {
    const dto = ForkSmartSearchDto.schema.parse({ query: ' synthetic ', filter: { rating: { eq: 0 } } });
    expect(dto).toEqual({ query: 'synthetic', filter: { rating: { eq: 0 } }, size: 60, withExif: true });
  });

  /** body逐项覆盖缺少/冲突查询、旧页码、非法游标和未知条件；全部必须在进入查询前拒绝。 */
  it.each([
    {},
    { query: ' ' },
    { query: 'synthetic', queryAssetId: '00000000-0000-4000-8000-000000000001' },
    { query: 'synthetic', page: 2 },
    { query: 'synthetic', cursor: '' },
    { query: 'synthetic', size: 0 },
    { query: 'synthetic', filter: { unknownCondition: true } },
  ])('rejects invalid request %j', (body) => {
    expect(ForkSmartSearchDto.schema.safeParse(body).success).toBe(false);
  });
});
