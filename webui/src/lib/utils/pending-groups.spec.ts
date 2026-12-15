import { MediaType } from '#lib/constants.ts';
import type { SearchPreset } from '#lib/queries/search-preset.query.ts';
import {
  correctionAction,
  gameCandidates,
  gameCode,
  parentPath,
  pendingGroups,
  repairTargets,
  type AlbumDay,
  type PendingPhoto,
  type VisualMatch,
} from '#lib/utils/pending-groups.ts';
import { describe, expect, it } from 'vitest';

const base = Date.parse('2026-01-01T00:00:00Z');
const at = (min: number) => new Date(base + min * 60_000).toISOString();
function photo(id: number, minute = id, dir = '/media/photos', name = 'IMG_' + id + '.JPG'): PendingPhoto {
  return {
    id: String(id),
    type: 'IMAGE',
    originalFileName: name,
    originalPath: dir + '/' + name,
    fileCreatedAt: at(minute),
  };
}
function preset(id: string, path = '/media/Games', prefix?: string): SearchPreset {
  return {
    id,
    name: 'Album ' + id,
    conditions: {
      directory: { path, recursive: true },
      ...(prefix && { fileName: { operator: 'startsWith', values: [prefix] } }),
    },
  };
}
const game = preset('one', '/media/Games', '1234567_');
const other = preset('two', '/media/Games', '2345678_');
const capture = (id: number, dir = '/media/Games') => photo(id, id, dir, '20260101123456_' + id + '.jpg');
const group = (
  items: PendingPhoto[],
  albums: AlbumDay[] = [],
  targets: SearchPreset[] = [],
  visual = new Map<string, VisualMatch>(),
) => pendingGroups(items, albums, targets, visual);

