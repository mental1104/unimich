import type { INestApplication } from '@nestjs/common';
import { DocumentBuilder, SwaggerModule } from '@nestjs/swagger';
import { Test } from '@nestjs/testing';
import { ForkSearchController } from 'src/controllers/fork-search.controller.js';
import { SearchController } from 'src/controllers/search.controller.js';
import { SearchService } from 'src/services/search.service.js';

/** 实际执行Swagger路径发现，确保Fork入口不会进入官方SDK生成输入。 */
describe('Fork search OpenAPI boundary', () => {
  let app: INestApplication;

  /** 只注册两个搜索控制器和无需执行的服务替身，不连接数据库或启动生产应用。 */
  beforeAll(async () => {
    const module = await Test.createTestingModule({
      controllers: [SearchController, ForkSearchController],
      providers: [{ provide: SearchService, useValue: {} }],
    }).compile();
    app = module.createNestApplication();
    await app.init();
  });

  /** 回收测试应用，不修改任何服务配置。 */
  afterAll(async () => {
    await app?.close();
  });

  /** 官方smart路径继续输出，新Fork路径不进入文档；不能只检查装饰器文本。 */
  it('keeps official smart discovery while excluding the Fork route', () => {
    const document = SwaggerModule.createDocument(app, new DocumentBuilder().build());
    expect(document.paths['/search/smart']?.post).toBeDefined();
    expect(document.paths['/fork/search/smart']).toBeUndefined();
  });
});
