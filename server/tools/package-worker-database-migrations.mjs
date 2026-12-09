/**
 * 将原历史迁移和数据库 schema 编译为独立的一次性维护工具；不携带 TypeScript worker 或 HTTP 服务。
 * 输入为原 server 目录和全新输出目录，依赖构建环境已有的 TypeScript 与原第三方包。
 * 原迁移仅按标准 TypeScript 编译和解析 src/ 别名，名称、SQL、迁移账本及源文件均不改写。
 */
import assert from 'node:assert/strict';
import {createHash} from 'node:crypto';
import {cpSync, existsSync, mkdirSync, readFileSync, readdirSync, realpathSync, writeFileSync} from 'node:fs';
import {createRequire} from 'node:module';
import {dirname, join, relative, resolve} from 'node:path';
import {fileURLToPath} from 'node:url';

/** packageWorkerDatabaseMigrations 编译原 serverRoot 的维护子集到 output；输出必须尚不存在，失败保留现场供诊断。
 * 返回原源码摘要清单；只读取构建依赖，不连接数据库或执行迁移。
 */
export function packageWorkerDatabaseMigrations(serverRoot, output) {
  serverRoot = resolve(serverRoot);
  if (existsSync(join(serverRoot, 'db/history/package.json'))) serverRoot = join(serverRoot, 'db/history');
  output = resolve(output);
  assert(!existsSync(output), 'Database migration output must be new');
  const require = createRequire(join(serverRoot, 'package.json'));
  const ts = require('typescript');
  const sources = new Map();
  mkdirSync(output, {recursive: true});
  writeFileSync(join(output, 'package.json'), JSON.stringify({name: 'unimich-historical-database-migrations', private: true, type: 'module'}, null, 2) + '\n');

  /** source 读取原相对路径并登记摘要；清单保留完整原文件而非抽取后的片段。 */
  function source(file) {
    const text = readFileSync(join(serverRoot, 'src', file), 'utf8');
    sources.set(file, createHash('sha256').update(text).digest('hex'));
    return text;
  }

  /** declarations 从原 file 按语法节点抽取指定 names；缺少原符号直接报错，避免默默编译替代实现。 */
  function declarations(file, names) {
    const text = source(file);
    const parsed = ts.createSourceFile(file, text, ts.ScriptTarget.Latest, true);
    return names.map(name => {
      const statement = parsed.statements.find(item => item.name?.text === name ||
        (ts.isVariableStatement(item) && item.declarationList.declarations.some(declaration => declaration.name.getText(parsed) === name)));
      assert(statement, 'Missing original database declaration: ' + file + ':' + name);
      return statement.getFullText(parsed);
    }).join('\n');
  }

  /** compile 将 text 编译到与原 file 一致的相对目录；仅将运行时 src/ 引用解析为普通相对引用。 */
  function compile(file, text) {
    const target = join(output, 'src', file.replace(/\.ts$/, '.js'));
    const result = ts.transpileModule(text, {fileName: file, compilerOptions: {
      target: ts.ScriptTarget.ES2022, module: ts.ModuleKind.ES2022, experimentalDecorators: true,
    }, reportDiagnostics: true});
    assert(!result.diagnostics?.some(item => item.category === ts.DiagnosticCategory.Error), 'Database source compilation failed: ' + file);
    const rewritten = result.outputText.replace(/((?:from\s+|import\s*)['"])src\/([^'"]+)(['"])/g, (_whole, prefix, path, quote) => {
      let destination = relative(dirname(target), join(output, 'src', path));
      if (!destination.startsWith('.')) destination = './' + destination;
      return prefix + destination + quote;
    });
    mkdirSync(dirname(target), {recursive: true});
    writeFileSync(target, rewritten);
  }

  // 只抽取迁移/schema需要的原枚举，避免把插件、DTO校验器和应用服务引入维护进程。
  compile('enum.ts', declarations('enum.ts', [
    'DatabaseExtension', 'DatabaseLock', 'VectorIndex', 'AlbumUserRole', 'AssetStatus', 'AssetVisibility',
    'ChecksumAlgorithm', 'SourceType', 'VideoCodec', 'AssetOrder', 'NotificationLevel', 'UserStatus', 'UserMetadataKey',
  ]));
  compile('dtos/person.dto.ts', declarations('dtos/person.dto.ts', ['PersonUserRole']));
  compile('constants.ts', `import {SemVer} from 'semver';\nimport {DatabaseExtension,VectorIndex} from 'src/enum.js';\n` +
    declarations('constants.ts', ['ErrorMessages', 'POSTGRES_VERSION_RANGE', 'VECTORCHORD_VERSION_RANGE', 'VECTOR_VERSION_RANGE',
      'EXTENSION_NAMES', 'VECTOR_EXTENSIONS', 'VECTOR_INDEX_TABLES', 'VECTORCHORD_LIST_SLACK_FACTOR']) +
    '\nexport const serverVersion = new SemVer(' + JSON.stringify(JSON.parse(readFileSync(join(serverRoot, 'package.json'))).version) + ');\n');
  compile('utils/database.ts', `import {DatabaseExtension} from 'src/enum.js';\n` +
    declarations('utils/database.ts', ['ASSET_CHECKSUM_CONSTRAINT', 'isCJK', 'tokenizeForSearch', 'vectorIndexQuery']));
  compile('decorators.ts', `import {Column,BeforeUpdateTrigger} from '@immich/sql-tools';\nimport {immich_uuid_v7,updated_at} from 'src/schema/functions.js';\n` +
    declarations('decorators.ts', ['GeneratedUuidV7Column', 'UpdateIdColumn', 'CreateIdColumn', 'PrimaryGeneratedUuidV7Column', 'UpdatedAtTrigger']) +
    '\nexport {GenerateSql} from "../support.mjs";\n');
  compile('repositories/database.repository.ts', source('repositories/database.repository.ts')
    .replaceAll("from '@nestjs/common'", "from '../../support.mjs'")
    .replaceAll("from 'nestjs-kysely'", "from '../../support.mjs'"));
  // schema树及全部历史迁移按原文件逐个编译；也包含原索引/触发器/函数的 schema drift 参考。
  /** walk 遍历 schema 下的原文件，保持完整相对路径和扩展名去除规则。 */
  function walk(directory) {
    for (const entry of readdirSync(join(serverRoot, 'src', directory), {withFileTypes: true})) {
      const file = join(directory, entry.name);
      if (entry.isDirectory()) walk(file);
      else if (file.endsWith('.ts')) compile(file, source(file));
    }
  }
  walk('schema');
  const here = dirname(fileURLToPath(import.meta.url));
  for (const file of ['runtime.mjs', 'support.mjs']) cpSync(join(here, 'worker-database-migrations', file), join(output, file));
  for (const file of ['config.repository', 'logging.repository']) {
    const target = join(output, 'src/repositories', file + '.js');
    writeFileSync(target, `export {${file.startsWith('config') ? 'ConfigRepository' : 'LoggingRepository'}} from '../../support.mjs';\n`);
  }

  // 复制实际已解析的纯JS依赖及其许可。每个包保留自己的依赖树，避免平铺导致不同版本被错误替换。
  const packageManifest = [];
  /** copyPackage 从 parent 的实际解析路径复制 name 及依赖；祖先命中时创建相对链接以终止循环。 */
  function copyPackage(name, parent, destination, ancestors = new Map()) {
    const scopedRequire = createRequire(join(parent, 'package.json'));
    let entry = scopedRequire.resolve(name);
    let base = dirname(realpathSync(entry));
    while (!existsSync(join(base, 'package.json')) || JSON.parse(readFileSync(join(base, 'package.json'))).name !== name) {
      const next = dirname(base);
      assert(next !== base, 'Dependency package root unavailable: ' + name);
      base = next;
    }
    const metadata = JSON.parse(readFileSync(join(base, 'package.json')));
    const ancestor = ancestors.get(base);
    if (ancestor) {
      // 已有祖先的Node查找规则会自动命中，不创建可能越过产物边界的链接。
      return;
    }
    cpSync(base, destination, {recursive: true, filter: path => !relative(base, path).split('/').includes('node_modules')});
    packageManifest.push({name, version: metadata.version});
    const next = new Map(ancestors).set(base, destination);
    for (const dependency of Object.keys(metadata.dependencies || {})) {
      copyPackage(dependency, base, join(destination, 'node_modules', dependency), next);
    }
  }
  for (const name of ['@immich/sql-tools', 'async-lock', 'kysely', 'kysely-postgres-js', 'postgres', 'semver', 'zod']) {
    copyPackage(name, serverRoot, join(output, 'node_modules', name));
  }
  const manifest = {kind: 'unimich_historical_database_maintenance', version: 1,
    sourceFiles: Object.fromEntries([...sources].sort(([a], [b]) => a.localeCompare(b))),
    migrationNames: [...sources.keys()].filter(file => file.startsWith('schema/migrations/')).map(file => file.slice('schema/migrations/'.length, -3)).sort(),
    packages: packageManifest, servicesIncluded: false, httpListener: false, persistentWorker: false};
  writeFileSync(join(output, 'SOURCE.json'), JSON.stringify(manifest, null, 2) + '\n');
  // 保留本项目及上游许可；工具只在显式构建时生成，不修改原历史源。
  if (existsSync(join(serverRoot, '../LICENSE'))) cpSync(join(serverRoot, '../LICENSE'), join(output, 'LICENSE'));
  return manifest;
}

if (process.argv[1] && resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  const [serverRoot, output] = process.argv.slice(2);
  assert(serverRoot && output, 'Expected original server directory and new output directory');
  const manifest = packageWorkerDatabaseMigrations(serverRoot, output);
  console.log(JSON.stringify({kind: manifest.kind, migrations: manifest.migrationNames.length, sourceFiles: Object.keys(manifest.sourceFiles).length}));
}
