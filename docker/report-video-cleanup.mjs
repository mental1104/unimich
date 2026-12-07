// 只读当前视频目录、旧评审与媒体，生成私人 CSV；不调用模型、不删除或写回 Immich。
import assert from "node:assert/strict";
import { createHash } from "node:crypto";
import { mkdir, open, readFile, stat, writeFile } from "node:fs/promises";
import path from "node:path";
import { pathToFileURL } from "node:url";

const uuid = /^[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}$/u;
const proofLabels = {
  catalog_candidate: "目录内容指纹与大小一致，待完整复核",
  verified_equal_bytes: "完整文件双哈希一致",
  needs_file_check: "文件读取、大小或版本需要复核",
  same_physical_file: "同一物理文件的重复引用",
  hash_mismatch: "文件内容不一致，禁止按重复处理",
};
const bucketLabels = {
  unreviewed: "尚未评审",
  stale_review: "来源已变化",
  invalid_evidence: "证据异常，需复核",
  uncertain: "画面证据不足",
  protected_recording: "先保护实况、收藏或备份关联",
  editing_candidate: "含高剪辑价值片段",
  ordinary_recording: "普通记录或混合价值",
  low_priority_review: "可优先复核低剪辑价值",
};

/**
 * @param video 视频目录行，设备型号可空；path 为已有来源路径，仅用于目录线索。
 * @returns ACTION 5 的型号证据、待核对目录线索、型号冲突或其他来源；DJI 文件名前缀本身无判定力。
 */
export function action5Origin(video) {
  const match = /(?:^|[^a-z]|osmo)action[ _-]*5(?:[ _-]*pro)?(?:$|[^a-z0-9])/iu;
  const model = video.cameraModel?.trim() ?? "";
  if (match.test(model)) return "device_model";
  const directories = path.dirname(video.path);
  if (match.test(directories))
    return model ? "conflicting_directory_hint" : "directory_hint";
  return "other";
}

/**
 * @param rows 完整视频目录；bytes 为十进制字符串，durationMs 为毫秒。
 * @returns 通过字段与唯一身份校验的原集合，任何不完整输入直接拒绝。
 */
export function validateInventory(rows) {
  const ids = new Set();
  for (const row of rows) {
    assert.ok(uuid.test(row.id) && !ids.has(row.id));
    ids.add(row.id);
    assert.ok(path.isAbsolute(row.path) && typeof row.name === "string");
    assert.ok(
      row.contentSha1 === null || /^[a-f0-9]{40}$/u.test(row.contentSha1),
    );
    assert.match(row.sourceRevision, /^[a-f0-9]{32}$/u);
    assert.ok(row.bytes === null || /^(0|[1-9][0-9]*)$/u.test(row.bytes));
    assert.ok(
      row.durationMs === null ||
        (Number.isInteger(row.durationMs) && row.durationMs >= 0),
    );
    assert.ok(["timeline", "archive", "hidden"].includes(row.visibility));
    assert.ok(
      [row.favorite, row.liveCompanion, row.virtual].every(
        (value) => typeof value === "boolean",
      ),
    );
  }
  return rows;
}

/**
 * @param videos 已校验的视频目录。
 * @returns 可信内容指纹相同、至少有两条独立路径的物理候选；不把逻辑备份当额外文件。
 */
export function duplicateCandidates(videos) {
  const groups = new Map();
  for (const video of videos) {
    if (!video.contentSha1 || video.virtual) continue;
    const group = groups.get(video.contentSha1) ?? [];
    group.push(video);
    groups.set(video.contentSha1, group);
  }
  return [...groups.values()].filter(
    (members) => new Set(members.map((row) => row.path)).size > 1,
  );
}

/**
 * 复用既有评审，不将低分片段推断成整片无价值，也不假称听过音频。
 * @param video 当前视频目录。
 * @param review 同一资产的已存评审，源代次不匹配时拒绝沿用。
 * @returns 证据分流和实际片段时间。结果始终只是人工清理的优先顺序。
 */
