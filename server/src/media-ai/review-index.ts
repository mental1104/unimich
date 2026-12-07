import { randomUUID } from 'node:crypto';
import { lstat } from 'node:fs/promises';
import path from 'node:path';
import { DatabaseSync, type SQLInputValue } from 'node:sqlite';
import { pathToFileURL } from 'node:url';
import z from 'zod';
import { groupKinds, photoReview } from 'src/media-ai/contract.js';

/** 离线验收索引覆盖照片、视频和关系，单次浏览不读取全库正文。 */
export const reviewIndexProfiles = z.enum(['photo', 'video', 'group']);
export type ReviewIndexProfile = z.infer<typeof reviewIndexProfiles>;

const metadata = z.object({ ownerId: z.uuid(), capturedAt: z.iso.datetime({ offset: true }), revision: z.uuid() });
const version = 3;
const scoreFields = ['technical', 'aesthetic', 'keeper'] as const;
const score = z.number().int().min(1).max(5).nullable();
/** 照片可选的排序维度；未指定维度时保留按评审时间排序。 */
export const reviewIndexSort = z.enum(scoreFields);
type ReviewIndexSort = z.infer<typeof reviewIndexSort>;
/** 视频筛选只索引能从已保存的片段和实测帧时间核实的精彩时刻。 */
export const reviewIndexVideoFilter = z.enum(['video_highlights', 'video_edit_worthy']);
const frameNumber = z.number().int().nonnegative();
const videoWindow = z.object({ startMs: frameNumber, endMs: frameNumber, frameIndices: z.array(frameNumber) });
const videoHighlight = z.object({
  index: frameNumber,
  editingValue: z.object({ score }).optional(),
  highlightFrameIndices: z.array(frameNumber),
});
const videoInputs = z.object({ segments: z.array(z.unknown()), frames: z.array(z.unknown()) });
const videoTimestamp = z.object({ timestampMs: frameNumber });
const genre = photoReview.shape.genres.element;
const mediaIndexRow = z.looseObject({
  kind: z.literal('review'),
  profile: z.enum(['photo', 'video']),
  id: z.uuid(),
  analyzedAt: metadata.shape.capturedAt,
  summary: z.string().max(1500),
  technicalScore: score,
  aestheticScore: score,
  keeperScore: score,
  result: z.looseObject({ genres: z.array(genre).optional(), focus: z.object({ score }).optional() }),
});
const groupIndexRow = z.looseObject({
  kind: z.literal('group'),
  id: z.uuid(),
  relation: z.enum(groupKinds),
  updatedAt: metadata.shape.capturedAt,
  accepted: z.boolean(),
  activeMembers: z.number().int().min(2),
  members: z.array(z.looseObject({ id: z.uuid() })).min(2),
});
/** 过滤键只接受预定义的照片、视频或关系条件。 */
export const reviewIndexFilter = z.union([
  genre,
  z.enum(['soft_focus', 'unrated_focus']),
  z.enum(groupKinds),
  reviewIndexVideoFilter,
]);
type ReviewIndexFilter = z.infer<typeof reviewIndexFilter>;

/**
为一条视频投影有证据的筛选标签。旧评审仍可读；缺失或越界的精彩帧不参与筛选。
@param segments 已保存的逐段评审，可能来自旧的导出。
@param inputManifest 实际发给模型的片段与帧时间，无需私有哈希或媒体路径。
@returns 按整个视频去重的筛选键。高剪辑价值与精彩帧必须来自同一个片段。
*/
function videoFacets(segments: unknown, inputManifest: unknown): ReviewIndexFilter[] {
  const input = videoInputs.safeParse(inputManifest).data;
  if (!input || !Array.isArray(segments)) return [];
  const tags = new Set<ReviewIndexFilter>();
  for (const [index, raw] of segments.entries()) {
    const review = videoHighlight.safeParse(raw).data;
    const window = videoWindow.safeParse(input.segments[index]).data;
    if (!window || review?.index !== index) continue;
    for (const frame of review.highlightFrameIndices) {
      if (!window.frameIndices.includes(frame)) continue;
      const timestamp = videoTimestamp.safeParse(input.frames[frame]).data?.timestampMs;
      if (timestamp === undefined || timestamp < window.startMs || timestamp >= window.endMs) continue;
      tags.add('video_highlights');
      if ((review.editingValue?.score ?? 0) >= 4) tags.add('video_edit_worthy');
      break;
    }
  }
  return [...tags];
}

/** 每页只携带列表列，段落、画面清单和成员详情由详情接口读取。 */
export interface ReviewIndexRow {
  seq: number;
  id: string;
  at: string;
  summary: string | null;
  technical: number | null;
  aesthetic: number | null;
  keeper: number | null;
  relation: string | null;
  accepted: number | null;
  members: number | null;
}

