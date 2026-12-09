/**
 * 只读选取明确授权账号的少量原片，复制为隔离 API 测试的私人样本；不创建源账号会话或修改生产数据库。
 * 参数：绝对私人状态目录、源 API 容器名、明确账号名。每种格式最多一个、每份不超过 16 MiB。
 * 凭据只在内存和子进程环境中使用；文件路径与原始摘要只写入 0700 目录，标准输出仅给出格式和大小。
 */
import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { createHash } from 'node:crypto';
import { chmodSync, closeSync, constants, existsSync, fstatSync, mkdirSync, openSync, readFileSync, writeFileSync } from 'node:fs';
import { dirname, extname, isAbsolute, relative, resolve, sep } from 'node:path';
import { fileURLToPath } from 'node:url';

const [stateArgument, apiName, account] = process.argv.slice(2);
assert(stateArgument && isAbsolute(stateArgument), 'An absolute private state directory is required');
assert.match(apiName ?? '', /^[a-zA-Z0-9_.-]+$/);
assert.match(account ?? '', /^[a-zA-Z0-9_.-]{1,64}$/);
const root = resolve(dirname(fileURLToPath(import.meta.url)), '../../..');
const state = resolve(stateArgument);
assert(state !== root && !state.startsWith(root + sep), 'Private samples must remain outside the repository');
const folder = resolve(state, 'real-samples');
assert(!existsSync(resolve(folder, 'manifest.json')), 'Samples already prepared; reuse the recorded manifest');
mkdirSync(folder, { recursive: true, mode: 0o700 });
chmodSync(state, 0o700); chmodSync(folder, 0o700);

/** docker 对固定参数 args 执行只读检查；options 可传只读 SQL 和不回显的凭据环境。 */
function docker(args, options = {}) {
  return execFileSync('docker', args, { encoding: 'utf8', maxBuffer: 4 * 1024 * 1024, ...options });
}

const api = JSON.parse(docker(['inspect', apiName]))[0];
const environment = Object.fromEntries(api.Config.Env.map(value => {
  const split = value.indexOf('='); return [value.slice(0, split), value.slice(split + 1)];
}));
const databaseName = environment.DB_DATABASE_NAME;
const databaseRole = environment.DB_USERNAME;
assert(databaseName && databaseRole && environment.DB_HOSTNAME, 'Source database configuration incomplete');
// 仅用源容器已配置的数据库容器及共同 Docker 网络，不猜测 IP 或读取其他数据库。
const database = JSON.parse(docker(['inspect', environment.DB_HOSTNAME]))[0];
assert(Object.keys(database.NetworkSettings.Networks).some(name => name in api.NetworkSettings.Networks), 'Source database is not on the API network');

/** sourceSQL 在显式只读事务中执行 statement；返回 JSON，不写会话、资产或索引，也不输出连接凭据。 */
function sourceSQL(statement) {
  const output = docker(['exec', '-i', '-e', 'PGPASSWORD', database.Id, 'psql', '-XAtq', '-v', 'ON_ERROR_STOP=1', '-U', databaseRole, '-d', databaseName], {
    env: { ...process.env, PGPASSWORD: environment.DB_PASSWORD ?? '' },
    input: "BEGIN READ ONLY; SET LOCAL statement_timeout='15s';\n" + statement + '\nCOMMIT;\n',
  });
  return JSON.parse(output.trim());
}

const owners = sourceSQL(`SELECT coalesce(json_agg(id),'[]'::json) FROM "user" WHERE "deletedAt" IS NULL AND (lower(name)=lower('${account}') OR lower(split_part(email,'@',1))=lower('${account}'));`);
assert.equal(owners.length, 1, 'The requested account must resolve to exactly one active user');
assert.match(owners[0], /^[a-f0-9-]{36}$/i);
const samples = sourceSQL(`SELECT coalesce(json_agg(sample),'[]'::json) FROM (VALUES ('jpeg'),('png'),('heic'),('mp4'),('nef')) AS requested(format)
CROSS JOIN LATERAL (
  SELECT requested.format, a.id, a."originalPath" AS path, e."fileSizeInByte" AS size,
    encode(CASE WHEN a."checksumAlgorithm"='sha1' THEN a.checksum ELSE a."contentChecksum" END,'hex') AS expected_sha1
  FROM asset a JOIN asset_exif e ON e."assetId"=a.id
  WHERE a."ownerId"='${owners[0]}'::uuid AND a."deletedAt" IS NULL AND NOT a."isOffline" AND a."backupSourceId" IS NULL
    AND e."fileSizeInByte">0 AND e."fileSizeInByte"<=16777216
    AND CASE requested.format WHEN 'jpeg' THEN lower(a."originalPath") ~ '\\.(jpe?g)$' ELSE lower(a."originalPath") LIKE '%.'||requested.format END
  ORDER BY a.id LIMIT 1
) sample;`);
assert(samples.length > 0, 'No bounded real samples found for the requested account');

/** hostPath 将数据库容器路径 path 映射到源 API 已声明的 bind mount；返回只读宿主路径。 */
function hostPath(path) {
  assert(isAbsolute(path), 'Absolute registered original path required');
  const mount = api.Mounts.filter(value => value.Type === 'bind' && (path === value.Destination || path.startsWith(value.Destination + '/')))
    .sort((a, b) => b.Destination.length - a.Destination.length)[0];
  assert(mount, 'Original does not belong to a source bind mount');
  const result = resolve(mount.Source, relative(mount.Destination, path));
  assert(result.startsWith(resolve(mount.Source) + sep), 'Original escaped its source mount');
  return result;
}

/** signature 从打开文件的 stat 取稳定读取标记；变化即拒绝把样本当成确定版本。 */
function signature(stat) { return [stat.dev, stat.ino, stat.size, stat.mtimeNs, stat.ctimeNs].join(':'); }

const manifest = { kind: 'private_authorized_content_samples', sourceImage: api.Image, sourceAccount: account, sourceOwnerID: owners[0], samples: [] };
for (const sample of samples) {
  const source = hostPath(sample.path);
  const fd = openSync(source, constants.O_RDONLY | constants.O_NOFOLLOW);
  let bytes, before;
  try {
    before = fstatSync(fd, { bigint: true });
    assert(before.isFile() && before.size > 0 && before.size <= 16777216, 'Source sample exceeds the bounded read');
    bytes = readFileSync(fd);
    assert.equal(signature(before), signature(fstatSync(fd, { bigint: true })), 'Source changed during sample read');
    assert.equal(BigInt(bytes.length), before.size, 'Incomplete source read');
  } finally { closeSync(fd); }
  const extension = extname(source).toLowerCase();
  assert.match(extension, /^\.[a-z0-9]+$/);
  const file = `sample-${manifest.samples.length + 1}${extension}`;
  const sha1 = createHash('sha1').update(bytes).digest('hex');
  const sha256 = createHash('sha256').update(bytes).digest('hex');
  writeFileSync(resolve(folder, file), bytes, { mode: 0o600, flag: 'wx' });
  manifest.samples.push({ file, format: sample.format, bytes: bytes.length, sha1, sha256, sourceAssetID: sample.id, sourcePath: source,
    sourceSignature: signature(before), databaseChecksumMatched: sample.expected_sha1 === sha1 });
}
writeFileSync(resolve(folder, 'manifest.json'), JSON.stringify(manifest, null, 2) + '\n', { mode: 0o600, flag: 'wx' });
console.log(JSON.stringify({ kind: manifest.kind, sourceReadOnly: true, samples: manifest.samples.map(value => ({ format: value.format, bytes: value.bytes, databaseChecksumMatched: value.databaseChecksumMatched })) }));
