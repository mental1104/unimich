import { Injectable } from '@nestjs/common';
import { ZipArchive } from 'archiver';
import { ChokidarOptions, watch as chokidarWatch } from 'chokidar';
import fastGlob from 'fast-glob';
import { randomUUID } from 'node:crypto';
import {
  Dirent,
  ReadOptionsWithBuffer,
  constants,
  createReadStream,
  createWriteStream,
  existsSync,
  mkdirSync,
  watch,
} from 'node:fs';
import fs from 'node:fs/promises';
import path from 'node:path';
import { PassThrough, Readable, Writable } from 'node:stream';
import { createGunzip, createGzip } from 'node:zlib';
import picomatch from 'picomatch';
import { CrawlOptionsDto, WalkOptionsDto } from 'src/dtos/library.dto.js';
import { LoggingRepository } from 'src/repositories/logging.repository.js';
import { mimeTypes } from 'src/utils/mime-types.js';

export interface WatchEvents {
  onReady(): void;
  onAdd(path: string): void;
  onChange(path: string): void;
  onUnlink(path: string): void;
  onError(error: Error): void;
}

export type WatchOptions = Omit<ChokidarOptions, 'ignored'> & { ignored?: string[] };

export interface ImmichReadStream {
  stream: Readable;
  type?: string;
  disposition?: string | string[];
  length?: number;
}

export interface ImmichZipStream extends ImmichReadStream {
  addFile: (inputPath: string, filename: string) => void;
  finalize: () => Promise<void>;
}

export interface DiskUsage {
  available: number;
  free: number;
  total: number;
}

@Injectable()
/** 封装文件系统操作；备份发布只创建新目标，不承担资产数据库事务。 */
export class StorageRepository {
  constructor(private logger: LoggingRepository) {
    this.logger.setContext(StorageRepository.name);
  }

  realpath(filepath: string) {
    return fs.realpath(filepath);
  }

  readdir(folder: string): Promise<string[]> {
    return fs.readdir(folder);
  }

  readdirWithTypes(folder: string): Promise<Dirent[]> {
    return fs.readdir(folder, { withFileTypes: true });
  }

  copyFile(source: string, target: string) {
    return fs.copyFile(source, target);
  }

  /**
   * 以文件系统CoW共用完全相同的原片数据块；每个资产仍有独立inode、路径和文件时间。
   * @param source 已登记的候选原片，只读；外部原片后来改写不会改变克隆文件。
   * @param target 本次上传已接收完整的私有暂存文件，只有逐字节一致才原子替换。
   * @returns 已使用reflink返回true；不支持CoW、文件消失或内容不同返回false并保留原上传。
   * 其他I/O错误拒绝，由上传事务清理；不会退化为硬链接或覆盖候选原片。
   */
  async reuseFileBlocks(source: string, target: string): Promise<boolean> {
    const temporary = `${target}.${randomUUID()}.cow.tmp`;
    try {
      const [sourceInfo, targetInfo] = await Promise.all([fs.lstat(source), fs.lstat(target)]);
      if (
        !sourceInfo.isFile() ||
        !targetInfo.isFile() ||
        sourceInfo.dev !== targetInfo.dev ||
        sourceInfo.size !== targetInfo.size
      ) {
        return false;
      }
      // 强制reflink才算存储复用，临时目标独占创建；内容校验前绝不替换上传文件。
      await fs.copyFile(source, temporary, constants.COPYFILE_EXCL | constants.COPYFILE_FICLONE_FORCE);
      const candidate = await fs.open(temporary, constants.O_RDONLY | constants.O_NOFOLLOW);
      try {
        const uploaded = await fs.open(target, constants.O_RDONLY | constants.O_NOFOLLOW);
        try {
          const left = Buffer.alloc(64 * 1024);
          const right = Buffer.alloc(left.length);
          while (true) {
            const [a, b] = await Promise.all([candidate.read(left), uploaded.read(right)]);
            if (a.bytesRead !== b.bytesRead || !left.subarray(0, a.bytesRead).equals(right.subarray(0, b.bytesRead))) {
              return false;
            }
            if (a.bytesRead === 0) break;
          }
        } finally {
          await uploaded.close();
        }
      } finally {
        await candidate.close();
      }
      // 克隆不能继承其他租户文件的权限和时间；保留这次独立上传的文件元数据。
      await fs.chmod(temporary, targetInfo.mode & 0o777);
      await fs.utimes(temporary, targetInfo.atime, targetInfo.mtime);
      await fs.rename(temporary, target);
      return true;
    } catch (error) {
      if (
        ['ENOENT', 'EXDEV', 'ENOTSUP', 'EOPNOTSUPP', 'ENOSYS', 'EINVAL', 'ELOOP'].includes(
          (error as NodeJS.ErrnoException).code ?? '',
        )
      ) {
        return false;
      }
      throw error;
    } finally {
      await fs.unlink(temporary).catch((error: NodeJS.ErrnoException) => {
        if (error.code !== 'ENOENT') this.logger.warn(`Unable to remove CoW temporary file: ${error.code}`);
      });
    }
  }

