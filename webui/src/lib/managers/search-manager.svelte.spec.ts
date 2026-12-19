import { albumBrowse } from '#lib/components/album-page/album-browse.svelte.ts';
import { MediaType, QueryType } from '#lib/constants.ts';
import { getSearchPresetQuery, getSmartAlbumQuery, searchManager } from '#lib/managers/search-manager.svelte.ts';
import { editableSizes } from '#lib/utils/pixel-sizes.ts';
import { AssetTypeEnum } from '@immich/sdk';
import { goto } from '$app/navigation';

vi.mock('$app/navigation', () => ({ goto: vi.fn(), afterNavigate: vi.fn() }));
vi.mock('#lib/managers/auth-manager.svelte.ts', () => ({ authManager: { authenticated: true, user: { id: 'test' } } }));

describe('SearchManager', () => {
  beforeEach(() => {
    localStorage.clear();
    searchManager.reset();
    vi.mocked(goto).mockClear();
  });

  it.each([
    ['lightroom-result', 'forkLightroomResult'],
    ['affinity-result', 'forkAffinityResult'],
    ['iphone-screenshot', 'forkIphoneScreenshot'],
    ['ipad-screenshot', 'forkIpadScreenshot'],
  ] as const)('retains %s when reopening and refining', (mediaCategory, flag) => {
    const conditions = { mediaCategory, mediaType: MediaType.Image } as const;
    const query = getSearchPresetQuery(conditions);
    expect(query.filter).toMatchObject({ [flag]: { eq: true }, type: { eq: AssetTypeEnum.Image } });
    searchManager.setQuery(query);
    expect(searchManager.filter.mediaCategory).toBe(mediaCategory);
    searchManager.filter.query = 'trip';
    expect(searchManager.structuredQuery.filter).toMatchObject({ [flag]: { eq: true } });
    expect(albumBrowse('smart:device', conditions).query.ratings).toBeUndefined();
    albumBrowse('smart:device', conditions).setRatings([2]);
    expect(albumBrowse('smart:device', conditions).query.ratings).toBe('2');
    expect(albumBrowse('ordinary').query.ratings).toBe('5,4,3,0');
  });
  it('restores editable version thresholds including legacy presets and zero', () => {
    for (const n of [0, 3, 6]) {
      const conditions = n === 3 ? { mediaCategory: 'versions-over-three' as const } : { versionCount: n };
      const query = getSmartAlbumQuery(conditions);
      expect(query.filter).toMatchObject({ forkVersionCount: { gt: n } });
      searchManager.setQuery(query);
      expect(searchManager.filter.versionCount).toBe(n);
      expect(albumBrowse('smart:versions', conditions).query.ratings).toBeUndefined();
      searchManager.removeConditionAtom('versionCount');
      expect(searchManager.filter.versionCount).toBeUndefined();
    }
  });
  it('defaults to smart search', () => {
    expect(searchManager.filter.queryType).toBe('smart');
  });

  /** 添加多个编辑条件时分别生成原子项，移除一个不会顺带清空相机或另一端EXIF范围。 */
  it('keeps added conditions atomic and removes one criterion independently', () => {
    searchManager.filter.camera.make = 'Canon';
    searchManager.filter.mediaType = MediaType.Image;
    searchManager.addExifCondition({ field: 'iso', operator: 'gte', value: 800 });
    searchManager.addExifCondition({ field: 'iso', operator: 'lte', value: 3200 });
    searchManager.addCurrentCondition('Combined label');
    expect(searchManager.conditionAtoms.map(({ id }) => id)).toEqual([
      'make',
      'mediaType',
      'exif:iso:gte',
      'exif:iso:lte',
    ]);
    searchManager.removeConditionAtom('exif:iso:gte');
    expect(searchManager.effectiveFilter.camera.make).toBe('Canon');
    expect(searchManager.effectiveFilter.mediaType).toBe(MediaType.Image);
    expect(searchManager.effectiveFilter.exifConditions).toEqual([{ field: 'iso', operator: 'lte', value: 3200 }]);
  });

  /** 登记只覆盖所含字段；设备、方向与EXIF一起提交和刷新时都能准确还原。 */
  it('reuses selected criteria and restores the structured request after refresh', async () => {
    searchManager.filter.query = 'flowers';
    searchManager.filter.location.country = 'France';
    searchManager.filter.orientation = 'landscape';
    searchManager.applyPreset({
      deviceModels: ['Camera One', 'Camera Two'],
      mediaType: MediaType.Video,
      exifConditions: [{ field: 'iso', operator: 'gte', value: 800 }],
    });
    await searchManager.submit();
    const target = String(vi.mocked(goto).mock.calls[0][0]);
    const query = JSON.parse(new URL(target, 'https://test.invalid').searchParams.get('query')!);
    expect(query.filter).toMatchObject({
      country: { eq: 'France' },
      model: { in: ['Camera One', 'Camera Two'] },
      orientation: { eq: 'landscape' },
      iso: { gte: 800 },
      type: { eq: AssetTypeEnum.Video },
    });
    searchManager.reset();
    searchManager.setQuery(query);
    expect(searchManager.filter.query).toBe('flowers');
    expect(searchManager.filter.location.country).toBe('France');
    expect(searchManager.filter.deviceModels).toEqual(['Camera One', 'Camera Two']);
    expect(searchManager.filter.orientation).toBe('landscape');
    expect(searchManager.filter.mediaType).toBe(MediaType.Video);
    expect(searchManager.filter.exifConditions).toEqual([{ field: 'iso', operator: 'gte', value: 800 }]);
  });

  it('remembers the selected query type', () => {
    searchManager.setQueryType('metadata');
    expect(searchManager.filter.queryType).toBe('metadata');

    searchManager.reset();
    expect(searchManager.filter.queryType).toBe('metadata');
  });

  it('overrides a previously stored query type', () => {
    localStorage.setItem('searchQueryType', 'metadata');
    searchManager.reset();

    searchManager.setQueryType('smart');
    searchManager.reset();
    expect(searchManager.filter.queryType).toBe('smart');
  });

  it('ignores an invalid stored query type', () => {
    localStorage.setItem('searchQueryType', 'invalid');
    searchManager.reset();
    expect(searchManager.filter.queryType).toBe('smart');
  });

  /** 通过 URL 恢复全景条件，清空筛选时关闭，避免误影响后续普通搜索。 */
  it('restores and clears the panorama filter', () => {
    expect(searchManager.filter.isPanorama).toBe(false);
    searchManager.setQuery({ isPanorama: true });
    expect(searchManager.filter.isPanorama).toBe(true);
    searchManager.reset();
    expect(searchManager.filter.isPanorama).toBe(false);
  });

  it('restores category shortcuts and clears them when filters reset', () => {
    searchManager.setQuery({ isPhoneVideo: true, type: AssetTypeEnum.Video });
    expect(searchManager.filter.mediaCategory).toBe('phone-video');
    expect(searchManager.filter.mediaType).toBe(MediaType.Video);
    searchManager.setQuery({ isScreenshot: true, type: AssetTypeEnum.Image });
    expect(searchManager.filter.mediaCategory).toBe('screenshot');
    expect(searchManager.filter.mediaType).toBe(MediaType.Image);
    searchManager.reset();
    expect(searchManager.filter.mediaCategory).toBeUndefined();
  });

  it.each(['phone-video', 'screenshot'] as const)('submits %s with its matching search flag', async (category) => {
    searchManager.filter.mediaCategory = category;
    await searchManager.submit();
    const target = String(vi.mocked(goto).mock.calls[0][0]);
    const query = JSON.parse(new URL(target, 'https://test.invalid').searchParams.get('query')!);
    expect(query.isPhoneVideo).toBe(category === 'phone-video' ? true : undefined);
    expect(query.isScreenshot).toBe(category === 'screenshot' ? true : undefined);
  });

  it('combines exposure and camera filters in the structured search filter', async () => {
    searchManager.filter.camera.make = 'Canon';
    searchManager.filter.camera.lensModel = 'RF 85mm F1.2 L USM';
    searchManager.addExifCondition({ field: 'fNumber', operator: 'lte', value: 2.8 });
    await searchManager.submit();

    const target = String(vi.mocked(goto).mock.calls[0][0]);
    const query = JSON.parse(new URL(target, 'https://test.invalid').searchParams.get('query')!);

    expect(query.filter).toMatchObject({
      fNumber: { lte: 2.8 },
      make: { eq: 'Canon' },
      lensModel: { eq: 'RF 85mm F1.2 L USM' },
    });
    expect(query.make).toBeUndefined();
    expect(query.lensModel).toBeUndefined();
  });
});

