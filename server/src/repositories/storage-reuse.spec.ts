import { constants } from 'node:fs';
import { chmod, copyFile, lstat, mkdtemp, readFile, readdir, rm, symlink, unlink, writeFile } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { LoggingRepository } from 'src/repositories/logging.repository.js';
import { StorageRepository } from 'src/repositories/storage.repository.js';

/** 真实合成文件验证可选 CoW 复用，不访问图库、账户或数据库。 */
describe('byte-verified storage reuse', () => {
  let directory: string;
  let source: string;
  let target: string;
  let repository: StorageRepository;

  /** 创建独立目录；可由隔离测试显式指定支持 reflink 的临时文件系统。 */
  beforeEach(async () => {
    directory = await mkdtemp(join(process.env.IMMICH_TEST_COW_DIR ?? tmpdir(), 'immich-cow-fixture-'));
    source = join(directory, 'source');
    target = join(directory, 'target');
    repository = new StorageRepository(LoggingRepository.create());
  });

  /** 仅回收本例自己创建的合成文件。 */
  afterEach(async () => {
    await rm(directory, { recursive: true, force: true });
  });

  /** 强制 reflink 成功时，独立 inode、权限和后续内容修改均不能互相污染。 */
  it('preserves independent files and uploaded permissions on a reflink-capable filesystem', async (context) => {
    const body = Buffer.from('synthetic-original-content'.repeat(1024));
    await writeFile(source, body, { mode: 0o644 });
    await writeFile(target, body, { mode: 0o600 });
    await chmod(target, 0o600);
    const probe = join(directory, 'capability-probe');
    try {
      await copyFile(source, probe, constants.COPYFILE_EXCL | constants.COPYFILE_FICLONE_FORCE);
    } catch (error) {
      if (
        ['ENOTSUP', 'EOPNOTSUPP', 'ENOSYS', 'EINVAL', 'EXDEV'].includes((error as NodeJS.ErrnoException).code ?? '')
      ) {
        context.skip('Filesystem does not support forced reflinks');
        return;
      }
      throw error;
    }
    await unlink(probe);
    expect(await repository.reuseFileBlocks(source, target)).toBe(true);
    expect((await lstat(source)).ino).not.toBe((await lstat(target)).ino);
    expect((await lstat(target)).mode & 0o777).toBe(0o600);
    await writeFile(source, 'changed-source');
    expect(await readFile(target)).toEqual(body);
    await unlink(source);
    expect(await readFile(target)).toEqual(body);
    expect(await readdir(directory)).toEqual(['target']);
  });

  /** 同尺寸内容不同也必须保留原上传，不能仅凭数据库候选摘要替换。 */
  it('retains uploaded bytes when a same-size candidate differs', async () => {
    await writeFile(source, 'aaaa');
    await writeFile(target, 'bbbb');
    expect(await repository.reuseFileBlocks(source, target)).toBe(false);
    expect(await readFile(source, 'utf8')).toBe('aaaa');
    expect(await readFile(target, 'utf8')).toBe('bbbb');
    expect((await readdir(directory)).sort()).toEqual(['source', 'target']);
  });

  /** 缺失文件和符号链接拒绝复用，不替换目标或跟随其他路径。 */
  it('rejects missing and symlink candidates without modifying the upload', async () => {
    await writeFile(target, 'private-upload');
    expect(await repository.reuseFileBlocks(source, target)).toBe(false);
    await symlink(target, source);
    expect(await repository.reuseFileBlocks(source, target)).toBe(false);
    expect(await readFile(target, 'utf8')).toBe('private-upload');
    expect((await readdir(directory)).sort()).toEqual(['source', 'target']);
  });
});
