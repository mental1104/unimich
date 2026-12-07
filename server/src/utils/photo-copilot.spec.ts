import { ChildProcessWithoutNullStreams, spawn } from 'node:child_process';
import { EventEmitter } from 'node:events';
import { PassThrough } from 'node:stream';
import z from 'zod';
import { PhotoCodexClient } from 'src/utils/photo-copilot.js';

/** @param original 原始模块读取器。只替换 spawn，保留其他 Node 导出。 */
vi.mock('node:child_process', async (original) => ({
  ...(await original<typeof import('node:child_process')>()),
  spawn: vi.fn(),
}));

/** 合成 stdio 消息，仅用来核对请求编号、初始化和审批拒绝，不运行真实模型。 */
interface WireMessage {
  id?: number;
  method?: string;
  result?: unknown;
  error?: { code: number };
}

/** 无子进程和网络的传输替身，保留真实 readline/stream 消息路径与客户端定时器。 */
interface Transport {
  process: ChildProcessWithoutNullStreams;
  input: PassThrough;
  output: PassThrough;
  error: PassThrough;
  messages: WireMessage[];
  kill: ReturnType<typeof vi.fn>;
}

/** @returns 新的 stdio 传输及完整请求轨迹；不会响应请求，由每个场景主动返回消息。 */
function transport(): Transport {
  const input = new PassThrough();
  const output = new PassThrough();
  const error = new PassThrough();
  const messages: WireMessage[] = [];
  const kill = vi.fn(() => true);
  // 捕获客户端实际写出的线协议，初始化和普通请求走相同的数据通道。
  input.on('data', (bytes: Buffer) => {
    for (const line of bytes.toString().trim().split('\n')) messages.push(JSON.parse(line) as WireMessage);
  });
  const process = Object.assign(new EventEmitter(), { stdin: input, stdout: output, stderr: error, kill });
  return { process: process as unknown as ChildProcessWithoutNullStreams, input, output, error, messages, kill };
}

describe('PhotoCodexClient RPC deadlines', () => {
  const active: { client: PhotoCodexClient; transport: Transport }[] = [];

  // 每个场景使用独立的虚拟时钟与请求轨迹，不运行真实子进程。
  beforeEach(() => {
    vi.clearAllMocks();
    vi.useFakeTimers();
  });

  // 归还本场景的流与计时器，避免失败场景留下待处理请求。
  afterEach(() => {
    for (const entry of active.splice(0)) {
      entry.client.close();
      entry.transport.input.destroy();
      entry.transport.output.destroy();
      entry.transport.error.destroy();
    }
    vi.useRealTimers();
  });

  /**
   * @param rpcTimeoutMs 可选的本地 RPC 等待毫秒数，省略时核对默认行为。
   * @returns 已通过真实线协议初始化的客户端和可控制的传输，不会创建模型轮次。
   */
  async function connected(rpcTimeoutMs?: number) {
    const channel = transport();
    vi.mocked(spawn).mockReturnValue(channel.process);
    const client = new PhotoCodexClient({
      executable: 'synthetic',
      home: '/synthetic',
      cwd: '/synthetic',
      rpcTimeoutMs,
    });
    active.push({ client, transport: channel });
    const ready = client.connect();
    expect(channel.messages[0]?.method).toBe('initialize');
    channel.output.write(JSON.stringify({ id: channel.messages[0].id, result: {} }) + '\n');
    await ready;
    expect(channel.messages[1]?.method).toBe('initialized');
    return { client, channel };
  }

  // 超过原有 30 秒之后仍能收到同一个请求的回复，不重发请求。
  it('allows an explicit longer RPC deadline without changing the wire contract', async () => {
    const { client, channel } = await connected(120_000);
    const outcome = client.request('synthetic/slow', {}, z.number()).then(
      (value) => ({ value }),
      () => ({ value: null }),
    );
    await vi.advanceTimersByTimeAsync(30_001);
    expect(channel.kill).not.toHaveBeenCalled();
    const request = channel.messages.at(-1)!;
    expect(request.method).toBe('synthetic/slow');
    channel.output.write(JSON.stringify({ id: request.id, result: 7 }) + '\n');
    expect(await outcome).toEqual({ value: 7 });
    expect(vi.getTimerCount()).toBe(0);
  });

  // 没有显式配置的新旧调用方都保留原来的 30 秒等待上限。
  it('preserves the default thirty second deadline', async () => {
    const { client, channel } = await connected();
    const outcome = client.request('synthetic/unanswered', {}, z.unknown()).then(
      () => 'unexpected',
      () => 'disconnected',
    );
    await vi.advanceTimersByTimeAsync(30_001);
    expect(await outcome).toBe('disconnected');
    expect(channel.kill).toHaveBeenCalledOnce();
    expect(vi.getTimerCount()).toBe(0);
  });

  // 延长等待不能阻止所有者主动结束任务。
  it('still cancels a longer request immediately when the owner closes it', async () => {
    const { client, channel } = await connected(120_000);
    const outcome = client.request('synthetic/unanswered', {}, z.unknown()).catch(() => 'cancelled');
    client.close();
    expect(await outcome).toBe('cancelled');
    expect(channel.kill).toHaveBeenCalledOnce();
    expect(vi.getTimerCount()).toBe(0);
  });

  // 等待策略的修改不放开工具执行或交互审批。
  it('keeps interactive server requests disabled', async () => {
    const { channel } = await connected(120_000);
    channel.output.write(
      JSON.stringify({ id: 800, method: 'item/commandExecution/requestApproval', params: {} }) + '\n',
    );
    expect(channel.messages.at(-1)).toMatchObject({ id: 800, error: { code: -32601 } });
  });

  // 非法配置在启动前失败，避免生成无法终止的协议请求。
  it('rejects invalid deadlines before spawning any process', () => {
    for (const rpcTimeoutMs of [0, -1, Number.NaN, 300_001]) {
      expect(
        () => new PhotoCodexClient({ executable: 'synthetic', home: '/synthetic', cwd: '/synthetic', rpcTimeoutMs }),
      ).toThrow('Invalid Codex RPC timeout');
    }
    expect(spawn).not.toHaveBeenCalled();
  });
});
