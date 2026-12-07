import {
  Body,
  Controller,
  Get,
  Header,
  HttpCode,
  HttpStatus,
  Next,
  Param,
  ParseUUIDPipe,
  Post,
  Req,
  Res,
} from '@nestjs/common';
import { ApiExcludeController } from '@nestjs/swagger';
import type { NextFunction, Request, Response } from 'express';
import type { AuthDto } from 'src/dtos/auth.dto.js';
import { Permission } from 'src/enum.js';
import { Auth, Authenticated, FileResponse } from 'src/middleware/auth.guard.js';
import { LoggingRepository } from 'src/repositories/logging.repository.js';
import { Insta360PreviewService } from 'src/services/insta360-preview.service.js';
import { ImmichFileResponse, sendFile } from 'src/utils/file.js';
import { UUIDParamDto } from 'src/validation.js';

/** Fork 私有按需播放接口；不改变官方播放 API、移动端 SDK 或资产元数据。 */
@ApiExcludeController()
@Controller('fork/insta360-preview')
export class Insta360PreviewController {
  /** @param service 显式生成与只读播放服务。@param logger 文件响应日志组件。 */
  constructor(
    private readonly service: Insta360PreviewService,
    private readonly logger: LoggingRepository,
  ) {}

  /** @param auth 当前身份。@param params 资产 UUID。@returns 当前状态，不启动生成。 */
  @Get(':id')
  @Authenticated({ permission: Permission.AssetView, sharedLink: true })
  @Header('Cache-Control', 'private, no-store')
  status(@Auth() auth: AuthDto, @Param() { id }: UUIDParamDto) {
    return this.service.status(auth, id);
  }

  /** @param auth 当前身份。@param params 用户显式点击播放的资产 UUID。@returns 已启动或已完成的状态。 */
  @Post(':id')
  @Authenticated({ permission: Permission.AssetView, sharedLink: true })
  @Header('Cache-Control', 'private, no-store')
  @HttpCode(HttpStatus.OK)
  prepare(@Auth() auth: AuthDto, @Param() { id }: UUIDParamDto) {
    return this.service.prepare(auth, id);
  }

  /** @param auth 当前身份。@param params 资产 UUID。@param res 文件响应。@param next 文件发送错误处理。 */
  @Get(':id/video.mp4')
  @FileResponse()
  @Authenticated({ permission: Permission.AssetView, sharedLink: true })
  async playback(
    @Auth() auth: AuthDto,
    @Param() { id }: UUIDParamDto,
    @Res() res: Response,
    @Next() next: NextFunction,
  ) {
    await sendFile(res, next, () => this.service.playback(auth, id), this.logger);
  }

  /** @param auth 当前身份。@param params 资产 UUID。@returns 首段与整段状态，读取不生成。 */
  @Get(':id/stream')
  @Authenticated({ permission: Permission.AssetView, sharedLink: true })
  @Header('Cache-Control', 'private, no-store')
  streamStatus(@Auth() auth: AuthDto, @Param() { id }: UUIDParamDto) {
    return this.service.streamStatus(auth, id);
  }

  /** @param auth 当前身份。@param params 用户显式播放的 UUID。@param positionSeconds 可选播放秒数。@returns 申请有界 HLS 窗口，GET 仍不生成。 */
  @Post(':id/stream')
  @Authenticated({ permission: Permission.AssetView, sharedLink: true })
  @Header('Cache-Control', 'private, no-store')
  @HttpCode(HttpStatus.OK)
  prepareStream(
    @Auth() auth: AuthDto,
    @Param() { id }: UUIDParamDto,
    @Body('positionSeconds') positionSeconds?: number,
  ) {
    return this.service.prepareStream(auth, id, positionSeconds);
  }

  /** @param auth 当前身份。@param params 资产 UUID。@param body 有界播放器状态。@param req 只解析系统/浏览器版本。@returns 无内容，不启动生成。 */
  @Post(':id/stream/diagnostic')
  @Authenticated({ permission: Permission.AssetView, sharedLink: true })
  @Header('Cache-Control', 'private, no-store')
  @HttpCode(HttpStatus.NO_CONTENT)
  playbackDiagnostic(@Auth() auth: AuthDto, @Param() { id }: UUIDParamDto, @Body() body: unknown, @Req() req: Request) {
    return this.service.reportPlaybackDiagnostic(auth, id, body, req.headers['user-agent'] ?? '');
  }

  /** @param auth 当前身份。@param id 资产 UUID。@param filename 清单或分片名。@param req 共享参数。@param res 响应。@param next 文件错误处理。 */
  @Get(':id/stream/:filename')
  @Authenticated({ permission: Permission.AssetView, sharedLink: true })
  async streamFile(
    @Auth() auth: AuthDto,
    @Param('id', new ParseUUIDPipe()) id: string,
    @Param('filename') filename: string,
    @Req() req: Request,
    @Res() res: Response,
    @Next() next: NextFunction,
  ) {
    const query = new URLSearchParams();
    for (const name of ['key', 'slug']) {
      const value = req.query[name];
      if (typeof value === 'string') query.set(name, value);
    }
    const result = await this.service.streamFile(auth, id, filename, query.toString());
    if (result instanceof ImmichFileResponse) await sendFile(res, next, () => Promise.resolve(result), this.logger);
    else
      res
        .header('Content-Type', 'application/vnd.apple.mpegurl')
        .header('Cache-Control', 'private, no-store')
        .send(result);
  }
}
