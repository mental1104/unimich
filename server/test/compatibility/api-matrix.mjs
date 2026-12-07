/** 只读审计已注册的 TypeScript 控制器与完整 OpenAPI，并生成/检查场景矩阵；不连接任何服务。 */
import { crossCuttingGates, scenarios } from './scenarios.mjs';
import assert from 'node:assert/strict';
import { createHash } from 'node:crypto';
import { mkdir, readFile, writeFile } from 'node:fs/promises';
import { createRequire } from 'node:module';
import { fileURLToPath } from 'node:url';

const root = new URL('../../../', import.meta.url);
const output = new URL('server/docs/go-api-compatibility/', root);
const require = createRequire(new URL('server/package.json', root));
const ts = require('typescript');
const methods = new Set(['get', 'post', 'put', 'patch', 'delete', 'head', 'options', 'trace']);
const routeDecorators = new Map([
  ['Get', 'GET'],
  ['Post', 'POST'],
  ['Put', 'PUT'],
  ['Patch', 'PATCH'],
  ['Delete', 'DELETE'],
  ['Head', 'HEAD'],
  ['Options', 'OPTIONS'],
  ['Sse', 'GET'],
]);
const baselineRevision = 'dae0ca73b0a2d6310fa7005c53cac697ff73d7d0';
const constantsText = await readFile(new URL('server/src/constants.ts', root), 'utf8');
const constantsSource = ts.createSourceFile('constants.ts', constantsText, ts.ScriptTarget.Latest, true);
const excludedPaths = new Set();
for (const statement of constantsSource.statements.filter(ts.isVariableStatement)) {
  for (const declaration of statement.declarationList.declarations) {
    if (declaration.name.getText() !== 'excludePaths') continue;
    assert(ts.isArrayLiteralExpression(declaration.initializer), 'Dynamic global-prefix exclusions');
    for (const element of declaration.initializer.elements) {
      assert(ts.isStringLiteral(element), 'Dynamic excluded path');
      excludedPaths.add(element.text);
    }
  }
}
assert(excludedPaths.size > 0, 'Global-prefix exclusions unavailable');
const enumText = await readFile(new URL('server/src/enum.ts', root), 'utf8');
const enumSource = ts.createSourceFile('enum.ts', enumText, ts.ScriptTarget.Latest, true);
const routeKeys = new Map();
for (const declaration of enumSource.statements.filter(ts.isEnumDeclaration)) {
  if (declaration.name.text !== 'RouteKey') continue;
  for (const member of declaration.members) {
    assert(member.initializer && ts.isStringLiteral(member.initializer), 'Non-literal RouteKey');
    routeKeys.set(`RouteKey.${member.name.getText()}`, member.initializer.text);
  }
}
const priorSmoke = new Set([
  'ServerController_pingServer',
  'UserController_getMyUser',
  'AssetController_getAssetInfo',
  'AlbumController_createAlbum',
  'AlbumController_getAlbumInfo',
  'AlbumController_updateAlbumInfo',
  'AssetMediaController_uploadAsset',
  'AssetController_updateAsset',
  'AlbumController_addAssetsToAlbum',
  'SearchController_searchAssets',
  'AssetMediaController_downloadAsset',
  'AlbumController_removeAssetFromAlbum',
  'AlbumController_deleteAlbum',
  'AssetController_deleteAssets',
]);

/** @param value 字符串或 Buffer。@returns 用于冻结输入和发现漂移的 SHA-256。 */
function hash(value) {
  return createHash('sha256').update(value).digest('hex');
}

/** @param node TypeScript 声明。@param name 装饰器名称。@returns 对应装饰器调用，缺少时返回 undefined。 */
function decorator(node, name) {
  return ts
    .getDecorators(node)
    ?.map((item) => item.expression)
    .find((item) => ts.isCallExpression(item) && item.expression.getText() === name);
}

/** @param node 装饰器路径参数，可为空、字符串、数组或 Controller 配置对象。@returns 静态路径列表；不支持的动态表达式明确失败。 */
function paths(node) {
  if (!node) return [''];
  if (ts.isStringLiteral(node) || ts.isNoSubstitutionTemplateLiteral(node)) return [node.text];
  if (routeKeys.has(node.getText())) return [routeKeys.get(node.getText())];
  if (ts.isArrayLiteralExpression(node)) return node.elements.flatMap(paths);
  if (ts.isObjectLiteralExpression(node))
    return paths(node.properties.find((property) => property.name?.getText() === 'path')?.initializer);
  throw new Error(`Cannot statically resolve route: ${node.getText()}`);
}

