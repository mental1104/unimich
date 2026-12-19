const maxPixels = 52_000_000;

export function checkDimensions(width: number, height: number) {
  if (width < 1 || height < 1 || width > 12_000 || height > 12_000 || width * height > maxPixels) {
    throw new Error('Invalid NEF dimensions');
  }
}

// HE/HE* 和传统压缩都可能使用 TIFF Compression 34713。只检查 CFA 原始条带，
// 避免在预览图或 MakerNote 中误识别 JPEG XS 标记，或把 HE 数据交给传统解码器。
export function nefFormat(bytes: ArrayBuffer, preview?: (blob: Blob) => void): 'he' | 'classic' {
  const view = new DataView(bytes);
  const order = view.getUint16(0);
  const littleEndian = order === 0x49_49;
  const short = (offset: number) => view.getUint16(offset, littleEndian);
  const long = (offset: number) => view.getUint32(offset, littleEndian);
  if ((!littleEndian && order !== 0x4d_4d) || short(2) !== 42) {
    throw new Error('Invalid TIFF header');
  }

  function directory(offset: number) {
    const count = short(offset);
    if (count > 512 || offset + 2 + count * 12 + 4 > bytes.byteLength) {
      throw new Error('Invalid NEF directory');
    }
    const fields = new Map<number, number>();
    for (let i = 0; i < count; i++) {
      const entry = offset + 2 + 12 * i;
      fields.set(short(entry), entry);
    }
    return fields;
  }

  const root = directory(long(4));
  const make = root.get(271);
  if (!make || short(make + 2) !== 2 || long(make + 4) < 5 || root.has(50_706)) {
    throw new Error('Expected a Nikon NEF');
  }
  const brand = new TextDecoder().decode(new Uint8Array(bytes, long(make + 8), 5));
  if (brand.toUpperCase() !== 'NIKON') {
    throw new Error('Expected a Nikon NEF');
  }

  const offsets = [long(4)];
  const sub = root.get(330);
  if (sub) {
    const count = long(sub + 4);
    if (short(sub + 2) !== 4 || count > 32) {
      throw new Error('Invalid NEF SubIFDs');
    }
    for (let i = 0; i < count; i++) {
      offsets.push(count === 1 ? long(sub + 8) : long(long(sub + 8) + 4 * i));
    }
  }

  let largest = 0;
  let raw: 'he' | 'classic' | undefined;
  for (const offset of offsets) {
    const entries = directory(offset);
    const value = (tag: number) => {
      const entry = entries.get(tag);
      if (!entry || long(entry + 4) !== 1) {
        return;
      }
      const type = short(entry + 2);
      if (type === 3 || type === 4) {
        return type === 3 ? short(entry + 8) : long(entry + 8);
      }
    };
    if (preview) {
      const start = value(513),
        length = value(514);
      if (
        start &&
        length &&
        length > largest &&
        length <= 16 * 1024 * 1024 &&
        start + length <= bytes.byteLength &&
        jpegDimensionsOk(view, start, length)
      ) {
        largest = length;
        preview(new Blob([new Uint8Array(bytes, start, length)], { type: 'image/jpeg' }));
      }
    }
    if (raw || value(262) !== 32_803 || (value(254) ?? 0) !== 0) {
      continue;
    }
    checkDimensions(value(256) ?? 0, value(257) ?? 0);
    const start = value(273);
    const length = value(279);
    if (!start || !length || length < 4 || start + length > bytes.byteLength) {
      throw new Error('Invalid NEF raw strip');
    }
    raw = view.getUint32(start) === 0xff_10_ff_50 ? 'he' : 'classic';
  }
  if (raw) return raw;
  throw new Error('Missing NEF raw strip');
}

// 限制浏览器要解码的内嵌 JPEG 尺寸，跳过 EXIF、ICC 等可变长段。
function jpegDimensionsOk(view: DataView, start: number, length: number) {
  const end = start + length;
  if (length < 12 || view.getUint16(start) !== 0xff_d8) return false;
  for (let pos = start + 2; pos + 9 <= end;) {
    const marker = view.getUint16(pos),
      size = view.getUint16(pos + 2);
    if (size < 2 || pos + 2 + size > end) return false;
    if (marker === 0xff_c0 || marker === 0xff_c2) {
      const h = view.getUint16(pos + 5),
        w = view.getUint16(pos + 7);
      return size >= 8 && w >= 320 && h >= 200 && w <= 12_000 && h <= 12_000 && w * h <= maxPixels;
    }
    if (marker === 0xff_da) return false;
    pos += size + 2;
  }
  return false;
}
export function embeddedPreview(bytes: ArrayBuffer) {
  let result: Blob | undefined;
  nefFormat(bytes, (blob) => (result = blob));
  return result;
}
