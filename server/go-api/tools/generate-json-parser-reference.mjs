/** 从冻结原版实际body-parser取得语法诊断，生成公开合成输入；只读容器文件，不改变API进程或配置。 */
import assert from 'node:assert/strict';
import fs from 'node:fs';
import { execFileSync } from 'node:child_process';
const [state, target] = process.argv.slice(2);
assert(state?.startsWith('/') && target?.startsWith('/'));
const identity = JSON.parse(fs.readFileSync(state + '/identity.json'));
const container = JSON.parse(execFileSync('docker', ['inspect', identity.project + '-api-1']))[0];
assert.equal(container.Image, identity.api);
assert.equal(container.Config.Labels['com.docker.compose.project'], identity.project);
const inputs = new Set(['', ' ', '\t\n', '{}', '[]', 'null', 'true', 'false', '123', '"x"', '😀', '[😀]', '["😀",X]', '{"甲":}', '["\\u12', '["\\x"]', '["\\', '[1.]', '[1e]', '[1e+', '[01]', '[-]', '[nulX]', '[falsX]', '[truX]', '[NaN]', '[Infinity]', '["\u0000"]', '["\n"]', '["\\uGGGG"]']);
for (const original of ['{"a":1,"b":[true,false,null,"text\\n\\u1234",-1.25e+3]}', '[{"甲":"😀"},0,[],{}]', '["abcdefghijklmnopqrstu",true]', ' \n {"a": [1,2]} ']) {
  for (let index = 0; index <= original.length; index++) inputs.add(original.slice(0, index));
  for (let index = 0; index < original.length; index++) inputs.add(original.slice(0, index) + 'X' + original.slice(index + 1));
}
for (const prefix of ['', ' ', '\n\t', ' '.repeat(25)]) for (const value of ['null', 'true', '"abcdefghijklmnopqrstuvwxyz"', '😀'.repeat(15)]) inputs.add(prefix + value);
const program = String.raw`const fs=require('fs'),Module=require('module'),{createRequire}=Module,path=require('path');let text='';process.stdin.on('data',v=>text+=v).on('end',()=>{
 const root=createRequire('/usr/src/app/server/package.json'),nest=createRequire(root.resolve('@nestjs/platform-express')),express=createRequire(nest.resolve('express')),location=express.resolve('body-parser/package.json'),source=path.join(path.dirname(location),'lib/types/json.js');
 const module=new Module(source);module.filename=source;module.paths=Module._nodeModulePaths(path.dirname(source));module._compile(fs.readFileSync(source,'utf8')+'\nmodule.exports.fixtureParser = createJsonParser;\n',source);const parse=module.exports.fixtureParser({});
 const cases=JSON.parse(text).map(input=>{input=Buffer.from(input).toString('utf8');try{parse(input);return{input,messageJSON:null};}catch(error){return{input,messageJSON:JSON.stringify(error.message)};}});
 console.log(JSON.stringify({node:process.version,bodyParser:JSON.parse(fs.readFileSync(location)).version,cases}));});`;
const result = JSON.parse(execFileSync('docker', ['exec', '-i', identity.project + '-api-1', 'node', '-e', program], { input: JSON.stringify([...inputs]), encoding: 'utf8', maxBuffer: 8 * 1024 * 1024 }));
fs.writeFileSync(target, JSON.stringify({ sourceImage: identity.api, ...result }, null, 2) + '\n');
console.log(JSON.stringify({ cases: result.cases.length, sourceImage: identity.api, node: result.node, bodyParser: result.bodyParser }));
