/** 从锁定依赖的已发布 JS 装饰器静态提取路由；不导入依赖、不创建应用或运行服务。 */
import assert from 'node:assert/strict';
import { createHash } from 'node:crypto';
import { readFile, writeFile } from 'node:fs/promises';
import { createRequire } from 'node:module';
import { resolve, sep } from 'node:path';

assert(
  process.argv[2] && process.argv[3],
  'Usage: node extract-backup-module.mjs <extracted-package-dir> <npm-archive.tgz>',
);
const root = resolve(process.argv[2]) + sep;
const project = new URL('../../../', import.meta.url);
const packageInfo = JSON.parse(await readFile(root + 'package.json', 'utf8'));
const projectInfo = JSON.parse(await readFile(new URL('server/package.json', project), 'utf8'));
assert.equal(packageInfo.name, '@futo-org/backups-orchestrator-api');
assert.equal(packageInfo.version, projectInfo.dependencies[packageInfo.name]);
const archive = await readFile(process.argv[3]);
const integrity = 'sha512-' + createHash('sha512').update(archive).digest('base64');
assert(
  (await readFile(new URL('pnpm-lock.yaml', project), 'utf8')).includes(integrity),
  'Archive does not match the pinned lock integrity',
);
const require = createRequire(new URL('server/package.json', project));
const ts = require('typescript');
const moduleText = await readFile(root + 'dist/orchestrationApi.module.js', 'utf8');
const module = ts.createSourceFile('module.js', moduleText, ts.ScriptTarget.Latest, true);
const controllers = new Map();
for (const statement of module.statements) {
  if (ts.isImportDeclaration(statement) && statement.moduleSpecifier.text.startsWith('./controllers/'))
    for (const item of statement.importClause.namedBindings.elements)
      controllers.set(item.name.text, 'dist/' + statement.moduleSpecifier.text.slice(2));
}
const routes = [];
const hashes = { 'dist/orchestrationApi.module.js': createHash('sha256').update(moduleText).digest('hex') };
for (const [name, file] of controllers) {
  const text = await readFile(root + file, 'utf8');
  hashes[file] = createHash('sha256').update(text).digest('hex');
  const source = ts.createSourceFile(file, text, ts.ScriptTarget.Latest, true);
  let prefix;
  // 已编译装饰器分别装饰类与 prototype 方法；拒绝推测动态前缀。
  for (const statement of source.statements) {
    if (!ts.isExpressionStatement(statement) || !ts.isBinaryExpression(statement.expression)) continue;
    const call = statement.expression.right;
    if (!ts.isCallExpression(call) || call.expression.getText() !== '__decorate') continue;
    const entry = call.arguments[0]?.elements?.find(
      (value) => ts.isCallExpression(value) && value.expression.getText() === 'Controller',
    );
    if (entry) {
      assert(ts.isStringLiteral(entry.arguments[0]));
      prefix = entry.arguments[0].text;
    }
  }
  assert(prefix !== undefined, `No prefix for ${name}`);
  for (const statement of source.statements) {
    if (
      !ts.isExpressionStatement(statement) ||
      !ts.isCallExpression(statement.expression) ||
      statement.expression.expression.getText() !== '__decorate'
    )
      continue;
    const call = statement.expression;
    const decorators = call.arguments[0]?.elements || [];
    const route = decorators.find(
      (value) =>
        ts.isCallExpression(value) &&
        ['Get', 'Post', 'Put', 'Patch', 'Delete', 'Head', 'Options'].includes(value.expression.getText()),
    );
    if (!route) continue;
    const suffix = route.arguments[0]?.text || '';
    const method = route.expression.getText().toUpperCase();
    const apiOperation = decorators.find(
      (value) => ts.isCallExpression(value) && value.expression.getText() === 'ApiOperation',
    );
    const fields = Object.fromEntries(
      (apiOperation?.arguments[0]?.properties || [])
        .filter(ts.isPropertyAssignment)
        .map((property) => [property.name.getText(), property.initializer.text]),
    );
    const httpCode = decorators.find((value) => ts.isCallExpression(value) && value.expression.getText() === 'HttpCode')
      ?.arguments[0];
    const code = httpCode
      ? ts.isNumericLiteral(httpCode)
        ? Number(httpCode.text)
        : { OK: 200, CREATED: 201, NO_CONTENT: 204, ACCEPTED: 202 }[httpCode.getText().split('.').at(-1)]
      : method === 'POST'
        ? 201
        : 200;
    assert(code, `Unknown status ${httpCode?.getText()}`);
    const input = decorators
      .filter((value) => ts.isCallExpression(value) && value.expression.getText() === '__param')
      .map((value) => value.arguments[1])
      .filter((value) => ts.isCallExpression(value))
      .map((value) => value.expression.getText());
    const types =
      decorators
        .find(
          (value) =>
            ts.isCallExpression(value) &&
            value.expression.getText() === '__metadata' &&
            value.arguments[0]?.text === 'design:paramtypes',
        )
        ?.arguments[1]?.elements?.map((value) => value.getText()) || [];
    routes.push({
      operationId: `Futo${name}_${call.arguments[2].text}`,
      declaredOperationId: fields.operationId,
      method,
      path: `/${prefix}/${suffix}`
        .replace(/\/+/g, '/')
        .replace(/\/$/, '')
        .replace(/:([A-Za-z0-9_]+)/g, '{$1}'),
      summary: fields.summary,
      successStatus: code,
      publicProviderRoute: decorators.some(
        (value) => ts.isCallExpression(value) && value.expression.getText() === 'PublicRoute',
      ),
      inputDecorators: input,
      inputTypes: types,
      source: `${packageInfo.name}@${packageInfo.version}/${file}:${source.getLineAndCharacterOfPosition(statement.getStart(source)).line + 1}`,
    });
  }
}
const manifest = {
  package: packageInfo.name,
  version: packageInfo.version,
  integrity,
  registrationSource: 'server/src/app.module.ts',
  controllerCount: controllers.size,
  sourceHashes: hashes,
  routes,
};
await writeFile(new URL('supplemental-routes.json', import.meta.url), JSON.stringify(manifest, null, 2) + '\n');
console.log(JSON.stringify({ controllers: controllers.size, routes: routes.length }));
