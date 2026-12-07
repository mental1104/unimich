/** 在离线冻结原镜像运行原分析服务/通知Schema，协议子进程仅为显式提供的合成Go测试ELF；参数为ELF和全新仓库外输出目录，不调用真实模型或个人登录。 */
import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { existsSync, mkdirSync, chmodSync, readFileSync, writeFileSync } from 'node:fs';
import { dirname, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
const [binaryArg, outputArg] = process.argv.slice(2);
assert(binaryArg?.startsWith('/') && outputArg?.startsWith('/'), 'Absolute synthetic executable and output required');
const binary=resolve(binaryArg),output=resolve(outputArg),repository=resolve(dirname(fileURLToPath(import.meta.url)),'../../..');
assert(!existsSync(output)&&output!==repository&&!output.startsWith(repository+'/'),'Fresh output outside repository required');
assert(readFileSync(binary).subarray(0,4).equals(Buffer.from([127,69,76,70])),'Native synthetic protocol ELF required');
mkdirSync(output,{recursive:true,mode:0o700});chmodSync(output,0o700);
const image='sha256:cbcc339d27998713a88421c80824bdb2b8e91f8a7966f326c1c9c3d301ceb754';
const script=String.raw`
import fs from'node:fs';import{createHash}from'node:crypto';import z from'zod';
import{PhotoCopilotService}from'./dist/services/photo-copilot.service.js';
import{codexNotificationSchema}from'./dist/utils/photo-copilot.js';
/** 返回只读bytes的SHA-256，不规范化源码或结果字节。 */
function hash(bytes){return createHash('sha256').update(bytes).digest('hex');}
const schema=z.object({value:z.string()}),outcomes=[];
const context={source:'<neutral>',note:'合成资料'};
const modes=['basic','events-before-ack','bad-thread','bad-turn','invalid-json','invalid-result','no-answer','failed','interrupted','long-result','long-unicode','valid-unicode','exit-turn','silent-turn','no-summary','empty-input'];
const originalTimeout=globalThis.setTimeout;
let currentMode='';
// 只把原分析服务的固定180秒事件等待缩为100ms；RPC仍保留原默认30秒，不改变协议分支。
globalThis.setTimeout=(handler,milliseconds,...args)=>originalTimeout(handler,milliseconds===180000&&currentMode==='silent-turn'?100:milliseconds,...args);
for(const mode of modes){
 currentMode=mode;
 const home='/out/'+mode;fs.mkdirSync(home,{recursive:true});fs.writeFileSync(home+'/mode',mode==='no-summary'||mode==='empty-input'?'basic':mode);
 process.env.IMMICH_PHOTO_COPILOT_ENABLED='true';process.env.IMMICH_PHOTO_COPILOT_HOME=home;process.env.IMMICH_PHOTO_COPILOT_EXECUTABLE='/fixture';process.env.IMMICH_PHOTO_COPILOT_MODEL='synthetic-model';
 const service=new PhotoCopilotService(null,null,null,null,null,null),summary=[];
 let accepted=false,resultSHA256=null,fixedError=null;
 try{
  const result=await service.analyzePhoto(mode==='empty-input'?'':'synthetic <prompt>',mode==='empty-input'?['']:['/synthetic/original.jpg','/synthetic/edited.jpg'],context,schema,mode==='no-summary'?undefined:(delta)=>summary.push(delta));
  accepted=true;resultSHA256=hash(JSON.stringify(result));
 }catch(error){
  if(['Photo analysis timed out','Photo analysis result is too long','Codex did not return a complete photo analysis','Unsupported Codex protocol response'].includes(error.message))fixedError=error.message;
  else if(error.message.includes('disconnected'))fixedError='disconnected';
 }finally{service.onModuleDestroy();}
 const wire=fs.readFileSync(home+'/wire.jsonl','utf8').trim().split('\n').map(line=>JSON.parse(line));
 for(const message of wire)if(message.method==='thread/start'){
  if(message.params.cwd!==home+'/workspace')throw Error('Unexpected source workspace');
  message.params.cwd='<dedicated-home>/workspace';
 }
 outcomes.push({mode,accepted,resultSHA256,summary,fixedError,wire});
}
globalThis.setTimeout=originalTimeout;
const notifications=[];
/** 对合成input实际调用原Zod，保存接受/拒绝及剔除未知字段后的结果。 */
function reference(label,input){const parsed=codexNotificationSchema.safeParse(input);notifications.push({label,input,accepted:parsed.success,normalized:parsed.success?parsed.data:null});}
const base={method:'item/reasoning/summaryTextDelta',params:{threadId:'thread',turnId:'turn',itemId:'item',delta:'摘要',summaryIndex:0,willRetry:false,tokenUsage:null,turn:{id:'turn',status:'completed',error:null},item:{id:'item',type:'agentMessage',text:'{}'}}};
reference('complete',base);reference('empty-params',{method:'unknown',params:{}});
for(const field of ['threadId','turnId','itemId','delta','summaryIndex','willRetry','tokenUsage','turn','item']){
 const missing=structuredClone(base);delete missing.params[field];reference(field+'-missing',missing);
 for(const [label,value]of [['null',null],['string','wrong'],['boolean',true],['array',[]],['object',{}]]){const input=structuredClone(base);input.params[field]=value;reference(field+'-'+label,input);}
}
for(const value of [-1,0,1,0.5,9007199254740991,9007199254740992,1e20,1e100]){const input=structuredClone(base);input.params.summaryIndex=value;reference('summary-index-'+String(value),input);}
for(const status of ['inProgress','completed','interrupted','failed','unknown',null,3]){const input=structuredClone(base);input.params.turn.status=status;reference('turn-status-'+String(status),input);}
for(const location of ['method','params','turn-id','item-id','item-type','item-text'])for(const value of [null,true,0,[]]){
 const input=structuredClone(base);
 if(location==='method'||location==='params')input[location]=value;
 else if(location==='turn-id')input.params.turn.id=value;
 else input.params.item[location.slice(5)]=value;
 reference(location+'-'+JSON.stringify(value),input);
}
const capital=structuredClone(base);capital.params.ThreadId='foreign';capital.params.turn.ID='foreign';capital.params.item.Text='foreign';reference('unknown-capital-fields',capital);
const unknown=structuredClone(base);unknown.unused=true;unknown.params.unused=true;unknown.params.turn.unused=true;unknown.params.item.unused=true;reference('unknown-fields',unknown);
const manifest={kind:'original_photo_codex_protocol_reference',image:'${image}',fixtureBinarySHA256:hash(fs.readFileSync('/fixture')),analysisSourceSHA256:hash(fs.readFileSync('/usr/src/app/server/dist/services/photo-copilot.service.js')),clientSourceSHA256:hash(fs.readFileSync('/usr/src/app/server/dist/utils/photo-copilot.js')),analysisTimeoutScaling:'Only silent-turn case original 180000ms analysis timer reduced to 100ms; default RPC remains 30000ms',schema:z.toJSONSchema(schema),context,outcomes,notifications,scope:'Actual frozen source analysis/notification behavior against synthetic stdio process; no real model, login, media, database or HTTP acceptance'};
fs.writeFileSync('/out/reference.json',JSON.stringify(manifest,null,2));process.stdout.write(JSON.stringify({analysisCases:outcomes.length,notificationCases:notifications.length,sourceImage:manifest.image}));
`;
const result=execFileSync('docker',['run','--rm','--network','none','--read-only','--tmpfs','/tmp','--memory','1g','--cpu-shares','256',
  '--entrypoint','node','-v',binary+':/fixture:ro','-v',output+':/out','-w','/usr/src/app/server',image,'--input-type=module','-e',script],{encoding:'utf8',maxBuffer:2*1024*1024});
writeFileSync(resolve(output,'freeze-summary.json'),result);console.log(result);
