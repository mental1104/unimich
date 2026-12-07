import { CodexVisionProvider } from 'src/media-ai/provider.js';

const client = vi.hoisted(() => ({ connect: vi.fn(), request: vi.fn(), close: vi.fn() }));
vi.mock('src/utils/photo-copilot.js', () => ({
  /** 返回只处理本测试握手和额度查询的传输替身。 */
  PhotoCodexClient: class {
    connect = client.connect;
    request = client.request;
    close = client.close;
  },
}));

/** 检查停止信号不必等待 App Server 的默认 RPC 超时。 */
describe('media AI quota shutdown', () => {
  /** 模拟连接正常但额度响应永久挂起，直到关闭传输才会解除等待。 */
  it('closes the idle transport and settles the quota check on abort', async () => {
    const quota = Promise.withResolvers<unknown>();
    client.connect.mockResolvedValue(undefined);
    client.request.mockReturnValue(quota.promise);
    client.close.mockImplementation(() => quota.reject(new Error('Transport closed')));
    const provider = new CodexVisionProvider({ executable: 'unused', home: '.', cwd: '.' }, 'fixture', 180_000);
    const controller = new AbortController();
    const wait = provider.quotaWaitMs(controller.signal);
    await vi.waitFor(() =>
      expect(client.request).toHaveBeenCalledWith('account/rateLimits/read', {}, expect.anything()),
    );
    controller.abort();
    await expect(wait).resolves.toBe(0);
    expect(client.close).toHaveBeenCalledTimes(1);
  });
});
