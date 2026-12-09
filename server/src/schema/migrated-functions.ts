import type { schemaFromCode } from '@immich/sql-tools';

type Schema = ReturnType<typeof schemaFromCode>;

/**
 * 为原始SQL迁移创建、没有migration_overrides记录的内容触发器补充只读比较投影。
 * source/target是本次schema快照；只有签名与完整正文相等才借用预期override，不写库、不跳过缺失或真实差异。
 */
export function alignContentInventoryFunction(source: Schema, target: Schema): void {
  const name = 'fork_content_inventory_generation';
  const expected = source.functions.find((item) => item.name === name);
  const actual = target.functions.find((item) => item.name === name);
  if (!expected?.override || !actual || actual.override) {
    return;
  }
  const override = expected.override;
  if (target.overrides.some((item) => item.name === override.name)) {
    return;
  }

  // 仅接受原无参、返回trigger、PLPGSQL默认属性的函数；SECURITY DEFINER、STRICT等变化不能被折叠。
  const expression = /^CREATE\s+OR\s+REPLACE\s+FUNCTION\s+(?:public\.)?fork_content_inventory_generation\(\)\s+RETURNS\s+trigger\s+LANGUAGE\s+plpgsql\s+AS\s+(\$[a-zA-Z0-9_]*\$)([\s\S]*)\1;?$/i;
  const expectedBody = expected.expression.trim().match(expression)?.[2];
  const actualBody = actual.expression.trim().match(expression)?.[2];
  // 只去掉正文首尾空白；不修改SQL内部空白、字面量、大小写或注释，避免把行为差异当作格式变化。
  if (expectedBody === undefined || actualBody === undefined || expectedBody.trim() !== actualBody.trim()) {
    return;
  }
  actual.override = override;
  target.overrides.push(override);
}
