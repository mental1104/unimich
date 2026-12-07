// 合成证据验证音轨与稀疏画面不能被解读成整片已核验。
import assert from "node:assert/strict";
import { test } from "node:test";
import {
  streamEvidence,
  visualSamplingEvidence,
} from "./probe-video-cleanup.mjs";

// 起止边缘也属于未观察间隔，不能只统计相邻帧。
test("Visual gaps include both edges and never claim continuous coverage", () => {
  assert.deepEqual(
    visualSamplingEvidence({
      durationMs: 10000,
      frames: [{ timestampMs: 1000 }, { timestampMs: 2000 }],
    }),
    {
      frames: 2,
      durationMs: 10000,
      maxUnobservedGapMs: 8000,
      firstFrameMs: 1000,
      lastFrameMs: 2000,
      continuousObservation: false,
    },
  );
});

// 重复帧不增加覆盖；片尾边界、缺时间和空清单必须拒绝。
test("Duplicate, missing and out-of-range timestamps do not overstate coverage", () => {
  assert.equal(
    visualSamplingEvidence({
      durationMs: 1000,
      frames: [{ timestampMs: 100 }, { timestampMs: 100 }],
    }).frames,
    1,
  );
  assert.equal(
    visualSamplingEvidence({
      durationMs: 1000,
      frames: [{ timestampMs: 1000 }],
    }),
    null,
  );
  assert.equal(
    visualSamplingEvidence({ durationMs: 1000, frames: [{}] }),
    null,
  );
  assert.equal(visualSamplingEvidence({ durationMs: 1000, frames: [] }), null);
});

// 存在音轨只意味着需要核验声音内容，不等于已经识别语音。
test("Audio track presence is separated from audio semantic review", () => {
  const video = {
    codec_type: "video",
    codec_name: "h264",
    width: 1920,
    height: 1080,
  };
  assert.equal(
    streamEvidence({ streams: [video] }).audioState,
    "no_audio_track",
  );
  assert.equal(
    streamEvidence({ streams: [video, { codec_type: "audio" }] }).audioState,
    "present_semantics_unchecked",
  );
  assert.throws(() => streamEvidence({}));
  assert.throws(() => streamEvidence({ streams: [{ codec_type: "audio" }] }));
});
