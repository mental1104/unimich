import { afterEach, describe, expect, it, vi } from 'vitest';
import { cloudCatalog, importRecipes } from './catalog.ts';

const revision = 'e3b71fb9f34437fdf7a4ac7a080303003217f9f2';

function sample(name: string) {
  const data = new Uint8Array(52);
  data.set(new TextEncoder().encode('NCP'));
  data[7] = 1;
  data[11] = 36;
  data.set(new TextEncoder().encode('0100' + name), 12);
  data.set([6, 77], 36);
  data.fill(128, 41, 45);
  return data;
}

describe('Import Nikon recipes', () => {
  afterEach(() => vi.unstubAllGlobals());

  it('filters a local folder and counts errors without any network access', async () => {
    const request = vi.fn();
    vi.stubGlobal('fetch', request);
    const folder = new DataTransfer();
    folder.items.add(new File([sample('Local')], 'local.nCp'));
    folder.items.add(new File(['broken'], 'broken.NP3'));
    folder.items.add(new File(['ignore'], 'index.md'));
    const big = new File([new ArrayBuffer(4097)], 'oversized.NP3');
    const read = vi.spyOn(big, 'arrayBuffer');
    folder.items.add(big);
    const progress = vi.fn();
    const result = await importRecipes(folder.files, new AbortController().signal, progress);
    expect(result).toMatchObject({ failed: 2, recipes: [{ name: 'Local' }] });
    expect(progress.mock.calls).toEqual([
      [0, 3],
      [1, 3],
      [2, 3],
      [3, 3],
    ]);
    expect(request).not.toHaveBeenCalled();
    expect(read).not.toHaveBeenCalled();
  });

  it('limits attempted imports to 400 files', async () => {
    const folder = new DataTransfer();
    const item = new File([sample('Test')], 'test.ncp');
    for (let i = 0; i < 401; i++) {
      folder.items.add(item);
    }
    const progress = vi.fn();
    const result = await importRecipes(folder.files, new AbortController().signal, progress);
    expect(result.recipes).toHaveLength(400);
    expect(result.failed).toBe(1);
    expect(progress).toHaveBeenLastCalledWith(400, 400);
  });

  it('loads all collections including extensionless NCP files via a single session request', async () => {
    const items = Array.from({ length: 282 }, (_, i) => ({
      path: ['Nikon Creators', 'Color Grading', 'NikonPC', 'Third Party Creators/Creator'][i % 4] + '/look' + i,
      data: btoa(String.fromCodePoint(...sample('Look' + i))),
    }));
    const request = vi.fn(() => Promise.resolve(Response.json({ revision, items })));
    vi.stubGlobal('fetch', request);
    const rows = await cloudCatalog(new AbortController().signal);
    expect(rows).toHaveLength(282);
    expect(rows.slice(0, 4).map((r) => r.collection)).toEqual(['creators', 'grading', 'classic', 'third']);
    expect(rows[3].author).toBe('Creator');
    expect(request).toHaveBeenCalledExactlyOnceWith(
      '/api/fork/nikon/recipes-v1.json',
      expect.objectContaining({ redirect: 'error' }),
    );
    items[2] = items[0];
    await expect(cloudCatalog(new AbortController().signal)).rejects.toThrow(/Duplicate/);
    items.pop();
    await expect(cloudCatalog(new AbortController().signal)).rejects.toThrow(/Incomplete/);
  });
  it('rejects oversized private catalogs without reading the response', async () => {
    const response = new Response('bad', { headers: { 'Content-Length': '1200000' } });
    vi.stubGlobal('fetch', () => Promise.resolve(response));
    await expect(cloudCatalog(new AbortController().signal)).rejects.toThrow(/download/);
  });
});
