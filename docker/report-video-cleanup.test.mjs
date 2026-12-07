// 合成数据验证清理建议边界、源代次和物理文件证明，不使用真实媒体或数据库。
import assert from "node:assert/strict";
import { action5Origin } from "./report-video-cleanup.mjs";

// 型号证据优先；目录只算线索，文件名 DJI 前缀与 Action50 都不能冒充 ACTION 5。
test("ACTION 5 priority uses device evidence and keeps ambiguous sources separate", () => {
  assert.equal(
    action5Origin({
      cameraModel: "DJI OsmoAction5 Pro",
      path: "/media/clip.mp4",
    }),
    "device_model",
  );
  assert.equal(
    action5Origin({
      cameraModel: "Osmo Action 5 Pro",
      path: "/media/clip.mp4",
    }),
    "device_model",
  );
  assert.equal(
    action5Origin({ cameraModel: null, path: "/media/Video-Action5/clip.mp4" }),
    "directory_hint",
  );
  assert.equal(
    action5Origin({
      cameraModel: "Osmo Pocket 3",
      path: "/media/Action5/clip.mp4",
    }),
    "conflicting_directory_hint",
  );
  assert.equal(
    action5Origin({ cameraModel: null, path: "/media/DJI_001.MP4" }),
    "other",
  );
  assert.equal(
    action5Origin({
      cameraModel: "Action50",
      path: "/media/Action50/clip.mp4",
    }),
    "other",
  );
  assert.equal(
    action5Origin({ cameraModel: null, path: "/media/Action5_clip.mp4" }),
    "other",
  );
});
import { createHash } from "node:crypto";
import { link, mkdtemp, rm, writeFile } from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import { test } from "node:test";
import {
  classifyReview,
  csvCell,
  duplicateCandidates,
  validateInventory,
  verifyDuplicates,
} from "./report-video-cleanup.mjs";

/** @param changes 本测试要覆盖的字段。@returns 一份来源明确的合成视频目录。 */
function video(changes = {}) {
  return {
    id: "00000000-0000-0000-0000-000000000001",
    name: "synthetic.mp4",
    path: "/sample/a.mp4",
    durationMs: 3000,
    bytes: "10",
    contentSha1: "a".repeat(40),
    sourceRevision: "b".repeat(32),
    visibility: "timeline",
    favorite: false,
    liveCompanion: false,
    virtual: false,
    ...changes,
  };
}

/** @param current 当前合成目录。@param scores 各片段剪辑评分。@returns 来源指纹匹配的合成评审。 */
function review(current, scores = [2]) {
  const row = {
    provider: "test",
    modelId: "none",
    schemaVersion: 1,
    pipelineVersion: "media-ai-video-v2",
    promptVersion: "test",
    contentSha1: current.contentSha1,
  };
  row.sourceRevision = createHash("sha256")
    .update(
      JSON.stringify([
        current.sourceRevision,
        "video",
        "test:none",
        1,
        row.pipelineVersion,
        row.promptVersion,
      ]),
    )
    .digest("hex");
  row.result = {
    confidence: 0.9,
    recommendation: "low_priority",
    segments: scores.map((score, index) => ({
      index,
      editingValue: {
        score,
        reason: "Synthetic evidence",
        evidence: ["Frame"],
      },
      highlightFrameIndices: [index],
    })),
  };
  row.manifest = {
    segments: scores.map((score, index) => ({
      startMs: index * 1000,
      endMs: (index + 1) * 1000,
      frameIndices: [index],
    })),
    frames: scores.map((score, index) => ({ timestampMs: index * 1000 + 500 })),
  };
  return row;
}

test("Only fully observed low-score segments become low-priority review candidates", () => {
  const source = video();
  assert.equal(
    classifyReview(source, review(source, [1, 2])).bucket,
    "low_priority_review",
  );
  assert.equal(
    classifyReview(source, review(source, [2, 4])).bucket,
    "editing_candidate",
  );
  assert.equal(
    classifyReview(source, review(source, [null, 2])).bucket,
    "uncertain",
  );
  assert.equal(classifyReview(source, undefined).bucket, "unreviewed");
  const incomplete = review(source);
  incomplete.result.segments[0].editingValue.evidence = [];
  assert.equal(classifyReview(source, incomplete).bucket, "uncertain");
});

