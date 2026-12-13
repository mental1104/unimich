import type { SearchDateFilter } from '#lib/types.ts';
import { DateTime } from 'luxon';

export type Circle = [latitude: number, longitude: number, meters: number];

export function validCircle(values: (number | undefined)[]): values is Circle {
  const [lat, lon, radius] = values;
  return (
    values.length === 3 &&
    values.every((v) => Number.isFinite(v)) &&
    Math.abs(lat!) <= 90 &&
    Math.abs(lon!) <= 180 &&
    radius! > 0 &&
    radius! <= 20_015_115
  );
}

export function circleLabel([lat, lon, radius]: Circle) {
  return lat + ', ' + lon + ' · ' + radius + ' m';
}

// 纯日期继续使用旧版 UTC 全天。精确时间采用选择当天的本地偏移并随规则保存。
export function captureBoundary(day?: DateTime, clock?: string) {
  const date = day?.toISODate();
  if (!date) return;
  if (!clock) return date;
  const stamp = date + 'T' + (clock.length === 5 ? clock + ':00' : clock);
  const parsed = DateTime.fromISO(stamp, { setZone: true });
  if (!parsed.isValid || parsed.toISODate() !== date || parsed.toFormat('HH:mm:ss') !== stamp.slice(11, 19))
    throw new Error('Invalid capture time');
  return parsed.toFormat("yyyy-MM-dd'T'HH:mm:ssZZ");
}

export function readDates(after?: string, before?: string): SearchDateFilter {
  function read(value: string | undefined, end: boolean) {
    if (!value) return {};
    const date = DateTime.fromISO(value, { setZone: true });
    if (!date.isValid) return {};
    const whole = value.length === 10 || value.endsWith(end ? 'T23:59:59.999Z' : 'T00:00:00.000Z');
    return {
      day: DateTime.fromISO(value.slice(0, 10), { zone: 'utc' }),
      clock: whole ? undefined : date.toFormat('HH:mm:ssZZ'),
    };
  }
  const a = read(after, false),
    b = read(before, true);
  return { takenAfter: a.day, takenBefore: b.day, afterTime: a.clock, beforeTime: b.clock };
}

export function queryBoundary(day: DateTime | undefined, clock: string | undefined, end: boolean) {
  const raw = captureBoundary(day, clock);
  if (!raw) return;
  if (raw.length === 10) return raw + (end ? 'T23:59:59.999Z' : 'T00:00:00.000Z');
  return raw.slice(0, 19) + (end ? '.999' : '.000') + raw.slice(19);
}

export function reversedDates(after?: string, before?: string) {
  if (!after || !before) return false;
  return Date.parse(after) > Date.parse(before.length === 10 ? before + 'T23:59:59.999Z' : before);
}
