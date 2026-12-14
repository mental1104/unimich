import type { TimelineAsset } from '#lib/managers/timeline-manager/types.ts';
import { DateTime, FixedOffsetZone } from 'luxon';

export type ZoneOption = {
  /**
  Timezone name with offset
  
  e.g. Asia/Jerusalem (+03:00)
  */
  label: string;

  /**
  Timezone name
  
  e.g. Asia/Jerusalem
  */
  value: string;

  /**
  Timezone offset in minutes
  
  e.g. 300
  */
  offsetMinutes: number;

  /**
  True iff the date is valid
  
  Dates may be invalid for various reasons, for example setting a day that does not exist (30 Feb 2024).
  Due to daylight saving time, 2:30am is invalid for Europe/Berlin on Mar 31 2024.The two following local times
  are one second apart:
  
  - Mar 31 2024 01:59:59 (GMT+0100, unix timestamp 1725058799)
  - Mar 31 2024 03:00:00 (GMT+0200, unix timestamp 1711846800)
  
  Mar 31 2024 02:30:00 does not exist in Europe/Berlin, this is an invalid date/time/time zone combination.
  */
  valid: boolean;
};

const userTimeZone = new Intl.DateTimeFormat().resolvedOptions().timeZone;
const knownTimezones = [...new Set(['UTC', ...Intl.supportedValuesOf('timeZone')])];

export function getTimezones(selectedDate: string, initialTimeZone?: string) {
  // 服务端可能只保存了 UTC+8 等固定偏移，不能默默换成某个采用夏令时的地区。
  const zones =
    initialTimeZone && !knownTimezones.includes(initialTimeZone)
      ? [...knownTimezones, initialTimeZone]
      : knownTimezones;
  return zones
    .map((zone) => zoneOptionForDate(zone, selectedDate))
    .filter((zone) => zone.valid)
    .sort((zoneA, zoneB) => sortTwoZones(zoneA, zoneB));
}

// 时间线的两个字段都以 UTC 分量存储，差值才是拍摄时的偏移，与浏览器所在时区无关。
export function getTimelineEditDate(asset: Pick<TimelineAsset, 'localDateTime' | 'fileCreatedAt'>) {
  const localDateTime = DateTime.fromObject(asset.localDateTime, { zone: 'utc' });
  const fileCreatedAt = DateTime.fromObject(asset.fileCreatedAt, { zone: 'utc' });
  const offset = Math.round(localDateTime.diff(fileCreatedAt, 'minutes').minutes);
  if (!Number.isFinite(offset) || Math.abs(offset) > 14 * 60) return localDateTime;
  return localDateTime.setZone(FixedOffsetZone.instance(offset), { keepLocalTime: true });
}

function zoneOptionForDate(zone: string, date: string) {
  // For validity, we still need to check if the exact date/time exists in the *original* timezone.
  // Use the fact that in DST gaps Luxon advances the missing time by an hour.
  // Ignore milliseconds:
  // - milliseconds are not relevant for TZ calculations
  // - browsers strip insignificant .000 making string comparison with milliseconds more fragile.
  //
  // Also, some browsers emit `datetime-local` values without seconds when seconds are 00,
  // e.g. `2024-01-01T00:00` instead of `2024-01-01T00:00:00.000`.
  // In that case we must compare with minute precision (otherwise every zone looks "invalid").
  const dateInTimezone = DateTime.fromISO(date, { zone });
  const withoutMillis = date.replace(/\.\d+/, '');
  const hasSeconds = /T\d{2}:\d{2}:\d{2}$/.test(withoutMillis);
  const compareFormat = hasSeconds ? "yyyy-MM-dd'T'HH:mm:ss" : "yyyy-MM-dd'T'HH:mm";
  const exists = withoutMillis === dateInTimezone.toFormat(compareFormat);
  const valid = dateInTimezone.isValid && exists;
  return {
    value: zone,
    offsetMinutes: dateInTimezone.offset,
    label: zone + ' (' + dateInTimezone.toFormat('ZZ') + ')' + (valid ? '' : ' [invalid date!]'),
    valid,
  };
}

function sortTwoZones(zoneA: ZoneOption, zoneB: ZoneOption) {
  const offsetDifference = zoneA.offsetMinutes - zoneB.offsetMinutes;
  if (offsetDifference !== 0) {
    return offsetDifference;
  }
  return zoneA.value.localeCompare(zoneB.value, undefined, { sensitivity: 'base' });
}

/*
 * If the time zone is not given, find the timezone to select for a given time, date, and offset (e.g. +02:00).
 *
 * This is done so that the list shown to the user includes more helpful names like "Europe/Berlin (+02:00)"
 * instead of just the raw offset or something like "UTC+02:00".
 *
 * The provided information (initialDate, from some asset) includes the offset (e.g. +02:00), but no information about
 * the actual time zone. As several countries/regions may share the same offset, for example Berlin (Germany) and
 * Blantyre (Malawi) sharing +02:00 in summer, we have to guess and somehow pick a suitable time zone.
 *
 * If the time zone configured by the user (in the browser) provides the same offset for the given date (accounting
 * for daylight saving time and other weirdness), we prefer to show it. This way, for German users, we might be able
 * to show "Europe/Berlin" instead of the lexicographically first entry "Africa/Blantyre".
 */
export function getPreferredTimeZone(
  date: DateTime,
  initialTimeZone: string | undefined,
  timezones: ZoneOption[],
  selectedOption?: ZoneOption,
) {
  const offset = date.offset;
  // 切换到夏令时跳过的时间时，保留原选择并阻止保存，避免自动换区。
  const previousSelection =
    selectedOption &&
    (timezones.find((item) => item.value === selectedOption.value) ?? { ...selectedOption, valid: false });
  const fromInitialTimeZone = timezones.find((item) => item.value === initialTimeZone);
  const sameAsUserTimeZone = timezones.find((item) => item.offsetMinutes === offset && item.value === userTimeZone);
  const firstWithSameOffset = timezones.find((item) => item.offsetMinutes === offset);
  const utcFallback = {
    label: 'UTC (+00:00)',
    offsetMinutes: 0,
    value: 'UTC',
    valid: true,
  };
  return previousSelection ?? fromInitialTimeZone ?? sameAsUserTimeZone ?? firstWithSameOffset ?? utcFallback;
}

export function toDatetime(selectedDate: string, selectedZone: ZoneOption) {
  // 按目标日期的历史时区规则解析，交给 Luxon 处理负半小时等非整点偏移。
  return DateTime.fromISO(selectedDate, { zone: selectedZone.value });
}

export function toIsoDate(selectedDate: string, selectedZone: ZoneOption) {
  return toDatetime(selectedDate, selectedZone).toISO({ includeOffset: true })!;
}

export const calcNewDate = (timestamp: DateTime, selectedDuration: number, timezone?: string) => {
  let newDateTime = timestamp.plus({ minutes: selectedDuration });
  if (timezone) {
    newDateTime = newDateTime.setZone(timezone);
  }
  return newDateTime.toFormat("yyyy-MM-dd'T'HH:mm:ss.SSS");
};
