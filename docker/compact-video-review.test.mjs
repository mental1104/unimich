// 协议阶段与计量不能混淆：模型轮次开始前的失败、已尝试的调用和结果校验失败分别保留。
import assert from "node:assert/strict";
import { EventEmitter } from "node:events";
import { createRequire } from "node:module";
import { test } from "node:test";
import { compactReview } from "./screen-video-cleanup.mjs";
const require = createRequire(
  new URL("../server/db/history/package.json", import.meta.url),
);
const z = require("zod").default;

/** 无网络的协议通道，保留真实通知顺序与阶段，绝不创建实际模型任务。 */
class MemoryClient extends EventEmitter {
  /** @param behavior 本场景的失败或成功位置。 */
  constructor(behavior) {
    super();
    this.behavior = behavior;
    this.connectCalls = 0;
    this.turnCalls = 0;
    this.closeCalls = 0;
  }
  /** @returns 建连完成或本场景的固定失败；不隐式重试。 */
  async connect() {
    this.connectCalls++;
    if (this.behavior === "connect_fail")
      throw new Error("Synthetic connection failure");
  }
  /** @param method 实际 RPC 名称。@param params 当前请求参数。@param schema 响应校验格式。@returns 合成协议响应。 */
  async request(method, params, schema) {
    if (method === "thread/start") {
      if (this.behavior === "thread_fail")
        throw new Error("Synthetic thread failure");
      return schema.parse({
        thread: { id: "synthetic-thread" },
        model: "synthetic-model",
      });
    }
    if (method === "turn/start") {
      this.turnCalls++;
      // 通知在 turn/start 返回附近到达，客户端必须已经绑定当前线程监听器。
      queueMicrotask(() => {
        this.emit("notification", {
          method: "thread/tokenUsage/updated",
          params: {
            threadId: params.threadId,
            tokenUsage: { total: { inputTokens: 120, outputTokens: 9 } },
          },
        });
        this.emit("notification", {
          method: "item/completed",
          params: {
            threadId: params.threadId,
            item: {
              type: "agentMessage",
              text:
                this.behavior === "bad_result" ? "broken JSON" : '{"ok":true}',
            },
          },
        });
        this.emit("notification", {
          method: "turn/completed",
          params: {
            threadId: params.threadId,
            turn: {
              status: this.behavior === "turn_fail" ? "failed" : "completed",
            },
          },
        });
      });
    }
    return schema.parse({});
  }
  /** 记录所有权关闭；不影响其他测试通道。 */
  close() {
    this.closeCalls++;
  }
}

/** @returns 固定结果 Schema 和只读合成输入，没有真实照片、路径或凭据。 */
function request() {
  return {
    images: [],
    schema: z.strictObject({ ok: z.boolean() }),
    prompt: "Synthetic input",
    context: {},
    signal: AbortSignal.timeout(1000),
  };
}

// 开始模型轮次前的失败明确标记为尚未尝试，不因失败自动重发。
test("Setup failures identify the exact pre-turn stage without inference retries", async () => {
  for (const [behavior, phase] of [
    ["connect_fail", "connecting"],
    ["thread_fail", "thread_start"],
  ]) {
    const client = new MemoryClient(behavior);
    await assert.rejects(
      compactReview(client, "synthetic-model", request(), z),
      (error) => {
        assert.equal(error.failurePhase, phase);
        assert.equal(error.turnStartAttempted, false);
        return true;
      },
    );
    assert.equal(client.connectCalls, 1);
    assert.equal(client.turnCalls, 0);
  }
});

// 已收到计量后发生失败，不能把它清零；可能已经提交的模型任务绝不重发。
test("A failed model turn keeps known usage and stays distinct from preflight", async () => {
  const client = new MemoryClient("turn_fail");
  await assert.rejects(
    compactReview(client, "synthetic-model", request(), z),
    (error) => {
      assert.equal(error.turnStartAttempted, true);
      assert.equal(error.failurePhase, "turn_or_stream");
      assert.equal(error.inputTokens, 120);
      assert.equal(error.outputTokens, 9);
      return true;
    },
  );
  assert.equal(client.turnCalls, 1);
});

// 返回文本不合格时仍保留已确认的计量，不能伪装成未发出请求。
test("Invalid completed output retains its terminal phase and usage", async () => {
  const client = new MemoryClient("bad_result");
  await assert.rejects(
    compactReview(client, "synthetic-model", request(), z),
    (error) => {
      assert.equal(error.failurePhase, "result_validation");
      assert.equal(error.turnStartAttempted, true);
      assert.equal(error.inputTokens, 120);
      return true;
    },
  );
  assert.equal(client.turnCalls, 1);
});

// 成功返回仍走真实 Schema 校验，订阅与取消监听必须在结束后清理。
test("Successful compact review validates output and releases listeners", async () => {
  const client = new MemoryClient("success");
  const result = await compactReview(client, "synthetic-model", request(), z);
  assert.deepEqual(result, {
    result: { ok: true },
    inputTokens: 120,
    outputTokens: 9,
  });
  assert.equal(client.listenerCount("notification"), 0);
  assert.equal(client.listenerCount("disconnected"), 0);
  assert.equal(client.turnCalls, 1);
});

// 初始化尚未完成时取消，也必须结束等待，不能启动后续模型轮次。
test("Cancellation during connection closes the owner before any turn starts", async () => {
  const controller = new AbortController(),
    client = new MemoryClient("success");
  const { promise: started, resolve: markStarted } = Promise.withResolvers();
  /** 初始化保持待处理，所有者关闭时唤醒，模拟实际协议层的中断。 */
  client.connect = () =>
    new Promise((resolve, reject) => {
      client.close = () => reject(new Error("Synthetic startup cancelled"));
      markStarted();
    });
  const outcome = compactReview(
    client,
    "synthetic-model",
    { ...request(), signal: controller.signal },
    z,
  );
  await started;
  controller.abort();
  await assert.rejects(outcome, (error) => {
    assert.equal(error.failurePhase, "connecting");
    assert.equal(error.turnStartAttempted, false);
    return true;
  });
  assert.equal(client.turnCalls, 0);
});
