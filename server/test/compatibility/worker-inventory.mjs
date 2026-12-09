/**
 * 从当前 TypeScript 枚举与实际注册服务生成 worker 迁移清单；不连接 Redis/数据库或启动消费者。
 * 无参数时校验已生成清单，--write 更新清单；仅修改 docs/engineering/go-worker/inventory.json。
 * 依赖服务端已安装的 TypeScript。结构歧义、漏注册、重复处理器或清单漂移均以非零退出。
 */
import assert from 'node:assert/strict';
import { createHash } from 'node:crypto';
import { readFileSync, readdirSync, mkdirSync, writeFileSync } from 'node:fs';
import { createRequire } from 'node:module';
import { dirname, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

const root = resolve(dirname(fileURLToPath(import.meta.url)), '../../..');
const ts = createRequire(resolve(root, 'server/package.json'))('typescript');
const hashes = new Map();

/** parse 对仓库相对 path 读取并解析 TypeScript；记录摘要，不执行源码或导入初始化逻辑。 */
function parse(path) {
  const source = readFileSync(resolve(root, path), 'utf8');
  hashes.set(path, createHash('sha256').update(source).digest('hex'));
  const tree = ts.createSourceFile(path, source, ts.ScriptTarget.Latest, true, ts.ScriptKind.TS);
  assert.equal(tree.parseDiagnostics.length, 0, `Invalid TypeScript: ${path}`);
  return tree;
}

/** enumValues 从 tree 中提取显式字符串枚举 name；任何非字符串成员均拒绝，避免猜测持久化协议值。 */
function enumValues(tree, name) {
  const node = tree.statements.find((item) => ts.isEnumDeclaration(item) && item.name.text === name);
  assert(node, `Missing enum: ${name}`);
  const values = new Map();
  for (const member of node.members) {
    assert(member.initializer && ts.isStringLiteral(member.initializer), `Non-literal enum: ${name}`);
    values.set(member.name.getText(tree), member.initializer.text);
  }
  assert.equal(new Set(values.values()).size, values.size, `Duplicate wire value: ${name}`);
  return values;
}

/** property 读取对象 node 的固定字段 name；缺失或重复会失败，不执行表达式。 */
function property(node, name) {
  const matches = node.properties.filter((item) => ts.isPropertyAssignment(item) && item.name.getText() === name);
  assert.equal(matches.length, 1, `Missing or duplicate decorator field: ${name}`);
  return matches[0].initializer;
}

/** enumReference 将表达式 node 映射到枚举 values 的线值，限定 namespace 防止跨枚举误配。 */
function enumReference(node, namespace, values) {
  assert(ts.isPropertyAccessExpression(node) && node.expression.getText() === namespace, `Invalid ${namespace} reference`);
  const value = values.get(node.name.text);
  assert(value, `Unknown ${namespace} member: ${node.name.text}`);
  return value;
}

/** decorators 提取 node 的指定 name 装饰器对象参数；参数不是单个对象时拒绝盘点。 */
function decorators(node, name) {
  const result = [];
  for (const decorator of ts.canHaveDecorators(node) ? ts.getDecorators(node) || [] : []) {
    const call = decorator.expression;
    if (!ts.isCallExpression(call) || call.expression.getText() !== name) continue;
    assert.equal(call.arguments.length, 1, `Invalid ${name} arguments`);
    assert(ts.isObjectLiteralExpression(call.arguments[0]), `Non-literal ${name} metadata`);
    result.push(call.arguments[0]);
  }
  return result;
}

const enums = parse('server/src/enum.ts');
const queues = enumValues(enums, 'QueueName');
const jobs = enumValues(enums, 'JobName');
const registry = parse('server/src/services/index.ts');
const declaration = registry.statements.filter(ts.isVariableStatement)
  .flatMap((statement) => [...statement.declarationList.declarations])
  .find((item) => item.name.getText() === 'services');
assert(declaration && ts.isArrayLiteralExpression(declaration.initializer), 'Literal service registry required');
const registered = new Set(declaration.initializer.elements.map((element) => {
  assert(ts.isIdentifier(element), 'Unexpected service provider expression');
  return element.text;
}));
const disabled = new Set();
const constants = parse('server/src/constants.ts');
for (const statement of constants.statements.filter(ts.isVariableStatement)) {
  for (const declaration of statement.declarationList.declarations) {
    if (declaration.name.getText() !== 'DISABLED_JOB_QUEUES') continue;
    const expression = declaration.initializer;
    assert(ts.isNewExpression(expression) && expression.arguments?.length === 1, 'Unexpected disabled queue set');
    const list = expression.arguments[0];
    assert(ts.isArrayLiteralExpression(list), 'Literal disabled queues required');
    for (const item of list.elements) disabled.add(enumReference(item, 'QueueName', queues));
  }
}
assert(disabled.size > 0, 'Disabled queue declaration missing');
const handlers = [];
const lifecycle = [];
const serviceHooks = [];
const customQueueSites = [];
for (const file of readdirSync(resolve(root, 'server/src/services')).filter((file) => file.endsWith('.service.ts')).sort()) {
  const path = `server/src/services/${file}`;
  const tree = parse(path);
  // 除装饰器队列外，盘点服务直接建立的 BullMQ 队列，避免漏掉自定义后台进程。
  const constants = new Map(tree.statements.filter(ts.isVariableStatement)
    .flatMap((statement) => [...statement.declarationList.declarations])
    .filter((item) => item.initializer && ts.isStringLiteral(item.initializer))
    .map((item) => [item.name.getText(), item.initializer.text]));
  const builders = new Map();
  for (const statement of tree.statements.filter(ts.isImportDeclaration)) {
    if (statement.moduleSpecifier.text !== 'bullmq') continue;
    const bindings = statement.importClause?.namedBindings;
    if (!bindings || !ts.isNamedImports(bindings)) continue;
    for (const binding of bindings.elements) {
      const original = binding.propertyName?.text || binding.name.text;
      if (['Queue', 'Worker'].includes(original)) builders.set(binding.name.text, original);
    }
  }
  /** inspectQueueSite 只遍历已注册服务的构造表达式；固定名称无法解析时拒绝猜测。 */
  function inspectQueueSite(node) {
    if (ts.isNewExpression(node) && builders.has(node.expression.getText())) {
      const argument = node.arguments?.[0];
      const wireName = argument && (ts.isStringLiteral(argument) ? argument.text : constants.get(argument.getText()));
      assert(wireName, 'Unable to resolve direct BullMQ queue: ' + path);
      if (![...queues.values()].includes(wireName)) customQueueSites.push({
        wireName, role: builders.get(node.expression.getText()) === 'Queue' ? 'producer' : 'consumer',
        source: path + ':' + (tree.getLineAndCharacterOfPosition(node.getStart(tree)).line + 1),
      });
    }
    ts.forEachChild(node, inspectQueueSite);
  }
  for (const declaration of tree.statements.filter(ts.isClassDeclaration)) {
    if (registered.has(declaration.name?.text)) inspectQueueSite(declaration);
    for (const member of declaration.members) {
      for (const metadata of decorators(member, 'OnJob')) {
        assert(registered.has(declaration.name?.text), `Unregistered job service: ${path}`);
        assert(ts.isMethodDeclaration(member), `Job handler must be a method: ${path}`);
        const method = member.name.getText();
        const line = tree.getLineAndCharacterOfPosition(member.getStart(tree)).line + 1;
        handlers.push({
          job: enumReference(property(metadata, 'name'), 'JobName', jobs),
          queue: enumReference(property(metadata, 'queue'), 'QueueName', queues),
          service: declaration.name.text,
          method,
          source: `${path}:${line}`,
          parameters: member.parameters.map((parameter) => parameter.getText(tree)),
        });
      }
      for (const metadata of decorators(member, 'OnEvent')) {
        const name = property(metadata, 'name');
        if (registered.has(declaration.name?.text)) serviceHooks.push({
          event: ts.isStringLiteral(name) ? name.text : name.getText(tree),
          service: declaration.name.text, method: member.name.getText(), source: path,
          metadata: metadata.getText(tree),
        });
        if (!ts.isStringLiteral(name) || !/^Job(Start|Run|Success|Error|Complete)$/.test(name.text)) continue;
        lifecycle.push({ event: name.text, service: declaration.name?.text, method: member.name.getText(), source: path });
      }
    }
  }
}
assert.equal(handlers.length, jobs.size, 'Job enum and handler counts differ');
assert.equal(new Set(handlers.map((item) => item.job)).size, jobs.size, 'Duplicate job handler');
assert([...jobs.values()].every((name) => handlers.some((handler) => handler.job === name)), 'Unmapped job');
for (const path of ['server/src/types.ts', 'server/src/repositories/config.repository.ts',
  'server/src/repositories/job.repository.ts', 'server/src/services/job.service.ts',
  'server/src/repositories/queue-pause.repository.ts', 'server/src/workers/microservices.ts',
  'server/src/app.module.ts']) parse(path);

const inventory = {
  kind: 'worker_source_inventory_only',
  queueCount: queues.size,
  customQueues: [...new Set(customQueueSites.map((site) => site.wireName))].sort().map((wireName) => ({
    wireName, sites: customQueueSites.filter((site) => site.wireName === wireName),
  })),
  handlerCount: handlers.length,
  queues: [...queues].map(([symbol, wireName]) => ({
    symbol, wireName, disabledByDefault: disabled.has(wireName),
    handlers: handlers.filter((handler) => handler.queue === wireName).sort((a, b) => a.job.localeCompare(b.job, 'en')),
  })),
  serviceHooks: serviceHooks.sort((a,b) => `${a.event}:${a.service}`.localeCompare(`${b.event}:${b.service}`, 'en')),
  lifecycle: lifecycle.sort((a, b) => `${a.event}:${a.service}`.localeCompare(`${b.event}:${b.service}`, 'en')),
  sources: Object.fromEntries([...hashes].sort(([a], [b]) => a.localeCompare(b, 'en'))),
};
const output = resolve(root, 'docs/engineering/go-worker/inventory.json');
const rendered = JSON.stringify(inventory, null, 2) + '\n';
assert(process.argv.slice(2).every((argument) => argument === '--write'), 'Usage: worker-inventory.mjs [--write]');
if (process.argv.includes('--write')) {
  mkdirSync(dirname(output), { recursive: true });
  writeFileSync(output, rendered);
} else {
  assert.equal(readFileSync(output, 'utf8'), rendered, 'Worker inventory is stale; review source changes before --write');
}
console.log(JSON.stringify({ kind: inventory.kind, queues: inventory.queueCount, handlers: inventory.handlerCount,
  defaultDisabled: inventory.queues.filter((queue) => queue.disabledByDefault).map((queue) => queue.wireName),
  customQueues: inventory.customQueues.length, lifecycleListeners: lifecycle.length, registeredServiceHooks: serviceHooks.length }));
