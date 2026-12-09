/** 从冻结原版iconv/body-parser生成公开UTF-16/32及UTF-7参照；只读组件，输入为合成配对Unicode。 */
import assert from 'node:assert/strict';
import fs from 'node:fs';
import { execFileSync } from 'node:child_process';
const [state, target] = process.argv.slice(2);
assert(state?.startsWith('/') && target?.startsWith('/'));
const identity = JSON.parse(fs.readFileSync(state + '/identity.json'));
const container = JSON.parse(execFileSync('docker', ['inspect', identity.project + '-api-1']))[0];
assert.equal(container.Image, identity.api); assert.equal(container.Config.Labels['com.docker.compose.project'], identity.project);
const program = String.raw`
const fs=require('node:fs'),path=require('node:path'),Module=require('node:module');const root=Module.createRequire('/usr/src/app/server/package.json');const location=root.resolve('body-parser/package.json'),req=Module.createRequire(location),iconv=req('iconv-lite');const source=path.join(path.dirname(location),'lib/types/json.js');const module=new Module(source);module.filename=source;module.paths=Module._nodeModulePaths(path.dirname(source));module._compile(fs.readFileSync(source,'utf8')+'\nmodule.exports.fixtureParser=createJsonParser;',source);const parse=module.exports.fixtureParser({});const cases=[];
/** add 记录实际解码UTF-8及原解析器结果，不将解码失败充当JSON语法失败。 */
function add(label,charset,bytes){let decoded,expectedStatus;try{decoded=iconv.decode(bytes,charset);try{parse(decoded);expectedStatus=200;}catch{expectedStatus=400;}}catch{expectedStatus=500;}cases.push({label,charset,dataBase64:bytes.toString('base64'),decodedBase64:decoded===undefined?null:Buffer.from(decoded).toString('base64'),expectedStatus});}
const texts=['','{}','{"text":"汉😀"}','{"text":}','[1,','["汉😀",X]','\ufeff{}'];
for(const width of [16,32])for(const endian of ['le','be'])for(const auto of [false,true])for(const bom of [false,true])for(const [index,text]of texts.entries()){const encoding='utf-'+width+endian,charset='utf-'+width+(auto?'':endian),bytes=iconv.encode(text,encoding,{addBOM:bom});add([width,endian,auto?'auto':'fixed',bom?'bom':'no-bom',index].join('-'),charset,bytes);}
for(const width of [16,32])for(const endian of ['le','be'])for(const count of [1,2,3]){const encoding='utf-'+width+endian;const bytes=Buffer.concat([iconv.encode('{}',encoding),Buffer.alloc(count,0xff)]);add('trailing-'+width+endian+'-'+count,encoding,bytes);}
for(const label of ['utf-16-le','utf-16-be','utf-32-le','utf-32-be','utf-16:2005','utf-32:2026','utf-8-']){add('alias-'+label,label,iconv.encode('{"text":"汉😀"}',label));}
for(const charset of ['utf-7','utf-7-imap']){
 for(const [index,text]of [...texts,'{"text":"汉😀+&"}','{"text":"\ufeffx"}'].entries())for(const bom of [false,true])add(charset+'-encoded-'+index+'-'+bom,charset,iconv.encode(text,charset,{addBOM:bom}));
 for(const [index,text]of ['{}','{"a":"+-&-"}','+','+-','++-','+A-','+AA-','+AAA-','+AAAA-','+AAAAAAA','+AAAAAAAA','+AAAAAAAAAA','+AAAAAA,','+AAAAAA=','&','&-','&&-','&AAA,AA-','["+2D3eAA-"]','["&2D3eAA-"]'].entries())add(charset+'-raw-'+index,charset,Buffer.from(text));
 add(charset+'-high-bytes',charset,Buffer.from([0x5b,0x22,0x80,0xff,0x22,0x5d]));
}
for(const charset of ['utf-7:2005','utf-7-imap:2005'])add('alias-'+charset,charset,iconv.encode('{"text":"汉😀"}',charset));
console.log(JSON.stringify({node:process.version,iconv:JSON.parse(fs.readFileSync(req.resolve('iconv-lite/package.json'))).version,bodyParser:JSON.parse(fs.readFileSync(location)).version,pairedUnicodeOnly:true,cases}));`;
const result = JSON.parse(execFileSync('docker', ['exec', identity.project + '-api-1', 'node', '-e', program], { encoding: 'utf8', maxBuffer: 4 * 1024 * 1024 }));
fs.writeFileSync(target, JSON.stringify({ sourceImage: identity.api, ...result }, null, 2) + '\n');
console.log(JSON.stringify({ sourceImage: identity.api, cases: result.cases.length, iconv: result.iconv, node: result.node }));
