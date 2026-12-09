/** 验证只读schema投影不隐藏函数缺失、正文或安全属性变化，不改写输入数据库。 */
import test from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import {createRequire} from 'node:module';

const require=createRequire(new URL('../db/history/package.json',import.meta.url));
const ts=require('typescript');
const compiled=ts.transpileModule(fs.readFileSync(new URL('../db/history/src/schema/migrated-functions.ts',import.meta.url),'utf8'),{compilerOptions:{target:ts.ScriptTarget.ES2022,module:ts.ModuleKind.ES2022}}).outputText;
const {alignContentInventoryFunction}=await import('data:text/javascript;base64,'+Buffer.from(compiled).toString('base64'));
const name='fork_content_inventory_generation';
const body="BEGIN\n  RAISE NOTICE 'two  spaces';\n  RETURN NULL;\nEND;";
const expected=`CREATE OR REPLACE FUNCTION ${name}()\n  RETURNS TRIGGER\n  LANGUAGE PLPGSQL\n  AS $$\n    ${body}\n  $$;`;
const actual=`CREATE OR REPLACE FUNCTION public.${name}()\n RETURNS trigger\n LANGUAGE plpgsql\nAS $function$\n${body}\n$function$\n`;

/** snapshots 根据targetExpression构造真实框架字段的最小快照；缺失函数场景由测试显式清空目标列表。 */
function snapshots(targetExpression=actual){const override={name:'function_'+name,value:{type:'function',name,sql:expected},synchronize:true};return [{functions:[{name,expression:expected,override}],overrides:[override]},{functions:[{name,expression:targetExpression}],overrides:[]}];}

test('Equivalent raw migration function receives only in-memory override',()=>{
  const [source,target]=snapshots();alignContentInventoryFunction(source,target);
  assert.equal(target.functions[0].expression,actual);
  assert.equal(target.functions[0].override,source.functions[0].override);
  assert.equal(target.overrides.length,1);
  alignContentInventoryFunction(source,target);assert.equal(target.overrides.length,1);
});

for(const [label,expression]of [
  ['body changed',actual.replace('RETURN NULL','RETURN NEW')],
  ['SQL literal changed',actual.replace('two  spaces','two spaces')],
  ['security definer added',actual.replace('LANGUAGE plpgsql','LANGUAGE plpgsql\n SECURITY DEFINER')],
  ['strict added',actual.replace('LANGUAGE plpgsql','LANGUAGE plpgsql STRICT')],
  ['return type changed',actual.replace('RETURNS trigger','RETURNS integer')],
  ['namespace changed',actual.replace('public.','private.')],
])test(label+' remains a schema difference',()=>{const [source,target]=snapshots(expression);alignContentInventoryFunction(source,target);assert.equal(target.functions[0].override,undefined);assert.equal(target.overrides.length,0);});

test('Missing function stays missing',()=>{const [source,target]=snapshots();target.functions=[];alignContentInventoryFunction(source,target);assert.equal(target.overrides.length,0);assert.equal(target.functions.length,0);});
test('Existing conflicting override is preserved for normal drift checks',()=>{const [source,target]=snapshots();const conflict={...source.overrides[0],value:{...source.overrides[0].value,sql:'different'}};target.overrides.push(conflict);alignContentInventoryFunction(source,target);assert.equal(target.functions[0].override,undefined);assert.equal(target.overrides[0],conflict);});
