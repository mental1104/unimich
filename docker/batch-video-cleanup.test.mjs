// 合批输出必须对应同一行视频和真正展示的帧，不能因漏行或跨行而产生错误清理建议。
import assert from "node:assert/strict";
import { test } from "node:test";
import {
  assessBatchVerdicts,
  normalizeBatchSlots,
  mergeScreeningEvidence,
  selectedFrameIndices,
  assessVideoValue,
  batchFrameRect,
  validateSamplingSources,
} from "./batch-video-cleanup.mjs";

/** @param startMs 观察窗口的原片绝对起点。@returns 同一长片的完整来源和实际采样点。 */
function windowInput(startMs) {
  return {
    evidence: {
      id: "a",
      durationMs: 600000,
      contentSha1: "a".repeat(40),
      sourceRevision: "source",
      sourceStamp: "stamp",
      window: { startMs, endMs: startMs + 120000 },
      frames: [
        { timestampMs: startMs + 1000 },
        { timestampMs: startMs + 100000 },
      ],
    },
    selectedIndices: [0, 1],
  };
}

// 多窗口仍属于同一真实资产；相同内容的不同资产和重叠范围不能重复进入模型请求。
test("Distinct windows of one source are accepted while overlaps and content copies are rejected", () => {
  const first = windowInput(0).evidence,
    second = windowInput(120000).evidence;
  validateSamplingSources([first, second]);
  assert.throws(() =>
    validateSamplingSources([first, windowInput(60000).evidence]),
  );
  assert.throws(() => validateSamplingSources([first, { ...second, id: "b" }]));
  assert.throws(() =>
    validateSamplingSources([first, { ...second, sourceStamp: "changed" }]),
  );
  assert.throws(() =>
    validateSamplingSources([{ ...first, frames: [{ timestampMs: 120000 }] }]),
  );
});

// 十分钟视频内的两分钟窗口可以有剪辑用途，但结论必须局限于这个窗口。
test("Window assessments retain absolute evidence and do not classify the whole long video", () => {
  const source = windowInput(240000);
  const verdict = {
    ...valueVerdict(),
    evidence: [{ frameIndex: 0, description: "Synthetic visible use" }],
    usefulFrameIndices: [0],
  };
  const value = assessVideoValue(source, verdict);
  assert.equal(value.marker, "editing_candidate_possible");
  assert.equal(value.scope, "sampled_window");
  assert.deepEqual(value.window, { startMs: 240000, endMs: 360000 });
  assert.equal(value.deletionAllowed, false);
  source.evidence.frames[0].timestampMs = 0;
  assert.equal(assessVideoValue(source, verdict).marker, "needs_more_evidence");
});

/** @returns 同时支持生活记录与剪辑用途的合成评语；引用可见的第二个实际帧。 */
function valueVerdict() {
  return {
    recordingKind: "daily_record",
    editingPotential: "possible",
    cleanupConcern: "none_visible",
    confidence: 0.9,
    evidence: [{ frameIndex: 2, description: "Synthetic establishing shot" }],
    usefulFrameIndices: [2],
  };
}

// 生活记录与剪辑用途共存；抽帧没有发现用途也不能推定整条无价值。
test("Daily records can be editing candidates and absent evidence stays unresolved", () => {
  const verdict = valueVerdict();
  const result = assessVideoValue(input("a"), verdict);
  assert.equal(result.marker, "editing_candidate_possible");
  assert.equal(result.recordingKind, "daily_record");
  assert.equal(result.deletionAllowed, false);
  assert.equal(result.personalMeaningReviewed, false);
  assert.equal(
    assessVideoValue(input("a"), {
      ...verdict,
      editingPotential: "not_observed",
      usefulFrameIndices: [],
    }).marker,
    "editing_use_not_observed",
  );
  assert.equal(
    mergeScreeningEvidence("unreviewed", { disposition: result }).marker,
    "editing_candidate_possible",
  );
});