export function classifyReview(video, review) {
  const base = {
    bucket: "unreviewed",
    lowSegments: [],
    highlights: [],
    reason: "没有可复用评审",
  };
  if (!review) return base;
  const expected = createHash("sha256")
    .update(
      JSON.stringify([
        video.sourceRevision,
        "video",
        review.provider + ":" + review.modelId,
        review.schemaVersion,
        review.pipelineVersion,
        review.promptVersion,
      ]),
    )
    .digest("hex");
  if (
    !video.contentSha1 ||
    video.contentSha1 !== review.contentSha1 ||
    review.sourceRevision !== expected ||
    review.pipelineVersion !== "media-ai-video-v2"
  ) {
    return {
      ...base,
      bucket: "stale_review",
      reason: "原片、预览或契约来源不符，需复核",
    };
  }
  const result = review.result,
    manifest = review.manifest;
  if (
    !Array.isArray(result?.segments) ||
    !Array.isArray(manifest?.segments) ||
    !Array.isArray(manifest?.frames) ||
    !result.segments.length ||
    result.segments.length !== manifest.segments.length
  ) {
    return { ...base, bucket: "invalid_evidence", reason: "片段清单不完整" };
  }
  const lowSegments = [],
    highlights = [];
  let fullyScored = true;
  for (let index = 0; index < result.segments.length; index++) {
    const decision = result.segments[index],
      span = manifest.segments[index],
      dimension = decision.editingValue;
    const valid =
      span &&
      decision.index === index &&
      Number.isInteger(span.startMs) &&
      Number.isInteger(span.endMs) &&
      span.startMs >= 0 &&
      span.endMs > span.startMs &&
      Array.isArray(span.frameIndices) &&
      span.frameIndices.length > 0 &&
      span.frameIndices.every(
        (i) =>
          Number.isInteger(i) &&
          i >= 0 &&
          manifest.frames[i] &&
          Number.isInteger(manifest.frames[i].timestampMs) &&
          manifest.frames[i].timestampMs >= span.startMs &&
          manifest.frames[i].timestampMs < span.endMs,
      ) &&
      Number.isInteger(dimension?.score) &&
      dimension.score >= 1 &&
      dimension.score <= 5 &&
      Array.isArray(dimension.evidence) &&
      dimension.evidence.length > 0;
    if (!valid) {
      fullyScored = false;
      continue;
    }
    const segment = {
      index,
      startMs: span.startMs,
      endMs: span.endMs,
      score: dimension.score,
      reason: dimension.reason,
      evidence: dimension.evidence,
    };
    if (dimension.score <= 2) lowSegments.push(segment);
    const references = Array.isArray(decision.highlightFrameIndices)
      ? decision.highlightFrameIndices
      : [];
    const times = references
      .filter((i) => span.frameIndices.includes(i))
      .map((i) => manifest.frames[i].timestampMs)
      .filter((time) => time >= span.startMs && time < span.endMs);
    if (dimension.score >= 4) highlights.push({ ...segment, times });
  }
  let bucket = highlights.length ? "editing_candidate" : "ordinary_recording";
  let reason = highlights.length
    ? "至少一段已有较高剪辑分"
    : "普通记录或混合评价，不能据此清理";
  if (
    !highlights.length &&
    fullyScored &&
    lowSegments.length === result.segments.length &&
    result.recommendation === "low_priority" &&
    result.confidence >= 0.7
  ) {
    bucket = "low_priority_review";
    reason = "已采样片段均低分且整体低优先级，仅建议优先人工复核";
  } else if (!highlights.length && !fullyScored) {
    bucket = "uncertain";
    reason = "部分片段证据不足";
  }
  if (
    video.favorite ||
    video.liveCompanion ||
    video.visibility === "hidden" ||
    video.virtual
  ) {
    bucket = "protected_recording";
    reason = "收藏、实况配套、隐藏或逻辑备份，先保护关联";
  }
  return { bucket, lowSegments, highlights, reason };
}

/**
 * @param file 已记录真实设备、inode、字节数和纳秒修改时间的普通文件。
 * @returns 完整 SHA-1 与 SHA-256。读取前后变化则拒绝，固定读取长度防止超出预算。
 */
async function hashFile(file) {
  const handle = await open(file.path, "r");
  try {
    const before = await handle.stat({ bigint: true });
    assert.ok(
      before.isFile() &&
        before.size === file.size &&
        before.dev === file.dev &&
        before.ino === file.ino &&
        before.mtimeNs === file.mtimeNs,
    );
    const content = createHash("sha1"),
      strong = createHash("sha256");
    let bytes = 0n;
    if (before.size > 0n)
      for await (const chunk of handle.createReadStream({
        autoClose: false,
        start: 0,
        end: Number(before.size - 1n),
      })) {
        content.update(chunk);
        strong.update(chunk);
        bytes += BigInt(chunk.length);
      }
    const after = await handle.stat({ bigint: true });
    assert.ok(
      bytes === before.size &&
        after.size === before.size &&
        after.mtimeNs === before.mtimeNs &&
        after.ctimeNs === before.ctimeNs,
    );
    return { sha1: content.digest("hex"), sha256: strong.digest("hex") };
  } finally {
    await handle.close();
  }
}

/**
 * @param groups 目录内容指纹相同的候选组。
 * @param budget 完整哈希的总读取预算，单位字节；按小文件优先串行复核。
 * @returns 每组物理身份及证明状态，硬链接、不可读和哈希不符单列，绝不提供删除动作。
 */
