import { link, lstat, mkdtemp, readFile, readdir, rm, symlink, writeFile } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import sharp from 'sharp';
import { LoggingRepository } from 'src/repositories/logging.repository.js';
import { MetadataRepository } from 'src/repositories/metadata.repository.js';
import { prepareTimelineFile, readOptionalTimelineSidecar } from 'src/utils/timeline-date-file.js';
import { hasEmbeddedCaptureDate, readEmbeddedTimelineDate, type TimelineDate } from 'src/utils/timeline-date.js';

/**
构造只有 IFD1 缩略图的真实 JPEG，补日期时 TIFF 指针必然重排，不使用私人测试图片。
@param path 合成测试图片路径。@returns 内嵌缩略图原始 JPEG 字节，供独立提取比对。
@param emptyOtherImage 是否同时构造一个长度为零、没有实际预览数据的 ExifIFD 指针。
*/
async function createThumbnailFixture(path: string, emptyOtherImage = false): Promise<Buffer> {
  const image = await sharp({ create: { width: 32, height: 16, channels: 3, background: 'red' } })
    .jpeg()
    .toBuffer();
  const thumbnail = await sharp({ create: { width: 8, height: 4, channels: 3, background: 'blue' } })
    .jpeg()
    .toBuffer();
  const ifd1 = emptyOtherImage ? 56 : 14;
  const thumbnailOffset = ifd1 + 42;
  const tiff = Buffer.alloc(thumbnailOffset);
  tiff.write('MM');
  tiff.writeUInt16BE(42, 2);
  tiff.writeUInt32BE(8, 4);
  if (emptyOtherImage) {
    tiff.writeUInt16BE(1, 8);
    tiff.writeUInt16BE(0x87_69, 10);
    tiff.writeUInt16BE(4, 12);
    tiff.writeUInt32BE(1, 14);
    tiff.writeUInt32BE(26, 18);
    tiff.writeUInt32BE(ifd1, 22);
    tiff.writeUInt16BE(2, 26);
    for (const [index, tag, value] of [
      [0, 0x02_01, thumbnailOffset],
      [1, 0x02_02, 0],
    ]) {
      const offset = 28 + index * 12;
      tiff.writeUInt16BE(tag, offset);
      tiff.writeUInt16BE(4, offset + 2);
      tiff.writeUInt32BE(1, offset + 4);
      tiff.writeUInt32BE(value, offset + 8);
    }
  } else tiff.writeUInt32BE(ifd1, 10);
  tiff.writeUInt16BE(3, ifd1);
  // Compression、ThumbnailOffset、ThumbnailLength 均为规范 TIFF IFD1 项。
  for (const [index, tag, type, value] of [
    [0, 0x01_03, 3, 6],
    [1, 0x02_01, 4, thumbnailOffset],
    [2, 0x02_02, 4, thumbnail.length],
  ]) {
    const offset = ifd1 + 2 + index * 12;
    tiff.writeUInt16BE(tag, offset);
    tiff.writeUInt16BE(type, offset + 2);
    tiff.writeUInt32BE(1, offset + 4);
    if (type === 3) tiff.writeUInt16BE(value, offset + 8);
    else tiff.writeUInt32BE(value, offset + 8);
  }
  const payload = Buffer.concat([Buffer.from('Exif\0\0'), tiff, thumbnail]);
  const marker = Buffer.alloc(4);
  marker.writeUInt16BE(0xff_e1);
  marker.writeUInt16BE(payload.length + 2, 2);
  await writeFile(path, Buffer.concat([image.subarray(0, 2), marker, payload, image.subarray(2)]));
  return thumbnail;
}

