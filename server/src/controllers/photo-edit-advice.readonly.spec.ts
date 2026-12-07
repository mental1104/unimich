import { UnauthorizedException } from '@nestjs/common';
import { mkdir, mkdtemp, rm, writeFile } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import path from 'node:path';
import sharp from 'sharp';
import request from 'supertest';
import { PhotoEditAdviceController } from 'src/controllers/photo-edit-advice.controller.js';
import { AssetType, AssetVisibility } from 'src/enum.js';
import { AccessRepository } from 'src/repositories/access.repository.js';
import { AssetRepository } from 'src/repositories/asset.repository.js';
import { LibraryRepository } from 'src/repositories/library.repository.js';
import { PhotoEditAdviceRepository, type PhotoEditVersion } from 'src/repositories/photo-edit-advice.repository.js';
import { AssetMediaService } from 'src/services/asset-media.service.js';
import { PhotoCopilotService } from 'src/services/photo-copilot.service.js';
import { PhotoEditAdviceService } from 'src/services/photo-edit-advice.service.js';
import { StackService } from 'src/services/stack.service.js';
import { photoEditReport } from 'src/utils/photo-edit-advice.js';
import { AssetFactory } from 'test/factories/asset.factory.js';
import { AuthFactory } from 'test/factories/auth.factory.js';
import { getForAsset } from 'test/mappers.js';
import { newAccessRepositoryMock } from 'test/repositories/access.repository.mock.js';
import { automock, controllerSetup, mockBaseService, type ControllerContext } from 'test/utils.js';

