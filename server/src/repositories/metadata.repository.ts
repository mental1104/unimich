import { Injectable } from '@nestjs/common';
import { BinaryField, DefaultReadTaskOptions, ExifTool, ReadTaskOptions, Tags } from 'exiftool-vendored';
import geotz from 'geo-tz';
import { LoggingRepository } from 'src/repositories/logging.repository.js';
import { mimeTypes } from 'src/utils/mime-types.js';

interface ExifDuration {
  Value: number;
  Scale?: number;
}

type StringOrNumber = string | number;

type TagsWithWrongTypes =
  | 'FocalLength'
  | 'Duration'
  | 'Description'
  | 'ImageDescription'
  | 'RegionInfo'
  | 'TagsList'
  | 'Keywords'
  | 'HierarchicalSubject'
  | 'ISO'
  | 'LensModel';

export interface ImmichTags extends Omit<Tags, TagsWithWrongTypes> {
  ContentIdentifier?: string;
  MotionPhoto?: number;
  MotionPhotoVersion?: number;
  MotionPhotoPresentationTimestampUs?: number;
  MediaGroupUUID?: string;
  ImagePixelDepth?: string;
  FocalLength?: number;
  Duration?: number | string | ExifDuration;
  EmbeddedVideoType?: string;
  EmbeddedVideoFile?: BinaryField;
  MotionPhotoVideo?: BinaryField;
  TagsList?: StringOrNumber[];
  HierarchicalSubject?: StringOrNumber[];
  Keywords?: StringOrNumber | StringOrNumber[];
  ISO?: number | number[];

  // Type is wrong, can also be number.
  Description?: StringOrNumber;
  ImageDescription?: StringOrNumber;

  // Apparently LensModel can also be a float: https://github.com/immich-app/immich/issues/30492
  LensModel?: StringOrNumber;

  // Extended properties for image regions, such as faces
  RegionInfo?: {
    AppliedToDimensions: {
      W: number;
      H: number;
      Unit: string;
    };
    RegionList: {
      Area: {
        // (X,Y) // center of the rectangle
        X: number | string;
        Y: number | string;
        W: number | string;
        H: number | string;
        Unit: string;
      };
      Rotation?: number;
      Type?: string;
      Name?: string;
    }[];
  };

  Device?: {
    Manufacturer?: string;
    ModelName?: string;
  };

  AndroidMake?: string;
  AndroidModel?: string;
  DeviceManufacturer?: string;
  DeviceModelName?: string;

  // Samsung specific tags
  Author?: string;
  SamsungModel?: string;
}

@Injectable()
export class MetadataRepository {
  private exiftool = new ExifTool({
    defaultVideosToUTC: true,
    backfillTimezones: true,
    inferTimezoneFromDatestamps: true,
    inferTimezoneFromTimeStamp: true,
    useMWG: true,
    numericTags: [...DefaultReadTaskOptions.numericTags, 'FocalLength', 'FileSize', 'Rotation'],
    /* eslint unicorn/no-array-callback-reference: off, unicorn/no-array-method-this-argument: off */
    // eslint-disable-next-line import-x/no-named-as-default-member
    geoTz: (lat, lon) => geotz.find(lat, lon)[0],
    geolocation: true,
    readArgs: [
      // Enable exiftool LFS to parse metadata for files larger than 2GB.
      '-api',
      'largefilesupport=1',
      '--ICC_Profile:DeviceManufacturer',
      '--ICC_Profile:DeviceModelName',
      // Ignore embedded thumbnail dimensions/orientation for the main asset.
      '--IFD1:Orientation',
      '--MWG:Orientation',
      '--IFD1:ImageWidth',
      '--IFD1:ImageHeight',
      '--Samsung:Rotation',
    ],
    writeArgs: ['-api', 'largefilesupport=1', '-overwrite_original'],
    taskTimeoutMillis: 2 * 60 * 1000,
  });

  // ExifTool 进程加载 MWG 后无法卸载；备份等价校验需使用独立的原始标签进程池。
  private backupExiftool = new ExifTool({ useMWG: false, taskTimeoutMillis: 2 * 60 * 1000 });

  constructor(private logger: LoggingRepository) {
    this.logger.setContext(MetadataRepository.name);
  }

