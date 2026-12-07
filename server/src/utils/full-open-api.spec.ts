import { Controller, Get, Header, Module, Post, Sse } from '@nestjs/common';
import { NestFactory } from '@nestjs/core';
import { ApiExcludeController, ApiExcludeEndpoint, DocumentBuilder, SwaggerModule } from '@nestjs/swagger';
import { of } from 'rxjs';
import { MetadataKey, Permission } from 'src/enum.js';
import { Authenticated } from 'src/middleware/auth.guard.js';
import { exposeFullOpenApi } from 'src/utils/full-open-api.js';

/** 代表默认隐藏文档、仍受既有权限保护的合成 Fork 控制器。 */
@ApiExcludeController()
@Controller('synthetic-hidden')
class HiddenController {
  /** @returns 合成读取结果；生成测试不实际调用处理函数。 */
  @ApiExcludeEndpoint()
  @Get('read')
  @Header('Content-Type', 'text/html')
  @Authenticated({ permission: Permission.AssetRead })
  read() {
    return '<p>Synthetic</p>';
  }

  /** @returns 合成创建结果，不连接数据库或写入文件。 */
  @Post()
  create() {
    return { created: true };
  }

  /** @returns 合成 SSE 事件，不连接后台任务。 */
  @Sse('events')
  events() {
    return of({ data: 'synthetic' });
  }
}

/** 提供一条原有可见路由，确认完整生成不会丢掉默认文档内容。 */
@Controller('synthetic-visible')
class VisibleController {
  /** @returns 固定合成状态。 */
  @Get()
  status() {
    return { ok: true };
  }
}

/** 不含数据库、队列或外部服务的文档夹具模块。 */
@Module({ controllers: [HiddenController, VisibleController] })
class DocumentationModule {}

describe('offline full OpenAPI visibility', () => {
  /** 真实 Swagger 扫描验证默认排除、完整收录、幂等性与鉴权元数据保留。 */
  it('includes hidden registered routes without changing authorization or handler identity', async () => {
    const app = await NestFactory.create(DocumentationModule, { preview: true, logger: false });
    try {
      const config = new DocumentBuilder().setTitle('Synthetic').setVersion('1').build();
      const original = SwaggerModule.createDocument(app, config);
      expect(Object.keys(original.paths)).toEqual(['/synthetic-visible']);
      const handler = HiddenController.prototype.read;
      const auth = Reflect.getMetadata(MetadataKey.AuthRoute, handler);
      exposeFullOpenApi([HiddenController, VisibleController]);
      exposeFullOpenApi([HiddenController, VisibleController]);
      const full = SwaggerModule.createDocument(app, config);
      expect(Object.keys(full.paths).sort()).toEqual([
        '/synthetic-hidden',
        '/synthetic-hidden/events',
        '/synthetic-hidden/read',
        '/synthetic-visible',
      ]);
      expect(full.paths['/synthetic-hidden/read'].get?.security).toContainEqual({ bearer: [] });
      expect(full.paths['/synthetic-hidden/read'].get?.responses['200']).toHaveProperty('content.text/html');
      expect(full.paths['/synthetic-hidden/events'].get?.responses['200']).toHaveProperty('content.text/event-stream');
      expect(HiddenController.prototype.read).toBe(handler);
      expect(Reflect.getMetadata(MetadataKey.AuthRoute, handler)).toEqual(auth);
    } finally {
      await app.close();
    }
  });
});
