/** 在隔离维护容器运行播放分流测试并编译两个运行模块；不连接业务数据库。 */
const fs = require('node:fs');
const path = require('node:path');
const { spawnSync } = require('node:child_process');
const assert = require('node:assert/strict');
const root = path.resolve(__dirname, '..');
const server = path.join(root, 'server');
const ts = require(path.join(server, 'node_modules/typescript'));

const result = spawnSync(process.execPath, [
  path.join(server, 'node_modules/vitest/vitest.mjs'), 'run', '--config', 'test/vitest.config.mjs',
  'src/services/hls.service.spec.ts', 'src/services/transcoding.service.spec.ts', '--maxWorkers=1',
], { cwd: server, stdio: 'inherit' });
assert.equal(result.status, 0, 'Playback routing tests failed');

/**
 * 将 src/ 导入转换为发布目录内的相对导入，不改变其他语法。
 * @param file 相对 server/src 的 TypeScript 路径。
 * @returns TypeScript 编译器转换器工厂。
 */
function imports(file) {
  return context => source => {
    /** @param node 当前 AST 节点。@returns 保留元数据、规范化导入后的节点。 */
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

for (const file of ['services/hls.service.ts', 'services/transcoding.service.ts']) {
  const compiled = ts.transpileModule(fs.readFileSync(path.join(server, 'src', file), 'utf8'), {
    fileName: file,
    compilerOptions: { target: ts.ScriptTarget.ES2024, module: ts.ModuleKind.ES2022, experimentalDecorators: true, emitDecoratorMetadata: true },
    transformers: { before: [imports(file)] },
    reportDiagnostics: true,
  });
  assert.ok(!compiled.diagnostics?.some(item => item.category === ts.DiagnosticCategory.Error));
  const dest = path.join(root, '.playback-release/dist', file.replace(/\.ts$/, '.js'));
  fs.mkdirSync(path.dirname(dest), { recursive: true });
  fs.writeFileSync(dest, compiled.outputText);
}
console.log('Playback routing tests and module compilation passed');
