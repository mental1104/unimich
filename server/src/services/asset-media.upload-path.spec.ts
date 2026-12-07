import { BadRequestException, InternalServerErrorException } from '@nestjs/common';
import { createHash } from 'node:crypto';
import { AssetMediaStatus } from 'src/dtos/asset-media-response.dto.js';
import { ChecksumAlgorithm, DatabaseLock, JobName } from 'src/enum.js';
import { AssetMediaService } from 'src/services/asset-media.service.js';
import { ASSET_LIBRARY_CHECKSUM_CONSTRAINT, isAssetChecksumConstraint } from 'src/utils/database.js';
import { AssetFactory } from 'test/factories/asset.factory.js';
import { AuthFactory } from 'test/factories/auth.factory.js';
import { ServiceMocks, newTestService } from 'test/utils.js';

/** 使用合成路径和内容模拟改名后的旧路径键；不连接数据库或生产图库。 */
describe('external backup upload path reservations', () => {
  let sut: AssetMediaService;
  let mocks: ServiceMocks;
  const auth = AuthFactory.create();
  const libraryId = 'fb1736b2-ee04-4675-b2a0-8101e519d802';
  const root = '/synthetic-backup';
  const target = `${root}/2026/11/IMG_20261130_100000.jpg`;
  const next = `${root}/2026/11/IMG_20261130_100000+1.jpg`;
  const dto = { fileCreatedAt: new Date('2026-11-30T02:00:00Z'), fileModifiedAt: new Date('2026-11-30T02:00:00Z') };
  const file = {
    uuid: 'synthetic-upload',
    originalPath: '/synthetic-staging/photo.jpg',
    originalName: 'photo.jpg',
    size: 12,
    checksum: createHash('sha1').update('new-original').digest(),
  };
  const asset = AssetFactory.create();

  /** 建立既有鉴权、发布锁与元数据假实现；每次仅改变本用例关心的故障。 */
  beforeEach(() => {
    ({ sut, mocks } = newTestService(AssetMediaService));
    vitest.stubEnv('IMMICH_FORK_IPHONE_BACKUP_LIBRARY_ID', libraryId);
    vitest.stubEnv('IMMICH_FORK_IPHONE_BACKUP_ROOT', root);
    vitest.stubEnv('IMMICH_FORK_IPHONE_BACKUP_HISTORICAL_ROOT', '');
    vitest.stubEnv('IMMICH_FORK_IPHONE_BACKUP_MIN_MONTH', undefined);
    vitest.stubEnv('IMMICH_FORK_IPHONE_BACKUP_UPLOADS_ENABLED', 'true');
    mocks.library.get.mockResolvedValue({
      id: libraryId,
      ownerId: auth.user.id,
      importPaths: [root],
      exclusionPatterns: [],
    } as never);
    // 路径规范化仍走真实生产分支；本例没有符号链接，也不触碰实际文件。
    mocks.storage.realpath.mockImplementation(async (value) => value);
    mocks.database.withLock.mockImplementation(async (_lock, work) => work());
    mocks.metadata.readTags.mockResolvedValue({});
    mocks.crypto.hashSha1.mockImplementation((value) => createHash('sha1').update(value).digest());
    mocks.asset.getUploadAssetIdByChecksum.mockResolvedValue(undefined);
    mocks.asset.create.mockResolvedValue(asset);
  });

  /** 恢复环境，避免备份目的地配置污染既有上传测试。 */
  afterEach(() => vitest.unstubAllEnvs());

  /** 已改名记录仍占用旧路径键时，换后缀创建新原片而不是伪造重复。 */
  it('skips a database-reserved path even when exclusive file publication would succeed', async () => {
    mocks.asset.isUploadPathReserved.mockResolvedValueOnce(true).mockResolvedValueOnce(false);
    await expect(sut.uploadAsset(auth, dto, file)).resolves.toEqual({ id: asset.id, status: AssetMediaStatus.CREATED });
    expect(mocks.database.withLock).toHaveBeenCalledWith(DatabaseLock.ForkIphoneBackup, expect.any(Function));
    expect(mocks.asset.isUploadPathReserved).toHaveBeenNthCalledWith(
      1,
      auth.user.id,
      libraryId,
      createHash('sha1').update(`path:${target}`).digest(),
    );
    expect(mocks.storage.publishFile).toHaveBeenCalledExactlyOnceWith(file.originalPath, next);
    expect(mocks.asset.create).toHaveBeenCalledWith(
      expect.objectContaining({
        originalPath: next,
        contentChecksum: file.checksum,
        checksumAlgorithm: ChecksumAlgorithm.sha1Path,
        checksum: createHash('sha1').update(`path:${next}`).digest(),
      }),
    );
    expect(mocks.storage.unlink).not.toHaveBeenCalled();
    expect(mocks.asset.remove).not.toHaveBeenCalled();
  });

  /** 数据库无占用并不替代文件系统独占检查；同秒另一个原片必须保留。 */
  it('still handles filesystem EEXIST without deleting the existing original', async () => {
    mocks.storage.publishFile.mockRejectedValueOnce(Object.assign(new Error('File exists'), { code: 'EEXIST' }));
    await sut.uploadAsset(auth, dto, file);
    expect(mocks.storage.publishFile).toHaveBeenNthCalledWith(2, file.originalPath, next);
    expect(mocks.storage.unlink).not.toHaveBeenCalled();
  });

  /** 有界换名耗尽后保留旧记录与原片，返回明确失败。 */
  it('bounds path allocation without writing when all keys are reserved', async () => {
    mocks.asset.isUploadPathReserved.mockResolvedValue(true);
    await expect(sut.uploadAsset(auth, dto, file)).rejects.toBeInstanceOf(BadRequestException);
    expect(mocks.asset.isUploadPathReserved).toHaveBeenCalledTimes(1000);
    expect(mocks.storage.publishFile).not.toHaveBeenCalled();
    expect(mocks.asset.create).not.toHaveBeenCalled();
    expect(mocks.storage.unlink).not.toHaveBeenCalled();
  });

  /** 空间和权限失败不能当作重名无限换路径。 */
  it('propagates non-collision filesystem failures without retrying other names', async () => {
    mocks.storage.publishFile.mockRejectedValue(Object.assign(new Error('Disk full'), { code: 'ENOSPC' }));
    await expect(sut.uploadAsset(auth, dto, file)).rejects.toThrow('Disk full');
    expect(mocks.storage.publishFile).toHaveBeenCalledTimes(1);
    expect(mocks.storage.unlink).not.toHaveBeenCalled();
  });

  /** 只清理本请求新发布的后缀文件，不能撤销被占用的旧路径。 */
  it('rolls back only newly published files if asset creation fails', async () => {
    mocks.asset.isUploadPathReserved.mockResolvedValueOnce(true).mockResolvedValueOnce(false);
    mocks.asset.create.mockRejectedValue(new Error('Insert failed'));
    await expect(sut.uploadAsset(auth, dto, file)).rejects.toThrow('Insert failed');
    expect(mocks.storage.unlink).toHaveBeenCalledExactlyOnceWith(next);
    expect(mocks.job.queue).toHaveBeenCalledWith({
      name: JobName.FileDelete,
      data: { files: [file.originalPath, undefined] },
    });
    expect(mocks.storage.unlink).not.toHaveBeenCalledWith(target);
    expect(mocks.asset.remove).not.toHaveBeenCalled();
  });

  /** 当前索引冲突后必须再次按传入原片内容查重，只有真实命中才返回 duplicate。 */
  it('rechecks content after the current unique-index conflict', async () => {
    mocks.asset.create.mockRejectedValue(
      Object.assign(new Error('Unique violation'), { constraint_name: ASSET_LIBRARY_CHECKSUM_CONSTRAINT }),
    );
    mocks.asset.getUploadAssetIdByChecksum.mockResolvedValueOnce(undefined).mockResolvedValueOnce(asset.id);
    await expect(sut.uploadAsset(auth, dto, file)).resolves.toEqual({
      id: asset.id,
      status: AssetMediaStatus.DUPLICATE,
    });
    expect(mocks.asset.getUploadAssetIdByChecksum).toHaveBeenNthCalledWith(2, auth.user.id, file.checksum);
    expect(mocks.storage.unlink).toHaveBeenCalledExactlyOnceWith(target);
  });

  /** 路径键冲突但找不到同内容时，绝不把另一张照片当作备份完成。 */
  it('does not claim a duplicate on a path-key conflict without matching content', async () => {
    mocks.asset.create.mockRejectedValue(
      Object.assign(new Error('Unique violation'), { constraint_name: ASSET_LIBRARY_CHECKSUM_CONSTRAINT }),
    );
    await expect(sut.uploadAsset(auth, dto, file)).rejects.toBeInstanceOf(InternalServerErrorException);
    expect(mocks.asset.getUploadAssetIdByChecksum).toHaveBeenCalledTimes(2);
    expect(mocks.storage.unlink).toHaveBeenCalledExactlyOnceWith(target);
  });

  /** 已有上传回执但客户端重试时，已有内容命中直接复用，不再发布副本。 */
  it('reuses a content duplicate before allocating or publishing another path', async () => {
    mocks.asset.getUploadAssetIdByChecksum.mockResolvedValue(asset.id);
    await expect(sut.uploadAsset(auth, dto, file)).resolves.toEqual({
      id: asset.id,
      status: AssetMediaStatus.DUPLICATE,
    });
    expect(mocks.asset.isUploadPathReserved).not.toHaveBeenCalled();
    expect(mocks.storage.publishFile).not.toHaveBeenCalled();
  });
});

/** 约束名只决定是否重新查重；无关错误不应进入重复恢复分支。 */
describe('asset checksum constraint compatibility', () => {
  /** 覆盖旧版本与当前版本的真实索引名。 */
  it.each(['UQ_assets_owner_checksum', 'asset_ownerId_libraryId_checksum_idx'])('recognizes %s', (constraint_name) => {
    expect(isAssetChecksumConstraint({ constraint_name })).toBe(true);
  });
  /** 保留其他异常的失败语义。 */
  it.each([null, undefined, {}, { constraint_name: 'asset_pkey' }])('rejects unrelated errors %j', (error) => {
    expect(isAssetChecksumConstraint(error)).toBe(false);
  });
});
