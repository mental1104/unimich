import { Controller, Delete, Get, Header, HttpCode, HttpStatus, Param } from '@nestjs/common';
import { ApiExcludeController } from '@nestjs/swagger';
import type { AuthDto } from 'src/dtos/auth.dto.js';
import { HlsSessionParamDto } from 'src/dtos/streaming.dto.js';
import { Permission } from 'src/enum.js';
import { Auth, Authenticated } from 'src/middleware/auth.guard.js';
import { HlsService } from 'src/services/hls.service.js';

/** 独立的账号内 HLS 播放入口；一次打开复用租约，不修改官方 API 和 SDK。 */
@ApiExcludeController()
@Controller('fork/video-playback')
export class ForkVideoPlaybackController {
  /** @param service 复用官方资产授权、分片和硬件转码服务。 */
  constructor(private readonly service: HlsService) {}

  /** @returns 有界能力声明；仅查询配置，不创建播放会话。 */
  @Get('capabilities')
  @Authenticated({ permission: Permission.AssetView })
  @Header('Cache-Control', 'no-store')
  capabilities() {
    return this.service.playbackCapabilities();
  }

  /** @param auth 当前身份。@param params 资产及本次打开的 UUID；后者不是实际服务端租约 ID。@returns 可重复读取的多档 HLS 主列表。 */
  @Get(':id/:sessionId/main.m3u8')
  @Authenticated({ permission: Permission.AssetView })
  @Header('Cache-Control', 'private, no-store')
  @Header('Content-Type', 'application/vnd.apple.mpegurl')
  playlist(@Auth() auth: AuthDto, @Param() { id, sessionId }: HlsSessionParamDto) {
    return this.service.getReusableMainPlaylist(auth, id, sessionId);
  }

  /** @param auth 当前身份。@param params 本次打开的两个 UUID。@returns 请求释放该账号的播放租约，不删除媒体。 */
  @Delete(':id/:sessionId')
  @Authenticated({ permission: Permission.AssetView })
  @HttpCode(HttpStatus.NO_CONTENT)
  release(@Auth() auth: AuthDto, @Param() { id, sessionId }: HlsSessionParamDto) {
    return this.service.endReusableSession(auth, id, sessionId);
  }
}
