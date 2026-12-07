import express from 'express';
import { createHash } from 'node:crypto';
import { once } from 'node:events';
import { createServer, get } from 'node:http';
import { setTimeout as delay } from 'node:timers/promises';
import { waitForDrain } from 'src/utils/response.js';

/**
 * 使用真实 HTTP socket 和合成正文，验证响应 drain 丢失或已发生时仍能完整结束。
 * @param mode 丢弃响应/底层通知，或在底层排空后注册等待；其他 I/O 均保持真实实现。
 * @returns 实际收到的字节和内容摘要；失败有三秒期限，所有 socket 最终关闭。
 */
async function nativeFlow(mode: 'dropResponseDrain' | 'dropSocketDrain' | 'registerLate') {
  const payload = Buffer.from('synthetic-jsonl-data\n'.repeat(32 * 1024));
  const expected = createHash('sha256').update(payload).digest('hex');
  const app = express();
  const server = createServer(app);
  let dropped = false;
  let timer: ReturnType<typeof setTimeout> | undefined;
  const deadline = Promise.withResolvers<never>();
  // 只破坏本例的响应通知，不修改底层 socket 写入或用户数据。
  app.get('/synthetic-native-drain', async (_request, response) => {
    response.type('application/jsonlines+json');
    response.setHeader('Cache-Control', 'no-transform');
    try {
      if (mode === 'dropResponseDrain' || mode === 'dropSocketDrain') {
        const emitter = mode === 'dropSocketDrain' ? response.socket! : response;
        const emit = emitter.emit;
        emitter.emit = function (event: string | symbol, ...args: unknown[]) {
          if (event === 'drain' && !dropped) {
            dropped = true;
            return false;
          }
          return emit.call(this, event, ...args);
        };
        if (!response.write(payload)) await waitForDrain(response);
      } else {
        const drained = once(response, 'drain');
        const accepted = response.write(payload);
        if (accepted) throw new Error('Synthetic payload did not create backpressure');
        await drained;
        await waitForDrain(response);
      }
      response.end();
    } catch (error) {
      deadline.reject(error);
      response.destroy();
    }
  });
  try {
    server.listen(0, '127.0.0.1');
    await once(server, 'listening');
    const address = server.address();
    if (!address || typeof address === 'string') throw new Error('Synthetic HTTP address unavailable');
    timer = setTimeout(() => {
      deadline.reject(new Error('Synthetic drain deadline'));
      server.closeAllConnections();
    }, 3000);
    const received = (async () => {
      const response = await new Promise<import('node:http').IncomingMessage>((resolve, reject) => {
        get({ hostname: '127.0.0.1', port: address.port, path: '/synthetic-native-drain' }, resolve).once(
          'error',
          reject,
        );
      });
      const hash = createHash('sha256');
      let bytes = 0;
      for await (const chunk of response) {
        hash.update(chunk);
        bytes += chunk.length;
        await delay(1);
      }
      return { bytes, checksum: hash.digest('hex') };
    })();
    const result = await Promise.race([received, deadline.promise]);
    expect(result).toEqual({ bytes: payload.length, checksum: expected });
    if (mode !== 'registerLate') expect(dropped).toBe(true);
  } finally {
    clearTimeout(timer);
    server.closeAllConnections();
    await new Promise<void>((resolve) => server.close(() => resolve()));
  }
}

describe('native HTTP backpressure recovery', () => {
  /** 底层 socket 已排空时，丢失一次响应层 drain 不能让完整响应永久挂起。 */
  it('finishes when the response drain notification is lost', async () => {
    await nativeFlow('dropResponseDrain');
  });
  /** 底层通知也缺失时，不能靠一直为真的旧响应标记等待到代理超时。 */
  it('finishes when the native socket notification is lost', async () => {
    await nativeFlow('dropSocketDrain');
  });
  /** 晚注册仍须根据真实输出状态完成，不能等待不会再次出现的通知。 */
  it('finishes when the socket drained before registration', async () => {
    await nativeFlow('registerLate');
  });
});
