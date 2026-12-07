import type { Kysely } from 'kysely';
import { createHash } from 'node:crypto';
import { chmod, mkdtemp, readFile, rm, writeFile } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { AssetFileType, JobName, JobStatus } from 'src/enum.js';
import { AccessRepository } from 'src/repositories/access.repository.js';
import { AssetJobRepository } from 'src/repositories/asset-job.repository.js';
import { AssetRepository } from 'src/repositories/asset.repository.js';
import { ConfigRepository } from 'src/repositories/config.repository.js';
import { EventRepository } from 'src/repositories/event.repository.js';
import { JobRepository } from 'src/repositories/job.repository.js';
import { LibraryRepository } from 'src/repositories/library.repository.js';
import { LoggingRepository } from 'src/repositories/logging.repository.js';
import { MetadataRepository } from 'src/repositories/metadata.repository.js';
import { StorageRepository } from 'src/repositories/storage.repository.js';
import { SystemMetadataRepository } from 'src/repositories/system-metadata.repository.js';
import { TagRepository } from 'src/repositories/tag.repository.js';
import { UserRepository } from 'src/repositories/user.repository.js';
import type { DB } from 'src/schema/index.js';
import { AssetService } from 'src/services/asset.service.js';
import { MetadataService } from 'src/services/metadata.service.js';
import { newMediumService } from 'test/medium.factory.js';
import { factory } from 'test/small.factory.js';
import { getKyselyDB, newRandomImage } from 'test/utils.js';

/** 真实PG与ExifTool验证只读外置库；只使用临时合成PNG，队列手动消费，不访问图库或实际队列。 */
describe('Read-only external-library rating persistence', () => {
  let database: Kysely<DB>;

  /** 从独立测试模板创建本文件专用数据库，非root执行保证Unix只读权限确实生效。 */
  beforeAll(async () => {
    expect(process.getuid?.()).not.toBe(0);
    database = await getKyselyDB();
  });

  /** 关闭连接，临时数据库由隔离PG环境整体回收。 */
  afterAll(async () => database?.destroy());

  it.each([
    { rating: 5, existingSidecar: false },
    { rating: 1, existingSidecar: false },
    { rating: -1, existingSidecar: false },
    { rating: null, existingSidecar: false },
    { rating: 5, existingSidecar: true },
    { rating: null, existingSidecar: true },
  ])(
    'retains rating $rating after failed sidecar write (existing=$existingSidecar)',
    async ({ rating, existingSidecar }) => {
      const { sut: metadataService, ctx } = newMediumService(MetadataService, {
        database,
        real: [
          AssetRepository,
          AssetJobRepository,
          ConfigRepository,
          MetadataRepository,
          StorageRepository,
          SystemMetadataRepository,
          TagRepository,
        ],
        mock: [EventRepository, LoggingRepository],
      });
      const { sut: assets, ctx: assetContext } = newMediumService(AssetService, {
        database,
        real: [AccessRepository, AssetRepository, AssetJobRepository, UserRepository],
        mock: [JobRepository, LoggingRepository],
      });
      assetContext.getMock(JobRepository).queue.mockResolvedValue();
      ctx.getMock(EventRepository).emit.mockResolvedValue();
      const metadata = ctx.get(MetadataRepository);
      const directory = await mkdtemp(join(tmpdir(), 'immich-readonly-rating-'));
      const originalPath = join(directory, 'synthetic.png');
      const sidecarPath = `${originalPath}.xmp`;
      try {
        await writeFile(originalPath, newRandomImage());
        await metadata.writeTags(originalPath, { Rating: 2 });
        if (existingSidecar) await metadata.writeTags(sidecarPath, { Rating: 2 });
        const originalHash = createHash('sha256')
          .update(await readFile(originalPath))
          .digest('hex');
        const { user } = await ctx.newUser();
        const library = await ctx
          .get(LibraryRepository)
          .create({ name: 'Synthetic readonly', ownerId: user.id, importPaths: [directory], exclusionPatterns: [] });
        const { asset } = await ctx.newAsset({
          originalPath,
          ownerId: user.id,
          libraryId: library.id,
          isExternal: true,
        });
        await ctx.newExif({ assetId: asset.id, rating: 2, description: '' });
        if (existingSidecar) {
          await ctx.newAssetFile({ assetId: asset.id, type: AssetFileType.Sidecar, path: sidecarPath });
          await chmod(sidecarPath, 0o444);
        }
        await chmod(originalPath, 0o444);
        await chmod(directory, 0o555);
        const auth = factory.auth({ user });
        const updated = await assets.update(auth, asset.id, { rating });
        expect(updated.exifInfo?.rating).toBe(rating);
        expect(assetContext.getMock(JobRepository).queue).toHaveBeenCalledWith({
          name: JobName.SidecarWrite,
          data: { id: asset.id },
        });
        // 写失败不能登记一个不存在的旁车或释放用户编辑锁。
        const writeStatus = await metadataService.handleSidecarWrite({ id: asset.id });
        for (let pass = 0; pass < 2; pass++) {
          await metadataService.handleMetadataExtraction({ id: asset.id });
          const fresh = new AssetRepository(database);
          const row = await database
            .selectFrom('asset_exif')
            .select(['rating', 'lockedProperties'])
            .where('assetId', '=', asset.id)
            .executeTakeFirstOrThrow();
          expect(row.rating).toBe(rating);
          expect(row.lockedProperties).toContain('rating');
          expect((await fresh.getById(asset.id, { exifInfo: true }))?.exifInfo?.rating).toBe(rating);
          expect(await assets.get(auth, asset.id)).toHaveProperty('exifInfo.rating', rating);
        }
        expect(writeStatus).toBe(JobStatus.Skipped);
        expect(
          createHash('sha256')
            .update(await readFile(originalPath))
            .digest('hex'),
        ).toBe(originalHash);
        expect((await metadata.readTags(originalPath)).Rating).toBe(2);
        if (existingSidecar) expect((await metadata.readTags(sidecarPath)).Rating).toBe(2);
        else await expect(readFile(sidecarPath)).rejects.toMatchObject({ code: 'ENOENT' });
      } finally {
        // 恢复本次临时目录权限后清理，始终结束ExifTool进程，不留下工作进程或样本。
        await chmod(directory, 0o755);
        await rm(directory, { recursive: true, force: true });
        await metadata.teardown();
      }
    },
  );
});
