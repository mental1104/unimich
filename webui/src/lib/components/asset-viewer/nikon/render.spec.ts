import { recipes, type Recipe } from './recipe.ts';
import { createRenderer } from './render.ts';

const original = recipes.find((r) => r.id === 'original')!;
const mono = recipes.find((r) => r.id === 'mono')!;
const settings = { strength: 1, exposure: 0, temperature: 0 };

function pixels(canvas: HTMLCanvasElement) {
  return canvas.getContext('2d')!.getImageData(0, 0, canvas.width, canvas.height).data;
}

function swatches(width: number, height: number) {
  const image = new ImageData(width, height);
  for (let i = 0; i < image.data.length; i += 4) {
    image.data.set([(i * 3) % 256, 255 - ((i * 5) % 256), (i * 13) % 256, 255], i);
  }
  return image;
}

describe('NEF grading', () => {
  it('reprocesses the source, with independent recipe intensity and exposure, through the last strip', () => {
    const image = swatches(5, 257);
    const before = image.data.slice();
    const canvas = document.createElement('canvas');
    const renderer = createRenderer(canvas, image, { cpu: true });
    expect(renderer.backend).toBe('cpu');
    renderer.render(mono, settings);
    const bw = pixels(canvas);
    expect(bw.at(-1)).toBe(255);
    expect(bw[0]).toBe(bw[1]);
    expect(bw[1]).toBe(bw[2]);
    renderer.render(mono, { ...settings, strength: 0.5 });
    expect(pixels(canvas)[0]).toBeCloseTo(bw[0] / 2, -1);
    renderer.render(mono, { ...settings, strength: 0 });
    expect(pixels(canvas)).toEqual(before);
    renderer.render(mono, { ...settings, strength: 0, exposure: 1 });
    expect(pixels(canvas)[4]).toBeGreaterThan(before[4]);
    renderer.render(original, settings);
    expect(pixels(canvas)).toEqual(before);
    expect(image.data).toEqual(before);
    renderer.dispose();
    expect(() => renderer.render(mono, settings)).toThrow(/disposed/);
  });

  it('supports imported hue bands, curves and split-toning', () => {
    const canvas = document.createElement('canvas');
    const image = new ImageData(new Uint8ClampedArray([128, 64, 64, 255, 128, 128, 128, 255]), 2, 1);
    const renderer = createRenderer(canvas, image, { cpu: true });
    const base: Recipe = { ...original, id: 'import', format: 'NP3' };
    const channels = Array.from({ length: 8 }, (_, i) => ({ hue: i === 0 ? 120 : 0, brightness: 0, saturation: 0 }));
    renderer.render({ ...base, channels }, settings);
    const green = pixels(canvas);
    expect(green[1]).toBeGreaterThan(green[0] + 52);
    expect(green[4]).toBeCloseTo(128, -1);
    renderer.render({ ...base, curve: Array.from({ length: 256 }, (_, i) => i / 510) }, settings);
    expect(pixels(canvas)[4]).toBeCloseTo(64, -1);
    const grading = Array.from({ length: 3 }, () => ({ hue: 240, saturation: 1, brightness: 0 }));
    renderer.render({ ...base, grading }, settings);
    const blue = pixels(canvas);
    expect(blue[6]).toBeGreaterThan(blue[4] + 55);
    renderer.render(original, { ...settings, temperature: 80 });
    const warm = pixels(canvas);
    expect(warm[4]).toBeGreaterThan(warm[5]);
    expect(warm[5]).toBeGreaterThan(warm[6]);
    renderer.dispose();
  });

  it('matches CPU interpolation and orientation on the accelerated canvas, retaining a readable JPEG', async () => {
    const image = swatches(41, 69);
    const canvas = document.createElement('canvas');
    const reference = document.createElement('canvas');
    const cpu = createRenderer(reference, image, { cpu: true });
    const renderer = createRenderer(canvas, image);
    const supported = !!document.createElement('canvas').getContext('webgl2');
    for (const recipe of [recipes[1], mono, recipes[3]]) {
      const controls = { strength: 0.88, exposure: -0.27, temperature: -25 };
      renderer.render(recipe, controls);
      expect(renderer.backend).toBe(supported ? 'webgl2' : 'cpu');
      cpu.render(recipe, controls);
      const a = pixels(canvas);
      const b = pixels(reference);
      expect(a.every((v, i) => Math.abs(v - b[i]) <= 2)).toBe(true);
    }
    const blob = await new Promise<Blob | null>((resolve) => canvas.toBlob(resolve, 'image/jpeg'));
    expect(blob?.type).toBe('image/jpeg');
    const decoded = await createImageBitmap(blob!);
    expect([decoded.width, decoded.height]).toEqual([41, 69]);
    decoded.close();
    cpu.dispose();
    renderer.dispose();
  });

  it('limits only the preview and never enlarges a source', () => {
    const canvas = document.createElement('canvas');
    const image = swatches(40, 20);
    const renderer = createRenderer(canvas, image, { cpu: true, maxEdge: 20 });
    renderer.render(original, settings);
    expect([canvas.width, canvas.height]).toEqual([20, 10]);
    expect(pixels(canvas)[0]).toBe((image.data[0] + image.data[4] + image.data[160] + image.data[164]) / 4);
    renderer.dispose();
    createRenderer(canvas, image, { cpu: true, maxEdge: 50 }).dispose();
    expect([canvas.width, canvas.height]).toEqual([40, 20]);
  });
});