  /**
   * 在目标目录完成复制后原子发布文件，已有目标绝不覆盖；扫描器不会看到半个文件。
   * @param source 已上传完整的暂存文件，成功后仍由调用者负责清理。
   * @param target 最终绝对路径，父目录须已存在。
   * @returns 发布完成；目标已存在时抛出 EEXIST，失败时清理本次临时文件。
   */
  async publishFile(source: string, target: string): Promise<void> {
    const temporary = `${target}.${randomUUID()}.tmp`;
    try {
      await fs.copyFile(source, temporary, constants.COPYFILE_EXCL);
      // hard link 的创建不会替换现有文件，且源临时文件此时已经完整写入。
      await fs.link(temporary, target);
    } finally {
      await fs.unlink(temporary).catch((error: NodeJS.ErrnoException) => {
        if (error.code !== 'ENOENT') {
          // 发布结果不能因临时硬链接清理失败被误报；残留 .tmp 不会被外部库扫描。
          this.logger.warn(`Unable to remove backup temporary file: ${error.code}`);
        }
      });
    }
  }

  stat(filepath: string) {
    return fs.stat(filepath);
  }

  createFile(filepath: string, buffer: Buffer) {
    return fs.writeFile(filepath, buffer, { flag: 'wx' });
  }

  createWriteStream(filepath: string): Writable {
    return createWriteStream(filepath, { flags: 'w', flush: true });
  }

  createOrOverwriteFile(filepath: string, buffer: Buffer) {
    return fs.writeFile(filepath, buffer, { flag: 'w' });
  }

  overwriteFile(filepath: string, buffer: Buffer) {
    return fs.writeFile(filepath, buffer, { flag: 'r+' });
  }

  rename(source: string, target: string) {
    return fs.rename(source, target);
  }

  utimes(filepath: string, atime: Date, mtime: Date) {
    return fs.utimes(filepath, atime, mtime);
  }

  createZipStream(): ImmichZipStream {
    const archive = new ZipArchive({ store: true });

    const addFile = (input: string, filename: string) => {
      archive.file(input, { name: filename, mode: 0o644 });
    };

    const finalize = () => archive.finalize();

    return { stream: archive, addFile, finalize };
  }

  createGzip(): PassThrough {
    return createGzip();
  }

  createGunzip(): PassThrough {
    return createGunzip();
  }

  createPlainReadStream(filepath: string): Readable {
    return createReadStream(filepath);
  }

  async createReadStream(filepath: string, mimeType?: string | null): Promise<ImmichReadStream> {
    const { size } = await fs.stat(filepath);
    await fs.access(filepath, constants.R_OK);
    return {
      stream: createReadStream(filepath),
      length: size,
      type: mimeType || undefined,
    };
  }

  async readFile(filepath: string, options?: ReadOptionsWithBuffer<Buffer>): Promise<Buffer> {
    // read a slice
    if (options) {
      const file = await fs.open(filepath);
      try {
        const { buffer } = await file.read(options);
        return buffer as Buffer;
      } finally {
        await file.close();
      }
    }

    // read everything
    return fs.readFile(filepath);
  }

  async readJsonFile<T>(filepath: string): Promise<T> {
    const file = await fs.readFile(filepath, 'utf8');
    return JSON.parse(file) as T;
  }

  async checkFileExists(filepath: string, mode = constants.F_OK): Promise<boolean> {
    try {
      await fs.access(filepath, mode);
      return true;
    } catch {
      return false;
    }
  }

  async unlink(file: string) {
    try {
      await fs.unlink(file);
    } catch (error) {
      if ((error as NodeJS.ErrnoException)?.code === 'ENOENT') {
        this.logger.warn(`File ${file} does not exist.`);
      } else {
        throw error;
      }
    }
  }

  async unlinkDir(folder: string, options: { recursive?: boolean; force?: boolean }) {
    await fs.rm(folder, { ...options, maxRetries: 5, retryDelay: 100 });
  }

