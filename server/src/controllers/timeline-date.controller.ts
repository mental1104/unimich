import { Body, Controller, Get, Put } from '@nestjs/common';
import { ApiExcludeController } from '@nestjs/swagger';
import { createZodDto } from 'nestjs-zod';
import z from 'zod';
import { Permission } from 'src/enum.js';
import { Authenticated } from 'src/middleware/auth.guard.js';
import { TimelineDateService } from 'src/services/timeline-date.service.js';

/** 只接收有限控制命令，不接收原片路径或任意任务参数。 */
class TimelineDateCommandDto extends createZodDto(
  z.object({ command: z.enum(['start', 'pause', 'resume', 'retry']), assetId: z.uuid().optional() }),
) {}

/** 日期固化叶子节点的管理员控制面；不进入官方 OpenAPI 或移动 SDK。 */
@ApiExcludeController()
@Controller('admin/fork/timeline-date')
export class TimelineDateController {
  /** @param service 持久化队列及逐资产日期写入服务。 */
  constructor(private service: TimelineDateService) {}

  /** @returns 实际检查、固化、跳过和失败数量，不触发回填。 */
  @Get()
  @Authenticated({ permission: Permission.QueueRead, admin: true })
  getProgress() {
    return this.service.getProgress();
  }

  /** @param dto 已校验的管理员命令。@returns 执行后的真实状态。 */
  @Put()
  @Authenticated({ permission: Permission.QueueUpdate, admin: true })
  command(@Body() dto: TimelineDateCommandDto) {
    return this.service.command(dto.command, dto.assetId);
  }
}
