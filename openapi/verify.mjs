#!/usr/bin/env node
/** 对照实际注册控制器验证完整 OpenAPI；只读编译元数据，不创建应用或连接服务。 */
import assert from "node:assert/strict";
import { readFile, writeFile } from "node:fs/promises";
import { createRequire } from "node:module";
import { controllers } from "../server/dist/controllers/index.js";

const require = createRequire(
  new URL("../server/package.json", import.meta.url),
);
const { RequestMethod } = require("@nestjs/common");
const { METHOD_METADATA, PATH_METADATA } = require("@nestjs/common/constants");
const root = new URL("./", import.meta.url);
const document = JSON.parse(
  await readFile(new URL("immich-full-openapi-specs.json", root), "utf8"),
);
const methods = new Set([
  "get",
  "post",
  "put",
  "patch",
  "delete",
  "head",
  "options",
  "trace",
]);

/** @param value Nest 路径字符串或别名数组。@returns 统一的路径列表，缺省表示当前根路径。 */
const paths = (value) => (Array.isArray(value) ? value : [value ?? ""]);

/** @param prefix 控制器路径。@param suffix 方法路径。@returns 转为 OpenAPI 命名参数形式的完整路径。 */
const canonicalPath = (prefix, suffix) =>
  `/${prefix}/${suffix}`
    .replace(/\/+/g, "/")
    .replace(/\/$/, "")
    .replace(/:([A-Za-z0-9_]+)/g, "{$1}") || "/";

const declared = new Set();
for (const controller of controllers) {
  const prefixes = paths(Reflect.getMetadata(PATH_METADATA, controller));
  for (const [name, descriptor] of Object.entries(
    Object.getOwnPropertyDescriptors(controller.prototype),
  )) {
    if (name === "constructor" || typeof descriptor.value !== "function")
      continue;
    const method =
      RequestMethod[
        Reflect.getMetadata(METHOD_METADATA, descriptor.value)
      ]?.toLowerCase();
    if (!method) continue;
    assert(
      methods.has(method),
      `Unsupported documented HTTP method: ${method}`,
    );
    for (const prefix of prefixes) {
      for (const suffix of paths(
        Reflect.getMetadata(PATH_METADATA, descriptor.value),
      )) {
        const path = canonicalPath(prefix, suffix);
        const key = `${method.toUpperCase()} ${path}`;
        declared.add(key);
        assert(
          document.paths[path]?.[method],
          `Missing registered route: ${key}`,
        );
      }
    }
  }
}

const ids = new Set();
const untyped = [];
let operations = 0;
for (const [path, item] of Object.entries(document.paths)) {
  for (const [method, operation] of Object.entries(item)) {
    if (!methods.has(method)) continue;
    operations++;
    assert(
      operation.operationId && !ids.has(operation.operationId),
      `Duplicate or missing operationId: ${operation.operationId}`,
    );
    ids.add(operation.operationId);
    for (const [status, response] of Object.entries(
      operation.responses ?? {},
    )) {
      if (response["x-immich-response-schema-incomplete"])
        untyped.push(`${method.toUpperCase()} ${path} ${status}`);
    }
  }
}

/** @param value 文档中的任意 JSON 节点。@returns 无返回值；本地引用缺失或意外外链时直接失败。 */
const verifyReferences = (value) => {
  if (!value || typeof value !== "object") return;
  if (typeof value.$ref === "string") {
    assert(
      value.$ref.startsWith("#/"),
      `External reference is not self-contained: ${value.$ref}`,
    );
    let target = document;
    for (const token of value.$ref.slice(2).split("/"))
      target = target?.[token.replaceAll("~1", "/").replaceAll("~0", "~")];
    assert(target !== undefined, `Missing schema reference: ${value.$ref}`);
  }
  for (const child of Object.values(value)) verifyReferences(child);
};
verifyReferences(document);
const coverage = {
  registeredControllerCount: controllers.length,
  declaredRouteCount: declared.size,
  documentedPathCount: Object.keys(document.paths).length,
  documentedOperationCount: operations,
  allRegisteredRoutesDocumented: true,
  uniqueOperationIds: true,
  selfContainedSchemaReferences: true,
  untypedResponses: untyped,
  scope:
    "source capabilities; runtime configuration and optional features still govern availability",
};
await writeFile(
  new URL("coverage.json", root),
  JSON.stringify(coverage, null, 2) + "\n",
);
console.log(
  JSON.stringify({
    paths: coverage.documentedPathCount,
    operations,
    registeredRoutes: declared.size,
    untypedResponses: untyped.length,
  }),
);
