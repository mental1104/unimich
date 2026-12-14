import type { SubjectChoice, SubjectEntry } from '#lib/queries/framing.query.ts';
import { render } from 'vitest-browser-svelte';
import { page, userEvent } from 'vitest/browser';
import ReviewPreview from './ReviewPreview.svelte';
import {
  bandValues,
  containsPoint,
  hasHeat,
  normalized,
  objectAt,
  region,
  reviewTiles,
  selectionHelp,
  subjectLight,
  suggested,
  switchRole,
  togglePoint,
  validChoice,
} from './photography.ts';

vi.mock('#lib/utils.ts', () => ({
  getAssetMediaUrl: () =>
    'data:image/svg+xml,' +
    encodeURIComponent(
      '<svg xmlns="http://www.w3.org/2000/svg" width="900" height="600"><rect width="900" height="600" fill="#323741"/></svg>',
    ),
}));

const object = {
  x: 0.125,
  y: 0.35,
  classId: 10,
  score: 0.75,
  area: 4.2,
  density: 2,
  delta: null,
  outline: [
    { x: 0.1, y: 0.25 },
    { x: 0.1, y: 0.4 },
    { x: 0.2, y: 0.3 },
  ],
};
const review: SubjectEntry['review'] = {
  role: 'single',
  light: 'layered',
  a50: 8.5,
  vertical: 9,
  bands: [89.94, 65, 0],
  spots: [{ x: 0.8, y: 0.4, mass: 38 }],
  objects: [object, { ...object, x: 0.95, classId: 15 }],
  picks: [0],
  truncated: false,
};
const entry = (id: string, scene?: string, version = 'v1'): SubjectEntry => ({ id, version, review, scene });

describe('scene review', () => {
  it('merges adjacent pages by scene and keeps only one current version per photo', () => {
    const first = [entry('a', 'one'), entry('b', 'one'), entry('c', 'two')];
    expect(reviewTiles(first, true)).toEqual([first.slice(0, 2)]);
    const next = [entry('b', 'one', 'v2'), entry('d', 'two'), entry('e'), entry('f', 'three', ''), entry('g', 'three')];
    const combined = [...first, ...next];
    expect(reviewTiles(combined, true)).toEqual([
      [first[0], next[0]],
      [first[2], next[1]],
    ]);
    expect(
      reviewTiles(combined, false)
        .flat()
        .map((e) => e.id),
    ).toEqual(['a', 'b', 'c', 'd', 'e', 'g']);
  });
  it('never pairs two copies of one photo or merges different scenes', () => {
    expect(reviewTiles([entry('a', 'one'), entry('a', 'one'), entry('b', 'two')], true)).toEqual([]);
    expect(reviewTiles([entry('a'), entry('b')], true)).toEqual([]);
  });
  it('uses object centers and drops all detection metadata from the saved choice', () => {
    expect(suggested(review)).toStrictEqual({ role: 'single', points: [{ x: 0.125, y: 0.35 }] });
    expect(suggested({ ...review, role: 'group', picks: [1, 0] })).toStrictEqual({
      role: 'group',
      points: [
        { x: 0.95, y: 0.35 },
        { x: 0.125, y: 0.35 },
      ],
    });
    expect(suggested({ ...review, picks: [] })).toStrictEqual({ role: 'single', points: [{ x: 0.8, y: 0.4 }] });
    expect(suggested({ ...review, role: 'overall' })).toEqual({ role: 'overall', points: [] });
    expect(suggested({ ...review, role: 'uncertain' })).toEqual({ role: 'uncertain', points: [] });
  });
  it('does not invent a point, heat measurement or nonzero band', () => {
    const missing = { ...review, a50: 100, picks: [], spots: [] };
    expect(validChoice(suggested(missing))).toBe(false);
    expect(hasHeat(missing)).toBe(false);
    expect(hasHeat({ ...missing, a50: 0 })).toBe(true);
    expect(bandValues(missing)).toBe('89.9 · 65 · 0');
  });
  it('replaces single subjects and toggles unique points in groups', () => {
    const first = suggested(review);
    const second = togglePoint(first, review.objects[1]);
    expect(second.points).toEqual([{ x: 0.95, y: 0.35 }]);
    const group = switchRole(first, 'group');
    expect(validChoice(group)).toBe(false);
    const both = togglePoint(group, review.objects[1]);
    expect(validChoice(both)).toBe(true);
    expect(containsPoint(both.points, object)).toBe(true);
    expect(togglePoint(both, { x: 0.125001, y: 0.35 })).toEqual(switchRole(second, 'group'));
    expect(switchRole(both, 'single')).toEqual(first);
    expect(switchRole(both, 'overall')).toEqual({ role: 'overall', points: [] });
    expect(switchRole(both, 'uncertain')).toEqual({ role: 'uncertain', points: [] });
  });
  it('bounds user coordinates and limits groups to eight distinct points', () => {
    expect(normalized({ x: -1, y: 1.2 })).toEqual({ x: 0, y: 1 });
    expect(normalized({ x: 0.43218, y: 0.11431 })).toEqual({ x: 0.4322, y: 0.1143 });
    const full: SubjectChoice = { role: 'group', points: Array.from({ length: 8 }, (_, i) => ({ x: i / 10, y: 0 })) };
    expect(validChoice(full)).toBe(true);
    expect(togglePoint(full, { x: 1, y: 1 })).toEqual(full);
    expect(togglePoint(full, { x: 0, y: 0 }).points).toHaveLength(7);
  });
});

