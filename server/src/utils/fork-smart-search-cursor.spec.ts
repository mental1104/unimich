import { BadRequestException } from '@nestjs/common';
import { decodeForkSmartCursor, encodeForkSmartCursor } from 'src/utils/fork-smart-search-cursor.js';

/** 独立游标必须绑定请求，不能把损坏令牌当成首屏。 */
describe('Fork smart search cursor', () => {
  const fingerprint = 'a'.repeat(64);

  /** 首屏/续页往返只暴露摘要与偏移，换请求摘要后必须拒绝。 */
  it('round trips positions and rejects another request fingerprint', () => {
    expect(decodeForkSmartCursor(undefined, fingerprint)).toBe(0);
    const cursor = encodeForkSmartCursor(60, fingerprint);
    expect(decodeForkSmartCursor(cursor, fingerprint)).toBe(60);
    expect(() => decodeForkSmartCursor(cursor, 'b'.repeat(64))).toThrow(BadRequestException);
  });

  /** payload是非合法续页位置/版本/字段形状；不能绕过严格解析。 */
  it.each([
    { version: 1, offset: 0 },
    { version: 1, offset: -1 },
    { version: 1, offset: 1.5 },
    { version: 2, offset: 60 },
    { version: 1, offset: 60, extra: true },
  ])('rejects malformed payload %j', (payload) => {
    const cursor = Buffer.from(JSON.stringify({ ...payload, fingerprint })).toString('base64url');
    expect(() => decodeForkSmartCursor(cursor, fingerprint)).toThrow(BadRequestException);
  });

  /** 任意文本不是有效游标；响应不得悄悄重复首屏。 */
  it('rejects non-JSON input', () => {
    expect(() => decodeForkSmartCursor('invalid', fingerprint)).toThrow(BadRequestException);
  });
});