/**
写入从 PostgreSQL 只读事务导出的验收记录。索引是可重建副本，不写评审库或原片。
@param db 工具独占的新 SQLite 文件；发布前保持在私有临时目录。
@param snapshot 包含同一所有者和导出时间的快照头。
@param rows 调用方流式读取的条目，按导出时间及 UUID 从旧到新排序。
@returns 各类型实际写入行数；无效或重复条目使构建失败。
*/
export async function writeReviewIndex(
  db: DatabaseSync,
  snapshot: Omit<z.infer<typeof metadata>, 'revision'>,
  rows: AsyncIterable<unknown> | Iterable<unknown>,
) {
  const { ownerId, capturedAt, revision } = metadata.parse({ ...snapshot, revision: randomUUID() });
  db.exec(`
    PRAGMA user_version = ${version};
    BEGIN;
    CREATE TABLE metadata (ownerId TEXT NOT NULL, capturedAt TEXT NOT NULL, revision TEXT NOT NULL) STRICT;
    CREATE TABLE entry (
      seq INTEGER PRIMARY KEY, profile TEXT NOT NULL, id TEXT NOT NULL, at TEXT NOT NULL,
      summary TEXT, technical INTEGER, aesthetic INTEGER, keeper INTEGER, relation TEXT, accepted INTEGER,
      members INTEGER, body TEXT NOT NULL, UNIQUE(profile, id)
    ) STRICT;
    CREATE TABLE facet (profile TEXT NOT NULL, tag TEXT NOT NULL, seq INTEGER NOT NULL,
      PRIMARY KEY (profile, tag, seq)) WITHOUT ROWID, STRICT;
    CREATE TABLE photo_score (metric INTEGER NOT NULL, tag TEXT NOT NULL, value INTEGER NOT NULL, seq INTEGER NOT NULL,
      PRIMARY KEY (metric, tag, value, seq)) WITHOUT ROWID, STRICT;
    CREATE INDEX entry_recent ON entry(profile, seq);
  `);
  db.prepare('INSERT INTO metadata VALUES (?, ?, ?)').run(ownerId, capturedAt, revision);
  const insert = db.prepare('INSERT INTO entry VALUES (NULL, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?) RETURNING seq');
  const addFacet = db.prepare('INSERT INTO facet VALUES (?, ?, ?)');
  const addScore = db.prepare('INSERT INTO photo_score VALUES (?, ?, ?, ?)');
  const counts = { photo: 0, video: 0, group: 0 };
  for await (const raw of rows) {
    const group = groupIndexRow.safeParse(raw).data;
    if (group) {
      if (group.activeMembers !== group.members.length) throw new Error('Invalid review member count');
      const { seq } = insert.get(
        'group',
        group.id,
        group.updatedAt,
        null,
        null,
        null,
        null,
        group.relation,
        Number(group.accepted),
        group.activeMembers,
        JSON.stringify(raw),
      )!;
      addFacet.run('group', group.relation, seq);
      counts.group++;
      continue;
    }
    const media = mediaIndexRow.parse(raw);
    const { seq } = insert.get(
      media.profile,
      media.id,
      media.analyzedAt,
      media.summary,
      media.technicalScore,
      media.aestheticScore,
      media.keeperScore,
      null,
      null,
      null,
      JSON.stringify(raw),
    )!;
    const tags: ReviewIndexFilter[] =
      media.profile === 'photo'
        ? [...(media.result.genres ?? [])]
        : videoFacets(media.result.segments, media.inputManifest);
    const focus = media.result.focus?.score;
    if (media.profile === 'photo' && focus === null) tags.push('unrated_focus');
    if (media.profile === 'photo' && focus !== null && focus !== undefined && focus <= 2) tags.push('soft_focus');
    const distinctTags = new Set(tags);
    for (const tag of distinctTags) addFacet.run(media.profile, tag, seq);
    if (media.profile === 'photo') {
      // 各筛选标签与未筛选列表共用一个位置索引；零只用于让空分排在末尾。
      const scores = [media.technicalScore, media.aestheticScore, media.keeperScore];
      for (const [metric, value] of scores.entries()) {
        for (const tag of ['', ...distinctTags]) addScore.run(metric, tag, value ?? 0, seq);
      }
    }
    counts[media.profile]++;
  }
  db.exec('COMMIT;');
  return counts;
}