export async function verifyDuplicates(groups, budget) {
  const staged = [];
  for (const members of groups) {
    const physical = new Map();
    let unreadable = 0,
      sizeMismatch = false;
    for (const member of members) {
      try {
        const info = await stat(member.path, { bigint: true });
        assert.ok(info.isFile());
        if (member.bytes !== null && BigInt(member.bytes) !== info.size)
          sizeMismatch = true;
        physical.set(String(info.dev) + ":" + info.ino, {
          path: member.path,
          size: info.size,
          dev: info.dev,
          ino: info.ino,
          mtimeNs: info.mtimeNs,
          nlink: info.nlink,
        });
      } catch {
        unreadable++;
      }
    }
    const files = [...physical.values()];
    staged.push({
      members,
      files,
      unreadable,
      sizeMismatch,
      sizesAgree: new Set(files.map((file) => String(file.size))).size === 1,
      hashCost: files.reduce((sum, file) => sum + file.size, 0n),
      status: "catalog_candidate",
    });
  }
  let bytesRead = 0n;
  for (const group of [...staged].sort((a, b) =>
    a.hashCost < b.hashCost ? -1 : a.hashCost > b.hashCost ? 1 : 0,
  )) {
    if (group.unreadable || group.sizeMismatch || !group.sizesAgree) {
      group.status = "needs_file_check";
      continue;
    }
    if (group.files.length < 2) {
      group.status = "same_physical_file";
      continue;
    }
    if (group.hashCost > budget - bytesRead) continue;
    try {
      const hashes = [];
      for (const file of group.files) {
        // 提前占用完整读取预算，异常也不能把已经发生的 I/O 算作零或无限重试。
        bytesRead += file.size;
        hashes.push(await hashFile(file));
      }
      group.status = hashes.every(
        (hash) =>
          hash.sha1 === group.members[0].contentSha1 &&
          hash.sha256 === hashes[0].sha256,
      )
        ? "verified_equal_bytes"
        : "hash_mismatch";
    } catch {
      group.status = "needs_file_check";
    }
  }
  return { groups: staged, bytesRead };
}

/** @param value CSV 单元格。@returns 已转义文本，避免私有文件名被表格当作公式。 */
export function csvCell(value) {
  const text = String(value ?? "");
  return (
    '"' +
    (/^\s*[=+@-]/u.test(text) ? "'" : "") +
    text.replaceAll('"', '""') +
    '"'
  );
}

/** @param file 私有 NDJSON 文件。@returns 解析的条目，错误不回显媒体内容。 */
async function readRows(file) {
  return (await readFile(file, "utf8"))
    .split(/\r?\n/u)
    .filter(Boolean)
    .map((line) => JSON.parse(line));
}

/**
 * @param args 目录 NDJSON、评审 NDJSON、新输出目录、可选哈希预算（默认 512 MiB）。
 * @returns 写入三份私有文件并输出聚合计数；既有报告不覆盖，失败返回非零。
 */
