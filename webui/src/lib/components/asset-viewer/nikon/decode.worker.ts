import { LibRaw } from '@colorhythm/libraw-wasm';
import librawUrl from '@colorhythm/libraw-wasm/libraw.wasm?url';
import { checkDimensions, nefFormat } from './decode-container.ts';
import { headroom, highlightCurve, refine } from './detail.ts';

type HeDecoder = {
  memory: WebAssembly.Memory;
  allocate: (length: number) => number;
  convert: () => number;
  output: () => number;
  exposure: () => number;
};

async function loadWasm(url: string) {
  const response = await fetch(url);
  if (!response.ok || response.headers.get('content-type')?.includes('text/html')) {
    throw new Error('NEF decoder unavailable');
  }
  return response.arrayBuffer();
}

async function unpackHe(bytes: ArrayBuffer) {
  const { instance } = await WebAssembly.instantiate(await loadWasm('/api/fork/nikon/he-v1.wasm'));
  const decoder = instance.exports as unknown as HeDecoder;
  const input = decoder.allocate(bytes.byteLength);
  new Uint8Array(decoder.memory.buffer, input, bytes.byteLength).set(new Uint8Array(bytes));
  const length = decoder.convert();
  if (!length) {
    throw new Error('Invalid or unsupported High Efficiency NEF');
  }
  const output = decoder.output();
  return { input: decoder.memory.buffer.slice(output, output + length), exposure: decoder.exposure() };
}

async function develop(bytes: ArrayBuffer, enhanced: boolean) {
  const highEfficiency = nefFormat(bytes) === 'he';
  const { input, exposure } = highEfficiency ? await unpackHe(bytes) : { input: bytes, exposure: 0 };
  await LibRaw.initialize(await loadWasm(librawUrl));
  const raw = new LibRaw();
  try {
    await raw.waitUntilReady();
    raw.open(input);
    const camera = raw.getIParams();
    if (camera.normalized_make !== 'Nikon' || Boolean(camera.dng_version) !== highEfficiency || !raw.getFilters()) {
      throw new Error('Invalid Nikon raw data');
    }
    checkDimensions(raw.getRawWidth(), raw.getRawHeight());

    // 相机白平衡 + AHD 去马赛克，LibRaw 按原始方向变换后输出 sRGB。
    raw.setUseCameraWb(1);
    raw.setBright((enhanced ? headroom : 1) * 2 ** exposure);
    raw.setDemosaic(3);
    raw.setOutputColor(1);
    raw.setGamma(0, 1 / 2.4);
    raw.setGamma(1, 12.92);
    raw.setOutputBps(8);
    raw.unpack();
    raw.dcrawProcess();
    const { width, height, bits, colors, type_, data } = raw.dcrawMakeMemImage();
    checkDimensions(width, height);
    if (type_ !== 'LIBRAW_IMAGE_BITMAP' || bits !== 8 || colors !== 3 || data.length !== width * height * colors) {
      throw new Error('Invalid NEF bitmap');
    }

    const image = new ImageData(width, height);
    for (let i = 0, j = 0; i < data.length; i += 3, j += 4) {
      image.data[j] = enhanced ? highlightCurve[data[i]] : data[i];
      image.data[j + 1] = enhanced ? highlightCurve[data[i + 1]] : data[i + 1];
      image.data[j + 2] = enhanced ? highlightCurve[data[i + 2]] : data[i + 2];
      image.data[j + 3] = 255;
    }
    if (enhanced) refine(image);
    return image;
  } finally {
    raw.dispose();
  }
}

addEventListener('message', (event: MessageEvent<{ bytes: ArrayBuffer; enhanced: boolean }>) => {
  void develop(event.data.bytes, event.data.enhanced)
    .then((image) => postMessage(image, { transfer: [image.data.buffer] }))
    .catch((error: unknown) => postMessage(error instanceof Error ? error.message : 'NEF decoding failed'));
});
