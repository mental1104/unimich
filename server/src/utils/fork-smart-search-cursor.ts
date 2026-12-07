import { BadRequestException } from '@nestjs/common';
import z from 'zod';

/** 游标只携带版本、位置和请求摘要，不携带原查询、照片内容或授权信息。 */
const ForkSmartCursorSchema = z.strictObject({
  version: z.literal(1),
  offset: z.int().min(1),
  fingerprint: z.string().regex(/^[\da-f]{64}$/),
});

/** @param offset 下一页偏移，必须为正安全整数。@param fingerprint 当前账号/模型/完整条件摘要。@returns 不透明续页令牌；它不授予权限，每页仍须重新鉴权。 */
export function encodeForkSmartCursor(offset: number, fingerprint: string): string {
  const payload = ForkSmartCursorSchema.parse({ version: 1, offset, fingerprint });
  return Buffer.from(JSON.stringify(payload)).toString('base64url');
}

/** @param cursor 首屏缺省，否则为上次响应令牌。@param fingerprint 当前请求摘要。@returns 首屏0或已验证偏移；格式/请求不匹配抛400，不回退为首屏。 */
export function decodeForkSmartCursor(cursor: string | undefined, fingerprint: string): number {
  if (cursor === undefined) return 0;
  try {
    const payload = ForkSmartCursorSchema.parse(JSON.parse(Buffer.from(cursor, 'base64url').toString('utf8')));
    if (payload.fingerprint !== fingerprint) throw new Error('Continuation request changed');
    return payload.offset;
  } catch {
    throw new BadRequestException('Invalid smart search continuation');
  }
}