/** 真实 Nest GET→真实服务→合成已存报告/文件；数据库与模型依赖为替身，不接生产或启动分析。 */
describe('Photo edit advice stored results over HTTP', () => {
  const auth = AuthFactory.create();
  const asset = AssetFactory.create({
    ownerId: auth.user.id,
    type: AssetType.Image,
    visibility: AssetVisibility.Timeline,
    originalFileName: 'synthetic-source.jpg',
  });
  const versionID = '22222222-2222-4222-8222-222222222222';
  const unknownID = '33333333-3333-4333-8333-333333333333';
  const base = `/fork/photo-edit-advice/assets/${asset.id}`;
  const detail = `${base}/versions/${versionID}`;
  const versions = automock(PhotoEditAdviceRepository, { strict: false });
  const assets = automock(AssetRepository, { strict: false });
  const libraries = automock(LibraryRepository, { strict: false });
  const access = newAccessRepositoryMock();
  const copilot = automock(PhotoCopilotService, { strict: false });
  const media = mockBaseService(AssetMediaService);
  const stacks = mockBaseService(StackService);
  const service = new PhotoEditAdviceService(
    versions,
    assets,
    access as unknown as AccessRepository,
    libraries,
    copilot,
    media,
    stacks,
  );
  const histogram = {
    darkPercent: 5,
    middlePercent: 90,
    brightPercent: 5,
    blackClippedPercent: 0,
    whiteClippedPercent: 0,
  };
  const step = { tool: 'Synthetic tool', change: 'Keep neutral', check: 'Synthetic checkpoint' };
  const report = photoEditReport.parse({
    kind: 'codex',
    source: 'synthetic-fixture',
    original: histogram,
    plan: {
      verdict: 'Synthetic verdict',
      score: 5,
      diagnosis: 'Synthetic diagnosis',
      style: 'Neutral',
      mask: 'None',
      curve: 'None',
      recoverable: 'Synthetic recovery',
      limits: 'Eight-bit input only',
      lightroom: [step],
      snapseed: [step],
      photomator: [step],
      // 已保存首版报告没有 regions；读取仍须接受历史合同，不补造建议或重跑模型。
      render: { crop: { left: 0, top: 0, right: 0, bottom: 0 }, exposure: 0, warmth: 0, contrast: 0, saturation: 1 },
    },
  });
  let context: ControllerContext;
  let root: string | undefined;
  let row: PhotoEditVersion;
  let jpeg: Buffer;
  let analysisJPEG: Buffer;
  let imageJPEG: Buffer;
  let png: Buffer;

  /** 建真实路由和服务，模型始终为替身；图片仅为本测试生成的一个像素。 */
  beforeAll(async () => {
    jpeg = await sharp({ create: { width: 1, height: 1, channels: 3, background: 'green' } })
      .jpeg()
      .toBuffer();
    // 三种 JPEG 必须不同，才会在 original/preview/image 路径意外互换时失败。
    analysisJPEG = await sharp({ create: { width: 1, height: 1, channels: 3, background: 'red' } })
      .jpeg()
      .toBuffer();
    imageJPEG = await sharp({ create: { width: 1, height: 1, channels: 3, background: 'blue' } })
      .jpeg()
      .toBuffer();
    png = await sharp(jpeg).png().toBuffer();
    context = await controllerSetup(PhotoEditAdviceController, [
      { provide: PhotoEditAdviceService, useValue: service },
    ]);
    return () => context.close();
  });

  /** 每例独立目录、账号绑定记录与文件；mock 只提供边界数据，不替换服务响应或读文件路径。 */
  beforeEach(async () => {
    vi.clearAllMocks();
    context.reset();
    context.authenticate.mockResolvedValue(auth);
    root = await mkdtemp(path.join(tmpdir(), 'remmich-ai-results-readonly-'));
    vi.stubEnv('IMMICH_PHOTO_EDIT_DIR', root);
    row = {
      id: versionID,
      ownerId: auth.user.id,
      assetId: asset.id,
      assetName: asset.originalFileName,
      parentId: null,
      kind: 'codex',
      editor: null,
      filename: 'codex-preview.jpg',
      extension: 'jpg',
      note: '',
      state: 'ready',
      committedAt: null,
      createdAt: new Date('2026-01-02T03:04:05.000Z'),
    };
    copilot.status.mockReturnValue({ enabled: false });
    access.asset.checkOwnerAccess.mockResolvedValue(new Set([asset.id]));
    assets.getById.mockResolvedValue(getForAsset(asset));
    versions.projects.mockResolvedValue([
      { assetId: asset.id, assetName: asset.originalFileName, updatedAt: row.createdAt },
    ]);
    versions.list.mockImplementation(() => Promise.resolve([row]));
    versions.get.mockImplementation((ownerID, assetID, id) =>
      Promise.resolve(ownerID === auth.user.id && assetID === asset.id && id === versionID ? row : undefined),
    );
    const directory = path.join(root, auth.user.id, versionID);
    await mkdir(directory, { recursive: true });
    await Promise.all([
      writeFile(path.join(directory, 'report.json'), JSON.stringify(report)),
      writeFile(path.join(directory, 'report.md'), '# Synthetic stored report\n'),
      writeFile(path.join(directory, 'original-input.jpg'), analysisJPEG),
      writeFile(path.join(directory, 'preview.jpg'), jpeg),
      writeFile(path.join(directory, 'image.jpg'), imageJPEG),
      writeFile(path.join(directory, 'annotation.png'), png),
    ]);
  });

  /** 所有 GET 均禁止模型、选图、版本写入与叠放；无论断言成功与否都清理本例的独立目录。 */
  afterEach(async () => {
    try {
      expect(versions.create).not.toHaveBeenCalled();
      expect(versions.update).not.toHaveBeenCalled();
      expect(copilot.analyzePhoto).not.toHaveBeenCalled();
      expect(copilot.photoImage).not.toHaveBeenCalled();
      expect(copilot.open).not.toHaveBeenCalled();
      expect(copilot.send).not.toHaveBeenCalled();
      expect(copilot.stop).not.toHaveBeenCalled();
      expect(stacks.create).not.toHaveBeenCalled();
      expect(media.importPhotoEdit).not.toHaveBeenCalled();
      expect(stacks.appendPhotoEdit).not.toHaveBeenCalled();
    } finally {
      vi.unstubAllEnvs();
      if (root) {
        await rm(root, { recursive: true, force: true });
        root = undefined;
      }
    }
  });

  /** 匿名在真实认证守卫被拒绝，四类只读入口都不能触及记录或私有文件。 */
  it('requires existing authentication on all read routes', async () => {
    context.authenticate.mockRejectedValue(new UnauthorizedException());
    for (const route of ['/fork/photo-edit-advice', base, detail, `${detail}/files/preview`]) {
      await request(context.getHttpServer()).get(route).expect(401);
    }
    expect(versions.projects).not.toHaveBeenCalled();
    expect(versions.list).not.toHaveBeenCalled();
    expect(versions.get).not.toHaveBeenCalled();
  });

  /** 模型关闭不隐藏已存项目、版本或旧报告；响应不泄露 ownerId，nullable key 保持显式。 */
  it('reads persisted projects and reports while analysis is disabled', async () => {
    const projects = await request(context.getHttpServer())
      .get('/fork/photo-edit-advice')
      .expect(200)
      .expect('Cache-Control', 'private, no-store');
    expect(projects.body).toEqual({
      enabled: true,
      analysisEnabled: false,
      projects: [{ assetId: asset.id, assetName: asset.originalFileName, updatedAt: row.createdAt.toISOString() }],
    });
    const list = await request(context.getHttpServer()).get(base).expect(200);
    expect(list.body).toEqual({
      assetId: asset.id,
      assetName: asset.originalFileName,
      versions: [
        expect.objectContaining({ id: versionID, parentId: null, editor: null, committedAt: null, analyzing: false }),
      ],
    });
    expect(list.body.versions[0]).not.toHaveProperty('ownerId');
    const response = await request(context.getHttpServer())
      .get(detail)
      .expect(200)
      .expect('Cache-Control', 'private, no-store');
    expect(response.body.report).toEqual(report);
    expect(response.body.report.plan.render).not.toHaveProperty('regions');
    expect(versions.get).toHaveBeenCalledWith(auth.user.id, asset.id, versionID);
  });

  /** 字节直接来自已存文件；original 是分析输入名，不是 AssetMedia 原片下载，所有响应私有且 nosniff。 */
  it('serves stored analysis input, preview, annotation, image and markdown', async () => {
    for (const [kind, mime, bytes] of [
      ['original', 'image/jpeg', analysisJPEG],
      ['preview', 'image/jpeg', jpeg],
      ['annotation', 'image/png', png],
      ['image', 'image/jpeg', imageJPEG],
    ] as const) {
      const response = await request(context.getHttpServer())
        .get(`${detail}/files/${kind}`)
        .expect(200)
        .expect('Content-Type', mime)
        .expect('Cache-Control', 'private, no-store')
        .expect('X-Content-Type-Options', 'nosniff');
      expect(response.body).toEqual(bytes);
    }
    const markdown = await request(context.getHttpServer())
      .get(`${detail}/files/report`)
      .expect(200)
      .expect('Content-Type', /text\/markdown/);
    expect(markdown.text).toBe('# Synthetic stored report\n');
  });

  /** required nullable 的上传父版和已有评价由持久报告读取，不调用评估重试。 */
  it('reads an existing uploaded-version review with a nullable parent', async () => {
    row = { ...row, kind: 'upload', editor: 'other' };
    const uploadReport = photoEditReport.parse({
      kind: 'upload',
      source: 'synthetic-fixture',
      original: histogram,
      parent: null,
      edited: histogram,
      review: { verdict: 'Synthetic verdict', improvements: [], regressions: [], nextStep: 'Read only' },
    });
    await writeFile(path.join(root!, auth.user.id, versionID, 'report.json'), JSON.stringify(uploadReport));
    const response = await request(context.getHttpServer()).get(detail).expect(200);
    expect(response.body.report).toEqual(uploadReport);
  });

  /** 参数无效先被管道拒绝；有效未知版本仍按账号+照片+版本查询，不退回其他记录或任意路径。 */
  it('rejects invalid file kinds and unrelated version identities', async () => {
    await request(context.getHttpServer()).get(`${detail}/files/arbitrary-path`).expect(400);
    expect(versions.get).not.toHaveBeenCalled();
    await request(context.getHttpServer()).get(`${base}/versions/${unknownID}`).expect(404);
    expect(versions.get).toHaveBeenCalledWith(auth.user.id, asset.id, unknownID);
  });

  /** source 字段覆盖表：已有 AssetRead 不能绕过本人 IMAGE、未删和 timeline/archive 的工作台范围。 */
  it.each([
    { ownerId: unknownID },
    { type: AssetType.Video },
    { deletedAt: new Date() },
    { visibility: AssetVisibility.Locked },
    { visibility: AssetVisibility.Hidden },
  ])('refuses an unavailable source even with asset read access: %j', async (change) => {
    assets.getById.mockResolvedValue(getForAsset(AssetFactory.create({ ...asset, ...change })));
    await request(context.getHttpServer()).get(base).expect(404);
    await request(context.getHttpServer()).get(detail).expect(404);
    await request(context.getHttpServer()).get(`${detail}/files/preview`).expect(404);
    expect(versions.list).not.toHaveBeenCalled();
    expect(versions.get).not.toHaveBeenCalled();
  });

  /** 未完成/失败不会因 GET 自动恢复分析；上传文件预览仍可读，尚无的报告/标注保持不可用。 */
  it.each(['pending', 'failed'] as const)('preserves a stored %s state without starting work', async (state) => {
    row = { ...row, state, kind: 'upload', editor: 'other' };
    const response = await request(context.getHttpServer()).get(detail).expect(200);
    expect(response.body).toMatchObject({ state, analyzing: false, report: null });
    await request(context.getHttpServer()).get(`${detail}/files/preview`).expect(200);
    await request(context.getHttpServer()).get(`${detail}/files/report`).expect(404);
    await request(context.getHttpServer()).get(`${detail}/files/annotation`).expect(404);
  });
});