/** 已保存的备注文字明确使用结构化匹配，不被旧description地址的画面搜索迁移影响。 */
it('unifies saved photo-note text without changing temporary search', () => {
  searchManager.filter.query = 'temporary';
  const request = getSearchPresetQuery({
    query: { type: QueryType.DESCRIPTION, value: 'harbor notes' },
    mediaType: MediaType.Image,
  });
  expect(request.type).toBe(AssetTypeEnum.Image);
  expect('description' in request).toBe(false);
  expect('query' in request ? request.query : undefined).toBe('harbor notes');
  expect(searchManager.filter.query).toBe('temporary');
});

/** 纯条件规则不包含语义搜索键，复用结果组件时应请求metadata端点。 */
it('omits undefined semantic keys from saved filter-only rules', () => {
  const request = getSearchPresetQuery({ mediaType: MediaType.Image });
  expect(request.type).toBe(AssetTypeEnum.Image);
  expect('query' in request).toBe(false);
  expect('queryAssetId' in request).toBe(false);
});

it('omits blank text while preserving AND exposure filters', () => {
  searchManager.reset();
  searchManager.filter.query = '  \n  ';
  searchManager.addExifCondition({ field: 'iso', operator: 'gte', value: 800 });
  searchManager.addExifCondition({ field: 'iso', operator: 'lte', value: 1600 });
  expect(searchManager.query.filter).toMatchObject({ iso: { gte: 800, lte: 1600 } });
  expect('query' in searchManager.query ? searchManager.query.query : undefined).toBeUndefined();
});