  async removeEmptyDirs(directory: string, self: boolean = false) {
    // lstat does not follow symlinks (in contrast to stat)
    const stats = await fs.lstat(directory);
    if (!stats.isDirectory()) {
      return;
    }

    const files = await fs.readdir(directory);
    await Promise.all(files.map((file) => this.removeEmptyDirs(path.join(directory, file), true)));

    if (!self) {
      return;
    }

    const updated = await fs.readdir(directory);
    if (updated.length === 0) {
      try {
        await fs.rmdir(directory);
      } catch (error: Error | any) {
        if (error.code !== 'ENOTEMPTY') {
          this.logger.warn(`Attempted to remove directory, but failed: ${error}`);
        }
      }
    }
  }

  mkdirSync(filepath: string): void {
    if (!existsSync(filepath)) {
      mkdirSync(filepath, { recursive: true });
    }
  }

  existsSync(filepath: string) {
    return existsSync(filepath);
  }

  async checkDiskUsage(folder: string): Promise<DiskUsage> {
    const stats = await fs.statfs(folder);
    return {
      available: stats.bavail * stats.frsize,
      free: stats.bfree * stats.frsize,
      total: stats.blocks * stats.frsize,
    };
  }

  crawl(crawlOptions: CrawlOptionsDto): Promise<string[]> {
    const { pathsToCrawl, exclusionPatterns, includeHidden } = crawlOptions;
    if (pathsToCrawl.length === 0) {
      return Promise.resolve([]);
    }

    const globbedPaths = pathsToCrawl.map((path) => this.asGlob(path));

    // eslint-disable-next-line import-x/no-named-as-default-member
    return fastGlob.glob(globbedPaths, {
      absolute: true,
      caseSensitiveMatch: false,
      onlyFiles: true,
      followSymbolicLinks: false,
      dot: includeHidden,
      ignore: exclusionPatterns,
    });
  }

  /**
  按现有媒体格式和排除规则流式遍历目录。
  @param walkOptions 根目录、过滤规则和批次大小；目录监听可明确禁止跟随符号链接。
  @returns 绝对路径批次，遍历结束后关闭迭代器。
  */
  async *walk(walkOptions: WalkOptionsDto): AsyncGenerator<string[]> {
    const { pathsToCrawl, exclusionPatterns, includeHidden } = walkOptions;
    if (pathsToCrawl.length === 0) {
      async function* emptyGenerator() {}
      return emptyGenerator();
    }

    const globbedPaths = pathsToCrawl.map((path) => this.asGlob(path));

    // eslint-disable-next-line import-x/no-named-as-default-member
    const stream = fastGlob.globStream(globbedPaths, {
      absolute: true,
      caseSensitiveMatch: false,
      onlyFiles: true,
      followSymbolicLinks: walkOptions.followSymbolicLinks ?? false,
      dot: includeHidden,
      ignore: exclusionPatterns,
    });

    let batch: string[] = [];
    for await (const value of stream) {
      batch.push(value.toString());
      if (batch.length !== walkOptions.take) {
        continue;
      }

      yield batch;
      batch = [];
    }

    if (batch.length > 0) {
      yield batch;
    }
  }

  watch(paths: string[], options: WatchOptions, events: Partial<WatchEvents>) {
    const matchesIgnoredPath = picomatch(options.ignored ?? [], {
      dot: true, // Match the behavior of fast-glob's micromatch by using these settings
      nocase: true,
      posix: true,
      strictSlashes: false,
    });

    const watcher = chokidarWatch(paths, {
      ...options,
      followSymlinks: false,
      // Chokidar still emits events for symlinks when followSymlinks is false.
      ignored: (path, stats) => !!stats?.isSymbolicLink() || matchesIgnoredPath(path),
    });

    watcher.on('ready', () => events.onReady?.());
    watcher.on('add', (path) => events.onAdd?.(path));
    watcher.on('change', (path) => events.onChange?.(path));
    watcher.on('unlink', (path) => events.onUnlink?.(path));
    watcher.on('error', (error) => events.onError?.(error as Error));

    return () => watcher.close();
  }

  watchDir = watch; // Native fs.watch without chokidar overhead

  private asGlob(pathToCrawl: string): string {
    // eslint-disable-next-line import-x/no-named-as-default-member
    const escapedPath = fastGlob
      .escapePath(pathToCrawl)
      .replaceAll('"', '["]')
      .replaceAll("'", "[']")
      .replaceAll('`', '[`]');
    const extensions = `*{${mimeTypes.getSupportedFileExtensions().join(',')}}`;
    return `${escapedPath}/**/${extensions}`;
  }
}
