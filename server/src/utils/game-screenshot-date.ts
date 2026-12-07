import { basename } from 'node:path';

/** 文件名中的本地拍摄时刻，没有时区时不推断设备所在时区。 */
export interface GameScreenshotCaptureDate {
  source: 'steam_filename' | 'switch_filename' | 'gamebar_filename' | 'desktop_screenshot_filename';
  exifDateTime: string;
  localIso: string;
}

/**
 * @param fileName 原始文件名或完整路径，只解析明确的截图命名格式。
 * @param camera 原片相机信息；真实相机照片不采用截图文件名回退，Nintendo例外。
 * @returns 校验后的拍摄时刻与来源；无格式、无效日期或相机照片返回空，不使用文件修改时间。
 */
export function getGameScreenshotCaptureDate(
  fileName: string,
  camera: { make?: string; model?: string } = {},
): GameScreenshotCaptureDate | undefined {
  if ([camera.make, camera.model].some((value) => value?.trim() && !/^nintendo\b/i.test(value.trim()))) return;
  const name = basename(fileName);
  let source: GameScreenshotCaptureDate['source'];
  let fields: number[];
  let milliseconds = 0;
  const steam =
    /^(?:IMG_|Screenshot[-_]|[^/\\\r\n]+-)?(?:\d{1,19}_)?(\d{4})(\d{2})(\d{2})(\d{2})(\d{2})(\d{2})(?:_\d+)+(?: \(\d+\)| \d+)?-?\.(?:png|jpe?g)$/i.exec(
      name,
    );
  const nintendo = /^(\d{4})(\d{2})(\d{2})(\d{2})(\d{2})(\d{2})(\d{2})-[a-f\d]{32}(?: \(\d+\))?\.(?:png|jpe?g)$/i.exec(
    name,
  );
  const gamebar = /^.+ (\d{4})_(\d{1,2})_(\d{1,2}) (\d{1,2})_(\d{1,2})_(\d{1,2})(?: \(\d+\))?\.(?:png|jpe?g)$/i.exec(
    name,
  );
  // 桌面截图的完整日期、秒与可选毫秒是拍摄依据；不解析只有序号或不完整日期的名称。
  const desktop =
    /^(?:.+[ _-])?(\d{4})-(\d{2})-(\d{2})[ _T](\d{2})[-:]?(\d{2})[-:]?(\d{2})(?:\.(\d{3}))?(?:_[^/\\]+)?(?: \(\d+\))?\.(?:bmp|png|jpe?g)$/i.exec(
      name,
    );
  const compact =
    /^(?:Screenshot|ScreenShot|ffxiv|IMG|photomode)[_-]?(\d{4})(\d{2})(\d{2})[_-](\d{2})(\d{2})(\d{2})(?:_\d+)?(?: \(\d+\))?\.(?:bmp|png|jpe?g)$/i.exec(
      name,
    );
  // 部分游戏照片模式使用日月年；末四位限定合法年份，避免抢占既有年月日格式。
  const photoModeDayFirst =
    /^photomode_(\d{2})(\d{2})(19\d{2}|20\d{2}|2100)_(\d{2})(\d{2})(\d{2})(?:_\d+)?(?: \(\d+\))?\.(?:png|jpe?g)$/i.exec(
      name,
    );
  if (steam) {
    source = 'steam_filename';
    fields = steam.slice(1, 7).map(Number);
  } else if (nintendo) {
    source = 'switch_filename';
    fields = nintendo.slice(1, 7).map(Number);
    milliseconds = Number(nintendo[7]) * 10;
  } else if (gamebar) {
    source = 'gamebar_filename';
    fields = gamebar.slice(1, 7).map(Number);
  } else if (photoModeDayFirst) {
    source = 'desktop_screenshot_filename';
    const [, day, month, year, hour, minute, second] = photoModeDayFirst;
    fields = [year, month, day, hour, minute, second].map(Number);
  } else if (desktop || compact) {
    source = 'desktop_screenshot_filename';
    const match = desktop ?? compact!;
    fields = match.slice(1, 7).map(Number);
    milliseconds = desktop?.[7] ? Number(desktop[7]) : 0;
  } else return;
  const [year, month, day, hour, minute, second] = fields;
  if (year < 1970 || year > 2100) return;
  const date = new Date(Date.UTC(year, month - 1, day, hour, minute, second, milliseconds));
  // Date.UTC会自动进位；逐字段核对以拒绝2月30日、闰秒及越界时刻。
  const actual = [
    date.getUTCFullYear(),
    date.getUTCMonth() + 1,
    date.getUTCDate(),
    date.getUTCHours(),
    date.getUTCMinutes(),
    date.getUTCSeconds(),
  ];
  if (actual.some((value, index) => value !== fields[index])) return;
  const localIso = date.toISOString().slice(0, -1);
  return { source, localIso, exifDateTime: localIso.slice(0, 10).replaceAll('-', ':') + ' ' + localIso.slice(11) };
}