test("Preview source changes and stale content prevent reuse", () => {
  const source = video(),
    old = review(source);
  assert.equal(
    classifyReview(video({ sourceRevision: "c".repeat(32) }), old).bucket,
    "stale_review",
  );
  assert.equal(
    classifyReview(video({ contentSha1: "d".repeat(40) }), old).bucket,
    "stale_review",
  );
});

test("Favorites, Live Photo companions, hidden and virtual assets stay protected", () => {
  for (const change of [
    { favorite: true },
    { liveCompanion: true },
    { visibility: "hidden" },
    { virtual: true },
  ]) {
    const source = video(change);
    assert.equal(
      classifyReview(source, review(source)).bucket,
      "protected_recording",
    );
  }
});

test("A highlight at segment end is excluded", () => {
  const source = video(),
    result = review(source, [4]);
  result.manifest.frames[0].timestampMs = 1000;
  const selected = classifyReview(source, result);
  assert.equal(selected.bucket, "uncertain");
  assert.equal(selected.highlights.length, 0);
});

test("Repeated UUIDs and formula names cannot silently enter a report", () => {
  assert.throws(() => validateInventory([video(), video()]));
  assert.equal(csvCell('=HYPERLINK("example")'), '"\'=HYPERLINK(""example"")"');
  assert.equal(csvCell("ordinary"), '"ordinary"');
});

test("Same path references and virtual records are not extra physical copies", () => {
  assert.equal(
    duplicateCandidates([
      video(),
      video({ id: "00000000-0000-0000-0000-000000000002" }),
    ]).length,
    0,
  );
  assert.equal(
    duplicateCandidates([
      video(),
      video({ path: "/sample/b.mp4", virtual: true }),
    ]).length,
    0,
  );
});

test("Full bytes, hard links, false hashes and read budget are verified independently", async () => {
  const directory = await mkdtemp(
    path.join(os.tmpdir(), "video-cleanup-test-"),
  );
  try {
    const first = path.join(directory, "a"),
      second = path.join(directory, "b"),
      alias = path.join(directory, "link");
    const bytes = Buffer.from("synthetic-video");
    await writeFile(first, bytes);
    await writeFile(second, bytes);
    await link(first, alias);
    const digest = createHash("sha1").update(bytes).digest("hex");
    const one = video({
      path: first,
      bytes: String(bytes.length),
      contentSha1: digest,
    });
    const two = video({
      path: second,
      bytes: String(bytes.length),
      contentSha1: digest,
    });
    const full = await verifyDuplicates([[one, two]], BigInt(bytes.length * 2));
    assert.equal(full.groups[0].status, "verified_equal_bytes");
    assert.equal(full.bytesRead, BigInt(bytes.length * 2));
    const same = await verifyDuplicates(
      [[one, { ...two, path: alias }]],
      1000n,
    );
    assert.equal(same.groups[0].status, "same_physical_file");
    assert.equal(same.bytesRead, 0n);
    const budget = await verifyDuplicates([[one, two]], BigInt(bytes.length));
    assert.equal(budget.groups[0].status, "catalog_candidate");
    assert.equal(budget.bytesRead, 0n);
    const falseHash = await verifyDuplicates(
      [[{ ...one, contentSha1: "e".repeat(40) }, two]],
      1000n,
    );
    assert.equal(falseHash.groups[0].status, "hash_mismatch");
    const badSize = await verifyDuplicates(
      [[{ ...one, bytes: "999" }, two]],
      1000n,
    );
    assert.equal(badSize.groups[0].status, "needs_file_check");
  } finally {
    await rm(directory, { recursive: true, force: true });
  }
});
