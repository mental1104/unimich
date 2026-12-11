import { AssetMediaStatus } from '@immich/sdk';
import { afterEach, expect, test, vi } from 'vitest';
import { contentPreflight } from './content-preflight';

afterEach(() => vi.unstubAllGlobals());

const id = '11111111-1111-4111-8111-111111111111';
const asset = '22222222-2222-4222-8222-222222222222';
const cap = { enabled: true, proofProtocols: [1, 2], maxFileBytes: Number.MAX_SAFE_INTEGER };
const challenge = { id, algorithm: 'hmac-sha256-file-v1', nonce: btoa('a'.repeat(32)) };

test('65 MiB video preflights with bounded reads and only small JSON requests', async () => {
  const chunk = new Uint8Array(1024 * 1024);
  const file = new File(
    Array.from({ length: 65 }, () => chunk),
    'DJI-synthetic.mp4',
  );
  let calls = 0;
  const fetcher = vi.fn(async (url: string, options: RequestInit) => {
    await Promise.resolve();
    const body = options.body ? JSON.parse(options.body as string) : undefined;
    expect((options.body as string | undefined)?.length ?? 0).toBeLessThan(1024);
    calls++;
    if (url.endsWith('capabilities')) {
      return Response.json(cap);
    }
    if (url.endsWith('challenges')) {
      expect(body.size).toBe(65 * 1024 * 1024);
      expect(body.protocol).toBe(2);
      expect(body.sha256).toMatch(/^[a-f\d]{64}$/);
      return Response.json(challenge, { status: 201 });
    }
    if (options.method === 'POST') {
      expect(body.proof).toMatch(/^[a-f\d]{64}$/);
      return Response.json({ status: 'processing' }, { status: 202 });
    }
    return Response.json({ id: asset, status: 'created' });
  });
  vi.stubGlobal('fetch', fetcher);
  expect(await contentPreflight(file, new AbortController().signal, () => {})).toEqual({
    id: asset,
    status: AssetMediaStatus.Created,
  });
  expect(calls).toBe(4);
}, 20_000);

test.each([503, 500])('verification HTTP %i fails instead of allowing original upload', async (status) => {
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string) => {
      await Promise.resolve();
      if (url.endsWith('capabilities')) {
        return Response.json(cap);
      }
      if (url.endsWith('challenges')) {
        return Response.json(challenge, { status: 201 });
      }
      return Response.json({ message: 'Retry verification' }, { status });
    }),
  );
  await expect(contentPreflight(new File(['video'], 'a.mp4'), new AbortController().signal, () => {})).rejects.toThrow(
    'retry before uploading',
  );
});

test('only explicit upload-required admits an original', async () => {
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string) => {
      await Promise.resolve();
      if (url.endsWith('capabilities')) {
        return Response.json(cap);
      }
      if (url.endsWith('challenges')) {
        return Response.json(challenge, { status: 201 });
      }
      return Response.json({ status: 'upload-required' });
    }),
  );
  expect(await contentPreflight(new File(['video'], 'a.mp4'), new AbortController().signal, () => {})).toBeUndefined();
});

test('cancellation stops before any request', async () => {
  const controller = new AbortController();
  controller.abort();
  const fetcher = vi.fn();
  vi.stubGlobal('fetch', fetcher);
  await expect(
    contentPreflight(new File(['video'], 'a.mp4'), controller.signal, () => {
      controller.signal.throwIfAborted();
    }),
  ).rejects.toThrow();
  expect(fetcher).not.toHaveBeenCalled();
});

test.each([null, { enabled: true, proofProtocols: [1], maxBytes: 67_108_864 }])(
  'an incomplete Fork capability cannot silently admit original upload',
  async (capability) => {
    vi.stubGlobal(
      'fetch',
      vi.fn(() => Promise.resolve(Response.json(capability))),
    );
    await expect(
      contentPreflight(new File(['video'], 'a.mp4'), new AbortController().signal, () => {}),
    ).rejects.toThrow('retry before uploading');
  },
);

test('a batch serializes proofs and cancelling a queued file does not bypass its predecessor', async () => {
  let active = 0;
  let peak = 0;
  vi.stubGlobal(
    'fetch',
    vi.fn((url: string, options: RequestInit) => {
      if (url.endsWith('capabilities')) {
        return Promise.resolve(Response.json(cap));
      }
      if (url.endsWith('challenges')) {
        return Promise.resolve(Response.json(challenge, { status: 201 }));
      }
      if (options.method === 'POST') {
        active++;
        peak = Math.max(peak, active);
        return Promise.resolve(Response.json({ status: 'processing' }, { status: 202 }));
      }
      active--;
      return Promise.resolve(Response.json({ id: asset, status: 'created' }));
    }),
  );
  const first = contentPreflight(new File(['a'], 'a.mp4'), new AbortController().signal, () => {});
  const controller = new AbortController();
  const cancelled = contentPreflight(new File(['b'], 'b.mp4'), controller.signal, () => {});
  controller.abort();
  const cancellation = expect(cancelled).rejects.toThrow();
  const third = contentPreflight(new File(['c'], 'c.mp4'), new AbortController().signal, () => {});
  await cancellation;
  await Promise.all([first, third]);
  expect(peak).toBe(1);
  expect(active).toBe(0);
});
