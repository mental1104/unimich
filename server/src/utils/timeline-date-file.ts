import { DateTime } from 'luxon';
import { execFile } from 'node:child_process';
import { createHash, randomUUID } from 'node:crypto';
import { constants } from 'node:fs';
import { chmod, copyFile, lstat, mkdir, open, readFile, realpath, rm, stat } from 'node:fs/promises';
import { dirname, extname, join, resolve } from 'node:path';
import { promisify } from 'node:util';
import type { MetadataRepository } from 'src/repositories/metadata.repository.js';
import { readIphoneBackupImage } from 'src/utils/iphone-backup-image.js';
import { preservesTimelineMetadata, timelineDateIdentifier, type TimelineDate } from 'src/utils/timeline-date.js';

/** 已落盘备份及校验通过的替换文件；由调用方在数据库锁内完成发布。 */
export interface TimelineFilePlan {
  stage: string;
  backup: string;
  beforeChecksum: string;
  afterChecksum: string;
  signature: string;
  image: string;
  afterSize: number;
}

/**
读取登记的可选旁车；失效引用和读取期间消失均按无旁车处理，不创建文件或删除数据库引用。
@param path 资产登记的旁车路径，只用于读取。
@param metadata 严格日期读取器；现存文件读取失败及元数据警告必须继续上报。
@returns 文件确认 ENOENT 时为 undefined，其余返回日期标签；权限等失败保留 cause 并抛出固定错误码。
*/
export async function readOptionalTimelineSidecar(
  path: string,
  metadata: Pick<MetadataRepository, 'readTimelineDateTags'>,
): Promise<Record<string, unknown> | undefined> {
  let tags: Record<string, unknown>;
  try {
    const info = await stat(path);
    if (!info.isFile()) throw new Error('INVALID_TIMELINE_SIDECAR');
    tags = await metadata.readTimelineDateTags(path);
  } catch (error) {
    // ExifTool 不保留文件系统错误码，重新核对路径，只允许确切的缺失回退，不能吞掉权限或损坏。
    try {
      await stat(path);
    } catch (statusError) {
      if ((statusError as NodeJS.ErrnoException).code === 'ENOENT') return undefined;
      throw new Error('TIMELINE_SIDECAR_READ_FAILED', { cause: statusError });
    }
    throw new Error('TIMELINE_SIDECAR_READ_FAILED', { cause: error });
  }
  const warnings = [
    tags.errors,
    tags.warnings,
    ...Object.entries(tags)
      .filter(([key]) => /(?:^|:)(?:Error|Warning)$/.test(key))
      .map(([, value]) => value),
  ];
  if (
    warnings.some((value) => (Array.isArray(value) ? value.length > 0 : typeof value === 'string' && value.length > 0))
  )
    throw new Error('TIMELINE_SIDECAR_METADATA_WARNING');
  return tags;
}

/** @param path 待验证的普通文件。@returns 不依赖秒级时间戳的稳定签名，拒绝符号链接。 */
export async function timelineFileSignature(path: string): Promise<string> {
  const info = await lstat(path, { bigint: true });
  if (!info.isFile() || (await realpath(path)) !== path) throw new Error('UNSAFE_TIMELINE_FILE');
  return `${info.dev}:${info.ino}:${info.size}:${info.mtimeNs}:${info.ctimeNs}`;
}

/** @param path 有界的普通图片文件。@returns 实际字节 SHA-1，不改变上传身份字段。 */
export async function timelineFileChecksum(path: string): Promise<string> {
  const info = await lstat(path);
  if (!info.isFile() || info.size > 64 * 1024 ** 2) throw new Error('UNSAFE_TIMELINE_FILE');
  return createHash('sha1')
    .update(await readFile(path))
    .digest('hex');
}

/** @param path 已创建的文件。@returns 同步数据至磁盘后关闭句柄，错误不被忽略。 */
async function syncFile(path: string): Promise<void> {
  const file = await open(path, 'r');
  try {
    await file.sync();
  } finally {
    await file.close();
  }
}

