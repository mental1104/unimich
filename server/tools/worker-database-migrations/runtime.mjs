/**
 * 读取stdin的一次JSON输入执行原历史迁移或schema drift检查，输出一行JSON后关闭全部数据库连接。
 * 父Go进程持有原200迁移锁；本工具还保留原Migrator的kysely_migrations_lock，不监听或消费任何服务。
 */
import {readFileSync} from 'node:fs';
import {Kysely} from 'kysely';
import {PostgresJSDialect} from 'kysely-postgres-js';
import postgres from 'postgres';
import {ConfigRepository, LoggingRepository, setBootstrapConfiguration} from './support.mjs';

/** main 输入仅接受parts连接与固定mode，迁移保留原名和允许无序补齐规则；错误退出时不输出输入内容。 */
async function main() {
  const request = JSON.parse(readFileSync(0, 'utf8'));
  if (!['migrate', 'drift'].includes(request.mode) || !['vector', 'vchord'].includes(request.vectorExtension)) {
    throw new Error('Invalid database maintenance request');
  }
  const connection = request.connection;
  if (!connection || typeof connection.host !== 'string' || typeof connection.password !== 'string') {
    throw new Error('Database maintenance connection required');
  }
  setBootstrapConfiguration({vectorExtension: request.vectorExtension, config: {connectionType: 'parts', ...connection}});
  const client = postgres({...connection, max: 4, onnotice: () => {}});
  const db = new Kysely({dialect: new PostgresJSDialect({postgres: client})});
  try {
    const {DatabaseRepository} = await import('./src/repositories/database.repository.js');
    const repo = new DatabaseRepository(db, new LoggingRepository(), new ConfigRepository());
    if (request.mode === 'migrate') {
      const migrations = await repo.runMigrations();
      console.log(JSON.stringify({migrations}));
    } else {
      const drift = await repo.getSchemaDrift();
      console.log(JSON.stringify({warnings: drift.items.length ? drift.asHuman() : []}));
    }
  } finally {
    await db.destroy();
  }
}

main().catch(() => {
  // 原始驱动错误可能含连接细节；业务阶段已写stderr，外层接收固定失败而不回显stdin。
  console.error('Database maintenance failed');
  process.exitCode = 1;
});