it('uses the same text query for every legacy mode', () => {
  for (const mode of Object.values(QueryType)) {
    searchManager.reset();
    searchManager.setQueryType(mode);
    searchManager.filter.query = 'travel';
    const dto = searchManager.query;
    expect('query' in dto ? dto.query : undefined).toBe('travel');
    expect('originalFileName' in dto ? dto.originalFileName : undefined).toBeUndefined();
    expect('originalPath' in dto ? dto.originalPath : undefined).toBeUndefined();
    expect(dto.ocr).toBeUndefined();
  }
});

test('keeps dimensions paired alongside filename alternatives and a saved phone rule', () => {
  const legacy = { mediaCategory: 'iphone-screenshot', mediaType: MediaType.Image } as const;
  const draft = editableSizes(legacy);
  expect(legacy.mediaCategory).toBe('iphone-screenshot');
  expect(draft.mediaCategory).toBeUndefined();
  expect(draft.pixelSizes).toContain('1179x2556:rotate');
  expect(draft.pixelSizes).toContain('tall-portrait');
  const query = getSearchPresetQuery({ ...draft, fileName: { operator: 'startsWith', values: ['A', 'B'] } });
  expect(query.filter).toMatchObject({ forkPixelSize: { in: draft.pixelSizes }, type: { eq: 'IMAGE' } });
  expect(query.filter?.or).toHaveLength(2);
});

