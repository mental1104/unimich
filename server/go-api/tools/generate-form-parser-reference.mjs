/** 从冻结原版body-parser生成depth=0表单参照；只运行独立解析函数，不变更服务进程或数据。 */
import fs from 'node:fs';
import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
const [state, target] = process.argv.slice(2); assert(state?.startsWith('/') && target?.startsWith('/'));
const identity = JSON.parse(fs.readFileSync(state + '/identity.json'));
const container = JSON.parse(execFileSync('docker', ['inspect', identity.project + '-api-1']))[0];
assert.equal(container.Image, identity.api); assert.equal(container.Config.Labels['com.docker.compose.project'], identity.project);
const inputs = new Set(['', '&', '=value', '?a=1', 'a=b=c', '__proto__=bad&constructor=good', 'a[__proto__]=v', 'a=1&a=2', 'a[]=1&a[]=2', 'a[b]=1', 'a[=1', 'a=1&a[]=2', 'a=%ZZ%41', 'a=%E1%80', 'a=%00', 'a=%u1234', 'utf8=%E2%9C%93&a=%E9', Array(1000).fill('a=1').join('&'), Array(1001).fill('a=1').join('&'), '&'.repeat(999), '&'.repeat(1000)]);
for (const key of ['a', 'a[]', 'a[b]', '__proto__', 'constructor', 'toString', '', '%E7%94%B2']) for (const value of ['x+y', '%2B', '%E9', '%C3%A9', '%ZZ%41', '%F0%9F%98%80', 'x=y']) inputs.add(key + '=' + value + '&' + key + '=again');
const cases = [...inputs].flatMap(input => ['utf-8', 'iso-8859-1'].map(charset => ({ input, charset })));
for (const input of ['[]=x', '[]=x&[]=y', '[a]=x', 'a[b=c]=x', '[a]=x&a=y', 'a=x&[a]=y', '0=a&[]=b', '[]=b&0=a', '[[a]]=x', '[__proto__]=bad', '[][]=x']) for (const charset of ['utf-8', 'iso-8859-1']) cases.push({ input, charset });
const program = String.raw`const fs=require('fs'),path=require('path'),Module=require('module'),{createRequire}=Module;let input='';process.stdin.on('data',v=>input+=v).on('end',()=>{
 const root=createRequire('/usr/src/app/server/package.json'),nest=createRequire(root.resolve('@nestjs/platform-express')),express=createRequire(nest.resolve('express')),packagePath=express.resolve('body-parser/package.json'),file=path.join(path.dirname(packagePath),'lib/types/urlencoded.js');
 const module=new Module(file);module.filename=file;module.paths=Module._nodeModulePaths(path.dirname(file));module._compile(fs.readFileSync(file,'utf8')+'\nmodule.exports.fixture=createQueryParser;\n',file);const parse=module.exports.fixture({});
 console.log(JSON.stringify({bodyParser:JSON.parse(fs.readFileSync(packagePath)).version,cases:JSON.parse(input).map(v=>{try{return{...v,value:parse(v.input,v.charset)}}catch(error){return{...v,errorType:error.type}}})}));});`;
const result = JSON.parse(execFileSync('docker', ['exec', '-i', identity.project + '-api-1', 'node', '-e', program], { input: JSON.stringify(cases), encoding: 'utf8', maxBuffer: 4 * 1024 * 1024 }));
fs.writeFileSync(target, JSON.stringify({ sourceImage: identity.api, ...result }, null, 2) + '\n');
console.log(JSON.stringify({ cases: result.cases.length, sourceImage: identity.api, bodyParser: result.bodyParser }));