/** 使用合成像素和真实 ExifTool 验证写入协议，不读取私人图库或连接数据库。 */
describe('timeline file preparation', () => {
  let root: string;
  let metadata: MetadataRepository;
  const date: TimelineDate = {
    instant: '2014-10-16T07:00:00.000Z',
    timeZone: 'Asia/Shanghai',
    source: 'manual',
    estimated: false,
    originalCaptureTimeRecovered: false,
  };
  beforeEach(async () => {
    root = await mkdtemp(join(tmpdir(), 'immich-timeline-test-'));
    metadata = new MetadataRepository(LoggingRepository.create());
  });
  afterEach(async () => {
    await metadata.teardown();
    await rm(root, { recursive: true, force: true });
  });

  it('ignores a missing registered sidecar without creating it or calling ExifTool', async () => {
    const path = join(root, 'missing.xmp');
    const reader = { readTimelineDateTags: vi.fn() };
    await expect(readOptionalTimelineSidecar(path, reader)).resolves.toBeUndefined();
    expect(reader.readTimelineDateTags).not.toHaveBeenCalled();
    expect(await readdir(root)).toEqual([]);
  });

  it('retains the capture date in an existing sidecar without changing its bytes', async () => {
    const path = join(root, 'existing.xmp');
    const bytes = Buffer.from(
      '<x:xmpmeta xmlns:x="adobe:ns:meta/"><rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#"><rdf:Description xmlns:exif="http://ns.adobe.com/exif/1.0/" exif:DateTimeOriginal="2019-08-15T13:21:00+08:00"/></rdf:RDF></x:xmpmeta>',
    );
    await writeFile(path, bytes);
    expect(hasEmbeddedCaptureDate((await readOptionalTimelineSidecar(path, metadata))!)).toBe(true);
    expect(await readFile(path)).toEqual(bytes);
  });

  it('allows a sidecar removed between stat and ExifTool to fall back', async () => {
    const path = join(root, 'removed.xmp');
    await writeFile(path, 'temporary');
    const reader = {
      /** @returns 模拟先通过存在检查，随后由外部移动导致读取缺失。 */
      readTimelineDateTags: async () => {
        await rm(path);
        throw new Error('File not found');
      },
    };
    await expect(readOptionalTimelineSidecar(path, reader)).resolves.toBeUndefined();
  });

  it.each(['EACCES', 'EPERM', 'EIO'])(
    'preserves a sidecar read failure %s while the file remains present',
    async (code) => {
      const path = join(root, 'unreadable.xmp');
      await writeFile(path, 'existing bytes');
      const reader = {
        /** @returns 注入非缺失读取错误，验证存在的文件不能被当成缺失忽略。 */
        readTimelineDateTags: vi.fn().mockRejectedValue(Object.assign(new Error('Cannot read sidecar'), { code })),
      };
      await expect(readOptionalTimelineSidecar(path, reader)).rejects.toThrow('TIMELINE_SIDECAR_READ_FAILED');
      expect(await readFile(path)).toEqual(Buffer.from('existing bytes'));
    },
  );

  it('keeps malformed existing XMP warnings as a failure', async () => {
    const path = join(root, 'malformed.xmp');
    await writeFile(path, '<x:xmpmeta><broken');
    await expect(readOptionalTimelineSidecar(path, metadata)).rejects.toThrow('TIMELINE_SIDECAR_METADATA_WARNING');
  });

  it.each([{ warnings: ['Invalid XMP'] }, { 'ExifTool:Warning': 'Invalid XMP' }])(
    'retains sidecar metadata warnings from %j',
    async (tags) => {
      const path = join(root, 'warning.xmp');
      await writeFile(path, 'existing bytes');
      const reader = { readTimelineDateTags: vi.fn().mockResolvedValue(tags) };
      await expect(readOptionalTimelineSidecar(path, reader)).rejects.toThrow('TIMELINE_SIDECAR_METADATA_WARNING');
    },
  );

  it.each(['jpeg', 'png'] as const)(
    'backs up %s without re-encoding pixels or modifying the original',
    async (format) => {
      const path = join(root, 'input.' + format);
      await sharp({ create: { width: 16, height: 8, channels: 3, background: '#478ac0' } })
        .toFormat(format)
        .toFile(path);
      const before = await readFile(path);
      const originalStat = await lstat(path, { bigint: true });
      const plan = await prepareTimelineFile(path, 'asset', date, metadata, join(root, 'backups'));
      const stagedStat = await lstat(plan.stage, { bigint: true });
      expect(stagedStat.mtimeNs).toBe(originalStat.mtimeNs);
      expect(stagedStat.mode).toBe(originalStat.mode);
      expect(stagedStat.uid).toBe(originalStat.uid);
      expect(stagedStat.gid).toBe(originalStat.gid);
      expect(await readFile(path)).toEqual(before);
      expect(await readFile(plan.backup)).toEqual(before);
      expect(readEmbeddedTimelineDate(await metadata.readBackupTags(plan.stage))).toEqual(date);
      expect(readEmbeddedTimelineDate(await metadata.readTimelineDateTags(plan.stage))).toEqual(date);
      expect(await sharp(plan.stage).raw().toBuffer()).toEqual(await sharp(path).raw().toBuffer());
      const names = await readdir(root);
      expect(names.filter((name) => name.endsWith('.xmp'))).toEqual([]);
      expect(plan.afterChecksum).not.toBe(plan.beforeChecksum);
    },
    30_000,
  );

  it('retains the original and removes the temporary file when verification fails', async () => {
    const path = join(root, 'input.png');
    await sharp({ create: { width: 8, height: 8, channels: 3, background: 'red' } })
      .png()
      .toFile(path);
    const before = await readFile(path);
    const writer = {
      readBackupTags: metadata.readBackupTags.bind(metadata),
      extractBinaryTag: metadata.extractBinaryTag.bind(metadata),
      /** @param stage 暂存副本；模拟工具误重编码，必须被严格编码指纹拒绝。 */
      writeTimelineTags: async (stage: string) => {
        await sharp({ create: { width: 8, height: 8, channels: 3, background: 'blue' } })
          .png()
          .toFile(stage);
      },
    };
    await expect(prepareTimelineFile(path, 'asset', date, writer, join(root, 'backups'))).rejects.toThrow(
      'TIMELINE_CONTENT_CHANGED',
    );
    expect(await readFile(path)).toEqual(before);
    const names = await readdir(root);
    expect(names.some((name) => name.startsWith('.immich-timeline-'))).toBe(false);
  }, 30_000);

  it.each([false, true])(
    'preserves moved TIFF thumbnail bytes with empty OtherImage=%s',
    async (emptyOtherImage) => {
      const path = join(root, 'thumbnail.jpg');
      const thumbnail = await createThumbnailFixture(path, emptyOtherImage);
      const original = await readFile(path);
      const before = await metadata.readBackupTags(path);
      const plan = await prepareTimelineFile(path, 'asset', date, metadata, join(root, 'backups'));
      const after = await metadata.readBackupTags(plan.stage);
      expect(after['EXIF:IFD1:ThumbnailOffset']).not.toBe(before['EXIF:IFD1:ThumbnailOffset']);
      expect(await metadata.extractBinaryTag(plan.stage, 'ThumbnailImage')).toEqual(thumbnail);
      expect(await readFile(path)).toEqual(original);
      expect(await readFile(plan.backup)).toEqual(original);
      expect(await sharp(plan.stage).raw().toBuffer()).toEqual(await sharp(path).raw().toBuffer());
    },
    30_000,
  );

  it('rejects changed embedded thumbnail bytes even when the main image is unchanged', async () => {
    const path = join(root, 'thumbnail.jpg');
    await createThumbnailFixture(path);
    const original = await readFile(path);
    const writer = {
      readBackupTags: metadata.readBackupTags.bind(metadata),
      writeTimelineTags: metadata.writeTimelineTags.bind(metadata),
      /** @param file 原片或暂存文件。@param tag 二进制标签。@returns 模拟暂存文件缩略图损坏的实际提取字节。 */
      extractBinaryTag: async (file: string, tag: string) => {
        const bytes = await metadata.extractBinaryTag(file, tag);
        if (file !== path) bytes[bytes.length - 1] ^= 1;
        return bytes;
      },
    };
    await expect(prepareTimelineFile(path, 'asset', date, writer, join(root, 'backups'))).rejects.toThrow(
      'TIMELINE_CONTENT_CHANGED',
    );
    expect(await readFile(path)).toEqual(original);
  }, 30_000);

  it('rejects symlinks and multiply linked files before writing', async () => {
    const path = join(root, 'input.png');
    await sharp({ create: { width: 8, height: 8, channels: 3, background: 'red' } })
      .png()
      .toFile(path);
    await symlink(path, join(root, 'symbol.png'));
    await expect(
      prepareTimelineFile(join(root, 'symbol.png'), 'asset', date, metadata, join(root, 'backups')),
    ).rejects.toThrow('UNSAFE_TIMELINE_FILE');
    await link(path, join(root, 'hard.png'));
    await expect(prepareTimelineFile(path, 'asset', date, metadata, join(root, 'backups'))).rejects.toThrow(
      'UNSAFE_TIMELINE_FILE',
    );
  });
});
