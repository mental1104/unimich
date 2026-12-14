import type { PhotoExif } from '#lib/utils/photo-review.ts';
import { factory } from '#test/common/factories.ts';
import { t } from 'svelte-i18n';
import { get } from 'svelte/store';
import { render } from 'vitest-browser-svelte';
import { page, userEvent } from 'vitest/browser';
import FramingPair from './FramingPair.svelte';
import { comparePair } from './framing-pair.ts';

vi.mock('#lib/managers/auth-manager.svelte.ts', () => ({
  authManager: { authenticated: true, user: { id: 'owner' } },
}));
vi.mock('#lib/utils.ts', () => ({
  getAssetMediaUrl: ({ id }: { id: string }) =>
    id === 'broken'
      ? 'data:image/png;base64,AA=='
      : 'data:image/svg+xml,' +
        encodeURIComponent(
          '<svg xmlns="http://www.w3.org/2000/svg" width="900" height="600"><rect width="900" height="600" fill="#323741"/></svg>',
        ),
}));

const first: PhotoExif = {
  fNumber: 2.8,
  exposureTime: '1/500',
  iso: 100,
  focalLength: 35,
  capture: { wbMode: 'auto', temperatureK: 5000 },
};
const second: PhotoExif = {
  fNumber: 4,
  exposureTime: '1/250',
  iso: 200,
  focalLength: 85,
  whiteBalance: { mode: 'manual', temperature: 6200 },
};
const a = factory.asset({ id: 'a', ownerId: 'owner', exifInfo: first });
const b = factory.asset({ id: 'b', ownerId: 'owner', exifInfo: second });
const results = page.getByTestId('framing-results');
const pickA = page.getByTestId('framing-pick-A');
const pickB = page.getByTestId('framing-pick-B');

describe('Framing pair', () => {
  it('shows only previews until a choice, then compares both photos and opens the requested one', async () => {
    const onreview = vi.fn();
    await render(FramingPair, { assets: [a, b], onclose: vi.fn(), onreview });
    await expect.element(pickA).toBeEnabled();
    await expect.element(results).not.toBeInTheDocument();
    await vi.waitFor(() => expect(page.getByTestId('framing-pair').element().textContent).not.toMatch(/1\/500/));
    await expect.element(page.getByTestId('framing-review-A')).not.toBeInTheDocument();
    await pickB.click();
    await expect.element(pickB).toHaveAttribute('aria-pressed', 'true');
    for (const value of ['1/500 s', '1/250 s', '35 mm', '85 mm', '5000 K', '6200 K', 'framing_pair.focal']) {
      expect(results.element().textContent).toContain(value);
    }
    await page.getByTestId('framing-review-A').click();
    expect(onreview).toHaveBeenCalledWith('a');
    expect(onreview).toHaveBeenCalledOnce();
  });

  it('isolates keyboard shortcuts and resets when the pair or image revision changes', async () => {
    const background = vi.fn();
    const onclose = vi.fn();
    const view = await render(FramingPair, { assets: [a, b], onclose, onreview: vi.fn() });
    await expect.element(pickB).toBeEnabled();
    addEventListener('keydown', background);
    try {
      await userEvent.keyboard('b');
      await expect.element(pickB).toHaveAttribute('aria-pressed', 'true');
      await view.rerender({ assets: [b, a] });
      await expect.element(pickA).toBeEnabled();
      await expect.element(results).not.toBeInTheDocument();
      await userEvent.keyboard('1');
      await expect.element(pickA).toHaveAttribute('aria-pressed', 'true');
      await view.rerender({ assets: [{ ...b, checksum: 'updated' }, a] });
      await expect.element(results).not.toBeInTheDocument();
      await userEvent.keyboard('{Escape}');
      await vi.waitFor(() => expect(onclose).toHaveBeenCalledOnce());
      expect(background).not.toHaveBeenCalled();
    } finally {
      removeEventListener('keydown', background);
    }
  });

  it('keeps restricted metadata hidden even after the reveal', async () => {
    await render(FramingPair, {
      assets: [
        { ...a, hasMetadata: false },
        { ...b, ownerId: 'other' },
      ],
      onclose: vi.fn(),
      onreview: vi.fn(),
    });
    await pickA.click();
    await vi.waitFor(() => expect(results.element().textContent).toMatch(/framing_pair\.missing/));
    await vi.waitFor(() => expect(results.element().textContent).not.toMatch(/1\/500/));
    await vi.waitFor(() => expect(results.element().textContent).not.toMatch(/6200 K/));
    await vi.waitFor(() => expect(results.element().textContent).toMatch(/framing_pair\.framing/));
  });

  it('requires two distinct loaded images and supports retry after an error', async () => {
    const view = await render(FramingPair, { assets: [a, a], onclose: vi.fn(), onreview: vi.fn() });
    await vi.waitFor(() => expect(page.getByRole('alert').element().textContent).toMatch(/framing_pair\.invalid/));
    await view.rerender({ assets: [a, { ...b, id: 'broken' }] });
    await vi.waitFor(() => expect(page.getByRole('alert').element().textContent).toMatch(/composition_review\.error/));
    await expect.element(pickA).toBeDisabled();
    await userEvent.keyboard('a');
    await expect.element(results).not.toBeInTheDocument();
    await page.getByRole('button', { name: 'retry' }).click();
    await vi.waitFor(() => expect(page.getByRole('alert').element().textContent).toMatch(/composition_review\.error/));
    await view.rerender({ assets: [a, b] });
    await expect.element(pickA).toBeEnabled();
  });

  it('does not label missing values or equivalent shutter times as differences', () => {
    const compared = comparePair(
      { exposureTime: '1/125', focalLength: 50 },
      { exposureTime: '0.008', iso: 400 },
      get(t),
      'en',
    );
    expect(compared.changed).toBe(false);
    expect(compared.exercise).toBe('framing_pair.framing');
    expect(compared.rows).toHaveLength(3);
  });

  it.each([
    [320, 640],
    [1240, 760],
  ])('keeps both choices and the comparison in view at %i × %i', async (width, height) => {
    await page.viewport(width, height);
    await render(FramingPair, { assets: [a, b], onclose: vi.fn(), onreview: vi.fn() });
    await expect.element(pickA).toBeEnabled();
    const left = pickA.element().getBoundingClientRect();
    const right = pickB.element().getBoundingClientRect();
    expect(width < 680 ? right.top >= left.bottom : right.left >= left.right).toBe(true);
    await pickA.click();
    await expect.element(results).toBeInTheDocument();
    const dialog = page.getByTestId('framing-pair').element();
    expect(dialog.scrollWidth).toBeLessThanOrEqual(dialog.clientWidth + 1);
    await expect.element(page.getByTestId('framing-review-B')).toBeEnabled();
  });

  it.each([
    [{ iso: 100 }, { iso: 400 }, 'iso'],
    [{ capture: { temperatureK: 5400 } }, { whiteBalance: { temperature: 6200 } }, 'color'],
    [{ fNumber: 2.8 }, { fNumber: 4 }, 'aperture'],
    [{ exposureTime: '1/125' }, { exposureTime: '1/250' }, 'shutter'],
    [{ capture: { compensationEv: 0 } }, { capture: { compensationEv: -1 } }, 'ev'],
  ] as [PhotoExif, PhotoExif, string][])(
    'chooses an exercise only for a known change in %j',
    (left, right, exercise) => {
      const compared = comparePair(left, right, get(t), 'en');
      expect(compared.changed).toBe(true);
      expect(compared.exercise).toBe('framing_pair.' + exercise);
    },
  );
});
