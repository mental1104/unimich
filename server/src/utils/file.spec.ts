import express from 'express';
import { mkdtemp, rm, writeFile } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import request from 'supertest';
import { CacheControl } from 'src/enum.js';
import { LoggingRepository } from 'src/repositories/logging.repository.js';
import { sendFile } from 'src/utils/file.js';

/** 通过真实 HTTP 传输核对 SVG 的正文、静态隔离头和 Range；只访问临时合成文件。 */
describe('SVG file responses', () => {
  let directory: string;
  const svg =
    '<svg xmlns="http://www.w3.org/2000/svg" width="32" height="32"><script>alert(1)</script><rect width="32" height="32" fill="red"/></svg>';
  const logger = LoggingRepository.create();

  /** 创建独立合成输入，不调用图库、数据库或外部网络。 */
  beforeAll(async () => {
    directory = await mkdtemp(join(tmpdir(), 'immich-svg-http-'));
    await writeFile(join(directory, 'test.svg'), svg);
    await writeFile(join(directory, 'test.png'), 'raster-fixture');
  });

  /** 删除本测试唯一创建的临时目录；不触及其他文件。 */
  afterAll(async () => {
    await rm(directory, { recursive: true, force: true });
  });

  /** @param contentType 已鉴权处理器返回的类型。@param path 合成文件名。@returns 测试专用 Express 应用。 */
  function app(contentType: string, path = 'test.svg') {
    const server = express();
    server.get('/media', (req, res, next) => {
      void sendFile(
        res,
        next,
        () => ({ path: join(directory, path), contentType, cacheControl: CacheControl.PrivateWithCache }),
        logger,
      );
    });
    return server;
  }

  /** MIME 规范化不改正文；另开原图也必须阻止脚本、外部网络及文档嵌入。 */
  it.each(['image/svg+xml', 'image/svg'])('sends static SVG with %s', async (contentType) => {
    const response = await request(app(contentType)).get('/media').expect(200);
    expect(response.headers['content-type']).toContain('image/svg+xml');
    expect(response.headers['x-content-type-options']).toBe('nosniff');
    expect(response.headers['content-security-policy']).toContain("default-src 'none'");
    expect(response.headers['content-security-policy']).toContain("script-src 'none'");
    expect(response.headers['content-security-policy']).toContain('sandbox');
    expect(Buffer.from(response.body).toString()).toBe(svg);
  });

  /** 原片下载继续支持部分请求，防护头同样覆盖 206 响应。 */
  it('preserves byte ranges', async () => {
    const response = await request(app('image/svg+xml')).get('/media').set('Range', 'bytes=0-9').expect(206);
    expect(response.headers['content-range']).toBe(`bytes 0-9/${Buffer.byteLength(svg)}`);
    expect(Buffer.from(response.body).toString()).toBe(svg.slice(0, 10));
    expect(response.headers['content-security-policy']).toContain('sandbox');
  });

  /** 非 SVG 文件保持原有类型和响应头，不套用 SVG 专用策略。 */
  it('leaves raster responses unchanged', async () => {
    const response = await request(app('image/png', 'test.png')).get('/media').expect(200);
    expect(response.headers['content-type']).toBe('image/png');
    expect(response.headers['content-security-policy']).toBeUndefined();
  });
});
