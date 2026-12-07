// 从同一后台的每分钟状态日志计算真实扫描速度。只输出阶段计数，不包含模型正文或资产键。
import assert from "node:assert/strict";
import { createInterface } from "node:readline";

const profiles = ["photo", "video", "group"];
const hour = 60 * 60 * 1000;

/**
 * @param input 带 Docker UTC 时间标记的单个工作进程日志流。
 * @returns 按时间排序、三个阶段都齐全的状态采样；排除不完整的头尾。
 */
async function collect(input) {
  const samples = [];
  let pending;
  const lines = createInterface({ input, crlfDelay: Infinity });
  for await (const line of lines) {
    const separator = line.indexOf(" ");
    if (separator < 0 || line[separator + 1] !== "{") continue;
    const at = Date.parse(line.slice(0, separator));
    if (!Number.isFinite(at)) continue;
    const row = JSON.parse(line.slice(separator + 1));
    if (
      !profiles.includes(row.profile) ||
      !Number.isInteger(row.scanned) ||
      !Number.isInteger(row.total)
    )
      continue;
    if (row.profile === "photo") pending = { at, rows: {} };
    if (!pending || at < pending.at || at - pending.at > 10_000) continue;
    pending.rows[row.profile] = row;
    if (profiles.every((profile) => pending.rows[profile])) {
      samples.push(pending);
      pending = undefined;
    }
  }
  return samples;
}

/**
 * @param first 窗口起点的真实记录。
 * @param last 窗口终点的真实记录，必须晚于起点。
 * @returns 按墙钟时间计算的游标与实际入库净增量。提前填充和正式扫描不能相互代替。
 */
function window(first, last) {
  const hours = (last.at - first.at) / hour;
  assert.ok(hours > 0);
  const phases = {};
  for (const profile of profiles) {
    const start = first.rows[profile];
    const end = last.rows[profile];
    const cursorGain = end.scanned - start.scanned;
    phases[profile] = {
      cursorGain,
      cursorPerHour: Math.round((cursorGain / hours) * 10) / 10,
      resultGain: "results" in end ? end.results - start.results : null,
      stillBeyondCursor: end.total - end.scanned,
      scopeGain: end.total - start.total,
    };
  }
  return {
    from: new Date(first.at).toISOString(),
    to: new Date(last.at).toISOString(),
    hours,
    phases,
  };
}

try {
  const samples = await collect(process.stdin);
  assert.ok(
    samples.length >= 120,
    "Expected at least two hours of worker progress",
  );
  const first = samples[0];
  const last = samples.at(-1);
  let maxGapSeconds = 0;
  let changed = 0;
  for (let index = 1; index < samples.length; index++) {
    const previous = samples[index - 1];
    const current = samples[index];
    const seconds = (current.at - previous.at) / 1000;
    assert.ok(
      seconds > 0 && seconds < 180,
      "Worker samples are out of order or have a large gap",
    );
    maxGapSeconds = Math.max(maxGapSeconds, seconds);
    assert.ok(
      profiles.every(
        (name) => current.rows[name].scanned >= previous.rows[name].scanned,
      ),
      "Checkpoint went backwards",
    );
    if (
      profiles.some(
        (name) => current.rows[name].scanned > previous.rows[name].scanned,
      )
    )
      changed++;
  }
  // 整体区间与两个半区间对照处理速度，避免把单次长视频或分组的等待外推至全库。
  const middle = samples.find(
    (sample) => sample.at >= (first.at + last.at) / 2,
  );
  console.log(
    JSON.stringify({
      observations: samples.length,
      maxSampleGapSeconds: Math.round(maxGapSeconds),
      checkpointsAdvancedInSamples: changed,
      overall: window(first, last),
      halves: [window(first, middle), window(middle, last)],
    }),
  );
} catch (error) {
  // JSON 解析异常可能包含日志正文。只允许输出本工具的固定断言文本。
  console.error(
    error?.code === "ERR_ASSERTION"
      ? error.message
      : "Could not read worker progress",
  );
  process.exitCode = 1;
}
