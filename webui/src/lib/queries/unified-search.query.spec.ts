import { unifiedTextQuery } from '#lib/queries/unified-search.query.ts';
import { describe, expect, it } from 'vitest';

describe('unified text query', () => {
  it('unifies each legacy text route without changing the source object', () => {
    for (const field of ['originalFileName', 'originalPath', 'ocr'] as const) {
      const source = { [field]: ' IMG_1234 ', city: 'Kyoto', page: 9 };
      expect(unifiedTextQuery(source)).toEqual({ city: 'Kyoto', query: 'IMG_1234', size: 100 });
      expect(source[field]).toBe(' IMG_1234 ');
    }
  });
  it('preserves structured numeric and date filters', () => {
    const source = { filter: { description: { like: 'trip' }, iso: { gte: 800 } } };
    expect(unifiedTextQuery(source)).toEqual({ filter: { iso: { gte: 800 } }, query: 'trip', size: 100 });
    expect(source.filter.description).toEqual({ like: 'trip' });
    expect(unifiedTextQuery({ query: 'trip', filter: { description: { like: 'sunset' }, iso: { gte: 800 } } })).toEqual(
      { query: 'trip', filter: { description: { like: 'sunset' }, iso: { gte: 800 } }, size: 100 },
    );
  });
  it('keeps non-text browsing and reference-image search on their existing routes', () => {
    expect(unifiedTextQuery({ city: 'Kyoto' })).toBeUndefined();
    expect(unifiedTextQuery({ query: ' \n ', filter: { iso: { gte: 800 } } })).toBeUndefined();
    expect(unifiedTextQuery({ queryAssetId: 'reference' })).toBeUndefined();
  });
});
