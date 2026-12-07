import { Body, Controller, Header, HttpCode, HttpStatus, Post } from '@nestjs/common';
import { ApiExcludeController } from '@nestjs/swagger';
import type { AuthDto } from 'src/dtos/auth.dto.js';
import { ForkSmartSearchDto } from 'src/dtos/fork-smart-search.dto.js';
import type { SearchResponseDto } from 'src/dtos/search.dto.js';
import { Permission } from 'src/enum.js';
import { Auth, Authenticated } from 'src/middleware/auth.guard.js';
import { SearchService } from 'src/services/search.service.js';

/** 账号内Fork智能分页入口；不用于分享链接，不改官方搜索路径或生成SDK。 */
@ApiExcludeController()
@Controller('fork/search')
export class ForkSearchController {
  /** @param service 复用官方搜索权限/查询链及已有Fork中文/目录分支。 */
  constructor(private readonly service: SearchService) {}

  /** @param auth 当前已鉴权身份。@param dto 完整结构化条件及绑定游标。@returns 一页结果与独立Fork续页令牌；每页重查权限，不写入媒体。 */
  @Post('smart')
  @Authenticated({ permission: Permission.AssetRead })
  @HttpCode(HttpStatus.OK)
  @Header('Cache-Control', 'no-store')
  searchSmart(@Auth() auth: AuthDto, @Body() dto: ForkSmartSearchDto): Promise<SearchResponseDto> {
    return this.service.searchForkSmart(auth, dto);
  }
}
