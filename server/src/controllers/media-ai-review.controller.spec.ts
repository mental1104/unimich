import { UnauthorizedException } from '@nestjs/common';
import { randomUUID } from 'node:crypto';
import { mkdtemp, rm, symlink, writeFile } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { DatabaseSync } from 'node:sqlite';
import request from 'supertest';
import { MediaAiReviewController } from 'src/controllers/media-ai-review.controller.js';
import { writeReviewIndex } from 'src/media-ai/review-index.js';
import { AuthFactory } from 'test/factories/auth.factory.js';
import { controllerSetup, type ControllerContext } from 'test/utils.js';

/** 使用真实 Nest HTTP 响应验证快照的登录边界、账户隔离与浏览器执行策略。 */
describe(MediaAiReviewController.name, () => {
  const base = '/fork/media-ai-review';
  const owner = AuthFactory.from().session().build();
  const other = AuthFactory.from().session().build();
  const html = '<!doctype html><title>Local fixture</title>';
  const capturedAt = '2026-11-17T08:45:00+00:00';
  const [older, newer, tied, unrated, video, ordinaryVideo, invalidVideo, group] = Array.from({ length: 8 }, () =>
    randomUUID(),
  );
  let context: ControllerContext;
  let directory: string;

  /** @returns 一份含照片、视频时间线和分组依据的合成导出。 */
  function* rows() {
    const photo = {
      kind: 'review',
      profile: 'photo',
      analyzedAt: capturedAt,
      summary: 'Photo fixture',
      technicalScore: 3,
      aestheticScore: 4,
      keeperScore: 4,
    };
    yield {
      ...photo,
      id: older,
      result: { genres: ['landscape'], focus: { score: null }, observations: ['Private evidence'] },
    };
    yield { ...photo, id: newer, keeperScore: 5, result: { genres: ['landscape', 'travel'], focus: { score: 2 } } };
    yield {
      ...photo,
      id: tied,
      aestheticScore: 5,
      keeperScore: 1,
      result: { genres: ['travel'], focus: { score: 2 } },
    };
    yield {
      ...photo,
      id: unrated,
      technicalScore: null,
      aestheticScore: null,
      keeperScore: null,
      result: { genres: ['travel'], focus: { score: 2 } },
    };
    yield {
      ...photo,
      id: video,
      profile: 'video',
      result: { segments: [{ index: 0, highlightFrameIndices: [0], editingValue: { score: 4 } }] },
      inputManifest: { frames: [{ timestampMs: 6523 }], segments: [{ startMs: 0, endMs: 7000, frameIndices: [0] }] },
    };
    yield {
      ...photo,
      id: ordinaryVideo,
      profile: 'video',
      result: {
        segments: [
          { index: 0, highlightFrameIndices: [0], editingValue: { score: 2 } },
          { index: 1, highlightFrameIndices: [], editingValue: { score: 5 } },
        ],
      },
      inputManifest: {
        frames: [{ timestampMs: 2000 }, { timestampMs: 5000 }],
        segments: [
          { startMs: 0, endMs: 3000, frameIndices: [0] },
          { startMs: 3000, endMs: 6000, frameIndices: [1] },
        ],
      },
    };
    yield {
      ...photo,
      id: invalidVideo,
      profile: 'video',
      result: { segments: [{ index: 0, highlightFrameIndices: [0, 1], editingValue: { score: 5 } }] },
      // 第一帧虽然时间在段内，却没分配给此段；第二帧刚好位于排他的结束边界。
      inputManifest: {
        frames: [{ timestampMs: 5000 }, { timestampMs: 7500 }],
        segments: [{ startMs: 0, endMs: 7500, frameIndices: [1] }],
      },
    };
    yield {
      kind: 'group',
      id: group,
      relation: 'same_scene',
      updatedAt: capturedAt,
      accepted: true,
      activeMembers: 2,
      members: [
        { id: older, userDecision: null },
        { id: newer, userDecision: 'keep' },
      ],
    };
  }

  /** 在私有临时目录创建只属于一个测试账户的合成快照。 */
  beforeAll(async () => {
    directory = await mkdtemp(path.join(tmpdir(), 'immich-media-review-'));
    await writeFile(path.join(directory, `${owner.user.id}.html`), html, { mode: 0o600 });
    for (const id of [owner.user.id, other.user.id]) {
      // 第二个文件模拟人工误放；即使文件名等于另一账号，也不能打开内含第一个账号的索引。
      const db = new DatabaseSync(path.join(directory, `${id}.review.sqlite`));
      try {
        await writeReviewIndex(db, { ownerId: owner.user.id, capturedAt }, rows());
      } finally {
        db.close();
      }
    }
    context = await controllerSetup(MediaAiReviewController, []);
  });

  /** 同分跨页、空分和筛选一起使用时，三种评分仍各自独立排序。 */
  it('ranks each score independently across cursor pages and keeps null scores last', async () => {
    context.authenticate.mockResolvedValue(owner);
    for (const [sort, filter, expected] of [
      ['technical', undefined, [tied, newer, older, unrated]],
      ['aesthetic', undefined, [tied, newer, older, unrated]],
      ['keeper', 'travel', [newer, tied, unrated]],
      ['keeper', 'soft_focus', [newer, tied, unrated]],
    ] as const) {
      let revision: string | undefined;
      let before: number | undefined;
      for (const [index, id] of expected.entries()) {
        const response = await request(context.getHttpServer())
          .get(`${base}/catalog/photo`)
          .query({
            limit: 1,
            sort,
            ...(filter && { filter }),
            ...(before && { before, revision }),
          })
          .expect(200);
        expect(response.body).toMatchObject({ scoreSorting: true, items: [{ id }] });
        revision = response.body.revision;
        if (index + 1 < expected.length) expect(response.body.nextBefore).toEqual(expect.any(Number));
        else expect(response.body.nextBefore).toBeNull();
        before = response.body.nextBefore ?? undefined;
        if (id === unrated) expect(response.body.items[0][sort]).toBeNull();
      }
    }
  });

  /** 不含评分索引的上一版文件仍可按时间浏览，且不会引导新版浏览器发送分数排序。 */
  it('keeps chronological browsing on version one index files', async () => {
    const old = AuthFactory.from().session().build();
    const db = new DatabaseSync(path.join(directory, `${old.user.id}.review.sqlite`));
    try {
      await writeReviewIndex(db, { ownerId: old.user.id, capturedAt }, rows());
      db.exec('DROP TABLE photo_score; PRAGMA user_version=1;');
    } finally {
      db.close();
    }
    context.authenticate.mockResolvedValue(old);
    const response = await request(context.getHttpServer())
      .get(`${base}/catalog/photo`)
      .query({ limit: 1 })
      .expect(200);
    expect(response.body).toMatchObject({ scoreSorting: false, items: [{ id: unrated }] });
    await request(context.getHttpServer()).get(`${base}/catalog/photo`).query({ sort: 'keeper' }).expect(400);
    await request(context.getHttpServer()).get(`${base}/catalog/photo/${older}`).expect(200);
  });

  /** 分页只接受在片段内有实测帧的精彩时刻；高分和精彩帧不能来自不同片段。 */
  it('filters video highlights and editing scores with matching segment evidence', async () => {
    context.authenticate.mockResolvedValue(owner);
    const first = await request(context.getHttpServer())
      .get(`${base}/catalog/video`)
      .query({ limit: 1, filter: 'video_highlights' })
      .expect(200);
    expect(first.body).toMatchObject({
      videoFiltering: true,
      items: [{ id: ordinaryVideo }],
      nextBefore: expect.any(Number),
    });
    const second = await request(context.getHttpServer())
      .get(`${base}/catalog/video`)
      .query({ limit: 1, filter: 'video_highlights', revision: first.body.revision, before: first.body.nextBefore })
      .expect(200);
    expect(second.body).toMatchObject({ items: [{ id: video }], nextBefore: null });
    const editing = await request(context.getHttpServer())
      .get(`${base}/catalog/video`)
      .query({ filter: 'video_edit_worthy' })
      .expect(200);
    expect(editing.body.items).toHaveLength(1);
    expect(editing.body.items[0]).toMatchObject({ id: video });
    await request(context.getHttpServer())
      .get(`${base}/catalog/photo`)
      .query({ filter: 'video_highlights' })
      .expect(400);
  });

  /** 旧索引仍能读视频、使用照片排序，但客户端不会收到不存在的视频筛选能力。 */
  it('keeps score sorting and video browsing on version two index files', async () => {
    const old = AuthFactory.from().session().build();
    const db = new DatabaseSync(path.join(directory, `${old.user.id}.review.sqlite`));
    try {
      await writeReviewIndex(db, { ownerId: old.user.id, capturedAt }, rows());
      db.exec("DELETE FROM facet WHERE profile = 'video'; PRAGMA user_version=2;");
    } finally {
      db.close();
    }
    context.authenticate.mockResolvedValue(old);
    const movies = await request(context.getHttpServer()).get(`${base}/catalog/video`).expect(200);
    expect(movies.body.videoFiltering).toBe(false);
    expect(movies.body.items).toHaveLength(3);
    await request(context.getHttpServer())
      .get(`${base}/catalog/video`)
      .query({ filter: 'video_edit_worthy' })
      .expect(400);
    const photos = await request(context.getHttpServer())
      .get(`${base}/catalog/photo`)
      .query({ sort: 'keeper' })
      .expect(200);
    expect(photos.body).toMatchObject({ scoreSorting: true, videoFiltering: false });
  });

  /** 隔离环境选项和登录替身，每个测试重新设置。 */
  beforeEach(() => {
    context.reset();
    vi.stubEnv('IMMICH_MEDIA_AI_REVIEW_DIR', directory);
  });

  /** 恢复环境并释放测试专用资源。 */
  afterEach(() => vi.unstubAllEnvs());
  afterAll(async () => {
    await context.close();
    await rm(directory, { recursive: true, force: true });
  });

  /** 未登录时不可读取状态或数据。 */
  it('uses the Immich session guard', async () => {
    context.authenticate.mockRejectedValue(new UnauthorizedException());
    await request(context.getHttpServer()).get(`${base}/available`).expect(401);
    await request(context.getHttpServer()).get(`${base}/snapshot`).expect(401);
    await request(context.getHttpServer()).get(`${base}/catalog/photo`).expect(401);
  });

  /** 只允许账户自己的快照，忽略客户端传入的其他用户标识。 */
  it('streams only the logged-in account snapshot with no cache or same-origin script privileges', async () => {
    context.authenticate.mockResolvedValue(owner);
    await request(context.getHttpServer()).get(`${base}/available`).expect(200, { available: true });
    await request(context.getHttpServer())
      .get(`${base}/snapshot`)
      .expect(200, html)
      .expect('Content-Type', /text\/html/)
      .expect('Cache-Control', 'private, no-store')
      .expect('Content-Security-Policy', /sandbox allow-scripts;/);

    context.authenticate.mockResolvedValue(other);
    await request(context.getHttpServer()).get(`${base}/available`).expect(200, { available: false });
    await request(context.getHttpServer()).get(`${base}/snapshot`).query({ owner: owner.user.id }).expect(404);
  });

  /** 即使守卫返回资产权限，从 API Key 或共享链接也无法取得账户快照。 */
  it('does not accept API keys or shared-link identities', async () => {
    for (const auth of [
      AuthFactory.from(owner.user).apiKey().build(),
      AuthFactory.from(owner.user).sharedLink().build(),
    ]) {
      context.authenticate.mockResolvedValue(auth);
      await request(context.getHttpServer()).get(`${base}/snapshot`).expect(404);
    }
  });

  /** 错误安装的符号链接不能从其他账户读取文件。 */
  it('does not follow a snapshot link', async () => {
    await symlink(`${owner.user.id}.html`, path.join(directory, `${other.user.id}.html`));
    context.authenticate.mockResolvedValue(other);
    await request(context.getHttpServer()).get(`${base}/snapshot`).expect(404);
  });

  /** 分页只读列表字段，筛选能跨页，详情才允许读取完整证据和时间线。 */
  it('pages and filters the immutable index and reads photo, video and group details', async () => {
    context.authenticate.mockResolvedValue(owner);
    const first = await request(context.getHttpServer())
      .get(`${base}/catalog/photo`)
      .query({ limit: 1, filter: 'landscape' })
      .expect(200)
      .expect('Cache-Control', 'private, no-store');
    expect(first.body).toMatchObject({
      capturedAt,
      items: [{ id: newer, technical: 3 }],
      nextBefore: expect.any(Number),
    });
    expect(first.body.items[0]).not.toHaveProperty('result');
    const { revision, nextBefore: before } = first.body;
    const second = await request(context.getHttpServer())
      .get(`${base}/catalog/photo`)
      .query({ limit: 1, filter: 'landscape', revision, before })
      .expect(200);
    expect(second.body).toMatchObject({ revision, items: [{ id: older }], nextBefore: null });
    const focused = await request(context.getHttpServer())
      .get(`${base}/catalog/photo`)
      .query({ filter: 'unrated_focus' })
      .expect(200);
    expect(focused.body.items.map(({ id }: { id: string }) => id)).toEqual([older]);
    const photo = await request(context.getHttpServer()).get(`${base}/catalog/photo/${older}`).expect(200);
    expect(photo.body.result.observations).toEqual(['Private evidence']);
    const movie = await request(context.getHttpServer())
      .get(`${base}/catalog/video/${video}`)
      .query({ revision })
      .expect(200);
    expect(movie.body.inputManifest.frames[0].timestampMs).toBe(6523);
    const members = await request(context.getHttpServer()).get(`${base}/catalog/group/${group}`).expect(200);
    expect(members.body.members).toEqual([
      { id: older, userDecision: null },
      { id: newer, userDecision: 'keep' },
    ]);
  });

  /** 账号、索引代次及输入上限都必须匹配，不能通过 HTTP 读其他索引或改变排序边界。 */
  it('rejects cross-account, non-session, malformed and stale index requests', async () => {
    for (const auth of [
      other,
      AuthFactory.from(owner.user).apiKey().build(),
      AuthFactory.from(owner.user).sharedLink().build(),
    ]) {
      context.authenticate.mockResolvedValue(auth);
      await request(context.getHttpServer()).get(`${base}/catalog/photo`).query({ owner: owner.user.id }).expect(404);
      await request(context.getHttpServer()).get(`${base}/catalog/photo/${older}`).expect(404);
    }
    context.authenticate.mockResolvedValue(owner);
    await request(context.getHttpServer()).get(`${base}/catalog/photo`).query({ before: 2 }).expect(400);
    await request(context.getHttpServer()).get(`${base}/catalog/photo`).query({ limit: 51 }).expect(400);
    await request(context.getHttpServer()).get(`${base}/catalog/photo`).query({ filter: 'arbitrary' }).expect(400);
    await request(context.getHttpServer()).get(`${base}/catalog/photo`).query({ sort: 'arbitrary' }).expect(400);
    await request(context.getHttpServer()).get(`${base}/catalog/video`).query({ sort: 'keeper' }).expect(400);
    await request(context.getHttpServer())
      .get(`${base}/catalog/photo`)
      .query({ revision: randomUUID(), before: 2 })
      .expect(409);
    await request(context.getHttpServer()).get(`${base}/catalog/video/${older}`).expect(404);
  });
});