/**
一个请求只读取一个账号的只读索引；未知版本、缺失、符号链接或账号不符时视为不可用。
@param root Immich 已经配置的私有只读快照挂载目录。
@param id 由会话提供、经过 UUID 校验的账号标识。
@param read 在同步连接打开期间执行的有界查询，同时传入索引支持的排序和筛选。
@returns 读取的结果，或空值表示没有有效索引。
*/
export async function withReviewIndex<T>(
  root: string,
  id: string,
  read: (
    db: DatabaseSync,
    snapshot: z.infer<typeof metadata>,
    features: { canRank: boolean; canFilterVideo: boolean },
  ) => T,
): Promise<T | undefined> {
  const filename = path.join(root, `${id}.review.sqlite`);
  const file = await lstat(filename).catch(() => null);
  if (!file?.isFile() || file.size === 0) return;
  let db: DatabaseSync | undefined;
  try {
    let snapshot: z.infer<typeof metadata> | undefined;
    let fileVersion: number;
    try {
      // 发布者仅能原子更换文件。即使发生替换，也必须从实际打开的文件再次验证账号。
      const url = pathToFileURL(filename);
      url.searchParams.set('immutable', '1');
      db = new DatabaseSync(url, { readOnly: true });
      db.exec('PRAGMA trusted_schema=OFF');
      const openedVersion = db.prepare('PRAGMA user_version').get()?.user_version;
      if (openedVersion !== 1 && openedVersion !== 2 && openedVersion !== version) return;
      fileVersion = openedVersion;
      snapshot = metadata.safeParse(
        db.prepare('SELECT ownerId, capturedAt, revision FROM metadata LIMIT 1').get(),
      ).data;
    } catch {
      // 残缺或版本不符的文件不应影响现有验收页，也不返回底层文件信息。
      return;
    }
    if (snapshot?.ownerId !== id) return;
    return read(db, snapshot, { canRank: fileVersion >= 2, canFilterVideo: fileVersion >= 3 });
  } finally {
    db?.close();
  }
}

/**
以索引位置向前续页，题材或关系筛选也走位置索引，不装载未请求的正文。
@param db 当前账号索引连接。
@param profile 请求的条目种类。
@param before 上一页游标，未设置时取最新。
@param limit 单页最多的条目数，调用方限制在 1 至 50。
@param filter 可选的精确题材、对焦或关系标签。
@param sort 启用了分数索引时可指定的照片排序维度；同分按原评审顺序。
@returns 列表及下一页位置；没有下一页时游标为空。
*/
export function pageReviewIndex(
  db: DatabaseSync,
  profile: ReviewIndexProfile,
  before: number | undefined,
  limit: number,
  filter?: ReviewIndexFilter,
  sort?: ReviewIndexSort,
) {
  const fields = 'e.seq, e.id, e.at, e.summary, e.technical, e.aesthetic, e.keeper, e.relation, e.accepted, e.members';
  const bound = before ?? Number.MAX_SAFE_INTEGER;
  let query: string;
  let params: SQLInputValue[];
  if (sort) {
    const metric = scoreFields.indexOf(sort);
    const previous =
      before === undefined
        ? undefined
        : db
            .prepare(
              `SELECT coalesce(CASE ? WHEN 0 THEN technical WHEN 1 THEN aesthetic ELSE keeper END, 0) AS value
         FROM entry WHERE profile = 'photo' AND seq = ?`,
            )
            .get(metric, before);
    if (before !== undefined && typeof previous?.value !== 'number') return { items: [], nextBefore: null };
    // 从上一页序号查回分数，让游标同时跨分数段和同分照片，且每页只读取索引前缀。
    query = `SELECT ${fields} FROM photo_score s CROSS JOIN entry e ON e.seq = s.seq
       WHERE s.metric = ? AND s.tag = ? AND (s.value, s.seq) < (?, ?) ORDER BY s.value DESC, s.seq DESC LIMIT ?`;
    params = [metric, filter ?? '', previous?.value ?? 6, bound, limit + 1];
  } else if (filter) {
    query = `SELECT ${fields} FROM facet f JOIN entry e ON e.seq = f.seq
       WHERE f.profile = ? AND f.tag = ? AND f.seq < ? ORDER BY f.seq DESC LIMIT ?`;
    params = [profile, filter, bound, limit + 1];
  } else {
    query = `SELECT ${fields} FROM entry e WHERE e.profile = ? AND e.seq < ? ORDER BY e.seq DESC LIMIT ?`;
    params = [profile, bound, limit + 1];
  }
  const rows = db.prepare(query).all(...params) as unknown as ReviewIndexRow[];
  const items = rows.slice(0, limit);
  return { items, nextBefore: rows.length > limit ? items.at(-1)!.seq : null };
}
