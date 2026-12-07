/** 编译按需全景白名单模块；保留正式镜像中其余服务端模块和硬件播放实现。 */
const fs = require('node:fs');
const path = require('node:path');
const assert = require('node:assert/strict');
const root = path.resolve(__dirname, '..'), server = path.join(root, 'server');
const ts = require(path.join(server, 'node_modules/typescript'));
/** @param file src 相对路径。@returns 仅将内部 src/ 导入转为发布目录中的相对路径。 */
function imports(file) {
  return context => source => {
    /** @param node 原始 AST 节点。@returns 保持模块语义的发布节点。 */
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
const files = ['controllers/index.ts', 'controllers/insta360-preview.controller.ts', 'services/index.ts',
  'services/insta360-preview.service.ts', 'utils/insta360-preview.ts', 'bin/insta360-preview.ts',
  'utils/insta360-stream.ts', 'bin/insta360-stream.ts'];
for (const file of files) {
  const result = ts.transpileModule(fs.readFileSync(path.join(server, 'src', file), 'utf8'), {
    fileName: file, compilerOptions: { target: ts.ScriptTarget.ES2024, module: ts.ModuleKind.ES2022,
      experimentalDecorators: true, emitDecoratorMetadata: true }, transformers: { before: [imports(file)] }, reportDiagnostics: true,
  });
  assert.ok(!result.diagnostics?.some(item => item.category === ts.DiagnosticCategory.Error));
  const output = path.join(root, '.insta360-release/dist', file.replace(/\.ts$/, '.js'));
  fs.mkdirSync(path.dirname(output), { recursive: true }); fs.writeFileSync(output, result.outputText);
}
console.log(`Compiled ${files.length} isolated panorama modules`);
