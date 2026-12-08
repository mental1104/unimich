/** 编译内容存储过渡模块并构建独立本地 worker；不启动、推送或替换生产服务。输入：输出镜像标签。 */
import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { createRequire } from 'node:module';
import { readFileSync, writeFileSync, mkdirSync, copyFileSync, rmSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '../../..');
const server = path.join(root, 'server');
const ts = createRequire(import.meta.url)(path.join(server, 'node_modules/typescript'));
const tag = process.argv[2];
assert.match(tag ?? '', /^unimich-worker:[a-zA-Z0-9_.-]+$/);
const source = 'sha256:253a55c778013c7aaf16ad84415b6d4d4286cbef677679e7fc59bf2597ec2273';
const frozen = 'unimich-worker-content-base:' + source.slice(7);
execFileSync('docker', ['tag', source, frozen]);
const folder = path.join(root, 'build/content-worker');
// 该目录只容纳本构建器生成的模块，清除上次白名单留下的文件，避免误带已移除模块。
rmSync(folder, { recursive: true, force: true });
mkdirSync(folder, { recursive: true });

/** @param file 原始模块相对 src 路径。@returns 仅转换内部 src/ 导入，保留运行镜像模块布局。 */
function imports(file) {
  return context => source => {
    /** @param node 原始 AST。@returns 保持导入语义的相对路径 AST。 */
    function visit(node) {
      if (ts.isImportDeclaration(node) && ts.isStringLiteral(node.moduleSpecifier) && node.moduleSpecifier.text.startsWith('src/')) {
        let spec = path.posix.relative(path.posix.dirname(file), node.moduleSpecifier.text.slice(4));
        if (!spec.startsWith('.')) spec = './' + spec;
        return ts.factory.updateImportDeclaration(node, node.modifiers, node.importClause, ts.factory.createStringLiteral(spec), node.attributes);
      }
      return ts.visitEachChild(node, visit, context);
    }
    return ts.visitNode(source, visit);
  };
}
const files = ['repositories/asset.repository.ts', 'services/metadata.service.ts', 'services/media.service.ts',
  'services/asset.service.ts', 'services/storage-template.service.ts', 'services/storage.service.ts', 'services/timeline-date.service.ts',
  'services/transcoding.service.ts', 'services/insta360-preview.service.ts',
  'utils/global-content.ts', 'utils/external-content-match.ts', 'utils/iphone-backup-heif.ts',
  'schema/migrations/1796688000000-ForkGlobalContentStorage.ts', 'schema/migrations/1796688000001-ForkContentPossessionIndexes.ts',
  'schema/migrations/1796688000002-ForkContentInventoryCoordination.ts'];
for (const file of files) {
  const result = ts.transpileModule(readFileSync(path.join(server, 'src', file), 'utf8'), {
    fileName: file, compilerOptions: { target: ts.ScriptTarget.ES2024, module: ts.ModuleKind.ES2022,
      experimentalDecorators: true, emitDecoratorMetadata: true }, transformers: { before: [imports(file)] }, reportDiagnostics: true,
  });
  assert(!result.diagnostics?.some(value => value.category === ts.DiagnosticCategory.Error), 'Module compilation failed');
  const output = path.join(folder, 'dist', file.replace(/\.ts$/, '.js'));
  mkdirSync(path.dirname(output), { recursive: true }); writeFileSync(output, result.outputText);
}
copyFileSync(path.join(server, 'src/schema/migrations/ORDER'), path.join(folder, 'dist/schema/migrations/ORDER'));
// 原生回填消费者单独按显式命令运行，不依附上传请求，也不随旧 worker 启动全库任务。
copyFileSync(path.join(root, 'build/content-inventory'), path.join(folder, 'content-inventory'));
writeFileSync(path.join(folder, 'Dockerfile'), `FROM ${frozen}\nCOPY dist/ /usr/src/app/server/dist/\nCOPY content-inventory /usr/local/bin/content-inventory\nLABEL com.unimich.purpose="global-content-worker-candidate"\n`);
execFileSync('docker', ['build', '-t', tag, folder], { stdio: 'inherit' });
console.log(JSON.stringify({ modules: files.length, source, tag, productionDeployed: false }));
