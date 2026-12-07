// 快筛只产生用途与复核标记，不能凭几个画面产生可删除结论。
import assert from "node:assert/strict";
import { test } from "node:test";
import {
  sparseFrameTargets,
  screenDisposition,
  frameContentRect,
  samplingWindow,
  videoTimeWindows,
} from "./screen-video-cleanup.mjs";

// 长片窗口连续且没有很短的尾巴，帧目标转换为原片的绝对时间并保持终点不含在内。
test("Long video windows cover the source once and keep absolute frame times inside bounds", () => {
  const durationMs = 240001;
  const windows = videoTimeWindows(durationMs);
  assert.equal(windows[0].startMs, 0);
  assert.equal(windows.at(-1).endMs, durationMs);
  assert.equal(
    windows.reduce((sum, window) => sum + window.endMs - window.startMs, 0),
    durationMs,
  );
  for (const [index, window] of windows.entries()) {
    if (index) assert.equal(window.startMs, windows[index - 1].endMs);
    assert.ok(
      window.endMs - window.startMs <= 120000 &&
        window.endMs - window.startMs >= 80000,
    );
    for (const target of sparseFrameTargets(window.endMs - window.startMs)) {
      const time = window.startMs + target;
      assert.ok(time >= window.startMs && time < window.endMs);
    }
  }
  assert.throws(() => samplingWindow(10000, { startMs: 0, endMs: 10001 }));
  assert.throws(() => samplingWindow(10000, { startMs: 5000, endMs: 5000 }));
  assert.throws(() => videoTimeWindows(10000, 0));
});

// 横竖屏都保留完整画面，方格内的位置可用于下一阶段安全移除人工填充。
test("Decoded image geometry preserves complete portrait and landscape frames", () => {
  assert.deepEqual(frameContentRect(216, 384), {
    left: 84,
    top: 0,
    width: 216,
    height: 384,
  });
  assert.deepEqual(frameContentRect(384, 216), {
    left: 0,
    top: 84,
    width: 384,
    height: 216,
  });
  assert.deepEqual(frameContentRect(100, 100), {
    left: 0,
    top: 0,
    width: 384,
    height: 384,
  });
  assert.throws(() => frameContentRect(0, 100));
});

// 极短片去重，常规片覆盖前后时间点；时长单位固定为毫秒。
test("Sparse seek targets stay inside the video window", () => {
  assert.deepEqual(sparseFrameTargets(1), [0]);
  assert.equal(sparseFrameTargets(10000).length, 6);
  assert.ok(
    sparseFrameTargets(10000).every((time) => time >= 0 && time < 10000),
  );
  assert.throws(() => sparseFrameTargets(0));
});

// 误拍需要多个有效画面引用，仍只给视觉疑似标记。
test("Accidental recording markers require supported references and never allow deletion", () => {
  const input = { durationMs: 10000, frames: [{}, {}], hasAudio: true };
  const verdict = {
    category: "likely_accidental",
    confidence: 0.9,
    usefulFrameIndices: [],
    evidence: [{ frameIndex: 0 }, { frameIndex: 1 }],
  };
  assert.deepEqual(screenDisposition(input, verdict), {
    marker: "suspected_accidental_visual_only",
    deletionAllowed: false,
    audioReviewed: false,
  });
  assert.equal(
    screenDisposition(input, { ...verdict, evidence: [{ frameIndex: 2 }] })
      .marker,
    "needs_more_evidence",
  );
  assert.equal(
    screenDisposition({ ...input, durationMs: 180001 }, verdict).marker,
    "needs_more_evidence",
  );
});

// 日常记录保持独立类别；高剪辑价值必须引用至少一个实际画面。
test("Routine records and useful sampled frames retain their distinct meanings", () => {
  const input = { durationMs: 2000, frames: [{}, {}] };
  const verdict = {
    confidence: 0.9,
    evidence: [{ frameIndex: 0 }],
    usefulFrameIndices: [],
  };
  assert.equal(
    screenDisposition(input, { ...verdict, category: "routine_record" }).marker,
    "routine_recording",
  );
  assert.equal(
    screenDisposition(input, { ...verdict, category: "editing_material" })
      .marker,
    "needs_more_evidence",
  );
  assert.equal(
    screenDisposition(input, {
      ...verdict,
      category: "editing_material",
      usefulFrameIndices: [1],
    }).marker,
    "editing_candidate",
  );
});
