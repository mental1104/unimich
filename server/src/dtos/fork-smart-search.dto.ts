import { createZodDto } from 'nestjs-zod';
import { SearchFilterSchema } from 'src/dtos/search.dto.js';
import z from 'zod';

/** Fork智能分页只接受结构化条件；不改变官方SmartSearchDto及其旧式页码语义。 */
export class ForkSmartSearchDto extends createZodDto(
  z
    .strictObject({
      query: z.string().trim().min(1).max(2000).optional(),
      queryAssetId: z.uuidv4().optional(),
      language: z.string().min(1).max(100).optional(),
      filter: SearchFilterSchema.default({}),
      size: z.int().min(1).max(1000).default(60),
      cursor: z.string().min(1).max(4096).optional(),
      withExif: z.boolean().default(true),
    })
    // 文本和参考图必须二选一，避免同一游标对应含糊的查询来源。
    .refine((dto) => (dto.query === undefined) !== (dto.queryAssetId === undefined), {
      path: ['query'],
      message: 'Provide exactly one query or queryAssetId',
    }),
) {}
