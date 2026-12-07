import {
  BadRequestException,
  ConflictException,
  Controller,
  Get,
  Header,
  NotFoundException,
  Param,
  Query,
  StreamableFile,
} from '@nestjs/common';
import { ApiExcludeController } from '@nestjs/swagger';
import { constants } from 'node:fs';
import { open } from 'node:fs/promises';
import path from 'node:path';
import z from 'zod';
import type { AuthDto } from 'src/dtos/auth.dto.js';
import { Permission } from 'src/enum.js';
import {
  pageReviewIndex,
  reviewIndexFilter,
  reviewIndexProfiles,
  reviewIndexSort,
  reviewIndexVideoFilter,
  withReviewIndex,
} from 'src/media-ai/review-index.js';
import { Auth, Authenticated } from 'src/middleware/auth.guard.js';

const cache = 'private, no-store';
const content =
  "sandbox allow-scripts; frame-ancestors 'self'; default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; img-src data:; media-src blob: data:; base-uri 'none'; form-action 'none'";
const uuid = /^[\da-f]{8}(?:-[\da-f]{4}){3}-[\da-f]{12}$/iu;
const indexedPage = z.object({
  before: z.coerce.number().int().positive().optional(),
  limit: z.coerce.number().int().min(1).max(50).default(24),
  revision: z.uuid().optional(),
  filter: reviewIndexFilter.optional(),
  sort: reviewIndexSort.optional(),
});

/** 通过 Immich 自身的登录会话为当前用户读取私有评审快照；不读取正式图库数据库中的评审表。 */
@ApiExcludeController()
@Controller('fork/media-ai-review')
export class MediaAiReviewController {
  /** @param auth Immich 登录身份。@returns 当前会话是否有已配置的可读快照。 */
  @Get('available')
  @Header('Cache-Control', cache)
  @Authenticated({ permission: Permission.AssetRead })
  async available(@Auth() auth: AuthDto) {
    const snapshot = await this.openSnapshot(auth);
    if (snapshot) await snapshot.file.close();
    return { available: Boolean(snapshot) };
  }

  /** @param auth Immich 登录身份。@returns 该用户的只读快照流，不允许客户端传入文件名。 */
  @Get('snapshot')
  @Header('Cache-Control', cache)
  @Header('X-Content-Type-Options', 'nosniff')
  @Header('Content-Security-Policy', content)
  @Authenticated({ permission: Permission.AssetRead })
  async snapshot(@Auth() auth: AuthDto): Promise<StreamableFile> {
    const snapshot = await this.openSnapshot(auth);
    if (!snapshot) throw new NotFoundException('Media review snapshot is not available');
    return new StreamableFile(snapshot.file.createReadStream(), {
      type: 'text/html; charset=utf-8',
      length: snapshot.size,
    });
  }

  /**
  @param auth 当前登录会话；只读已配置给本账号的索引。
  @param profile 照片、视频或关系。
  @param query 可选的筛选、照片分数排序及同一个快照中的页游标；一页最多 50 件。
  @returns 列表列、快照功能、版本及下一页位置。版本更替时要求从首页重读。
  */
  @Get('catalog/:profile')
  @Header('Cache-Control', cache)
  @Authenticated({ permission: Permission.AssetRead })
  async catalog(@Auth() auth: AuthDto, @Param('profile') profile: string, @Query() query: unknown) {
    const source = this.reviewSource(auth);
    if (!source) throw new NotFoundException('Media review index is not available');
    const kind = reviewIndexProfiles.safeParse(profile).data;
    const options = indexedPage.safeParse(query).data;
    const videoFacet = reviewIndexVideoFilter.safeParse(options?.filter).success;
    if (
      !kind ||
      !options ||
      (options.before !== undefined && !options.revision) ||
      (options.sort && kind !== 'photo') ||
      (videoFacet && kind !== 'video')
    ) {
      throw new BadRequestException('Invalid media review page');
    }
    const result = await withReviewIndex(source.root, source.id, (db, { revision, capturedAt }, features) => {
      if (options.revision && options.revision !== revision) throw new ConflictException('Media review index changed');
      if (!features.canRank && options.sort)
        throw new BadRequestException('This media review index has no score sorting');
      if (!features.canFilterVideo && videoFacet)
        throw new BadRequestException('This media review index has no video filters');
      return {
        revision,
        capturedAt,
        scoreSorting: kind === 'photo' && features.canRank,
        videoFiltering: features.canFilterVideo,
        ...pageReviewIndex(db, kind, options.before, options.limit, options.filter, options.sort),
      };
    });
    if (!result) throw new NotFoundException('Media review index is not available');
    return result;
  }

  /**
  @param auth 当前登录的账号。
  @param profile 照片、视频或关系。
  @param id 索引中的资产或组 UUID。
  @param revision 列表页的快照版本；用于防止换页期间读到新一代详情。
  @returns 单项完整字段，包括画面证据、视频片段或分组成员。
  */
  @Get('catalog/:profile/:id')
  @Header('Cache-Control', cache)
  @Authenticated({ permission: Permission.AssetRead })
  async catalogDetail(
    @Auth() auth: AuthDto,
    @Param('profile') profile: string,
    @Param('id') id: string,
    @Query('revision') revision?: string,
  ) {
    const source = this.reviewSource(auth);
    if (!source) throw new NotFoundException('Media review item is not available');
    const kind = reviewIndexProfiles.safeParse(profile).data;
    if (!kind || !uuid.test(id) || (revision !== undefined && !z.uuid().safeParse(revision).success)) {
      throw new BadRequestException('Invalid media review item');
    }
    const result = await withReviewIndex(source.root, source.id, (db, current) => {
      if (revision && revision !== current.revision) throw new ConflictException('Media review index changed');
      const { body } = db.prepare('SELECT body FROM entry WHERE profile = ? AND id = ?').get(kind, id) ?? {};
      return typeof body === 'string' ? (JSON.parse(body) as unknown) : undefined;
    });
    if (!result) throw new NotFoundException('Media review item is not available');
    return result;
  }

  /** @param auth 已鉴权的身份。@returns 仅供网页会话读取的目录及用户键；其他身份为空。 */
  private reviewSource(auth: AuthDto) {
    const root = process.env.IMMICH_MEDIA_AI_REVIEW_DIR;
    const id = auth.user.id;
    if (root && path.isAbsolute(root) && auth.session && !auth.sharedLink && !auth.apiKey && uuid.test(id)) {
      return { root, id };
    }
  }

  /**
  @param auth 当前会话及所有者；共享链接和 API Key 都不能打开完整评审快照。
  @returns 当前账户的普通文件；未启用或无可读文件时为空，调用方负责关闭句柄。
  */
  private async openSnapshot(auth: AuthDto) {
    const source = this.reviewSource(auth);
    if (!source) return;
    const { root, id } = source;

    // 只打开已配置目录中的当前用户文件；拒绝链接和非普通文件，避免跟随意外挂载。
    const file = await open(
      path.join(root, `${id}.html`),
      constants.O_RDONLY | constants.O_NOFOLLOW | constants.O_NONBLOCK,
    ).catch(() => null);
    if (!file) return;
    const info = await file.stat().catch(() => null);
    if (!info?.isFile() || info.size === 0 || info.size > 32 * 1024 * 1024) {
      await file.close();
      return;
    }
    return { file, size: info.size };
  }
}
