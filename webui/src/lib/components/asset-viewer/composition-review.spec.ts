import en from '#i18n/en.json';
import zh from '#i18n/zh_Hans.json';
import type { PhotoExif } from '#lib/utils/photo-review.ts';
import { factory } from '#test/common/factories.ts';
import { addMessages, init, locale } from 'svelte-i18n';
import { render } from 'vitest-browser-svelte';
import { page, userEvent } from 'vitest/browser';
import CompositionReview from './CompositionReview.svelte';
import type { CompositionAnalysis } from './composition-geometry.ts';

vi.mock('#lib/managers/auth-manager.svelte.ts', () => ({
  authManager: { authenticated: true, user: { id: 'owner' } },
}));
vi.mock('#lib/managers/event-manager.svelte.ts', () => ({ eventManager: { emit: vi.fn() } }));
vi.mock('#lib/utils/asset-utils.ts', () => ({ getDimensions: vi.fn() }));
vi.mock('#lib/utils.ts', () => ({
  getAssetMediaUrl: () =>
    'data:image/svg+xml,' +
    encodeURIComponent(
      '<svg xmlns="http://www.w3.org/2000/svg" width="600" height="400"><rect width="600" height="400" fill="#323741"/></svg>',
    ),
}));
const analysis: CompositionAnalysis = {
  width: 1200,
  height: 800,
  topic: 'snow',
  points: [
    { kind: 'eye', x: 0.62, y: 0.25, confidence: 0.8 },
    { kind: 'peak', x: 0.28, y: 0.33, confidence: 0.67 },
    { kind: 'saliency', x: 0.4, y: 0.25, confidence: 0.7 },
  ],
};
const exifInfo: PhotoExif = {
  orientation: '1',
  exposureTime: '1/60',
  iso: 400,
  fNumber: 2.8,
  focalLength: 50,
  capture: {
    wbMode: 'auto',
    regions: [
      { kind: 'af_box', referenceWidth: 600, referenceHeight: 400, centerX: 180, centerY: 120, width: 40, height: 20 },
    ],
  },
};
const asset = factory.asset({ ownerId: 'owner', exifInfo });
const button = (name: string) => page.getByTestId('composition-' + name);

const expectText = (id: string, pattern: RegExp) =>
  vi.waitFor(() => expect(button(id).element().textContent?.replaceAll(/\s+/g, ' ')).toMatch(pattern));

