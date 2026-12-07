import { DateTime } from 'luxon';

export const TIMELINE_DATE_KEY = 'fork.timeline-date-freeze';
export const TIMELINE_MANUAL_KEY = 'fork.timeline-date-provenance';
export const TIMELINE_DATE_TASK = 'timeline-date-freeze';
const IDENTIFIER_PREFIX = 'urn:immich:timeline-date:v1:';

/** 固化的归档时间及来源；不把推定日期声明为真实拍摄时间。 */
export interface TimelineDate {
  instant: string;
  timeZone: string;
  source: 'manual' | 'filename' | 'first-ingested' | 'existing-timeline';
  estimated: boolean;
  originalCaptureTimeRecovered: false;
  precision?: string;
  originalDateUnknown?: boolean;
}

/** 日期选择的已有事实；localDateTime 是 Immich 以 UTC 编码的本地墙钟时间。 */
export interface TimelineDateInput {
  createdAt: Date;
  localDateTime: Date;
  dateTimeOriginal: Date | null;
  timeZone: string | null;
  historical: boolean;
  locked: boolean;
  filenameLocalIso?: string;
  manual?: Record<string, unknown>;
  embedded?: TimelineDate;
}

/**
选择固定时间；存量缺少时区时保留已显示的日期和钟点，避免直接加八小时导致跨日。
@param input 入库时间、现有墙钟时间及已经核实的来源。
@returns UTC 时刻与明确时区、来源和估定信息；无效日期拒绝写入。
*/
export function chooseTimelineDate(input: TimelineDateInput): TimelineDate {
  if (input.embedded && !input.manual && !input.locked) return input.embedded;
  const preserve = !!input.manual || input.locked || (input.historical && !input.filenameLocalIso);
  const requestedZone = input.manual?.timeZone ?? (preserve ? input.timeZone : null);
  const timeZone =
    typeof requestedZone === 'string' && DateTime.now().setZone(requestedZone).isValid
      ? requestedZone
      : 'Asia/Shanghai';
  const named = input.filenameLocalIso ? DateTime.fromISO(input.filenameLocalIso, { zone: timeZone }) : undefined;
  const local =
    input.manual && input.dateTimeOriginal
      ? DateTime.fromJSDate(input.dateTimeOriginal).setZone(timeZone)
      : preserve
        ? DateTime.fromJSDate(input.localDateTime, { zone: 'UTC' }).setZone(timeZone, { keepLocalTime: true })
        : (named ?? DateTime.fromJSDate(input.createdAt).setZone(timeZone));
  if (!local.isValid) throw new Error('INVALID_TIMELINE_DATE');
  const source = input.manual
    ? 'manual'
    : named?.startOf('second').toMillis() === local.startOf('second').toMillis()
      ? 'filename'
      : preserve
        ? 'existing-timeline'
        : 'first-ingested';
  return {
    instant: local.startOf('second').toUTC().toISO()!,
    timeZone,
    source,
    estimated: input.manual ? input.manual.estimated === true : source !== 'filename',
    originalCaptureTimeRecovered: false,
    ...(input.manual && {
      precision: String(input.manual.datePrecision ?? 'day'),
      originalDateUnknown: input.manual.originalDateUnknown === true,
    }),
  };
}

/**
从文件内恢复本节点写入的来源，复制或重新导入后仍保留相同时间。
@param tags 严格分组的原片标签。
@returns 已校验的归档记录；没有标记时返回 undefined，损坏的标记拒绝处理。
*/
export function readEmbeddedTimelineDate(tags: Record<string, unknown>): TimelineDate | undefined {
  const value = tags['XMP:XMP-dc:Identifier'];
  const identifiers = Array.isArray(value) ? value : [value];
  const marker = identifiers.find((item) => typeof item === 'string' && item.startsWith(IDENTIFIER_PREFIX));
  if (!marker) return;
  const data = JSON.parse(Buffer.from(marker.slice(IDENTIFIER_PREFIX.length), 'base64url').toString('utf8'));
  if (
    !data ||
    !['manual', 'filename', 'first-ingested', 'existing-timeline'].includes(data.source) ||
    typeof data.estimated !== 'boolean' ||
    data.originalCaptureTimeRecovered !== false ||
    !DateTime.fromISO(data.instant, { zone: 'UTC' }).isValid ||
    !DateTime.now().setZone(data.timeZone).isValid
  )
    throw new Error('INVALID_EMBEDDED_TIMELINE_DATE');
  const date = data as TimelineDate;
  for (const [key, value] of Object.entries(tags)) {
    if (!/^(EXIF|XMP):.*:DateTimeOriginal$/.test(key) || typeof value !== 'string') continue;
    const parsed = DateTime.fromISO(value.replace(/^(\d{4}):(\d{2}):(\d{2})/, '$1-$2-$3').replace(' ', 'T'), {
      zone: date.timeZone,
    });
    if (
      !parsed.isValid ||
      parsed.startOf('second').toMillis() !== DateTime.fromISO(date.instant).startOf('second').toMillis()
    )
      throw new Error('EMBEDDED_TIMELINE_DATE_CONFLICT');
  }
  return date;
}