/** @param prefix 控制器前缀。@param suffix 方法路径。@returns 和 OpenAPI 相同的命名参数路径。 */
function canonicalPath(prefix, suffix) {
  return (
    `/${prefix}/${suffix}`
      .replace(/\/+/g, '/')
      .replace(/\/$/, '')
      .replace(/:([A-Za-z0-9_]+)/g, '{$1}') || '/'
  );
}

/** @param path 控制器的逻辑路径。@returns 按真实全局前缀例外转换的 HTTP 路径。 */
function wirePath(path) {
  return excludedPaths.has(path) ? path : `/api${path}`;
}

/** @param node Authenticated 的配置对象。@returns 不执行源码的鉴权选项表示。 */
function authOptions(node) {
  if (!node || !ts.isObjectLiteralExpression(node)) return {};
  return Object.fromEntries(
    node.properties
      .filter(ts.isPropertyAssignment)
      .map((property) => [
        property.name.getText(),
        property.initializer.kind === ts.SyntaxKind.TrueKeyword
          ? true
          : property.initializer.kind === ts.SyntaxKind.FalseKeyword
            ? false
            : property.initializer.getText(),
      ]),
  );
}

/** @param mode core 或 maintenance；分别读取实际 API 注册表和维护模块。@returns 注册路由及控制器源码摘要；不支持的注册表达式直接失败。 */
async function sourceInventory(mode = 'core') {
  const indexPath = new URL(mode === 'core' ? 'server/src/controllers/index.ts' : 'server/src/app.module.ts', root);
  const indexText = await readFile(indexPath, 'utf8');
  const index = ts.createSourceFile(fileURLToPath(indexPath), indexText, ts.ScriptTarget.Latest, true);
  const imports = new Map();
  const registered = [];
  for (const statement of index.statements) {
    if (
      ts.isImportDeclaration(statement) &&
      statement.importClause?.namedBindings &&
      ts.isNamedImports(statement.importClause.namedBindings)
    ) {
      for (const item of statement.importClause.namedBindings.elements)
        imports.set(
          item.name.text,
          statement.moduleSpecifier.text.replace(/^src\//, 'server/src/').replace(/\.js$/, '.ts'),
        );
    }
    if (ts.isVariableStatement(statement)) {
      for (const declaration of statement.declarationList.declarations) {
        if (declaration.name.getText() === 'controllers') {
          assert(ts.isArrayLiteralExpression(declaration.initializer), 'Dynamic controller registration');
          for (const item of declaration.initializer.elements) {
            assert(ts.isIdentifier(item), 'Dynamic registered controller');
            registered.push(item.text);
          }
        }
      }
    }
    if (mode === 'maintenance' && ts.isClassDeclaration(statement) && statement.name?.text === 'MaintenanceModule') {
      const configuration = decorator(statement, 'Module')?.arguments[0];
      assert(configuration && ts.isObjectLiteralExpression(configuration), 'Maintenance registration unavailable');
      const list = configuration.properties.find((property) => property.name?.getText() === 'controllers')?.initializer;
      assert(list && ts.isArrayLiteralExpression(list), 'Dynamic maintenance controllers');
      for (const item of list.elements) {
        assert(ts.isIdentifier(item), 'Dynamic maintenance controller');
        registered.push(item.text);
      }
    }
  }
  assert(registered.length > 0, `No controllers found for mode ${mode}`);
  const routes = new Map();
  const hashes = { 'server/src/enum.ts': hash(enumText), 'server/src/constants.ts': hash(constantsText) };
  for (const name of registered) {
    const file = imports.get(name);
    assert(file, `Unresolved controller: ${name}`);
    const text = await readFile(new URL(file, root), 'utf8');
    hashes[file] = hash(text);
    const source = ts.createSourceFile(file, text, ts.ScriptTarget.Latest, true);
    const controller = source.statements.find((node) => ts.isClassDeclaration(node) && node.name?.text === name);
    assert(controller, `Missing registered class: ${name}`);
    const controllerDecorator = decorator(controller, 'Controller');
    assert(controllerDecorator, `Missing Controller decorator: ${name}`);
    for (const member of controller.members.filter(ts.isMethodDeclaration)) {
      const operationId = `${name}_${member.name.getText()}`;
      const sourceRef = `${file}:${source.getLineAndCharacterOfPosition(member.getStart(source)).line + 1}`;
      const maintenanceProtected = !!decorator(member, 'MaintenanceRoute');
      const auth =
        mode === 'maintenance'
          ? { public: !maintenanceProtected, maintenanceToken: maintenanceProtected }
          : authOptions((decorator(member, 'Authenticated') || decorator(controller, 'Authenticated'))?.arguments[0]);
      const headers = (ts.getDecorators(member) || [])
        .map((item) => item.expression)
        .filter((item) => ts.isCallExpression(item) && item.expression.getText() === 'Header')
        .map((item) =>
          item.arguments.map((argument) => (ts.isStringLiteral(argument) ? argument.text : argument.getText())),
        );
      for (const item of (ts.getDecorators(member) || []).map((item) => item.expression)) {
        if (!ts.isCallExpression(item) || !routeDecorators.has(item.expression.getText())) continue;
        for (const prefix of paths(controllerDecorator.arguments[0]))
          for (const suffix of paths(item.arguments[0])) {
            const key = `${routeDecorators.get(item.expression.getText())} ${canonicalPath(prefix, suffix)}`;
            assert(!routes.has(key), `Duplicate registered route: ${key}`);
            const code = decorator(member, 'HttpCode')?.arguments[0];
            const successStatus = code
              ? ts.isNumericLiteral(code)
                ? Number(code.text)
                : { OK: 200, CREATED: 201, ACCEPTED: 202, NO_CONTENT: 204 }[code.getText().split('.').at(-1)]
              : item.expression.getText() === 'Post'
                ? 201
                : 200;
            assert(successStatus, `Unknown source HTTP code: ${key}`);
            routes.set(key, {
              operationId,
              sourceRef,
              auth,
              headers,
              successStatus,
              sse: item.expression.getText() === 'Sse',
            });
          }
      }
    }
  }
  return { routes, controllerCount: registered.length, sourceDigest: hash(JSON.stringify(hashes)), hashes };
}

/** @param operationId 文档操作 ID。@returns 唯一业务场景；没有归属或重复归属都失败，不设置兜底分类。 */
function ownerScenario(operationId) {
  const split = operationId.indexOf('_');
  const controller = operationId.slice(0, split),
    method = operationId.slice(split + 1);
  const owners = scenarios.filter((scenario) =>
    scenario.selectors.some((selector) => {
      const [className, names] = selector.split(':');
      return className === controller && (names === '*' || names.split(',').includes(method));
    }),
  );
  assert.equal(
    owners.length,
    1,
    `Expected one scenario for ${operationId}; found ${owners.map((owner) => owner.id).join(',')}`,
  );
  return owners[0];
}

/** @param path API 路径。@param method HTTP 方法。@param operation OpenAPI 操作。@param source 当前路由源码。@returns 每个操作必须实现的验收分支，状态始终为计划。 */
function variants(path, method, operation, source) {
  const result = [
    { id: 'success', expectation: '按场景完成成功闭环；核对精确状态、响应字段/类型、头和独立回读或产物。' },
  ];
  if (source.auth.public !== true) {
    result.push({
      id: 'unauthenticated',
      expectation: '缺失、无效、过期或撤销凭据分别按基线比较；保存准确错误状态和封套。',
    });
    result.push({
      id: 'authorization',
      expectation: '允许身份与缺少权限/非管理员/非成员身份分别验证；合法共享不能一概判为越权。',
    });
  }
  if ((operation.security || []).length > 1 || source.auth.sharedLink)
    result.push({
      id: 'auth-scheme-parity',
      expectation: '逐个验证源码允许的会话、API Key、分享链接及锁定身份；不假定列出的身份在全部运行配置中都可用。',
    });
  if (/\{/.test(path) || operation.requestBody)
    result.push({
      id: 'scope-isolation',
      expectation: '将测试 ID 换成 U2/已撤权/不存在 ID；核对允许与拒绝范围，禁止测试夹具之外的修改。',
    });
  if ((operation.parameters || []).length || operation.requestBody)
    result.push({
      id: 'invalid-input',
      expectation: '逐个覆盖 required、类型、枚举、数值/长度/数量界限与格式；状态和错误字段由当前实现基线固定。',
    });
  if (
    (operation.parameters || []).some((parameter) =>
      /page|cursor|size|limit|sort|order|filter/i.test(parameter.name),
    ) ||
    /search|query|getAll|list|catalog/i.test(operation.operationId)
  )
    result.push({
      id: 'empty-bounds-pagination',
      expectation: '固定空/单个/多页夹具，核对筛选、边界和分页完整性；不按真实图库总数断言。',
    });
  if (!['get', 'head', 'options'].includes(method))
    result.push({
      id: 'repetition-and-readback',
      expectation: '重复调用及失败后重试，按基线核对幂等或明确非幂等行为、部分成功和持久化结果。',
    });
  const media = Object.values(operation.responses || {}).flatMap((response) => Object.keys(response.content || {}));
  if (
    source.sse ||
    path.includes('/sync/stream') ||
    media.some((type) => !/json/.test(type)) ||
    /download|playback|thumbnail|streamFile|getSegment|getMainPlaylist|getMediaPlaylist/i.test(operation.operationId)
  )
    result.push({
      id: 'stream-or-file',
      expectation: '核对实际字节/散列或逐帧事件、Content-Type/缓存/Range；验证慢客户端、断开、重连与资源释放。',
    });
  if (operation.deprecated || /Legacy|Deprecated|V3$/.test(operation.operationId))
    result.push({
      id: 'legacy-contract',
      expectation: '分别保存旧入口和新入口的 PUT/PATCH、默认值、弃用和错误语义，不从新实现推断旧入口通过。',
    });
  return result.map((variant) => ({ ...variant, status: 'planned', baseline: 'not_captured', candidate: 'not_run' }));
}

/** 无参数；生成可机器核对的完整设计矩阵。@returns 按稳定操作 ID 排序的矩阵与冻结来源。 */
async function buildMatrix() {
  const raw = await readFile(new URL('open-api/immich-full-openapi-specs.json', root), 'utf8');
  const document = JSON.parse(raw);
  const inventory = await sourceInventory();
  const operations = [];
  for (const [path, item] of Object.entries(document.paths))
    for (const [method, operation] of Object.entries(item)) {
      if (!methods.has(method)) continue;
      const key = `${method.toUpperCase()} ${path}`;
      const source = inventory.routes.get(key);
      assert(source, `Documented route not registered in source: ${key}`);
      assert.equal(source.operationId, operation.operationId, `Operation ID mismatch: ${key}`);
      const scenario = ownerScenario(operation.operationId);
      const responses = Object.entries(operation.responses || {}).map(([status, response]) => ({
        status,
        mediaTypes: Object.keys(response.content || {}),
        schemaIncomplete: response['x-immich-response-schema-incomplete'] === true,
      }));
      operations.push({
        operationId: operation.operationId,
        method: method.toUpperCase(),
        path,
        wirePath: wirePath(path),
        scenarioId: scenario.id,
        summary: operation.summary || operation.description || operation.operationId,
        source: source.sourceRef,
        auth: source.auth,
        declaredSecurity: operation.security || [],
        permission: operation['x-immich-permission'] || source.auth.permission || null,
        responseHeaders: source.headers,
        responses,
        parameters: operation.parameters || [],
        requestBody: operation.requestBody || null,
        profile: scenario.profile,
        variants: variants(path, method, operation, source),
        implementationStatus: 'planned',
        priorSmokeEvidence: priorSmoke.has(operation.operationId) ? 'partial_evidence_only' : 'none',
        baselineStatus: 'not_captured',
        candidateStatus: 'not_run',
      });
    }
  assert.equal(operations.length, inventory.routes.size, 'Undocumented registered routes');
  for (const [key] of inventory.routes)
    assert(
      operations.some((operation) => `${operation.method} ${operation.path}` === key),
      `Unmapped source route: ${key}`,
    );
  const documentedOperations = operations.length;
  // 被 ApiExcludeController 隐藏的传递导入模块另存静态来源清单，不误称它已出现在完整 OpenAPI 中。
  const supplemental = JSON.parse(await readFile(new URL('supplemental-routes.json', import.meta.url), 'utf8'));
  const packageJson = JSON.parse(await readFile(new URL('server/package.json', root), 'utf8'));
  const lock = await readFile(new URL('pnpm-lock.yaml', root), 'utf8');
  const moduleText = await readFile(new URL('server/src/app.module.ts', root), 'utf8');
  assert.equal(
    packageJson.dependencies[supplemental.package],
    supplemental.version,
    'Dependency route manifest version drift',
  );
  assert(lock.includes(supplemental.integrity), 'Dependency archive integrity drift');
  assert(
    moduleText.includes('OrchestrationApiModule.forRootAsync') && moduleText.includes('futoBackupsControllers'),
    'Imported backup module registration drift',
  );
  assert.equal(supplemental.controllerCount, 11, 'Imported controller manifest drift');
  assert.equal(supplemental.routes.length, 53, 'Imported route manifest drift');
  for (const route of supplemental.routes) {
    assert(
      !operations.some((operation) => `${operation.method} ${operation.path}` === `${route.method} ${route.path}`),
      `Duplicate imported route: ${route.path}`,
    );
    const scenario = ownerScenario(route.operationId);
    const contract = {
      operationId: route.operationId,
      parameters: route.inputDecorators.includes('Query')
        ? [{ name: 'module-query', in: 'query', sourceTypes: route.inputTypes }]
        : [],
      requestBody: route.inputDecorators.some((name) => ['Body', 'UploadedFile', 'UploadedFiles'].includes(name))
        ? { sourceTypes: route.inputTypes, status: 'source_dto_requires_contract_capture' }
        : null,
      responses: { [route.successStatus]: { 'x-immich-response-schema-incomplete': true } },
    };
    const source = { auth: { admin: true, providerPublicRoute: route.publicProviderRoute }, sse: false };
    operations.push({
      ...contract,
      method: route.method,
      path: route.path,
      wirePath: wirePath(route.path),
      scenarioId: scenario.id,
      summary: route.summary,
      source: route.source,
      auth: source.auth,
      declaredOperationId: route.declaredOperationId,
      declaredSecurity: [],
      permission: 'global Immich administrator plus module guard',
      responseHeaders: [],
      responses: [{ status: String(route.successStatus), mediaTypes: [], schemaIncomplete: true }],
      profile: scenario.profile,
      variants: variants(route.path, route.method.toLowerCase(), contract, source),
      implementationStatus: 'planned',
      priorSmokeEvidence: 'none',
      baselineStatus: 'not_captured',
      candidateStatus: 'not_run',
      inventorySource: 'locked_dependency_not_in_openapi',
    });
  }
  const maintenance = await sourceInventory('maintenance');
  const alternateModeOperations = [];
  for (const [key, source] of maintenance.routes) {
    const normal = operations.find((operation) => `${operation.method} ${operation.path}` === key);
    assert(normal, `Maintenance-only route requires a new scenario: ${key}`);
    const operation = { ...normal, operationId: source.operationId, responses: { [source.successStatus]: {} } };
    alternateModeOperations.push({
      ...normal,
      operationId: source.operationId,
      normalOperationId: normal.operationId,
      mode: 'maintenance',
      source: source.sourceRef,
      auth: source.auth,
      responses: [{ status: String(source.successStatus), mediaTypes: [], schemaIncomplete: false }],
      profile: 'isolated-maintenance',
      priorSmokeEvidence: 'none',
      variants: variants(normal.path, normal.method.toLowerCase(), operation, source),
    });
  }
  operations.sort((a, b) => a.operationId.localeCompare(b.operationId, 'en'));
  // 公开合同使用方法、真实路径及运行模式作为稳定键，不依赖 Go 将来采用的控制器命名。
  for (const operation of operations) {
    operation.mode = 'normal';
    operation.contractId = `${operation.method} ${operation.wirePath} @normal`;
  }
  for (const operation of alternateModeOperations) {
    operation.contractId = `${operation.method} ${operation.wirePath} @maintenance`;
  }
  const contractIds = new Set([...operations, ...alternateModeOperations].map((operation) => operation.contractId));
  assert.equal(contractIds.size, operations.length + alternateModeOperations.length, 'Duplicate mode contracts');
  const ids = new Set(operations.map((operation) => operation.operationId));
  assert.equal(ids.size, operations.length, 'Duplicate operation IDs');
  for (const scenario of scenarios)
    assert(
      operations.some((operation) => operation.scenarioId === scenario.id),
      `Empty scenario: ${scenario.id}`,
    );
  for (const gate of crossCuttingGates) await readFile(new URL(gate.source, root));
  return {
    schemaVersion: 1,
    scope: 'design_only_not_an_executable_acceptance_suite',
    baseline: {
      revision: baselineRevision,
      apiVersion: document.info.version,
      openapi: 'open-api/immich-full-openapi-specs.json',
      openapiSha256: hash(raw),
      controllerSourceSha256: inventory.sourceDigest,
      maintenanceSourceSha256: maintenance.sourceDigest,
      moduleRegistrationSha256: hash(moduleText),
      importedModule: {
        package: supplemental.package,
        version: supplemental.version,
        integrity: supplemental.integrity,
        manifestSha256: hash(JSON.stringify(supplemental)),
      },
      coreControllerCount: inventory.controllerCount,
      importedControllerCount: supplemental.controllerCount,
      registeredControllerCount: inventory.controllerCount + supplemental.controllerCount,
      maintenanceControllerCount: maintenance.controllerCount,
      registeredOperationCount: operations.length,
    },
    executionPolicy: {
      default: 'isolated',
      productionBulkExecution: false,
      fixtureYear: 1970,
      compareSeparateStateCopies: true,
      missingFixtureMeans: 'blocked_not_passed',
      skippedRequiredCasesMean: 'not_compatible',
    },
    scenarios,
    crossCuttingGates,
    operations,
    alternateModeOperations,
    statistics: {
      scenarios: scenarios.length,
      documentedOperations,
      importedOperations: supplemental.routes.length,
      operations: operations.length,
      maintenanceContracts: alternateModeOperations.length,
      totalModeContracts: operations.length + alternateModeOperations.length,
      variants: [...operations, ...alternateModeOperations].reduce(
        (sum, operation) => sum + operation.variants.length,
        0,
      ),
      schemaIncompleteOperations: operations.filter((operation) =>
        operation.responses.some((response) => response.schemaIncomplete),
      ).length,
      priorSmokePartialOperations: operations.filter((operation) => operation.priorSmokeEvidence !== 'none').length,
      fullyImplementedOperations: 0,
      fullyBaselinedOperations: 0,
      goVerifiedOperations: 0,
    },
  };
}

/** @param value Markdown 表格单元格内容。@returns 不改变含义的安全单行表示。 */
function cell(value) {
  return String(value)
    .replace(/\|/g, '\\|')
    .replace(/[\r\n]+/g, ' ');
}

/** @param matrix 完整设计矩阵。@returns 按业务场景组织、包含每个操作的可阅读矩阵。 */
function render(matrix) {
  const lines = [
    '# Immich API 场景测试矩阵',
    '',
    `冻结基线：\`${matrix.baseline.revision}\`，API ${matrix.baseline.apiVersion}。核心注册表的 ${matrix.baseline.coreControllerCount} 个控制器提供 ${matrix.statistics.documentedOperations} 个文档操作；锁定备份依赖的 ${matrix.baseline.importedControllerCount} 个控制器另提供 ${matrix.statistics.importedOperations} 个未入文档操作。合计 ${matrix.statistics.operations} 个常规模式操作，分配到 ${matrix.statistics.scenarios} 个业务场景。`,
    '',
    `维护进程另有 ${matrix.statistics.maintenanceContracts} 个同路径合同变体；总计 ${matrix.statistics.totalModeContracts} 个“方法＋路径＋运行模式”合同，列出 ${matrix.statistics.variants} 个待实现验收分支组。分支组还需展开为具体输入和可执行断言，不等于已实现的测试数量。`,
    '',
    '这是覆盖设计，不是运行结果。每行均处于 planned / not_captured / not_run；已有生产 smoke 只提供部分证据，不表示该操作的全部分支通过。',
    '',
    `其中 ${matrix.statistics.schemaIncompleteOperations} 个常规模式操作的成功响应合同待补齐：原 OpenAPI 的 28 个动态响应，以及未进入该文档的 53 个依赖操作。必须先在正确功能配置下捕获真实响应合同。`,
    '',
    '## 场景索引',
    '',
    '| 场景 | 业务闭环 | 操作数 | 执行配置 |',
    '| --- | --- | ---: | --- |',
  ];
  for (const scenario of matrix.scenarios)
    lines.push(
      `| ${scenario.id} | ${cell(scenario.title)} | ${matrix.operations.filter((operation) => operation.scenarioId === scenario.id).length} | ${scenario.profile} |`,
    );
  for (const scenario of matrix.scenarios) {
    lines.push(
      '',
      `## ${scenario.id} ${scenario.title}`,
      '',
      `前置夹具：${scenario.fixture}。`,
      `执行配置：\`${scenario.profile}\`；实现状态：planned。`,
      '',
      '步骤：',
      '',
      ...scenario.steps.map((step, index) => `${index + 1}. ${step}。`),
      '',
      '验收依据：',
      '',
      ...scenario.assertions.map((item) => `- ${item}。`),
      '',
      `边界：${scenario.edges.join('；')}。`,
      '',
      '| 操作 ID | 请求 | 声明成功码 | 必测分支 | 源码 |',
      '| --- | --- | --- | --- | --- |',
    );
    for (const operation of matrix.operations.filter((item) => item.scenarioId === scenario.id)) {
      const codes =
        operation.responses
          .filter((response) => /^[23]\d\d$/.test(response.status))
          .map((response) => response.status)
          .join(',') || '需捕获';
      const [file, line] = operation.source.split(':');
      const sourceLink = file.startsWith('server/')
        ? `[控制器](../../../${file}#L${line})`
        : `[锁定依赖清单](../../test/compatibility/supplemental-routes.json)；\`${cell(operation.source)}\``;
      lines.push(
        `| \`${operation.operationId}\` | \`${operation.method} ${operation.wirePath}\` | ${codes}${operation.responses.some((response) => response.schemaIncomplete) ? '；正文待捕获' : ''} | ${operation.variants.map((variant) => variant.id).join(', ')} | ${sourceLink} |`,
      );
    }
  }
  lines.push(
    '',
    '## 维护模式的同路径合同变体',
    '',
    '下列路由在维护进程中由不同控制器和维护守卫承接。状态码、公开/维护身份、正文及任务行为必须单独捕获，不能从正常进程通过推断维护进程通过。',
    '',
    '| 维护操作 | 请求 | 对应正常操作 | 维护源码声明成功码 | 身份 | 源码 |',
    '| --- | --- | --- | --- | --- | --- |',
  );
  for (const operation of matrix.alternateModeOperations) {
    const [file, line] = operation.source.split(':');
    lines.push(
      `| \`${operation.operationId}\` | \`${operation.method} ${operation.wirePath}\` | \`${operation.normalOperationId}\` | ${operation.responses.map((response) => response.status).join(',')} | ${operation.auth.maintenanceToken ? '维护 token' : '维护进程公开分支，仍需校验响应范围'} | [控制器](../../../${file}#L${line}) |`,
    );
  }
  lines.push('', '## OpenAPI 之外的替换门禁', '');
  for (const gate of matrix.crossCuttingGates)
    lines.push(`### ${gate.id} ${gate.title}`, '', gate.acceptance, `源码：\`${gate.source}\`。`, '');
  return lines.join('\n') + '\n';
}

// --write 只写设计产物；默认模式重建期望值并核对已保存文件，绝不把结构检查当成功能通过。
const matrix = await buildMatrix();
const json = JSON.stringify(matrix, null, 2) + '\n';
const markdown = render(matrix);
if (process.argv.includes('--write')) {
  await mkdir(output, { recursive: true });
  await writeFile(new URL('matrix.json', output), json);
  await writeFile(new URL('matrix.md', output), markdown);
} else {
  assert.equal(
    await readFile(new URL('matrix.json', output), 'utf8'),
    json,
    'Matrix data is stale; review source/schema/scenario changes before regenerating',
  );
  assert.equal(await readFile(new URL('matrix.md', output), 'utf8'), markdown, 'Rendered scenario matrix is stale');
}
console.log(
  JSON.stringify({
    kind: 'design_coverage_only',
    ...matrix.statistics,
    registeredControllers: matrix.baseline.registeredControllerCount,
    unmapped: 0,
    duplicates: 0,
  }),
);