export async function main(args) {
  assert.ok(args.length === 3 || args.length === 4);
  const [source, previous, output, limit = "536870912"] = args;
  assert.match(limit, /^(0|[1-9][0-9]*)$/u);
  const budget = BigInt(limit);
  assert.ok(budget <= 4n * 1024n ** 3n);
  const videos = validateInventory(await readRows(source)),
    reviews = await readRows(previous);
  const byId = new Map();
  for (const row of reviews) {
    assert.ok(uuid.test(row.id) && !byId.has(row.id));
    byId.set(row.id, row);
  }
  const buckets = {};
  const classified = videos.map((video) => {
    const decision = classifyReview(video, byId.get(video.id));
    buckets[decision.bucket] = (buckets[decision.bucket] ?? 0) + 1;
    return { ...video, ...decision };
  });
  const verified = await verifyDuplicates(duplicateCandidates(videos), budget);
  const duplicateRows = [],
    groupRows = [],
    states = {};
  let upperBytes = 0n,
    verifiedUpperBytes = 0n,
    protectedGroups = 0;
  for (const [index, group] of verified.groups.entries()) {
    states[group.status] = (states[group.status] ?? 0) + 1;
    const protectedGroup = group.members.some(
      (row) => row.liveCompanion || row.favorite || row.visibility === "hidden",
    );
    if (protectedGroup) protectedGroups++;
    const extra =
      !group.unreadable &&
      !group.sizeMismatch &&
      group.sizesAgree &&
      group.files.length > 1
        ? group.files[0].size * BigInt(group.files.length - 1)
        : 0n;
    upperBytes += extra;
    if (group.status === "verified_equal_bytes") verifiedUpperBytes += extra;
    groupRows.push([
      "D" + String(index + 1).padStart(5, "0"),
      proofLabels[group.status],
      protectedGroup ? "先保护实况或收藏关联" : "优先检查副本",
      group.members.length,
      group.files.length,
      String(extra),
      group.members.map((member) => member.name).join("\n"),
      group.members
        .map((member) => "https://immich.mental1104.xyz/photos/" + member.id)
        .join("\n"),
    ]);
    for (const member of group.members)
      duplicateRows.push([
        "D" + String(index + 1).padStart(5, "0"),
        proofLabels[group.status],
        protectedGroup ? "先保护实况或收藏关联" : "优先检查副本",
        member.name,
        member.id,
        "https://immich.mental1104.xyz/photos/" + member.id,
        member.path,
        member.bytes,
        group.files.length,
        String(extra),
        member.liveCompanion,
        member.favorite,
      ]);
  }
  const reviewRows = classified
    .filter((row) => byId.has(row.id))
    .map((row) => [
      bucketLabels[row.bucket],
      row.name,
      row.id,
      "https://immich.mental1104.xyz/photos/" + row.id,
      row.durationMs,
      row.reason,
      byId.get(row.id).result?.summary ?? "",
      JSON.stringify(row.lowSegments),
      JSON.stringify(row.highlights),
      row.liveCompanion,
      row.favorite,
    ]);
  const summary = {
    createdAt: new Date().toISOString(),
    videos: videos.length,
    standaloneVisible: videos.filter(
      (row) => !row.liveCompanion && row.visibility !== "hidden",
    ).length,
    liveCompanions: videos.filter((row) => row.liveCompanion).length,
    reviewedOnCurrentAssets: reviewRows.length,
    buckets,
    duplicateGroups: verified.groups.length,
    duplicateStates: states,
    protectedDuplicateGroups: protectedGroups,
    duplicateUpperBytes: String(upperBytes),
    verifiedDuplicateUpperBytes: String(verifiedUpperBytes),
    hashReadBudget: String(budget),
    hashBytesRead: String(verified.bytesRead),
    modelCalls: 0,
    limits: [
      "Sparse frames cannot prove absence of meaningful moments or audio",
      "No automatic deletion",
      "Bytes are upper estimates, not guaranteed reclaimed storage",
      "A low-priority segment does not condemn a whole video",
    ],
  };
  await mkdir(output, { recursive: true, mode: 0o700 });
  /** @param name 新 CSV 文件名。@param headers 列名。@param rows 私有数据行。 */
  const writeCsv = async (name, headers, rows) =>
    writeFile(
      path.join(output, name),
      "\uFEFF" +
        [headers, ...rows]
          .map((row) => row.map(csvCell).join(","))
          .join("\r\n") +
        "\r\n",
      { mode: 0o600, flag: "wx" },
    );
  // 组表每组只列一次冗余大小，成员表的重复展示不能相加当作可回收容量。
  groupRows.sort((a, b) => Number(BigInt(b[5]) - BigInt(a[5])));
  await writeCsv(
    "重复组汇总.csv",
    [
      "组号",
      "核验状态",
      "处理提示",
      "资产记录数",
      "独立物理文件数",
      "冗余字节上限",
      "成员文件名",
      "在 Immich 打开各成员",
    ],
    groupRows,
  );
  await writeCsv(
    "重复视频候选.csv",
    [
      "组号",
      "核验状态",
      "处理提示",
      "文件名",
      "Immich ID",
      "打开视频",
      "原片路径",
      "目录字节",
      "独立物理文件数",
      "本组冗余字节上限",
      "实况配套",
      "收藏",
    ],
    duplicateRows,
  );
  await writeCsv(
    "已评审视频分流.csv",
    [
      "分类",
      "文件名",
      "Immich ID",
      "打开视频",
      "时长毫秒",
      "分流原因",
      "原评审摘要",
      "低分片段",
      "剪辑候选片段",
      "实况配套",
      "收藏",
    ],
    reviewRows,
  );
  await writeCsv(
    "优先复核低价值视频.csv",
    [
      "分类",
      "文件名",
      "Immich ID",
      "打开视频",
      "时长毫秒",
      "分流原因",
      "原评审摘要",
      "低分片段",
      "剪辑候选片段",
      "实况配套",
      "收藏",
    ],
    reviewRows.filter((row) => row[0] === bucketLabels.low_priority_review),
  );
  await writeFile(
    path.join(output, "summary.json"),
    JSON.stringify(summary, null, 2) + "\n",
    { mode: 0o600, flag: "wx" },
  );
  console.log(JSON.stringify(summary));
}

if (
  process.argv[1] &&
  import.meta.url === pathToFileURL(path.resolve(process.argv[1])).href
) {
  main(process.argv.slice(2)).catch(() => {
    console.error("Video cleanup report did not finish safely");
    process.exitCode = 1;
  });
}
