import { factory } from '#test/common/factories.ts';
import { AssetTypeEnum, AssetVisibility } from '@immich/sdk';
import { canDevelop } from './access.ts';
import { recipes } from './recipe.ts';
import { defaults, filename, jpeg, restore, sameSource } from './studio.ts';

const asset = factory.asset({
  originalFileName: 'DSC_001.NeF',
  checksum: 'known',
  visibility: AssetVisibility.Timeline,
  type: AssetTypeEnum.Image,
  isTrashed: false,
});
const saved = { version: 1, digest: 'known', recipe: recipes[2], adjustments: defaults };

describe('NEF studio', () => {
  it('accepts equivalent stack and detail timestamps but rejects changed or invalid sources', () => {
    const stack = { ...asset, fileModifiedAt: '2025-04-15T09:00:00+08:00' };
    const detail = { ...asset, fileModifiedAt: '2025-04-15T01:00:00.000Z' };
    expect(sameSource(stack, detail)).toBe(true);
    expect(sameSource({ ...stack, fileModifiedAt: '2025-04-15T01:00:00Z' }, detail)).toBe(true);
    expect(
      sameSource(
        { ...stack, fileModifiedAt: '2025-04-15T09:00:00.456789+08:00' },
        { ...detail, fileModifiedAt: '2025-04-15T01:00:00.456Z' },
      ),
    ).toBe(true);
    for (const patch of [
      { id: 'other' },
      { checksum: 'changed' },
      { fileModifiedAt: '2025-04-15T01:00:00.001Z' },
      { fileModifiedAt: 'invalid' },
    ]) {
      expect(sameSource(stack, { ...detail, ...patch })).toBe(false);
    }
    const invalid = { ...stack, fileModifiedAt: '' };
    expect(sameSource(invalid, invalid)).toBe(false);
  });
  it('only offers available, visible NEF images and keeps the source filename intact', () => {
    expect(canDevelop(asset)).toBe(true);
    expect(canDevelop({ ...asset, visibility: AssetVisibility.Archive })).toBe(true);
    expect(filename(asset)).toBe('DSC_001-NEF.jpg');
    for (const originalFileName of [
      'DSC_001.dng',
      'DSC_001.NEF.jpg',
      'DSC_001.nef2',
      'DSC_001.NRW',
      'DSC_001.cr3',
      'DSC_001.NEF ',
    ]) {
      expect(canDevelop({ ...asset, originalFileName })).toBe(false);
    }
    for (const patch of [
      { isTrashed: true },
      { isOffline: true },
      { hasMetadata: false },
      { checksum: '' },
      { visibility: AssetVisibility.Locked },
      { visibility: AssetVisibility.Hidden },
      { type: AssetTypeEnum.Video },
    ]) {
      expect(canDevelop({ ...asset, ...patch })).toBe(false);
    }
  });
  it('restores validated edits only on identical RAW content', () => {
    expect(restore(saved, 'known')).toEqual({ recipe: saved.recipe, adjustments: defaults });
    expect(restore(saved, 'changed')).toBeUndefined();
    expect(restore({ ...saved, development: 2 }, 'known')?.development).toBe(2);
    expect(restore({ ...saved, development: 3 }, 'known')).toBeUndefined();
    for (const patch of [
      { version: 2 },
      { recipe: { ...saved.recipe, curve: [] } },
      { adjustments: null },
      ...[{ strength: 2 }, { exposure: -3.1 }, { temperature: 101 }, { strength: NaN }, { temperature: '0' }].map(
        (v) => ({ adjustments: { ...defaults, ...v } }),
      ),
    ]) {
      expect(restore({ ...saved, ...patch }, 'known')).toBeUndefined();
    }
  });
  it('exports JPEG pixels at source dimensions without modifying the decoded image', async () => {
    const input = new ImageData(24, 32);
    input.data.fill(128);
    const file = await jpeg(input, saved);
    expect(file.type).toBe('image/jpeg');
    const decoded = await createImageBitmap(file);
    expect([decoded.width, decoded.height]).toEqual([24, 32]);
    decoded.close();
    expect(input.data.every((v) => v === 128)).toBe(true);
  });
});
