// 仅用相机预览统计明暗，所有实际调色与导出像素仍取自 RAW。
function distribution(image: ImageData) {
  const histogram = new Float64Array(256);
  const step = Math.max(1, Math.floor(Math.max(image.width, image.height) / 420));
  let count = 0;
  for (let y = 0; y < image.height; y += step) {
    for (let x = 0; x < image.width; x += step) {
      const i = (image.width * y + x) * 4;
      histogram[(54 * image.data[i] + 183 * image.data[i + 1] + 19 * image.data[i + 2]) >> 8]++;
      count++;
    }
  }
  let total = 0;
  return histogram.map((n) => {
    total += n;
    return (total - n / 2) / count;
  });
}

export function toneCurve(raw: ImageData, reference: ImageData) {
  const src = distribution(raw),
    dst = distribution(reference);
  if (src[245] - src[10] < 0.35 || dst[245] - dst[10] < 0.35) return;
  let k = 0;
  const lut = src.map((p, i) => {
    while (k < 255 && dst[k] < p) k++;
    // 限制大面积纯色、极暗区域与高光对曲线的影响。
    const distance = Math.min(72, i * 0.85, (255 - i) * 0.78);
    return i + 0.9 * Math.min(Math.max(0, (248 - i) * 0.8), distance, Math.max(-distance, k - i));
  });
  return Array.from(lut, (_, i) => {
    let sum = 0;
    for (let j = -6; j <= 6; j++) sum += lut[Math.max(0, Math.min(255, i + j))] * (7 - Math.abs(j));
    return i === 0 || i === 255 ? i : Math.round(sum / 49);
  });
}

export function validTone(value: unknown): value is number[] {
  return (
    Array.isArray(value) &&
    value.length === 256 &&
    value[0] === 0 &&
    value[255] === 255 &&
    value.every((v, i) => Number.isSafeInteger(v) && v >= 0 && v <= 255 && (!i || v >= value[i - 1]))
  );
}

// 缩小后只保留用于测光的小样，不把完整 JPEG 留在显影缓存。
export async function cameraSample(blob?: Blob) {
  if (!blob) return;
  try {
    const image = await createImageBitmap(blob, { resizeWidth: 384, resizeQuality: 'low' });
    try {
      const canvas = document.createElement('canvas');
      canvas.width = 384;
      canvas.height = Math.max(1, Math.min(576, Math.round((384 * image.height) / image.width)));
      const ctx = canvas.getContext('2d');
      ctx?.drawImage(image, 0, 0, canvas.width, canvas.height);
      return ctx?.getImageData(0, 0, canvas.width, canvas.height);
    } finally {
      image.close();
    }
  } catch {
    return;
  }
}
