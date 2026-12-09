/** 建立专用黑盒测试栈；不读取生产环境变量，不挂载图库，只使用本目录创建的 Docker 卷。 */
import { execFileSync } from 'node:child_process';
import { createHash, randomBytes } from 'node:crypto';
import { chmodSync, existsSync, mkdirSync, readFileSync, writeFileSync } from 'node:fs';
import { dirname, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

/** @param args Docker 参数，直接传递而不经过 shell。@returns Docker 的文本输出；失败直接抛出。 */
function docker(...args) {
  return execFileSync('docker', args, { encoding: 'utf8', maxBuffer: 8 * 1024 * 1024 });
}

/** @param reference 本地镜像引用。@returns 不可变的镜像 ID，避免标签更新导致同一轮基线漂移。 */
function imageId(reference) {
  return docker('image', 'inspect', reference, '--format', '{{.Id}}').trim();
}

const [action, directory] = process.argv.slice(2);
if (!['up', 'down', 'status', 'logs'].includes(action) || !directory) {
  throw new Error('Usage: node isolated-stack.mjs up|down|status|logs /absolute/private/state-directory');
}
const state = resolve(directory);
const repository = resolve(dirname(fileURLToPath(import.meta.url)), '../../..');
if (!directory.startsWith('/') || state === repository || state.startsWith(repository + '/')) {
  throw new Error('State directory must be absolute and outside the repository');
}
mkdirSync(state, { recursive: true, mode: 0o700 });
// NAS 共享目录的继承 ACL 可能覆盖创建模式，必须在写入凭据前显式收紧父目录。
chmodSync(state, 0o700);
const file = resolve(state, 'compose.json');
const project = `immich-contract-${createHash('sha256').update(state).digest('hex').slice(0, 10)}`;
if (!existsSync(file)) {
  if (action !== 'up') throw new Error('No owned stack exists');
  if (!process.env.CONTRACT_API_IMAGE) throw new Error('CONTRACT_API_IMAGE must identify the baseline image');
  const api = imageId(process.env.CONTRACT_API_IMAGE);
  // 冷恢复探针仍使用原 Go 内部入口；不将 shell 命令或任意参数引入隔离栈。
  const restoreProbe = process.env.CONTRACT_RESTORE_HEALTH_PROBE === 'true';
  if (restoreProbe && JSON.parse(docker('image', 'inspect', api))[0].Config.Entrypoint?.join(' ') !== '/immich-api') {
    throw new Error('Restore health probe requires the native Go API image');
  }
  const worker = imageId(process.env.CONTRACT_WORKER_IMAGE || process.env.CONTRACT_API_IMAGE);
  const workerSupervisor = process.env.CONTRACT_WORKER_SUPERVISOR === 'true';
  if (workerSupervisor && JSON.parse(docker('image', 'inspect', api))[0].Config.Entrypoint?.join(' ') !== '/immich-api') {
    throw new Error('Microservices-only supervisor requires the native Go API image');
  }
  const workerSource = workerSupervisor
    ? readFileSync(resolve(repository, 'server/test/compatibility/reference/typescript-worker-supervisor.mjs'), 'utf8')
    : undefined;
  const postgres = imageId(process.env.CONTRACT_DB_IMAGE || 'homelab-postgres:17.11-vchord0.4.3-vector0.8.1-20261110');
  const redis = imageId(process.env.CONTRACT_REDIS_IMAGE || 'valkey/valkey:9');
  // 仅专用测试栈显式启用原开发分支；后台仍使用 production，避免扩大主应用迁移/日志行为。
  const apiEnvironment = process.env.CONTRACT_API_ENV || 'production';
  if (!['production', 'development'].includes(apiEnvironment)) throw new Error('Unsupported isolated API environment');
  const password = randomBytes(32).toString('hex');
  const environment = {
    DB_HOSTNAME: 'database',
    DB_USERNAME: 'postgres',
    DB_PASSWORD: password,
    DB_DATABASE_NAME: 'immich',
    REDIS_HOSTNAME: 'redis',
    IMMICH_MACHINE_LEARNING_ENABLED: 'false',
    IMMICH_ENV: 'production',
    IMMICH_IGNORE_MOUNT_CHECK_ERRORS: 'true',
    IMMICH_LOG_LEVEL: 'warn',
    ...(process.env.CONTRACT_CONTENT_STORAGE === 'true' ? { IMMICH_FORK_CONTENT_STORAGE_ENABLED: 'true' } : {}),
    TZ: 'UTC',
  };
  // API 与原有 worker 使用相同冻结镜像和独立角色；重构时只替换 API 镜像。
  /** @param role API 或保留的后台 worker 角色。@returns 只访问测试卷及测试依赖的容器配置。 */
  const service = (role) => ({
    image: role === 'api' ? api : worker,
    ...(role === 'api' && restoreProbe ? { command: ['--restore-health-check'] } : {}),
    // 原 worker 镜像保持不变；将版本化启动器作为独立 Node 输入，既不挂载源代码也不复制进 Go API 镜像。
    ...(role === 'microservices' && workerSupervisor
      ? { init: true, entrypoint: ['node', '--input-type=module', '-e'], command: [workerSource.replaceAll('$', () => '$$')] }
      : {}),
    pull_policy: 'never',
    environment: { ...environment, ...(role === 'api' ? { IMMICH_ENV: apiEnvironment } : {}), IMMICH_WORKERS_INCLUDE: role },
    volumes: ['media:/data'],
    restart: 'no',
    cpu_shares: 256,
    mem_limit: '2g',
    depends_on: { database: { condition: 'service_healthy' }, redis: { condition: 'service_started' } },
  });
  const compose = {
    name: project,
    services: {
      database: {
        image: postgres,
        pull_policy: 'never',
        environment: { POSTGRES_PASSWORD: password, POSTGRES_DB: 'immich' },
        volumes: ['database:/var/lib/postgresql/data'],
        shm_size: '128mb',
        mem_limit: '1g',
        healthcheck: {
          test: ['CMD-SHELL', 'pg_isready -U postgres -d immich'],
          interval: '2s',
          timeout: '5s',
          retries: 40,
        },
      },
      redis: {
        image: redis,
        pull_policy: 'never',
        mem_limit: '256m',
        command: ['valkey-server', '--save', '', '--appendonly', 'no'],
      },
      api: service('api'),
      worker: service('microservices'),
    },
    networks: {
      default: { internal: true, ipam: { config: [{ subnet: process.env.CONTRACT_SUBNET || '10.245.25.0/28' }] } },
    },
    volumes: { database: {}, media: {} },
  };
  writeFileSync(file, JSON.stringify(compose, null, 2) + '\n', { mode: 0o600 });
  chmodSync(file, 0o600);
  writeFileSync(
    resolve(state, 'identity.json'),
    JSON.stringify(
      { project, api, worker, postgres, redis, ...(workerSupervisor ? { workerSupervisorSHA256: createHash('sha256').update(workerSource).digest('hex') } : {}), endpointDiscovery: 'owned internal Docker network' },
      null,
      2,
    ),
  );
}
const compose = JSON.parse(readFileSync(file, 'utf8'));
if (compose.name !== project || Object.keys(compose.services).sort().join() !== 'api,database,redis,worker') {
  throw new Error('Stack ownership mismatch');
}
const prefix = ['compose', '-p', project, '-f', file];
// down 保留证据和专用卷；清空测试卷必须单独明确执行，不能扩大到其他 compose 项目。
const commands = { up: ['up', '-d'], down: ['down'], status: ['ps'], logs: ['logs', '--no-color', '--tail', '120'] };
process.stdout.write(docker(...prefix, ...commands[action]));