/**
备份完整原片，只对同目录的临时副本写日期，再检查编码与旧元数据均未损坏。
@param path 当前原片绝对路径，不允许符号链接，最大 64 MiB。
@param assetId 服务器提供的 UUID，只用于备份分组。
@param date 已确认的归档日期及来源。
@param metadata 严格读取及写入暂存文件的工具。
@param backupRoot 图库之外的持久化恢复目录。
@returns 可原子发布的计划；失败自动移除本次暂存文件，保留已验证备份。
*/
export async function prepareTimelineFile(
  path: string,
  assetId: string,
  date: TimelineDate,
  metadata: Pick<MetadataRepository, 'readBackupTags' | 'writeTimelineTags' | 'extractBinaryTag'>,
  backupRoot: string,
): Promise<TimelineFilePlan> {
  const info = await lstat(path);
  if (!info.isFile() || info.nlink !== 1 || info.size > 64 * 1024 ** 2 || (await realpath(path)) !== path) {
    throw new Error('UNSAFE_TIMELINE_FILE');
  }
  const tags = await metadata.readBackupTags(path);
  if (!['JPEG', 'PNG'].includes(String(tags['File:FileType']))) throw new Error('UNSUPPORTED_TIMELINE_FORMAT');
  const before = await readIphoneBackupImage(path, metadata);
  const root = resolve(backupRoot);
  if (root === dirname(path) || path.startsWith(root + '/')) throw new Error('UNSAFE_TIMELINE_BACKUP_ROOT');
  const stage = join(dirname(path), `.immich-timeline-${randomUUID()}${extname(path)}`);
  const backup = join(root, assetId, before.checksum + extname(path));
  try {
    // 在只读挂载上先失败，避免生成大量无用备份；永远不直接让 ExifTool 修改原片。
    await copyFile(path, stage, constants.COPYFILE_EXCL);
    await mkdir(dirname(backup), { recursive: true, mode: 0o700 });
    try {
      await copyFile(path, backup, constants.COPYFILE_EXCL);
    } catch (error) {
      if ((error as NodeJS.ErrnoException).code !== 'EEXIST') throw error;
    }
    if ((await timelineFileChecksum(backup)) !== before.checksum) throw new Error('TIMELINE_BACKUP_MISMATCH');
    await chmod(backup, 0o600);
    await syncFile(backup);
    const existing = tags['XMP:XMP-dc:Identifier'];
    const identifiers = (Array.isArray(existing) ? existing : existing ? [existing] : []).map(String);
    const local = DateTime.fromISO(date.instant, { zone: 'UTC' }).setZone(date.timeZone);
    await metadata.writeTimelineTags(stage, local.toFormat('yyyy:MM:dd HH:mm:ss'), local.toFormat('ZZ'), [
      ...identifiers,
      timelineDateIdentifier(date),
    ]);
    const after = await readIphoneBackupImage(stage, metadata);
    const written = await metadata.readBackupTags(stage);
    // 新增 EXIF 会重排 TIFF 内嵌缩略图位置；只允许指针变化，缩略图本身仍须逐字节相同。
    let verifiedThumbnail = false;
    if (tags['EXIF:IFD1:ThumbnailOffset'] !== undefined) {
      const [oldThumbnail, newThumbnail] = await Promise.all([
        metadata.extractBinaryTag(path, 'ThumbnailImage'),
        metadata.extractBinaryTag(stage, 'ThumbnailImage'),
      ]);
      verifiedThumbnail = oldThumbnail.length > 0 && oldThumbnail.equals(newThumbnail);
      if (!verifiedThumbnail) throw new Error('TIMELINE_CONTENT_CHANGED');
    }
    if (before.image !== after.image || !preservesTimelineMetadata(tags, written, verifiedThumbnail))
      throw new Error('TIMELINE_CONTENT_CHANGED');
    const embedded = String(written['EXIF:ExifIFD:DateTimeOriginal'] ?? '');
    if (
      embedded !== local.toFormat('yyyy:MM:dd HH:mm:ss') ||
      written['EXIF:ExifIFD:OffsetTimeOriginal'] !== local.toFormat('ZZ')
    ) {
      throw new Error('TIMELINE_DATE_READBACK_MISMATCH');
    }
    if ((await timelineFileSignature(path)) !== before.signature) throw new Error('TIMELINE_FILE_CHANGED');
    // 在替换前复制 ACL、扩展属性、属主和权限；Node copyFile 本身不会保留这些属性。
    // GNU cp 已是运行镜像依赖，只复制属性，不覆盖已经校验的图片字节；ctime 仍反映实际改写。
    await promisify(execFile)('cp', ['--attributes-only', '--preserve=all', '--', path, stage]);
    await syncFile(stage);
    return {
      stage,
      backup,
      beforeChecksum: before.checksum,
      afterChecksum: after.checksum,
      signature: before.signature,
      image: before.image,
      afterSize: after.size,
    };
  } catch (error) {
    await rm(stage, { force: true });
    throw error;
  }
}
