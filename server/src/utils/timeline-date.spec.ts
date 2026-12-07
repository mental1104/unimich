import {
  chooseTimelineDate,
  hasEmbeddedCaptureDate,
  preservesTimelineMetadata,
  readEmbeddedTimelineDate,
  sameTimelineDate,
  timelineDateIdentifier,
  type TimelineDate,
} from 'src/utils/timeline-date.js';

const date: TimelineDate = {
  instant: '2014-10-16T07:00:00.000Z',
  timeZone: 'Asia/Shanghai',
  source: 'manual',
  estimated: false,
  originalCaptureTimeRecovered: false,
};

describe('timeline date provenance', () => {
  it.each([true, false])(
    'preserves the existing late-night calendar day with unknown timezone (locked=%s)',
    (locked) => {
      const selected = chooseTimelineDate({
        createdAt: new Date('2026-11-30T00:00:00Z'),
        localDateTime: new Date('2014-10-16T23:30:00Z'),
        dateTimeOriginal: new Date('2014-10-16T23:30:00Z'),
        timeZone: null,
        historical: true,
        locked,
      });
      expect(selected.instant).toBe('2014-10-16T15:30:00.000Z');
      expect(selected.timeZone).toBe('Asia/Shanghai');
    },
  );
  it('compares JSONB reordered keys by meaning', () => {
    const reordered = Object.fromEntries(Object.entries(date).toReversed()) as unknown as TimelineDate;
    expect(sameTimelineDate(date, reordered)).toBe(true);
    expect(sameTimelineDate(date, { ...date, estimated: true })).toBe(false);
  });
  it('recovers the same instant and provenance after a file copy', () => {
    expect(readEmbeddedTimelineDate({ 'XMP:XMP-dc:Identifier': ['existing', timelineDateIdentifier(date)] })).toEqual(
      date,
    );
  });
  it('rejects an embedded marker that conflicts with a later capture-date edit', () => {
    expect(() =>
      readEmbeddedTimelineDate({
        'XMP:XMP-dc:Identifier': timelineDateIdentifier(date),
        'EXIF:ExifIFD:DateTimeOriginal': '2014:10:17 15:00:00',
      }),
    ).toThrow('EMBEDDED_TIMELINE_DATE_CONFLICT');
  });
  it('rejects corrupted provenance instead of assigning a new import date', () => {
    expect(() => readEmbeddedTimelineDate({ 'XMP:XMP-dc:Identifier': 'urn:immich:timeline-date:v1:broken' })).toThrow();
  });
  it('never treats filesystem or derived timestamps as capture evidence', () => {
    expect(
      hasEmbeddedCaptureDate({
        'System:FileModifyDate': '2026:11:30 15:00:00+08:00',
        'Composite:FileCreateDate': '2026:11:30 15:00:00Z',
      }),
    ).toBe(false);
  });
  it.each(['EXIF:ExifIFD:DateTimeOriginal', 'XMP:XMP-xmp:CreateDate', 'PNG:CreationTime:CreateDate'])(
    'preserves valid source dates from %s',
    (key) => {
      expect(hasEmbeddedCaptureDate({ [key]: '2018:08:15 15:00:00+08:00' })).toBe(true);
      expect(hasEmbeddedCaptureDate({ [key]: '2018:02:30 15:00:00' })).toBe(false);
    },
  );
  it('detects unrelated metadata changes and retains existing identifier values', () => {
    const before = { 'EXIF:GPS:GPSLatitude': 31, 'XMP:XMP-dc:Identifier': 'old' };
    expect(preservesTimelineMetadata(before, { ...before, 'XMP:XMP-dc:Identifier': ['old', 'new'] })).toBe(true);
    expect(preservesTimelineMetadata(before, { ...before, 'EXIF:GPS:GPSLatitude': 32 })).toBe(false);
    expect(preservesTimelineMetadata(before, { ...before, 'XMP:XMP-dc:Identifier': 'new' })).toBe(false);
  });
  it('allows only an empty OtherImage pointer to move without binary evidence', () => {
    const before = { 'EXIF:ExifIFD:OtherImageStart': 160, 'EXIF:ExifIFD:OtherImageLength': 0 };
    expect(preservesTimelineMetadata(before, { ...before, 'EXIF:ExifIFD:OtherImageStart': 384 })).toBe(true);
    expect(preservesTimelineMetadata(before, { ...before, 'EXIF:ExifIFD:OtherImageLength': 1 })).toBe(false);
    const nonempty = { ...before, 'EXIF:ExifIFD:OtherImageLength': 1 };
    expect(preservesTimelineMetadata(nonempty, { ...nonempty, 'EXIF:ExifIFD:OtherImageStart': 384 })).toBe(false);
  });
  it.each(['Composite:GPSDateTime', 'MakerNotes:Sony:SonyDateTime2', 'XMP:XMP-photoshop:SourceImageCreateTime'])(
    'preserves the upstream capture-date source %s',
    (key) => {
      expect(hasEmbeddedCaptureDate({ [key]: '2018:08:15 15:00:00Z' })).toBe(true);
    },
  );
});