  setMaxConcurrency(concurrency: number) {
    this.exiftool.batchCluster.setMaxProcs(concurrency);
  }

  async teardown() {
    await Promise.all([this.exiftool.end(), this.backupExiftool.end()]);
  }

  readTags(path: string): Promise<ImmichTags> {
    const options: ReadTaskOptions | undefined = mimeTypes.isVideo(path) ? { readArgs: ['-ee'] } : undefined;

    return this.exiftool.read(path, options).catch((error) => {
      this.logger.warn(`Error reading exif data (${path}): ${error}\n${error?.stack}`);
      return {};
    }) as Promise<ImmichTags>;
  }

  /**
  严格读取备份等价校验所需的分组元数据和图像 SHA-256，不写入任何标签。
  @param path 已限制在目标库内的 JPEG/PNG 原片路径。
  @returns 原始分组字段；读取失败直接抛错，不能以空标签误判两份文件等价。
  */
  async readBackupTags(path: string): Promise<Record<string, unknown>> {
    return this.backupExiftool.readRaw(path, {
      readArgs: ['-G0:1', '-a', '-s', '-n', '-struct', '-api', 'ImageHashType=SHA256', '-ImageDataHash', '-all'],
    });
  }

  /**
  只向隔离暂存原片写入归档日期；异常向上传递，不将写失败伪装成空元数据。
  @param path 同目录暂存 JPEG/PNG，调用者负责校验后原子替换。
  @param date 含时区偏移的 EXIF 本地日期。
  @param offset 对应 UTC 偏移，避免跨时区重新导入时移日。
  @param identifiers 已保留旧值并追加归档来源的标准 XMP Identifier 列表。
  */
  async writeTimelineTags(path: string, date: string, offset: string, identifiers: string[]): Promise<void> {
    // 分组写入名属于 ExifTool 的稳定接口，vendored 类型尚未列出所有分组前缀。
    const tags: Partial<Tags> = {};
    Object.assign(tags, {
      'EXIF:DateTimeOriginal': date,
      'EXIF:OffsetTimeOriginal': offset,
      'XMP-exif:DateTimeOriginal': date + offset,
      'XMP-dc:Identifier': identifiers,
    });
    await this.backupExiftool.write(path, tags, ['-overwrite_original']);
  }

  /** @param path 原片或既有旁车路径。@returns 严格读取日期和归档标记；审计时不计算整张图像哈希。 */
  async readTimelineDateTags(path: string): Promise<Record<string, unknown>> {
    return this.backupExiftool.readRaw(path, {
      readArgs: [
        '-G0:1',
        '-a',
        '-s',
        '-n',
        '-XMP-dc:Identifier',
        '-DateTimeOriginal',
        '-SubSecDateTimeOriginal',
        '-CreateDate',
        '-SubSecCreateDate',
        '-CreationDate',
        '-MediaCreateDate',
        '-DateCreated',
        '-DateTimeCreated',
        '-DateTimeUTC',
        '-GPSDateTime',
        '-SonyDateTime2',
        '-SourceImageCreateTime',
        '-CreationTime',
        '-FileType',
        '-Error',
        '-Warning',
      ],
    });
  }

  extractBinaryTag(path: string, tagName: string): Promise<Buffer> {
    return this.exiftool.extractBinaryTagToBuffer(tagName, path);
  }

  /** @param path 原片或旁车路径。@param tags 待写标签。@returns ExifTool写入成功为true；失败保留日志并返回false，调用者不得释放用户编辑锁。 */
  async writeTags(path: string, tags: Partial<Tags>): Promise<boolean> {
    // If exiftool assigns a field with ^= instead of =, empty values will be written too.
    // Since exiftool-vendored doesn't support an option for this, we append the ^ to the name of the tag instead.
    // https://exiftool.org/exiftool_pod.html#:~:text=is%20used%20to%20write%20an%20empty%20string
    const tagsToWrite = Object.fromEntries(Object.entries(tags).map(([key, value]) => [`${key}^`, value]));
    try {
      await this.exiftool.write(path, tagsToWrite);
      return true;
    } catch (error) {
      this.logger.warn(`Error writing exif data (${path}): ${error}`);
      return false;
    }
  }
}
