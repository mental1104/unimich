import { createReadStream } from 'node:fs';
import { open, unlink } from 'node:fs/promises';
import { createInterface } from 'node:readline';
import { DatabaseSync } from 'node:sqlite';
import { writeReviewIndex } from 'src/media-ai/review-index.js';

/**
逐行从只读 PostgreSQL 导出的私有文件构建独立索引。仅创建新的目标文件，不覆盖已发布版本。
@param input 导出的 NDJSON 文件，首行包含账号和采集时间。
@param output 私有暂存目录中的新索引文件。失败后移除工具创建的不完整文件。
*/
async function build(input: string, output: string) {
  const source = createReadStream(input);
  const lines = createInterface({ input: source, crlfDelay: Infinity });
  const iterator = lines[Symbol.asyncIterator]();
  let db: DatabaseSync | undefined;
  let created = false;
  try {
    const head = await iterator.next();
    if (head.done) throw new Error('Empty media review export');
    const snapshot = JSON.parse(head.value);
    const file = await open(output, 'wx', 0o600);
    created = true;
    await file.close();
    db = new DatabaseSync(output);
    /** @returns 跳过头部，逐条解析已经属于同一所有者的评审及关系。 */
    async function* rows() {
      for (let next = await iterator.next(); !next.done; next = await iterator.next()) {
        if (next.value) yield JSON.parse(next.value) as unknown;
      }
    }
    const counts = await writeReviewIndex(db, snapshot, rows());
    console.info(JSON.stringify(counts));
  } catch (error) {
    db?.close();
    db = undefined;
    if (created) await unlink(output).catch(() => {});
    throw error;
  } finally {
    db?.close();
    lines.close();
    source.destroy();
  }
}

const [input, output] = process.argv.slice(2);
if (input && output) {
  // 不输出源路径、完整评语或出错记录。
  await build(input, output).catch(() => {
    console.error('Could not build media review index');
    process.exitCode = 1;
  });
} else {
  console.error('Expected a media review export and a new index path');
  process.exitCode = 1;
}
