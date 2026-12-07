#!/usr/bin/env node
import { NestFactory } from '@nestjs/core';
import { NestExpressApplication } from '@nestjs/platform-express';
import { ApiModule } from 'src/app.module.js';
import { controllers } from 'src/controllers/index.js';
import { exposeFullOpenApi } from 'src/utils/full-open-api.js';
import { useSwagger } from 'src/utils/misc.js';

process.env.DB_URL = 'postgres://postgres:postgres@localhost:5432/immich';

/**
 * 以离线 preview 模式生成源码接口合同；--full 另存包含 Fork 和隐藏端点的完整文档。
 * @returns 生成成功后结束，失败由命令入口报告；不监听端口、不执行数据库迁移或队列。
 */
const sync = async () => {
  const full = process.argv.includes('--full');
  if (full) exposeFullOpenApi(controllers);
  const app = await NestFactory.create<NestExpressApplication>(ApiModule, { preview: true });
  useSwagger(app, { write: true, scope: full ? 'full' : 'public' });
  await app.close();
};

sync()
  .then(() => {
    console.log('Done');
    process.exit(0);
  })
  .catch((error) => {
    console.error(error);
    console.log('Something went wrong');
    process.exit(1);
  });