/** @param date 已校验的归档记录。@returns 追加到标准 XMP Identifier 列表的标记，不占用描述或标题。 */
export function timelineDateIdentifier(date: TimelineDate): string {
  return IDENTIFIER_PREFIX + Buffer.from(JSON.stringify(date)).toString('base64url');
}

/** @param left 文件标记。@param right JSONB 记录。@returns 按字段比较日期来源，不依赖 JSONB 的键排序。 */
export function sameTimelineDate(left: TimelineDate, right: TimelineDate): boolean {
  return (
    [
      'instant',
      'timeZone',
      'source',
      'estimated',
      'originalCaptureTimeRecovered',
      'precision',
      'originalDateUnknown',
    ] as const
  ).every((key) => left[key] === right[key]);
}

/**
判断原片或现有旁车是否已有可用日期；文件系统时间绝不作为拍摄证据。
@param tags 严格分组标签；排除文件系统派生日期，保留实际 GPS 组合时间。
@returns 任一真实元数据日期有效时为 true；遇到 0000 年或非法日历日期不会跳过整改。
*/
export function hasEmbeddedCaptureDate(tags: Record<string, unknown>): boolean {
  return Object.entries(tags).some(([key, value]) => {
    if (
      /^(File|System|ExifTool):/.test(key) ||
      (key.startsWith('Composite:') && key !== 'Composite:GPSDateTime') ||
      typeof value !== 'string'
    )
      return false;
    if (
      !/(?:DateTimeOriginal|CreateDate|CreationDate|CreationTime|DateCreated|DateTimeCreated|DateTimeUTC|GPSDateTime|SonyDateTime2|SourceImageCreateTime)$/.test(
        key,
      )
    )
      return false;
    const normalized = value.replace(/^(\d{4}):(\d{2}):(\d{2})/, '$1-$2-$3').replace(' ', 'T');
    const date = DateTime.fromISO(normalized, { zone: 'UTC' });
    return date.isValid && date.year >= 1900;
  });
}

/**
比较写入前已存在的非日期标签；ExifTool 补充的默认结构字段不应掩盖旧字段丢失。
@param before 原片标签。@param after 暂存文件标签。
@param verifiedThumbnail 已独立验证内嵌缩略图的完整字节相同，才允许 TIFF 指针重排。
@returns 所有既有业务标签均保留时为 true；只允许新增归档日期及 Identifier 列表项。
*/
export function preservesTimelineMetadata(
  before: Record<string, unknown>,
  after: Record<string, unknown>,
  verifiedThumbnail = false,
): boolean {
  return Object.entries(before).every(([key, value]) => {
    if (/^(File|System|Composite|ExifTool)(:|$)/.test(key) || ['SourceFile', 'errors', 'warnings'].includes(key))
      return true;
    if (/(?:DateTimeOriginal|OffsetTimeOriginal)$/.test(key) || key === 'XMP:XMP-x:XMPToolkit') return true;
    if (/^MPF:.*:MPImageStart$/.test(key)) return true;
    if (key === 'EXIF:IFD1:ThumbnailOffset') return verifiedThumbnail;
    // 长度为零的预览并不存在图像数据，ExifTool 可重排其空指针；非空预览继续严格拒绝。
    if (
      key === 'EXIF:ExifIFD:OtherImageStart' &&
      before['EXIF:ExifIFD:OtherImageLength'] === 0 &&
      after['EXIF:ExifIFD:OtherImageLength'] === 0
    )
      return true;
    if (key === 'XMP:XMP-dc:Identifier') {
      const oldValues = Array.isArray(value) ? value : [value];
      const newValues = Array.isArray(after[key]) ? after[key] : [after[key]];
      return oldValues.every((item) => newValues.includes(item));
    }
    return JSON.stringify(value) === JSON.stringify(after[key]);
  });
}
