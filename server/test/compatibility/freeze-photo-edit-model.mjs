/** 从离线冻结的原工作进程提取后期模型提示词和Zod输出Schema；只写调用者指定的新目录，不连接模型或图库。 */
import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { existsSync, mkdirSync } from 'node:fs';
import { dirname, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
const repository=resolve(dirname(fileURLToPath(import.meta.url)),'../../..');
const [output] = process.argv.slice(2);
assert(output?.startsWith('/') && !existsSync(output), 'Fresh absolute output required');
mkdirSync(output, { recursive: true, mode: 0o700 });
const script = String.raw`
import fs from 'node:fs';
import {createHash} from 'node:crypto';
import z from 'zod';
import {photoEditPlan,photoEditReview,photoEditReport,photoEditMarkdown} from './dist/utils/photo-edit-advice.js';
const source=fs.readFileSync('./dist/services/photo-edit-advice.service.js','utf8');
/** 提取原编译产物中无插值的固定模板文本；不执行或改写原业务代码。 */
function prompt(name){const match=source.match(new RegExp('const '+name+' = \x60([^\x60]*)\x60;'));if(!match||match[1].includes('$'+'{'))throw Error('Static prompt required');return match[1];}
for(const [name,schema] of [['plan',photoEditPlan],['review',photoEditReview]]){
 fs.writeFileSync('/out/'+name+'-schema.json',JSON.stringify(z.toJSONSchema(schema),null,2)+'\n');
 fs.writeFileSync('/out/'+name+'-prompt.txt',prompt(name+'Prompt'));
}
fs.writeFileSync('/out/source.json',JSON.stringify({image:'sha256:cbcc339d27998713a88421c80824bdb2b8e91f8a7966f326c1c9c3d301ceb754',serviceSha256:createHash('sha256').update(source).digest('hex'),utilsSha256:createHash('sha256').update(fs.readFileSync('./dist/utils/photo-edit-advice.js')).digest('hex')},null,2)+'\n');
const cases=[];
for(const sample of JSON.parse(fs.readFileSync('/reference.json','utf8')).cases){
 let value;try{value=JSON.parse(sample.input)}catch{continue}
 if(!value||!['codex','upload'].includes(value.kind))continue;
 const schema=value.kind==='codex'?photoEditPlan:photoEditReview,model=value.kind==='codex'?value.plan:value.review;
 const result=schema.safeParse(model),report=photoEditReport.safeParse(value);
 cases.push({label:sample.label,input:sample.input,modelAccepted:result.success,model:result.success?result.data:null,markdown:report.success?photoEditMarkdown(report.data):null,document:report.success?JSON.stringify(report.data,null,2)+'\n':null});
}
fs.writeFileSync('/out/reference.json',JSON.stringify({cases},null,2)+'\n');
// 冻结镜像的应用文件只允许root读取；仅把新生成输出交还宿主调用者，不修改镜像文件权限。
for(const name of fs.readdirSync('/out'))fs.chownSync('/out/'+name,Number(process.env.OUTPUT_UID),Number(process.env.OUTPUT_GID));
`;
execFileSync('docker', ['run','--rm','--network','none','--read-only','-e',`OUTPUT_UID=${process.getuid()}`,'-e',`OUTPUT_GID=${process.getgid()}`,'--entrypoint','node','-w','/usr/src/app/server','-v',`${output}:/out`,'-v',`${repository}/server/go-api/internal/adapters/photoedit/testdata/original-report-reference.json:/reference.json:ro`,'sha256:cbcc339d27998713a88421c80824bdb2b8e91f8a7966f326c1c9c3d301ceb754','--input-type=module','-e',script], {stdio:'inherit'});
