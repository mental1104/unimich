// 对已有低剪辑价值候选做只读证据核对；只检查流信息，不识别语音、不把缺帧当作无价值。
import assert from "node:assert/strict";
import { execFile } from "node:child_process";
import { readFile, stat, writeFile } from "node:fs/promises";
import path from "node:path";
import { promisify } from "node:util";
import { pathToFileURL } from "node:url";
import { classifyReview, validateInventory } from "./report-video-cleanup.mjs";

const execute = promisify(execFile);

/**
 * @param manifest 已存帧清单。帧时间是播放器相对毫秒，不代表连续观察的时长。
 * @returns 实际采样点数和最大未观测间隔；格式不完整时返回空值。
 */
export function visualSamplingEvidence(manifest) {
  if (
    !Number.isInteger(manifest?.durationMs) ||
    manifest.durationMs <= 0 ||
    !Array.isArray(manifest.frames)
  )
    return null;
  const times = manifest.frames.map((frame) => frame?.timestampMs);
  if (
    !times.length ||
    !times.every(
      (time) =>
        Number.isInteger(time) && time >= 0 && time < manifest.durationMs,
    )
  )
    return null;
  const sorted = [...new Set(times)].sort((a, b) => a - b);
  const positions = [0, ...sorted, manifest.durationMs];
  const maxGapMs = positions
    .slice(1)
    .reduce(
      (largest, value, index) => Math.max(largest, value - positions[index]),
      0,
    );
  return {
    frames: sorted.length,
    durationMs: manifest.durationMs,
    maxUnobservedGapMs: maxGapMs,
    firstFrameMs: sorted[0],
    lastFrameMs: sorted.at(-1),
    continuousObservation: false,
  };
}

/**
 * @param metadata FFprobe 返回的流信息；轨道存在不能证明有语音或没有纪念价值。
 * @returns 是否存在音轨、音频语义是否待核验，以及视频尺寸。解码不可用不能推断为无声。
 */
export function streamEvidence(metadata) {
  assert.ok(Array.isArray(metadata.streams));
  const video = metadata.streams.find(
    (stream) => stream.codec_type === "video",
  );
  assert.ok(
    video && Number.isInteger(video.width) && Number.isInteger(video.height),
  );
  const audio = metadata.streams.filter(
    (stream) => stream.codec_type === "audio",
  );
  return {
    width: video.width,
    height: video.height,
    audioTracks: audio.length,
    audioState: audio.length ? "present_semantics_unchecked" : "no_audio_track",
    codec: video.codec_name ?? "unknown",
  };
}

/**
 * @param video 当前目录中的一份视频，只接受普通文件。
 * @returns 流元数据与本轮文件版本是否保持不变。错误由外层记录为需复核，不返回私人路径。
 */
async function probe(video) {
  const before = await stat(video.path, { bigint: true });
  assert.ok(before.isFile());
  const start = performance.now();
  const result = await execute(
    "ffprobe",
    [
      "-v",
      "error",
      "-show_entries",
      "stream=codec_type,codec_name,width,height:format=duration",
      "-of",
      "json",
      video.path,
    ],
    { encoding: "utf8", timeout: 12_000, maxBuffer: 100_000 },
  );
  const after = await stat(video.path, { bigint: true });
  assert.ok(
    before.dev === after.dev &&
      before.ino === after.ino &&
      before.size === after.size &&
      before.mtimeNs === after.mtimeNs &&
      before.ctimeNs === after.ctimeNs,
  );
  return {
    ...streamEvidence(JSON.parse(result.stdout)),
    elapsedMs: Math.round(performance.now() - start),
  };
}

/**
 * @param args 现行目录 NDJSON、既有评审 NDJSON、新输出 JSON 路径。
 * @returns 串行核对最多 64 条低剪辑价值候选并保存私有证据；不改写旧候选或原片。
 */
export async function main(args) {
  assert.equal(args.length, 3);
  const [inventoryFile, reviewFile, output] = args;
  const inventory = validateInventory(
    (await readFile(inventoryFile, "utf8")).trim().split("\n").map(JSON.parse),
  );
  const reviews = (await readFile(reviewFile, "utf8"))
    .trim()
    .split("\n")
    .map(JSON.parse);
  const byId = new Map(reviews.map((review) => [review.id, review]));
  const candidates = inventory.filter(
    (video) =>
      classifyReview(video, byId.get(video.id)).bucket ===
      "low_priority_review",
  );
  assert.ok(candidates.length <= 64);
  const rows = [];
  for (const video of candidates) {
    const visual = visualSamplingEvidence(byId.get(video.id).manifest);
    try {
      const media = await probe(video);
      rows.push({
        id: video.id,
        visual,
        media,
        reviewRequired: true,
        reasons: [
          "personal_context_unchecked",
          ...(media.audioTracks ? ["audio_semantics_unchecked"] : []),
          ...(visual === null
            ? ["invalid_visual_evidence"]
            : ["sparse_frames_only"]),
        ],
      });
    } catch {
      rows.push({
        id: video.id,
        visual,
        media: null,
        reviewRequired: true,
        reasons: ["media_probe_failed"],
      });
    }
  }
  const summary = {
    candidates: rows.length,
    probed: rows.filter((row) => row.media).length,
    probeFailed: rows.filter((row) => !row.media).length,
    withAudio: rows.filter((row) => row.media?.audioTracks > 0).length,
    noAudioTrack: rows.filter((row) => row.media?.audioTracks === 0).length,
    invalidVisualEvidence: rows.filter((row) => !row.visual).length,
    maximumUnobservedGapMs: rows.length
      ? Math.max(...rows.map((row) => row.visual?.maxUnobservedGapMs ?? 0))
      : null,
    automaticDeleteEligible: 0,
    modelCalls: 0,
  };
  await writeFile(
    output,
    JSON.stringify(
      { createdAt: new Date().toISOString(), summary, rows },
      null,
      2,
    ) + "\n",
    { mode: 0o600, flag: "wx" },
  );
  console.log(JSON.stringify(summary));
}

if (
  process.argv[1] &&
  import.meta.url === pathToFileURL(path.resolve(process.argv[1])).href
) {
  main(process.argv.slice(2)).catch(() => {
    console.error("Video cleanup evidence probe failed");
    process.exitCode = 1;
  });
}