describe('directory and file name corrections', () => {
  it('accepts an image-only target and rejects a video-only target', () => {
    const image: SearchPreset = {
      ...preset('image'),
      conditions: { directory: { path: '/media/Games', recursive: true }, mediaType: MediaType.Image },
    };
    const video: SearchPreset = {
      ...image,
      id: 'video',
      conditions: { ...image.conditions, mediaType: MediaType.Video },
    };
    expect(repairTargets([image, video])).toEqual([image]);
    expect(correctionAction(photo(1), image)).toBe('directory');
    expect(correctionAction(photo(1), video)).toBeUndefined();
  });
  it('allows a directory move with distinct physical and original names of the same format', () => {
    const image: SearchPreset = {
      ...preset('image'),
      conditions: { directory: { path: '/media/Games', recursive: true }, mediaType: MediaType.Image },
    };
    const item = {
      ...photo(1),
      originalFileName: 'IMG_4102.HEIC',
      originalPath: '/media/photos/IMG_20251017_000535.HEIC',
    };
    expect(correctionAction(item, image)).toBe('directory');
    expect(correctionAction({ ...item, originalFileName: 'different.jpg' }, image)).toBeUndefined();
    expect(correctionAction({ ...item, originalPath: '/media/Games/20260101123456_1.HEIC' }, game)).toBeUndefined();
  });
  it('accepts only non-shared, organizing, literal directories with no extra matching conditions', () => {
    const targets = [
      game,
      { ...other, countsAsOrganized: false },
      { ...other, sharedAlbumId: 'shared' },
      { ...other, conditions: { ...other.conditions, isFavorite: true as const } },
      ...['/', '/**/Games', '/a/../Games', '/Games/', 'relative', '/a//Games'].map((path) => preset(path, path)),
    ];
    expect(repairTargets(targets)).toEqual([game]);
    for (const rule of targets.slice(1)) expect(correctionAction(capture(1), rule)).toBeUndefined();
  });
  it('only changes the directory when the file name already matches, including path boundaries', () => {
    const item = photo(1, 0, '/media/Games-other', '1234567_20260101090000_1.jpg');
    expect(correctionAction(item, game)).toBe('directory');
    expect(correctionAction(item, other)).toBeUndefined();
    expect(correctionAction({ ...item, type: 'VIDEO' }, game)).toBeUndefined();
    expect(correctionAction({ ...item, originalPath: '/media/other/unrelated.jpg' }, game)).toBeUndefined();
    expect(correctionAction(capture(1, '/media/Games-other'), game)).toBeUndefined();
    const child = photo(2, 0, '/media/Games/subdir', item.originalFileName);
    expect(correctionAction(child, game)).toBeUndefined();
    expect(
      correctionAction(child, {
        ...game,
        conditions: { ...game.conditions, directory: { path: '/media/Games', recursive: false } },
      }),
    ).toBe('directory');
    expect(group([item, child], [], [game, other]).filter((g) => g.kind === 'directory')).toMatchObject([
      { preset: game, items: [item] },
    ]);
  });
  it('matches a complete directory name, independent filename words or an exact file rule without substring leaks', () => {
    const dir = preset('art', '/media/Art');
    const fromName = photo(1, 1, '/inbox', 'Art_0001.JPG');
    const fromDir = photo(2, 2, '/other/Art/subdir');
    const unrelated = photo(3, 3, '/other/Party', 'party.jpg');
    const groups = group([fromName, fromDir, unrelated], [], [dir]);
    expect(groups.find((g) => g.kind === 'directory')?.items).toEqual([fromDir, fromName]);
  });
  it('does not infer a destination from numeric counters, date folders or a file extension alone', () => {
    const ext = preset('extension', '/media/archives');
    ext.conditions.fileName = { operator: 'endsWith', values: ['.jpg'] };
    expect(group([photo(12, 12, '/media/2025/12')], [], [preset('month', '/media/12'), ext])).toEqual([]);
  });
  it.each(['contains', 'startsWith', 'endsWith'] as const)(
    'matches literal %s and deduplicates multiple matching rule values',
    (operator) => {
      const rule = preset('code', '/media/Codes');
      rule.conditions.fileName = { operator, values: ['code_', '_ABC.jpg', 'code_abc.jpg'] };
      const good = photo(1, 1, '/media/inbox', 'Code_ABC.jpg');
      const bad = photo(2, 2, '/media/inbox', 'CodeXABC.jpg');
      expect(group([good, bad], [], [rule]).filter((g) => g.kind === 'directory')).toMatchObject([
        { preset: rule, items: [good] },
      ]);
    },
  );
  it('compares only unnumbered screenshots with a valid timestamp and multiple game codes in that same directory', () => {
    const item = capture(1);
    const invalid = photo(2, 2, '/media/Games', '20260230123456_0.jpg');
    const nested = capture(3, '/media/Games/other');
    expect(gameCode(game)).toBe('1234567_');
    expect(correctionAction(item, game)).toBe('prefix');
    expect(correctionAction(invalid, game)).toBeUndefined();
    expect(correctionAction(photo(5, 5, '/media/Games', '20261012240000_0.jpg'), game)).toBeUndefined();
    expect(gameCandidates([item], [game, { ...game, id: 'duplicate' }]).size).toBe(0);
    expect([...gameCandidates([item, item, invalid, nested, { ...capture(4), type: 'VIDEO' }], [game, other])]).toEqual(
      [['one', ['1']]],
    );
  });
  it('keeps uncertain ties, stale IDs and non-sibling visual results out of the suggested prefix group', () => {
    const items = [1, 2, 3, 4, 5].map((id) => capture(id));
    const matches = new Map(
      items.map((p, i) => [
        p.id,
        { id: i === 3 ? 'stale' : p.id, presetId: i === 4 ? 'wrong' : 'one', score: 0.7, margin: i * 0.02 },
      ]),
    );
    const results = group(items, [], [game, other, preset('wrong', '/media/Other', '3456_')], matches);
    expect(results.filter((g) => g.kind === 'prefix')).toMatchObject([
      { preset: game, detail: '1234567_', items: [items[2], items[1]] },
    ]);
    expect(results.some((g) => g.kind === 'directory')).toBe(false);
  });
});

