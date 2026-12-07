/** 为 API 创建独立构建上下文，仅合并同目录、同权限且字节相同的 ELF 共享库别名。
 * 输入为已有绝对构建目录和全新绝对输出目录；不修改来源，不读取容器或业务数据。
 * 保持所有工具路径和读到的字节，输出上下文及旁置来源收据；失败时保留现场并以非零退出。
 */
import assert from 'node:assert/strict';
import fs from 'node:fs';
import path from 'node:path';
import {createHash} from 'node:crypto';
import {fileURLToPath} from 'node:url';

const layers = ['postgres-runtime', 'geodata', 'certs', 'restic-runtime', 'identity', 'notices',
  'compression-runtime', 'profile-image-runtime', 'search-unicode-runtime', 'panorama-runtime',
  'photo-edit-image-runtime', 'photo-edit-metadata-runtime', 'restic-proxy-runtime', 'web-runtime', 'build-versions'];

/** digest 对公开运行文件计算内容摘要；符号链接由调用方限定在同一目录内再读取。 */
function digest(file) {
  return createHash('sha256').update(fs.readFileSync(file)).digest('hex');
}

/** optimizeSharedLibraries 只修改 root 下的普通 ELF .so 文件，返回可核验的别名与节省字节数。
 * 别名指向同一目录的普通文件，因此保留动态加载器的目录和 $ORIGIN；不同权限/内容绝不合并。
 * 已有符号链接、可执行程序、配置、证书、字体和许可证均保持原样。
 */
export function optimizeSharedLibraries(root) {
  const changes = [];
  /** visit 逐目录分组，不跨目录或稳定层合并，防止改变动态加载定位与层复用关系。 */
  function visit(directory) {
    const groups = new Map();
    for (const entry of fs.readdirSync(directory, {withFileTypes: true}).sort((a, b) => a.name.localeCompare(b.name, 'en'))) {
      const file = path.join(directory, entry.name);
      if (entry.isDirectory()) { visit(file); continue; }
      if (!entry.isFile() || !/^lib[^/]+\.so(?:\.[0-9.]+)?$/.test(entry.name)) continue;
      const bytes = fs.readFileSync(file);
      if (!bytes.subarray(0, 4).equals(Buffer.from([127, 69, 76, 70]))) continue;
      const mode = fs.statSync(file).mode & 0o7777;
      const sha256 = createHash('sha256').update(bytes).digest('hex');
      const key = `${mode}:${bytes.length}:${sha256}`;
      const group = groups.get(key) || [];
      group.push({file, mode, bytes: bytes.length, sha256});
      groups.set(key, group);
    }
    for (const group of groups.values()) {
      // 优先保留完整版本号的文件；只在相同目录里建立相对链接，避免宿主绝对路径进入镜像。
      group.sort((a, b) => b.file.length - a.file.length || a.file.localeCompare(b.file, 'en'));
      const [target, ...aliases] = group;
      for (const alias of aliases) {
        assert(fs.readFileSync(alias.file).equals(fs.readFileSync(target.file)));
        fs.unlinkSync(alias.file);
        fs.symlinkSync(path.basename(target.file), alias.file);
        assert.equal(digest(alias.file), alias.sha256);
        changes.push({path: path.relative(root, alias.file), target: path.basename(target.file),
          sha256: alias.sha256, savedBytes: alias.bytes});
      }
    }
  }
  visit(root);
  return changes;
}

/** prepare 将固定白名单上下文复制到全新目录，验证复制前后字节，再记录各稳定层的合并结果。 */
function prepare(source, output) {
  assert(source?.startsWith('/') && output?.startsWith('/'), 'Absolute source and fresh output required');
  source = fs.realpathSync(source);
  output = path.resolve(output);
  assert(!fs.existsSync(output) && !output.startsWith(source + '/'), 'Output must be fresh and outside source');
  assert(fs.readFileSync(path.join(source, 'binary')).subarray(0, 4).equals(Buffer.from([127, 69, 76, 70])));
  for (const name of ['binary', 'Dockerfile', '.dockerignore', ...layers]) assert(fs.existsSync(path.join(source, name)), `Missing context entry: ${name}`);
  fs.mkdirSync(path.dirname(output), {recursive: true, mode: 0o700});
  fs.mkdirSync(output, {mode: 0o700});
  const changes = [];
  for (const name of ['binary', 'Dockerfile', '.dockerignore', ...layers]) {
    fs.cpSync(path.join(source, name), path.join(output, name), {recursive: true, preserveTimestamps: true, verbatimSymlinks: true});
    if (layers.includes(name)) changes.push(...optimizeSharedLibraries(path.join(output, name)).map(change => ({layer: name, ...change})));
  }
  const receipt = {kind: 'same_directory_elf_alias_deduplication', binarySHA256: digest(path.join(output, 'binary')),
    sourceBinarySHA256: digest(path.join(source, 'binary')), savedBytes: changes.reduce((sum, item) => sum + item.savedBytes, 0),
    aliases: changes.length, changes, apiAndToolVersionsUnchanged: true};
  fs.writeFileSync(output + '.source.json', JSON.stringify(receipt, null, 2) + '\n', {mode: 0o600});
  console.log(JSON.stringify({aliases: receipt.aliases, savedBytes: receipt.savedBytes, binarySHA256: receipt.binarySHA256}));
}

if (process.argv[1] && path.resolve(process.argv[1]) === fileURLToPath(import.meta.url)) prepare(...process.argv.slice(2));