// 引用隐藏帧、未解释用途或单点误拍证据都不产生清理标记。
test("Value judgments require shown, explained frames and independent cleanup evidence", () => {
  const verdict = valueVerdict();
  assert.equal(
    assessVideoValue(input("a"), { ...verdict, usefulFrameIndices: [1] })
      .marker,
    "needs_more_evidence",
  );
  assert.equal(
    assessVideoValue(input("a"), { ...verdict, evidence: [{ frameIndex: 3 }] })
      .marker,
    "needs_more_evidence",
  );
  const accidental = {
    ...verdict,
    editingPotential: "not_observed",
    usefulFrameIndices: [],
    cleanupConcern: "suspected_accidental",
  };
  assert.equal(
    assessVideoValue(input("a"), accidental).cleanupMarker,
    "no_supported_cleanup_flag",
  );
  const supported = {
    ...accidental,
    evidence: [{ frameIndex: 0 }, { frameIndex: 5 }],
  };
  assert.equal(
    assessVideoValue(input("a"), supported).cleanupMarker,
    "suspected_accidental_visual_only",
  );
  assert.equal(
    assessVideoValue(input("a"), { ...supported, confidence: 0.7 })
      .cleanupMarker,
    "no_supported_cleanup_flag",
  );
  assert.equal(
    assessVideoValue(input("a"), {
      ...supported,
      editingPotential: "possible",
      usefulFrameIndices: [0],
    }).cleanupMarker,
    "no_supported_cleanup_flag",
  );
});

// 只裁掉工具清单中记录的边框；不凭黑边或画面颜色猜测真实素材边界。
test("Portrait cropping uses explicit content rectangles and rejects invalid bounds", () => {
  const evidence = {
    version: "video-cleanup-screen-v2",
    frames: Array.from({ length: 6 }, () => ({
      contentRect: { left: 84, top: 0, width: 216, height: 384 },
    })),
  };
  assert.deepEqual(batchFrameRect(evidence, 4), {
    left: 468,
    top: 412,
    width: 216,
    height: 384,
  });
  assert.throws(() => batchFrameRect(evidence, 6));
  evidence.frames[0].contentRect.width = 400;
  assert.throws(() => batchFrameRect(evidence, 0));
});

// 旧高分的来源由调用方校验。粗筛普通、证据不足或格式失败都不能覆盖既有剪辑线索。
test("Existing editing evidence survives coarse negative and missing results", () => {
  const ordinary = { disposition: { marker: "routine_recording" } };
  assert.equal(
    mergeScreeningEvidence("editing_candidate", ordinary, undefined).marker,
    "editing_candidate_existing_evidence",
  );
  assert.equal(
    mergeScreeningEvidence("editing_candidate", undefined, undefined).marker,
    "editing_candidate_existing_evidence",
  );
  assert.equal(
    mergeScreeningEvidence("unreviewed", ordinary, undefined).marker,
    "routine_recording_potential_unresolved",
  );
  const useful = { disposition: { marker: "editing_candidate" } };
  const combined = mergeScreeningEvidence(
    "low_priority_review",
    ordinary,
    useful,
  );
  assert.equal(combined.marker, "editing_candidate");
  assert.equal(combined.deletionAllowed, false);
  assert.equal(combined.audioReviewed, false);
  assert.equal(
    mergeScreeningEvidence("unreviewed", undefined, undefined).marker,
    "analysis_incomplete",
  );
});

// 固定槽位防止模型省略某条视频，或用重复行号覆盖另一条结果。
test("Fixed slots require every video and cannot replace source row numbers", () => {
  const a = input("a"),
    b = input("b");
  const { videoIndex, ...row } = verdict(0);
  assert.deepEqual(
    normalizeBatchSlots([a, b], { video1: row, video0: row }).videos.map(
      (value) => value.videoIndex,
    ),
    [0, 1],
  );
  assert.throws(() => normalizeBatchSlots([a, b], { video0: row }));
  assert.throws(() => normalizeBatchSlots([a], { video0: row, video1: row }));
  assert.throws(() =>
    normalizeBatchSlots([a], { video0: { ...row, videoIndex: 3 } }),
  );
});