describe('travel search boundaries', () => {
  it('keeps date-only rules unchanged', () => {
    expect(getSearchPresetQuery({ takenAfter: '2026-10-01', takenBefore: '2026-10-02' })).toMatchObject({
      takenAfter: '2026-10-01T00:00:00.000Z',
      takenBefore: '2026-10-02T23:59:59.999Z',
    });
  });
  it('retains the offset, includes the last second and combines GPS with time after reopening', () => {
    const q = getSearchPresetQuery({
      takenAfter: '2026-10-07T00:55:43+08:00',
      takenBefore: '2026-10-07T19:51:52+08:00',
      geo: [30, 118, 5000],
    });
    expect(q.filter).toMatchObject({
      takenAt: { gte: '2026-10-07T00:55:43.000+08:00', lte: '2026-10-07T19:51:52.999+08:00' },
      forkGeo: { within: [30, 118, 5000] },
    });
    searchManager.setQuery(q);
    expect(searchManager.query.filter).toEqual(q.filter);
    searchManager.reset();
    expect(searchManager.query.filter).toBeUndefined();
  });
});

it('retains paired rule groups when refining a saved album and restoring the query', () => {
  const anyOf = [
    {
      takenAfter: '2026-01-01',
      takenBefore: '2026-01-01',
      geo: [30, 118, 500] as [number, number, number],
      directory: { path: '/a', recursive: false },
    },
    {
      takenAfter: '2026-03-01',
      takenBefore: '2026-03-02',
      geo: [31, 119, 100] as [number, number, number],
      directory: { path: '/b', recursive: true },
    },
  ];
  const query = getSearchPresetQuery({ isFavorite: true, anyOf });
  expect(query.filter).toMatchObject({ isFavorite: { eq: true }, forkGroups: { any: anyOf } });
  searchManager.setQuery(query);
  searchManager.filter.query = 'trip';
  expect(searchManager.structuredQuery.filter).toMatchObject({ forkGroups: { any: anyOf } });
  searchManager.removeConditionAtom('anyOf');
  expect(searchManager.structuredQuery.filter).not.toHaveProperty('forkGroups');
  searchManager.reset();
});

test('combines portrait cells and shot size with an EXIF range and restores them', () => {
  const query = getSearchPresetQuery({
    forkShot: ['waist'],
    forkPlacement: ['bottomCenter', 'center'],
    exifConditions: [{ field: 'focalLength', operator: 'gte', value: 70 }],
  });
  expect(query.filter).toMatchObject({
    forkShot: { in: ['waist'] },
    forkPlacement: { in: ['bottomCenter', 'center'] },
    focalLength: { gte: 70 },
  });
  searchManager.setQuery(query);
  expect(searchManager.filter.forkPlacement).toEqual(['bottomCenter', 'center']);
  expect(searchManager.filter.forkShot).toEqual(['waist']);
  searchManager.reset();
  expect(searchManager.filter.forkPlacement).toBeUndefined();
});

it('applies hidden people only to a smart album view, preserving positive filters and the stored rule', () => {
  const conditions = { personIds: ['included'], city: 'Kyoto', query: { value: 'temple', type: 'smart' as const } };
  expect(getSearchPresetQuery(conditions, ['hidden'])).toMatchObject({
    query: 'temple',
    filter: { city: { eq: 'Kyoto' }, personIds: { any: ['included'], none: ['hidden'] } },
  });
  expect(getSearchPresetQuery(conditions)).toEqual({ personIds: ['included'], city: 'Kyoto', query: 'temple' });
});

it('excludes trash in structured smart albums without changing saved tags or archive scope', () => {
  const conditions = { tagIds: ['guide'], mediaType: MediaType.Image as const };
  expect(getSmartAlbumQuery(conditions, ['hidden']).filter).toMatchObject({
    tagIds: { any: ['guide'] },
    personIds: { none: ['hidden'] },
    trashedAt: { eq: null },
  });
  expect(getSmartAlbumQuery(conditions).filter).toMatchObject({ tagIds: { any: ['guide'] }, trashedAt: { eq: null } });
  expect(getSmartAlbumQuery({ directory: { path: '/**/Games', recursive: true } }).filter).toMatchObject({
    trashedAt: { eq: null },
    visibility: { in: ['timeline', 'archive'] },
  });
});
