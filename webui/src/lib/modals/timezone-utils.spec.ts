import {
  calcNewDate,
  getPreferredTimeZone,
  getTimelineEditDate,
  getTimezones,
  toIsoDate,
} from '#lib/modals/timezone-utils.ts';
import { DateTime } from 'luxon';

const berlin = (date: string) => getTimezones(date).find((zone) => zone.value === 'Europe/Berlin')!;

describe('getPreferredTimeZone', () => {
  it('prefers the initial time zone with its offset for the date', () => {
    const date = DateTime.fromISO('2024-01-01');
    expect(getPreferredTimeZone(date, 'Europe/Berlin', getTimezones('2024-01-01T00:00:00.000'))).toMatchObject({
      value: 'Europe/Berlin',
      label: 'Europe/Berlin (+01:00)',
    });
  });

  it('uses the daylight saving offset for a summer date', () => {
    const date = DateTime.fromISO('2024-07-01');
    expect(getPreferredTimeZone(date, 'Europe/Berlin', getTimezones('2024-07-01T00:00:00.000'))).toMatchObject({
      label: 'Europe/Berlin (+02:00)',
    });
  });

  it('keeps the previously selected zone', () => {
    const date = DateTime.fromISO('2024-01-01');
    const timezones = getTimezones('2024-01-01T00:00:00.000');
    const tokyo = timezones.find((zone) => zone.value === 'Asia/Tokyo');
    expect(getPreferredTimeZone(date, 'Europe/Berlin', timezones, tokyo)).toBe(tokyo);
  });

  it('falls back to UTC when nothing matches', () => {
    expect(getPreferredTimeZone(DateTime.fromISO('2024-01-01'), undefined, [])).toMatchObject({ value: 'UTC' });
  });

  it('keeps a fixed camera offset across a date change', () => {
    const local = { year: 2025, month: 7, day: 21, hour: 20, minute: 14, second: 37, millisecond: 123 };
    const date = getTimelineEditDate({ localDateTime: local, fileCreatedAt: { ...local, hour: 12 } });
    expect(date.toISO()).toBe('2025-07-21T20:14:37.123+08:00');
    const target = '1990-07-21T20:14:37.123';
    const zones = getTimezones(target, 'UTC+8');
    expect(toIsoDate(target, getPreferredTimeZone(date, 'UTC+8', zones))).toBe('1990-07-21T20:14:37.123+08:00');
  });

  it('does not silently switch away from a zone during a daylight saving gap', () => {
    const date = DateTime.fromISO('2024-03-30');
    const previous = berlin('2024-03-30T02:30');
    const gap = getPreferredTimeZone(date, undefined, getTimezones('2024-03-31T02:30'), previous);
    expect(gap).toMatchObject({ value: 'Europe/Berlin', valid: false });
    expect(getPreferredTimeZone(date, undefined, getTimezones('2024-03-31T03:30'), gap)).toMatchObject({
      value: 'Europe/Berlin',
      valid: true,
      offsetMinutes: 120,
    });
  });
});

describe('getTimezones', () => {
  it.each(['2024-01-01T00:00', '2024-01-01T00:00:00', '2024-01-01T00:00:00.000'])(
    'treats %s as a valid date for every precision a datetime-local input emits',
    (date) => {
      expect(berlin(date)).toMatchObject({ valid: true, label: 'Europe/Berlin (+01:00)' });
    },
  );

  it('marks a time that does not exist in a zone as invalid', () => {
    expect(getTimezones('2024-03-31T02:30:00').some((zone) => zone.value === 'Europe/Berlin')).toBe(false);
  });
});

describe('toIsoDate', () => {
  it.each([
    ['America/New_York', '2000-03-13T10:00:00.000', '-05:00'],
    ['Asia/Shanghai', '1990-07-21T20:00:00.000', '+09:00'],
    ['America/St_Johns', '2026-03-01T01:02:03.123', '-03:30'],
    ['UTC', '2026-03-01T01:02:03.123', 'Z'],
  ])('applies the actual offset in %s on %s', (name, date, offset) => {
    const zone = getTimezones(date).find((item) => item.value === name)!;
    expect(toIsoDate(date, zone)).toBe(date + offset);
  });

  it('keeps the local time and applies the zone offset', () => {
    expect(toIsoDate('2024-01-01T00:00:00.000', berlin('2024-01-01T00:00:00.000'))).toBe(
      '2024-01-01T00:00:00.000+01:00',
    );
  });

  it('applies the daylight saving offset', () => {
    expect(toIsoDate('2024-07-01T00:00:00.000', berlin('2024-07-01T00:00:00.000'))).toBe(
      '2024-07-01T00:00:00.000+02:00',
    );
  });
});

describe('calcNewDate', () => {
  it.each([
    ['2024-01-01T00:00:00.000+01:00', 0, undefined, '2024-01-01T00:00:00.000'],
    ['2024-01-01T04:00:00.000+05:00', 0, undefined, '2024-01-01T04:00:00.000'],
    ['2024-01-01T00:00:00.000+00:00', 0, 'Europe/Berlin', '2024-01-01T01:00:00.000'],
    ['2024-07-01T00:00:00.000+00:00', 0, 'Europe/Berlin', '2024-07-01T02:00:00.000'],
    ['2024-01-01T00:00:00.000+01:00', 1440, undefined, '2024-01-02T00:00:00.000'],
    ['2024-01-01T00:00:00.000+01:00', -1440, undefined, '2023-12-31T00:00:00.000'],
    ['2024-01-01T00:00:00.000-01:00', -1440, 'America/Anchorage', '2023-12-30T16:00:00.000'],
  ])('%s shifted by %i minutes in %s is %s', (timestamp, duration, timezone, expected) => {
    expect(calcNewDate(DateTime.fromISO(timestamp, { setZone: true }), duration, timezone)).toBe(expected);
  });
});