describe('plain language review', () => {
  it('describes thirds, including points on the right and bottom edges', () => {
    expect([0, 0.5, 1].flatMap((y) => [0, 0.5, 1].map((x) => region({ x, y })))).toEqual([0, 1, 2, 3, 4, 5, 6, 7, 8]);
  });
  it('uses only the matched object and distinguishes an unknown light measurement', () => {
    expect(objectAt(review, { x: 0.12501, y: 0.35 })).toBe(0);
    expect(objectAt(review, { x: 0.13, y: 0.35 })).toBe(-1);
    expect([null, -10, -9.9, 0, 9.9, 10].map((delta) => subjectLight(delta))).toEqual([
      'only',
      'dark',
      'close',
      'close',
      'close',
      'bright',
    ]);
  });
  it('explains why a group cannot be saved', () => {
    expect(selectionHelp({ role: 'single', points: [] })).toBe('choose_one');
    expect(selectionHelp({ role: 'group', points: [] })).toBe('choose_two');
    expect(selectionHelp({ role: 'group', points: [object] })).toBe('one_more');
    expect(selectionHelp({ role: 'group', points: review.objects })).toBe('group_help');
  });
});

describe('review preview', () => {
  async function mount(lighting = false) {
    const onpick = vi.fn();
    await render(ReviewPreview, {
      entry: entry('a'),
      choice: suggested(review),
      lighting,
      edited: false,
      busy: false,
      onpick,
      ready: false,
    });
    const point = page.getByTestId('review-point');
    await expect.element(point).toBeEnabled();
    return { point, onpick };
  }
  it('marks the suggested object, selects the exact candidate from its label and leaves the original clean', async () => {
    const { point, onpick } = await mount();
    const selected = point.element().querySelector<HTMLElement>('[data-selected="0"]')!;
    expect(selected.textContent).toBe('1');
    await page.getByTestId('review-layer-outline').click();
    const candidate = point.element().querySelector<HTMLElement>('[data-candidate="1"]')!;
    candidate.dispatchEvent(new MouseEvent('click', { bubbles: true, detail: 1, clientX: 3, clientY: 4 }));
    expect(onpick).toHaveBeenCalledExactlyOnceWith(review.objects[1]);
    await page.getByTestId('review-layer-original').click();
    expect(point.element().querySelector('[data-selected]')).toBeNull();
  });
  it('shows a missing heat layer distinctly, then draws an outline', async () => {
    const { point } = await mount();
    await page.getByTestId('review-layer-heat').click();
    await expect.element(page.getByText('photography.no_heat')).toBeVisible();
    await page.getByTestId('review-layer-outline').click();
    expect(point.element().querySelectorAll('polygon')).toHaveLength(2);
    await page.getByTestId('review-layer-original').click();
    expect(point.element().querySelectorAll('polygon')).toHaveLength(0);
  });
  it('starts on the three bands for lighting and supports keyboard selection', async () => {
    const { point, onpick } = await mount(true);
    await expect.element(page.getByTestId('review-layer-bands')).toHaveAttribute('aria-pressed', 'true');
    expect(point.element().textContent).toContain('photography.middle · 65');
    (point.element() as HTMLButtonElement).focus();
    await userEvent.keyboard('{ArrowRight}{ArrowUp}{Enter}');
    expect(onpick).toHaveBeenCalledExactlyOnceWith({ x: 0.135, y: 0.34 });
  });
});