describe('photo sessions and album days', () => {
  const near = { latitude: 31, longitude: 121 };
  it('merges close locations for up to four hours, saves an enclosing circle, and does not reorder inputs', () => {
    const items = [0, 240, 480, 720].map((minute, i) => ({
      ...photo(i, minute),
      latitude: 31,
      longitude: 121 + i * 0.002,
      city: 'City',
    }));
    const event = group(items).find((g) => g.kind === 'event')!;
    expect(items.map((p) => p.id)).toEqual(['0', '1', '2', '3']);
    expect(event.items.map((p) => p.id)).toEqual(['3', '2', '1', '0']);
    expect(event.title).toContain('City');
    expect(Date.parse(event.conditions!.takenAfter!)).toBe(base);
    expect(Date.parse(event.conditions!.takenBefore!)).toBe(base + 720 * 60_000);
    expect(event.conditions?.geo?.slice(0, 2)).toEqual([31, 121]);
    expect(event.conditions!.geo![2]).toBeGreaterThan(570);
  });
  it('splits distant shots across a missing GPS item and keeps the group without coordinates on a time-only rule', () => {
    const shots = [
      { ...photo(1), ...near },
      photo(2),
      { ...photo(3), ...near },
      photo(4),
      ...[5, 6, 7].map((i) => ({ ...photo(i), latitude: 32, longitude: 121 })),
    ];
    const events = group(shots).filter((g) => g.kind === 'event');
    expect(events).toHaveLength(2);
    expect(events.find((g) => g.items.some((p) => p.id === '1'))?.conditions?.geo).toBeUndefined();
  });
  it('preserves midnight, limits chained sessions, splits long gaps, and ignores invalid timestamps', () => {
    const first = [-60, 0, 120].map((min, i) => photo(i, min));
    const second = [241, 242, 243].map((min, i) => photo(i + 3, min));
    const invalid = { ...photo(8), fileCreatedAt: 'invalid' };
    const events = group([...first, ...second, invalid]).filter((g) => g.kind === 'event');
    expect(events.map((g) => g.items.map((p) => p.id))).toEqual([
      ['5', '4', '3'],
      ['2', '1', '0'],
    ]);
    const long = Array.from({ length: 15 }, (_, i) => photo(i, 60 * i));
    expect(group(long).find((g) => g.kind === 'event')!.items).toHaveLength(13);
  });
  it('keeps the final photograph even when its timestamp falls after the last millisecond', () => {
    for (const [fraction, extra] of [
      ['999000', 0],
      ['999001', 1000],
    ] as const) {
      const end = { ...photo(3), fileCreatedAt: at(3).replace('.000Z', () => '.' + fraction + 'Z') };
      const event = group([photo(1), photo(2), end]).find((g) => g.kind === 'event')!;
      expect(Date.parse(event.conditions!.takenBefore!)).toBe(Date.parse(at(3)) + extra);
    }
  });
  it('handles antimeridian locations and overlapping day ranges, rejecting far locations and stale times', () => {
    const album = { id: 'album', name: 'Album', start: at(-1), end: at(-1), latitude: 0, longitude: 179.99 };
    const across = { ...photo(1, 1), latitude: 0, longitude: -179.99 };
    const noGPS = photo(2, -61);
    const far = { ...photo(3, 0), ...near };
    const outside = photo(4, -62);
    const results = group([across, noGPS, far, outside], [album, { ...album, start: at(0), end: at(0) }]);
    expect(results.filter((g) => g.kind === 'album')).toMatchObject([{ albumId: 'album', items: [across, noGPS] }]);
  });
});

describe('source groups', () => {
  it('deduplicates by asset ID within each source and keeps real month/day directories', () => {
    const items = [1, 2, 3].map((i) => ({ ...photo(i, i, '/media/12/13'), model: 'Phone', make: 'Camera' }));
    const sources = group([...items, items[0]]).filter((g) => g.kind === 'source');
    expect(sources).toHaveLength(3);
    expect(sources.every((g) => g.items.length === 3)).toBe(true);
    expect(sources.map((g) => g.conditions)).toContainEqual({ directory: { path: '/media/12/13', recursive: false } });
    expect(sources.map((g) => g.conditions)).toContainEqual({ fileName: { operator: 'startsWith', values: ['IMG_'] } });
    expect(sources.map((g) => g.conditions)).toContainEqual({ model: 'Phone' });
    expect(group([items[0], items[1], items[1]])).toEqual([]);
  });
  it('groups common unsuffixed letter prefixes but skips generated storage hash paths', () => {
    const items = [1, 2, 3].map((i) => photo(i, i, '/data/upload/owner/ab/cd', 'mmexport' + i + '.jpg'));
    expect(parentPath(items[0])).toBe('/data/upload/owner/ab/cd');
    expect(group(items).filter((g) => g.kind === 'source')).toMatchObject([
      { conditions: { fileName: { operator: 'startsWith', values: ['mmexport'] } } },
    ]);
  });
});