/** @param id 合成的视频身份。@returns 一行六帧来源，只显示其中四帧。 */
function input(id) {
  return {
    evidence: { id, durationMs: 10000, frames: [{}, {}, {}, {}, {}, {}] },
    selectedIndices: [0, 2, 3, 5],
  };
}

/** @param videoIndex 模型对应的拼图行。@returns 有可见依据的剪辑候选。 */
function verdict(videoIndex) {
  return {
    videoIndex,
    category: "editing_material",
    confidence: 0.8,
    evidence: [{ frameIndex: 2, description: "Synthetic visible event" }],
    usefulFrameIndices: [2],
  };
}

// 五帧和六帧选择都保留首尾，不把单帧伪装成多个观察点。
test("Batch sampling keeps source frame indices and both edges", () => {
  assert.deepEqual(selectedFrameIndices(6), [0, 2, 3, 5]);
  assert.deepEqual(selectedFrameIndices(5), [0, 1, 3, 4]);
  assert.deepEqual(selectedFrameIndices(1), [0]);
  assert.deepEqual(selectedFrameIndices(6, "complement"), [0, 1, 4, 5]);
  assert.deepEqual(
    [
      ...new Set([
        ...selectedFrameIndices(6),
        ...selectedFrameIndices(6, "complement"),
      ]),
    ].sort(),
    [0, 1, 2, 3, 4, 5],
  );
  assert.throws(() => selectedFrameIndices(6, "unknown"));
  assert.throws(() => selectedFrameIndices(0));
});

// 模型返回顺序可以不同，结果身份必须仍然与原视频一致。
test("Reordered rows map to the exact original videos", () => {
  const rows = assessBatchVerdicts(
    [input("a"), input("b")],
    [verdict(1), verdict(0)],
  );
  assert.deepEqual(
    rows.map((row) => row.id),
    ["a", "b"],
  );
  assert.ok(
    rows.every(
      (row) =>
        row.disposition.marker === "editing_candidate" &&
        row.disposition.deletionAllowed === false,
    ),
  );
});

// 重行、漏行和越界行是契约错误，不能用其他行结果补齐。
test("Duplicate, missing and out-of-range rows are rejected", () => {
  assert.throws(() =>
    assessBatchVerdicts([input("a"), input("b")], [verdict(0), verdict(0)]),
  );
  assert.throws(() =>
    assessBatchVerdicts([input("a"), input("b")], [verdict(0)]),
  );
  assert.throws(() => assessBatchVerdicts([input("a")], [verdict(1)]));
});

// 省略的原帧不能作为实际观察依据；同帧重复描述也不能当两份误拍证据。
test("Unshown frames and duplicate evidence cannot justify accidental recording", () => {
  const hidden = { ...verdict(0), evidence: [{ frameIndex: 1 }] };
  assert.equal(
    assessBatchVerdicts([input("a")], [hidden])[0].disposition.marker,
    "needs_more_evidence",
  );
  const repeated = {
    ...verdict(0),
    category: "likely_accidental",
    confidence: 0.9,
    usefulFrameIndices: [],
    evidence: [{ frameIndex: 0 }, { frameIndex: 0 }],
  };
  assert.equal(
    assessBatchVerdicts([input("a")], [repeated])[0].disposition.marker,
    "needs_more_evidence",
  );
  const distinct = {
    ...repeated,
    evidence: [{ frameIndex: 0 }, { frameIndex: 5 }],
  };
  assert.deepEqual(
    assessBatchVerdicts([input("a")], [distinct])[0].disposition,
    {
      marker: "suspected_accidental_visual_only",
      deletionAllowed: false,
      audioReviewed: false,
    },
  );
});
