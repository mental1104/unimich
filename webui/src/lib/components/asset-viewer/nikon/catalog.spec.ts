import { afterEach, describe, expect, it, vi } from 'vitest';
import { importRecipes } from './catalog.ts';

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

function catalog(paths: string[]) {
  return Response.json({
    sha: revision,
    truncated: false,
    tree: paths.map((path) => ({ path, type: 'blob', url: 'https://untrusted.invalid' })),
  });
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

  it('fetches only pinned public paths anonymously with four workers and keeps successful files in order', async () => {
    const paths = [
      'Nikon Creators/A & B.NP3',
      'Nikon Creators/C.NP3',
      'Color Grading/D.NP3',
      'Color Grading/E.NP3',
      'Nikon Creators/F.NP3',
      'Nikon Creators/G.NP3',
      'Nikon Creators/H.NP3',
      'Third Party Creators/X.NP3',
      'Color Grading/../X.NP3',
      'Nikon Creators/X%2FY.NP3',
      'README.md',
    ];
    let active = 0;
    let peak = 0;
    const request = vi.fn(async (url: string, _: RequestInit) => {
      if (url.startsWith('https://api.github.com/')) {
        return catalog(paths);
      }
      peak = Math.max(peak, ++active);
      await Promise.resolve();
      active--;
      if (url.endsWith('/C.NP3')) {
        return new Response(null, { status: 404 });
      }
      if (url.endsWith('/D.NP3')) {
        return new Response(new Uint8Array(4097));
      }
      if (url.endsWith('/E.NP3')) {
        return new Response('not a picture control');
      }
      return new Response(sample(url.split('/').at(-1)![0]));
    });
    vi.stubGlobal('fetch', request);
    const progress = vi.fn();
    const result = await importRecipes('github', new AbortController().signal, progress);
    expect(result.failed).toBe(3);
    expect(result.recipes.map(({ name }) => name)).toEqual(['A', 'F', 'G', 'H']);
    expect(peak).toBe(4);
    expect(request).toHaveBeenCalledTimes(8);
    expect(progress).toHaveBeenLastCalledWith(7, 7);
    expect(request.mock.calls[0][0]).toBe(
      `https://api.github.com/repos/shouryan01/Nikon-Recipes/git/trees/${revision}?recursive=1`,
    );
    const prefix = `https://raw.githubusercontent.com/shouryan01/Nikon-Recipes/${revision}/`;
    expect(request.mock.calls[1][0]).toBe(prefix + 'Nikon%20Creators/A%20%26%20B.NP3');
    expect(request.mock.calls.slice(1).every(([url]) => url.startsWith(prefix))).toBe(true);
    for (const [, options] of request.mock.calls) {
      expect(options).toMatchObject({
        credentials: 'omit',
        referrerPolicy: 'no-referrer',
        redirect: 'error',
        signal: expect.any(AbortSignal),
      });
    }
  });

  it('rejects unavailable, oversized and incomplete catalogs before starting raw requests', async () => {
    const request = vi
      .fn()
      .mockResolvedValueOnce(new Response(null, { status: 403 }))
      .mockResolvedValueOnce(new Response('{}', { headers: { 'Content-Length': '999999' } }))
      .mockResolvedValueOnce(Response.json({ sha: revision, truncated: true, tree: [] }));
    vi.stubGlobal('fetch', request);
    for (let i = 0; i < 3; i++) {
      await expect(importRecipes('github', new AbortController().signal, vi.fn())).rejects.toThrow();
    }
    expect(request).toHaveBeenCalledTimes(3);
  });

  it('propagates cancellation rather than counting interrupted requests as failures', async () => {
    const controller = new AbortController();
    const request = vi
      .fn()
      .mockResolvedValueOnce(catalog(['Nikon Creators/X.NP3']))
      .mockImplementationOnce((_url: string, { signal }: RequestInit) => {
        controller.abort();
        signal!.throwIfAborted();
      });
    vi.stubGlobal('fetch', request);
    const progress = vi.fn();
    await expect(importRecipes('github', controller.signal, progress)).rejects.toMatchObject({ name: 'AbortError' });
    expect(progress).toHaveBeenCalledTimes(1);
    await expect(importRecipes('github', controller.signal, progress)).rejects.toMatchObject({ name: 'AbortError' });
    expect(request).toHaveBeenCalledTimes(2);
  });
});