describe('Composition review', () => {
  beforeAll(async () => {
    addMessages('en', en);
    addMessages('zh-Hans', zh);
    await init({ fallbackLocale: 'en', initialLocale: 'en' });
  });
  it('switches anchor and rules, compares the camera and resets the crop without changing the asset', async () => {
    const onpoint = vi.fn();
    await render(CompositionReview, { asset, analysis, onclose: vi.fn(), onpoint });
    await expect.element(button('peak1')).toHaveAttribute('aria-pressed', 'true');
    await expectText('measure', /28% · 33%/);
    await expectText('review', /Nearest AF center/);
    await expectText('review', /1\/60 s/);
    await button('align').click();
    await expectText('measure', /0% · 0%/);
    await expect.element(button('reset')).toBeEnabled();
    await button('reset').click();
    await expectText('measure', /28% · 33%/);
    await button('eye1').click();
    await expectText('review', /At 1\/60 s/);
    await button('center').click();
    await expectText('measure', /\+12% · -25%/);
    await button('golden').click();
    await expectText('measure', /61\.8% · 38\.2%/);
    expect(onpoint).not.toHaveBeenCalled();
  });
  it('allows studio alignment without offering a saved crop', async () => {
    await render(CompositionReview, {
      asset: { ...asset, exifInfo: { ...asset.exifInfo!, exifImageWidth: 1200, exifImageHeight: 800 } },
      analysis,
      readOnly: true,
      onclose: vi.fn(),
    });
    await button('align').click();
    await expect.element(button('reset')).toBeEnabled();
    await expect.element(button('save')).not.toBeInTheDocument();
  });
  it('reports original coordinates after cropping and isolates escape from the viewer', async () => {
    const onpoint = vi.fn();
    const onclose = vi.fn();
    await render(CompositionReview, { asset, analysis, onclose, onpoint });
    await button('align').click();
    await button('photo').click();
    expect(onpoint).toHaveBeenCalledOnce();
    expect(onpoint.mock.calls[0][0].x).toBeCloseTo(0.42);
    expect(onpoint.mock.calls[0][0].y).toBeCloseTo(0.47);
    await userEvent.keyboard('{ArrowRight}');
    expect(onpoint.mock.calls[1][0].x).toBeCloseTo(0.4284);
    await button('clear').click();
    expect(onpoint).toHaveBeenLastCalledWith(null);
    const background = vi.fn();
    addEventListener('keydown', background);
    try {
      await userEvent.keyboard('{Escape}');
      await vi.waitFor(() => expect(onclose).toHaveBeenCalledOnce());
      expect(background).not.toHaveBeenCalled();
    } finally {
      removeEventListener('keydown', background);
    }
  });
  it('rejects a rotated analysis and camera data on edited photos, but permits a manual point', async () => {
    await render(CompositionReview, {
      asset: { ...asset, isEdited: true },
      analysis: { ...analysis, width: 800, height: 1200 },
      onclose: vi.fn(),
    });
    await expectText('review', /Analysis does not match/);
    await expect.element(button('peak1')).not.toBeInTheDocument();
    await expect.element(button('focus1')).not.toBeInTheDocument();
    await button('photo').click();
    await expect.element(button('manual1')).toHaveAttribute('aria-pressed', 'true');
  });

  it('keeps the saved selection while a correction is pending', async () => {
    const onpoint = vi.fn();
    await render(CompositionReview, {
      asset,
      analysis,
      manual: { x: 0.23, y: 0.59 },
      busy: true,
      onpoint,
      onclose: vi.fn(),
    });
    await button('photo').click();
    await userEvent.keyboard('{ArrowUp}');
    await expectText('measure', /23% · 59%/);
    await expect.element(button('clear')).toBeDisabled();
    expect(onpoint).not.toHaveBeenCalled();
  });

  it('withholds camera data and face requests when metadata is unavailable', async () => {
    await render(CompositionReview, { asset: { ...asset, hasMetadata: false }, onclose: vi.fn() });
    await button('photo').click();
    await expect.element(button('focus1')).not.toBeInTheDocument();
    await expect.element(button('manual1')).toBeVisible();
    expect(button('review').element().textContent).not.toContain('1/60 s');
  });

  it.each([
    [390, 844],
    [1280, 800],
  ])('keeps the photo and measurement panel in view at %i × %i', async (width, height) => {
    await page.viewport(width, height);
    await locale.set('zh-Hans');
    try {
      await render(CompositionReview, { asset, analysis, manual: { x: 0.1, y: 0.8 }, onclose: vi.fn() });
      await expect.element(button('manual1')).toHaveAttribute('aria-pressed', 'true');
      await expectText('review', /构图复盘/);
      await expectText('measure', /10% · 80%/);
      await expect.element(button('photo')).toBeVisible();
      const photo = button('photo').element().getBoundingClientRect();
      const panel = button('measure').element().getBoundingClientRect();
      expect(photo.width).toBeGreaterThan(210);
      expect(photo.width / photo.height).toBeCloseTo(1.5);
      expect(photo.right).toBeLessThanOrEqual(width);
      expect(panel.right).toBeLessThanOrEqual(width);
      expect(panel.bottom).toBeLessThanOrEqual(height);
      expect(width < 640 ? photo.bottom <= panel.top : photo.right <= panel.left).toBe(true);
      await button('peak1').click();
      await expectText('review', /置信度 67%/);
      await expectText('review', /白平衡/);
    } finally {
      await locale.set('en');
    }
  });
});
