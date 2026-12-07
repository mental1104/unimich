/** 以独立HTTP客户端验收三条工作台写入流程；参数为合成模型ELF和原版/Go隔离state绝对路径。
 * 仅创建本轮1970资产与独立/external工作台，模型是离线协议夹具；不调用真实模型或生产图库。
 */
import assert from 'node:assert/strict';
import fs from 'node:fs';
import {execFileSync,spawnSync} from 'node:child_process';
import {createHash,randomBytes,randomUUID} from 'node:crypto';
const [binary,...states]=process.argv.slice(2);
assert(binary?.startsWith('/')&&states.length>0&&states.length<=2);
const executable=fs.readFileSync(binary);assert(executable.subarray(0,4).equals(Buffer.from([127,69,76,70])));
const runID='photoeditwrite1970-'+Date.now()+'-'+randomBytes(3).toString('hex'),summaries=[];
const samples=JSON.parse(fs.readFileSync(new URL('../../go-api/internal/adapters/photoedit/testdata/original-report-reference.json',import.meta.url))).cases;
const plan=JSON.parse(samples.find(v=>v.label==='empty-regions').input).plan;
const review=JSON.parse(samples.find(v=>v.label==='nullable-upload').input).review;
/** quote 仅编码本轮固定UUID/路径/合成元数据；从不把登录凭据拼入SQL。 */
function quote(value){return "'"+String(value).replaceAll("'","''")+"'";}
for(const state of states){
 assert(state.startsWith('/')&&['ts-state','go-fresh-state'].includes(state.split('/').at(-1)));
 const identity=JSON.parse(fs.readFileSync(state+'/identity.json')),original=JSON.parse(fs.readFileSync(state+'/compose.json'));
 assert.equal(identity.project,'immich-contract-'+createHash('sha256').update(state).digest('hex').slice(0,10));
 for(const [role,image]of [['api',identity.api],['worker',identity.worker],['database',identity.postgres]]){const c=JSON.parse(execFileSync('docker',['inspect',identity.project+'-'+role+'-1']))[0];assert.equal(c.Image,image);assert.equal(c.Config.Labels['com.docker.compose.project'],identity.project);assert(c.Mounts.every(v=>v.Type==='volume'&&v.Name.startsWith(identity.project+'_')));}
 assert(JSON.parse(execFileSync('docker',['network','inspect',identity.project+'_default']))[0].Internal);
 const output=state+'/runs/'+runID;fs.mkdirSync(output,{recursive:true,mode:0o700});
 const root='/external/'+runID,media='/data/'+runID,workbench=root+'/workbench',home=root+'/model',assetID=randomUUID(),records=[],versionIDs=[];
 let base,admin,user,token,configured=false,filesCreated=false,failure,cleanup,generation=0,rejectedWritesWithoutNewRows=0;
 const credentials=JSON.parse(fs.readFileSync(state+'/admin.json')),secrets=[credentials.password];
 /** sql 只访问本任务隔离数据库，精确登记/回收本轮UUID行，禁止迁移与全表清空。 */
 function sql(query){return execFileSync('docker',['exec','-i',identity.project+'-database-1','psql','-XAtq','-v','ON_ERROR_STOP=1','-U','postgres','-d','immich'],{input:query,encoding:'utf8'}).trim();}
 /** address 在API重建后获取拥有的内部地址，不发布宿主端口。 */
 function address(){const c=JSON.parse(execFileSync('docker',['inspect',identity.project+'-api-1']))[0];assert.equal(c.Image,identity.api);base='http://'+c.NetworkSettings.Networks[identity.project+'_default'].IPAddress+':2283';}
 /** redact 只用于失败证据，测试凭据留在内存，不改变请求本身。 */
 function redact(value){for(const secret of secrets)if(secret)value=value.replaceAll(secret,'<redacted>');for(const [key,secret]of Object.entries(original.services.api.environment))if(/password|secret|token/i.test(key)&&typeof secret==='string'&&secret)value=value.replaceAll(secret,'<redacted>');return value.replace(/eyJ[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+/g,'<redacted-jwt>');}
 /** archive 在每次重建前保留当前API stdout/stderr；归档脱敏日志不能被容器消失后的空输出覆盖。 */
 function archive(){const result=spawnSync('docker',['logs',identity.project+'-api-1'],{encoding:'utf8',maxBuffer:64*1024*1024});assert.equal(result.status,0);fs.writeFileSync(output+'/api-generation-'+generation+++'.sanitized.log',redact((result.stdout??'')+'\n'+(result.stderr??'')),{mode:0o600});}
 /** request 发起一次真实HTTP并保存工作台公开响应；不记录任何登录响应或认证头。 */
 async function request(label,method,path,status,body,auth=token){
  const headers={Connection:'close'};if(auth)headers.Authorization='Bearer '+auth;if(body!==undefined&&!(body instanceof FormData))headers['Content-Type']='application/json';
  const rejectedWrite=method==='POST'&&status>=400&&path.startsWith('/api/fork/photo-edit-advice');
  const before=rejectedWrite?sql(`SELECT count(*)FROM fork_photo_edit_version WHERE "ownerId"=${quote(user.id)}AND"assetId"=${quote(assetID)};`):undefined;
  let response,bytes;
  try{response=await fetch(base+path,{method,headers,body:body===undefined?undefined:body instanceof FormData?body:JSON.stringify(body),signal:AbortSignal.timeout(30000)});bytes=Buffer.from(await response.arrayBuffer());}
  catch(e){fs.writeFileSync(output+'/unknown-outcome.json',JSON.stringify({label,method,path,error:e.name,causeCode:e.cause?.code,causeMessage:redact(e.cause?.message??'')},null,2),{mode:0o600});throw e;}
  const value=(response.headers.get('content-type')??'').includes('json')&&bytes.length?JSON.parse(bytes):null;
  if(path.startsWith('/api/fork/photo-edit-advice')){records.push({label,method,path,status:response.status,value,sha256:createHash('sha256').update(bytes).digest('hex')});fs.writeFileSync(output+'/http.json',JSON.stringify(records,null,2));}
  assert.equal(response.status,status,label+' '+JSON.stringify(value));
  if(rejectedWrite){assert.equal(sql(`SELECT count(*)FROM fork_photo_edit_version WHERE "ownerId"=${quote(user.id)}AND"assetId"=${quote(assetID)};`),before,label+' created a version');rejectedWritesWithoutNewRows++;}
  return{value,bytes};
 }
 /** ready 只轮询health，不重放具有写入副作用的业务请求。 */
 async function ready(){const end=Date.now()+60000;while(Date.now()<end){address();try{if((await fetch(base+'/api/server/ping',{signal:AbortSignal.timeout(1500)})).ok)return;}catch{}await new Promise(resolve=>setTimeout(resolve,100));}throw Error('Owned readiness timeout');}
 /** configure 只重建当前拥有的API；恢复时逐字使用原Compose，worker/卷/网络保持原归属。 */
 async function configure(enabled,restore=false){archive();const c=structuredClone(original);if(!restore)Object.assign(c.services.api.environment,{IMMICH_PHOTO_EDIT_DIR:workbench,IMMICH_PHOTO_COPILOT_ENABLED:String(enabled),IMMICH_PHOTO_COPILOT_HOME:home,IMMICH_PHOTO_COPILOT_EXECUTABLE:home+'/fixture'});fs.writeFileSync(state+'/compose.json',JSON.stringify(c,null,2),{mode:0o600});execFileSync('docker',['compose','-p',identity.project,'-f',state+'/compose.json','up','-d','--no-deps','--force-recreate','api'],{stdio:'pipe'});await ready();}
 /** interruptAPI 只SIGKILL当前拥有且无自动重启的隔离API，记录真实137退出；不停止worker/数据库或触碰生产。 */
 function interruptAPI(){
  const before=JSON.parse(execFileSync('docker',['inspect',identity.project+'-api-1']))[0];assert.equal(before.Image,identity.api);assert.equal(before.Config.Labels['com.docker.compose.project'],identity.project);assert.equal(before.HostConfig.RestartPolicy.Name,'no');assert(before.State.Running&&before.State.Pid>0);
  archive();execFileSync('docker',['kill','--signal','KILL',before.Id],{stdio:'pipe'});
  const after=JSON.parse(execFileSync('docker',['inspect',before.Id]))[0];assert.equal(after.State.Running,false);assert.equal(after.State.ExitCode,137);assert.equal(after.State.OOMKilled,false);
  return{containerID:before.Id,image:before.Image,pidBefore:before.State.Pid,exitCode:after.State.ExitCode,oomKilled:false,signal:'SIGKILL'};
 }
 /** control 只在原worker中建立/核对/删除本轮固定根；照片与模型均为当前生成的合成夹具。 */
 function control(action){const program=String.raw`const fs=require('fs'),crypto=require('crypto');let data='';process.stdin.on('data',v=>data+=v).on('end',async()=>{try{const v=JSON.parse(data);if(!/^photoeditwrite1970-[0-9]+-[a-f0-9]+$/.test(v.runID))throw Error('Invalid owned root');const root='/external/'+v.runID,media='/data/'+v.runID,home=root+'/model';let result;
 if(v.action==='create'){const sharp=require('/usr/src/app/server/node_modules/sharp');fs.mkdirSync(root);fs.mkdirSync(root+'/workbench');fs.mkdirSync(home);fs.mkdirSync(media);fs.writeFileSync(home+'/fixture',Buffer.from(v.executable,'base64'),{mode:0o755});fs.writeFileSync(home+'/plan.json',JSON.stringify(v.plan));fs.writeFileSync(home+'/review.json',JSON.stringify(v.review));const bytes=await sharp({create:{width:31,height:19,channels:3,background:'red'}}).jpeg().toBuffer();fs.writeFileSync(media+'/original.jpg',bytes,{mode:0o600});fs.utimesSync(media+'/original.jpg',86400,86400);result={bytes:bytes.toString('base64'),sha256:crypto.createHash('sha256').update(bytes).digest('hex')};}
 else if(['failed','success','hold','release'].includes(v.action)){if(v.action==='hold'){fs.rmSync(home+'/release',{force:true});fs.writeFileSync(home+'/mode','hold');}else if(v.action==='release'){fs.writeFileSync(home+'/mode','');fs.writeFileSync(home+'/release','owned synthetic release');fs.rmSync(home+'/active-gate',{force:true});}else fs.writeFileSync(home+'/mode',v.action==='failed'?'failed':'');result=true;}
 else if(v.action==='proof'){const files=[];const walk=(dir)=>{for(const name of fs.readdirSync(dir).sort()){const file=dir+'/'+name,info=fs.statSync(file);if(info.isDirectory())walk(file);else files.push({name:file.slice(root.length+1),bytes:info.size,sha256:crypto.createHash('sha256').update(fs.readFileSync(file)).digest('hex')});}};walk(root+'/workbench');result={files,original:crypto.createHash('sha256').update(fs.readFileSync(media+'/original.jpg')).digest('hex'),gateHeld:fs.existsSync(home+'/active-gate'),wire:fs.existsSync(home+'/wire.jsonl')?fs.readFileSync(home+'/wire.jsonl','utf8').trim().split('\n').filter(Boolean).map(JSON.parse):[]};}
 else if(v.action==='cleanup'){for(const directory of[root,media])if(fs.existsSync(directory))fs.rmSync(directory,{recursive:true});result=!fs.existsSync(root)&&!fs.existsSync(media);}else throw Error('Unknown fixture action');process.stdout.write(JSON.stringify(result));}catch(e){process.stderr.write(e.stack);process.exitCode=1;}});`;
 return JSON.parse(execFileSync('docker',['exec','-i',identity.project+'-worker-1','node','-e',program],{input:JSON.stringify({action,runID,executable:action==='create'?executable.toString('base64'):undefined,plan,review}),encoding:'utf8',maxBuffer:4*1024*1024}));}
 /** track 在收到创建结果后登记后台版本；失败时还会按本轮owner/asset精确查询，以回收未知响应结果。 */
 function track(row){assert(row.id&&row.assetId===assetID);versionIDs.push(row.id);return row;}
 const endpoint='/api/fork/photo-edit-advice/assets/'+assetID;
 /** poll 只轮询版本GET直到期望状态，模型失败不得伪装为ready或靠无限重试通过。 */
 async function poll(id,state='ready'){const end=Date.now()+45000;while(Date.now()<end){const row=(await request('poll-'+state,'GET',endpoint+'/versions/'+id,200)).value;if(row.state===state&&!row.analyzing)return row;if(row.state==='failed'&&state!=='failed')throw Error('Synthetic analysis failed');await new Promise(resolve=>setTimeout(resolve,100));}throw Error('Synthetic analysis timeout');}
 /** upload 通过真实multipart发送本轮合成图像，可选parent直接参与真实三图评价。 */
 async function upload(bytes,parent){const body=new FormData();body.set('editor','other');body.set('note','  Synthetic 1970  ');if(parent)body.set('parentId',parent);body.set('file',new Blob([bytes],{type:'image/jpeg'}),'edited1970.jpg');return track((await request('upload','POST',endpoint+'/versions',201,body)).value);}
 try{
  await ready();assert.equal(sql('SELECT(SELECT count(*)FROM asset),(SELECT count(*)FROM fork_photo_edit_version);'),'0|0');
  admin=(await request('admin-login','POST','/api/auth/login',201,credentials,null)).value.accessToken;secrets.push(admin);
  const password=randomBytes(24).toString('hex');secrets.push(password);const login={email:runID+'@example.invalid',password,name:'Workbench 1970'};
  user=(await request('create-user','POST','/api/admin/users',201,login,admin)).value;
  token=(await request('user-login','POST','/api/auth/login',201,login,null)).value.accessToken;secrets.push(token);
  filesCreated=true;const fixture=control('create'),bytes=Buffer.from(fixture.bytes,'base64');
  fs.writeFileSync(output+'/owned-fixtures.json',JSON.stringify({runID,root,media,assetID,userID:user.id},null,2));
  sql(`INSERT INTO asset(id,"ownerId",type,"originalPath","originalFileName","fileCreatedAt","fileModifiedAt","localDateTime",checksum,"checksumAlgorithm",visibility)VALUES(${quote(assetID)},${quote(user.id)},'IMAGE',${quote(media+'/original.jpg')},'source1970.jpg','1970-01-02','1970-01-02','1970-01-02',decode('${createHash('sha1').update(assetID).digest('hex')}','hex'),'sha1','timeline');`);
  configured=true;await configure(false);
  for(const [label,body]of [['direction-null',{direction:null}],['direction-number',{direction:1}],['direction-long',{direction:'x'.repeat(1001)}],['generate-array',[]]])await request(label,'POST',endpoint+'/generate',400,body);
  await request('upload-missing-body','POST',endpoint+'/versions',400);
  for(const [label,body]of [['upload-empty',{}],['upload-bad-editor',{editor:'bad'}],['upload-bad-parent',{editor:'other',parentId:'bad'}],['upload-note-null',{editor:'other',note:null}],['upload-note-long',{editor:'other',note:'x'.repeat(201)}]])await request(label,'POST',endpoint+'/versions',400,body);
  await request('upload-missing-file','POST',endpoint+'/versions',400,{editor:'other'});
  const corrupt=new FormData();corrupt.set('editor','other');corrupt.set('file',new Blob(['synthetic invalid image']),'invalid.jpg');await request('upload-corrupt','POST',endpoint+'/versions',400,corrupt);
  // append-field会把合法方括号字段合成为数组/对象，不能把这些字段当未知键丢弃后接受上传。
  for(const [label,entries]of [
   ['multipart-parent-array',[['editor','other'],['parentId[]',randomUUID()]]],
   ['multipart-parent-index',[['editor','other'],['parentId[0]',randomUUID()]]],
   ['multipart-parent-object',[['editor','other'],['parentId[value]',randomUUID()]]],
   ['multipart-note-array',[['editor','other'],['note[]','Synthetic']]],
   ['multipart-note-object',[['editor','other'],['note[hint]','Synthetic']]],
   ['multipart-note-index-nested',[['editor','other'],['note[2][hint]','Synthetic']]],
   ['multipart-editor-array',[['editor[]','other']]],
   ['multipart-duplicate-note',[['editor','other'],['note','a'],['note','b']]],
   ['multipart-scalar-note-nested',[['editor','other'],['note','a'],['note[0]','b']]],
   ['multipart-array-note-object',[['editor','other'],['note[]','a'],['note[hint]','b']]],
  ]){const body=new FormData();for(const [name,value]of entries)body.append(name,value);body.append('file',new Blob([bytes]),'edited1970.jpg');await request(label,'POST',endpoint+'/versions',400,body);}
  for(const [label,fields,fileNames]of [
   ['multipart-too-many-fields',[['editor','other'],['note','a'],['unused','b'],['extra','c']],['file']],
   ['multipart-wrong-file',[['editor','other']],['wrong']],
   ['multipart-two-files',[['editor','other']],['file','file']],
  ]){const body=new FormData();for(const [name,value]of fields)body.append(name,value);for(const name of fileNames)body.append(name,new Blob([bytes]),'edited1970.jpg');await request(label,'POST',endpoint+'/versions',400,body);}
  const maximumField=new FormData();maximumField.set('editor','other');maximumField.set('unused','x'.repeat(1024*1024));maximumField.set('file',new Blob([bytes]),'edited1970.jpg');await request('multipart-exact-field-limit','POST',endpoint+'/versions',400,maximumField);
  for(const size of[32*1024*1024,32*1024*1024+1]){const body=new FormData(),image=Buffer.alloc(size);bytes.copy(image);body.set('editor','other');body.set('file',new Blob([image]),'edited1970.jpg');const response=await request('multipart-file-limit-'+size,'POST',endpoint+'/versions',size===32*1024*1024?201:413,body);if(response.value?.id)track(response.value);}
  const belowLimit=Buffer.alloc(32*1024*1024-1);bytes.copy(belowLimit);const belowBody=new FormData();belowBody.set('editor','other');belowBody.set('file',new Blob([belowLimit]),'large-synthetic1970.jpg');const belowVersion=track((await request('multipart-file-below-limit','POST',endpoint+'/versions',201,belowBody)).value);assert((await request('download-below-limit','GET',endpoint+'/versions/'+belowVersion.id+'/files/image',200)).bytes.equals(belowLimit));
  for(const [index,filename]of ['quoted"1970.jpg','line\n1970.jpg','50%22literal1970.jpg','合成1970.jpg','folder\\windows1970.jpg'].entries()){const body=new FormData();body.set('editor','other');body.set('file',new Blob([bytes]),filename);track((await request('filename-'+index,'POST',endpoint+'/versions',201,body)).value);}
  await request('disabled-generate','POST',endpoint+'/generate',503,{});
  const first=await upload(bytes);assert.equal(first.state,'pending');assert.equal(first.analyzing,false);assert.equal(first.note,'Synthetic 1970');
  await request('disabled-retry','POST',endpoint+'/versions/'+first.id+'/retry',503);
  const downloaded=await request('upload-original-bytes','GET',endpoint+'/versions/'+first.id+'/files/image',200);assert(downloaded.bytes.equals(bytes));
  await configure(true);
  await request('retry-pending','POST',endpoint+'/versions/'+first.id+'/retry',201);const firstReady=await poll(first.id);assert.equal(firstReady.report.kind,'upload');assert.equal(firstReady.report.source,'original');assert.deepEqual(firstReady.report.review,review);
  const generated=track((await request('generate','POST',endpoint+'/generate',201,{direction:'  Neutral synthetic direction  '})).value),generatedReady=await poll(generated.id);assert.equal(generatedReady.note,'Neutral synthetic direction');assert.deepEqual(generatedReady.report.plan,plan);
  for(const kind of['original','preview','image','annotation','report'])assert((await request('generated-'+kind,'GET',endpoint+'/versions/'+generated.id+'/files/'+kind,200)).bytes.length>0);
  const child=await upload(bytes,first.id),childReady=await poll(child.id);assert.equal(childReady.parentId,first.id);assert.deepEqual(childReady.report.parent,firstReady.report.edited);
  const beforeReady=control('proof').wire.length;await request('ready-no-reanalysis','POST',endpoint+'/versions/'+generated.id+'/retry',201);assert.equal(control('proof').wire.length,beforeReady);
  control('failed');const failed=track((await request('generate-failure','POST',endpoint+'/generate',201,{})).value);const failedReady=await poll(failed.id,'failed');assert.equal(failedReady.report,null);await request('failed-no-result','GET',endpoint+'/versions/'+failed.id+'/files/preview',404);
  control('success');await request('retry-failed','POST',endpoint+'/versions/'+failed.id+'/retry',201);const recovered=await poll(failed.id);assert.equal(recovered.id,failed.id);assert.equal(recovered.createdAt,failed.createdAt);
  // 第一个任务在真实模型子进程中持有gate；第二个必须保持queued，重复retry不能新增模型调用。
  control('hold');const held=track((await request('generate-held','POST',endpoint+'/generate',201,{direction:'Synthetic serial first'})).value);
  const activeEnd=Date.now()+15000;let active;
  while(Date.now()<activeEnd){active=(await request('observe-active','GET',endpoint+'/versions/'+held.id,200)).value;const proof=control('proof');if(active.progress?.stage==='analyzing'&&proof.wire.length===6&&proof.gateHeld)break;await new Promise(resolve=>setTimeout(resolve,50));}
  assert.equal(active.progress?.stage,'analyzing');assert.equal(control('proof').wire.length,6);assert(control('proof').gateHeld);
  const queued=track((await request('generate-queued','POST',endpoint+'/generate',201,{direction:'Synthetic serial second'})).value);
  const retries=await Promise.all([0,1,2].map(n=>request('retry-active-'+n,'POST',endpoint+'/versions/'+held.id+'/retry',201)));
  assert(retries.every(v=>v.value.id===held.id&&v.value.analyzing&&v.value.progress.queuedAt===active.progress.queuedAt));
  const waiting=(await request('observe-queued','GET',endpoint+'/versions/'+queued.id,200)).value;assert.equal(waiting.progress?.stage,'queued');assert.equal(control('proof').wire.length,6);
  control('release');await poll(held.id);await poll(queued.id);
  // 真正中断正在运行的API，保留共享卷和数据库；重启后GET只能显示持久版本，不能自动恢复内存任务。
  control('hold');const interrupted=track((await request('generate-before-interruption','POST',endpoint+'/generate',201,{direction:'Synthetic interrupted 1970'})).value);
  const interruptionEnd=Date.now()+15000;let interruptedActive;
  while(Date.now()<interruptionEnd){interruptedActive=(await request('observe-before-interruption','GET',endpoint+'/versions/'+interrupted.id,200)).value;const proof=control('proof');if(interruptedActive.progress?.stage==='analyzing'&&proof.wire.length===8&&proof.gateHeld)break;await new Promise(resolve=>setTimeout(resolve,50));}
  assert.equal(interruptedActive.progress?.stage,'analyzing');assert(control('proof').gateHeld);assert.equal(control('proof').wire.length,8);
  const interruptedUpload=await upload(bytes,first.id);const queuedBefore=(await request('upload-queued-before-interruption','GET',endpoint+'/versions/'+interruptedUpload.id,200)).value;assert.equal(queuedBefore.progress?.stage,'queued');
  const beforeInterruption=control('proof'),workerBefore=JSON.parse(execFileSync('docker',['inspect',identity.project+'-worker-1']))[0].Id;
  const interruptedProcess=interruptAPI();await configure(true);
  const newContainer=JSON.parse(execFileSync('docker',['inspect',identity.project+'-api-1']))[0];assert.notEqual(newContainer.Id,interruptedProcess.containerID);assert.equal(JSON.parse(execFileSync('docker',['inspect',identity.project+'-worker-1']))[0].Id,workerBefore);
  const afterInterruption=control('proof');assert.deepEqual(afterInterruption.files,beforeInterruption.files);assert.deepEqual(afterInterruption.wire,beforeInterruption.wire);assert.equal(afterInterruption.original,fixture.sha256);
  const interruptedRows=[];
  for(const previous of[interrupted,interruptedUpload]){const row=(await request('retained-after-interruption-'+previous.kind,'GET',endpoint+'/versions/'+previous.id,200)).value;assert.equal(row.id,previous.id);assert.equal(row.createdAt,previous.createdAt);assert.equal(row.state,'pending');assert.equal(row.analyzing,false);assert.equal(row.report,null);assert.equal(row.parentId,previous.parentId);assert.equal(row.filename,previous.filename);interruptedRows.push({kind:row.kind,state:row.state,analyzing:row.analyzing});}
  assert((await request('retained-upload-after-interruption','GET',endpoint+'/versions/'+interruptedUpload.id+'/files/image',200)).bytes.equals(bytes));
  control('release');await request('retry-after-interruption-codex','POST',endpoint+'/versions/'+interrupted.id+'/retry',201);const resumedPlan=await poll(interrupted.id);assert.deepEqual(resumedPlan.report.plan,plan);assert.equal(resumedPlan.note,interrupted.note);
  const stillQueued=(await request('no-implicit-upload-resume','GET',endpoint+'/versions/'+interruptedUpload.id,200)).value;assert.equal(stillQueued.state,'pending');assert.equal(stillQueued.analyzing,false);
  await request('retry-after-interruption-upload','POST',endpoint+'/versions/'+interruptedUpload.id+'/retry',201);const resumedUpload=await poll(interruptedUpload.id);assert.deepEqual(resumedUpload.report.review,review);assert.deepEqual(resumedUpload.report.parent,firstReady.report.edited);
  const restartProof={realProcessInterruption:interruptedProcess,newContainerID:newContainer.Id,workerContainerUnchanged:true,storedRowsAfterInterruption:interruptedRows,allPriorFileBytesPreserved:true,originalUnchanged:true,noAutomaticModelCalls:true,explicitRetryCompletedBothKinds:true,preservedUploadedBytes:true};fs.writeFileSync(output+'/restart-proof.json',JSON.stringify(restartProof,null,2));
  const proof=control('proof');assert.equal(proof.original,fixture.sha256);assert.deepEqual(proof.wire.map(v=>[v.kind,v.images.length]),[['review',2],['plan',1],['review',3],['plan',1],['plan',1],['plan',1],['plan',1],['plan',1],['plan',1],['review',3]]);
  assert.equal(new Set(versionIDs).size,versionIDs.length);assert.equal(Number(sql(`SELECT count(*)FROM fork_photo_edit_version WHERE "ownerId"=${quote(user.id)}AND"assetId"=${quote(assetID)};`)),versionIDs.length);assert(proof.files.every(v=>versionIDs.includes(v.name.split('/')[2])));
  assert.equal(sql(`SELECT count(*)FROM asset WHERE "ownerId"=${quote(user.id)};`),'1');assert.equal(sql(`SELECT extract(year FROM "fileCreatedAt")::int FROM asset WHERE id=${quote(assetID)};`),'1970');
  fs.writeFileSync(output+'/workflow-proof.json',JSON.stringify({syntheticModelOnly:true,nativeModelProtocol:true,actualModelInputsRead:true,originalUnchanged:true,uploadsPreserved:true,parentCompared:true,failedRetryRecovered:true,readyRetryDidNotAnalyze:true,serialQueueObservedWhileActive:true,threeConcurrentRetriesDidNotDuplicate:true,multipartBracketAndLimitBoundaries:true,realAPIInterruptionAndExplicitRetry:true,rejectedWritesWithoutNewRows,allWorkbenchFilesBelongToExpectedVersions:true,sourceYear:1970,...proof},null,2));
 }catch(e){failure=redact(e.stack??e.message);}
 finally{
  try{if(configured)await configure(false,true);if(user){sql(`DELETE FROM fork_photo_edit_version WHERE "ownerId"=${quote(user.id)}AND"assetId"=${quote(assetID)};DELETE FROM asset WHERE id=${quote(assetID)}AND"ownerId"=${quote(user.id)}AND"originalPath"=${quote(media+'/original.jpg')};`);await request('cleanup-user','DELETE','/api/admin/users/'+user.id,200,{force:true},admin);const end=Date.now()+30000;while(sql(`SELECT count(*)FROM "user"WHERE id=${quote(user.id)};`)!=='0'){assert(Date.now()<end,'User cleanup timeout');await new Promise(resolve=>setTimeout(resolve,100));}}if(filesCreated)assert(control('cleanup'));if(admin)await request('logout','POST','/api/auth/logout',200,undefined,admin);assert.equal(sql('SELECT(SELECT count(*)FROM asset),(SELECT count(*)FROM fork_photo_edit_version);'),'0|0');cleanup={ownedRowsUsersFilesRemoved:true,environmentRestored:true};}
  catch(e){failure??=redact(e.stack??e.message);cleanup={retainedForReconciliation:true};}
  archive();const summary={runID,apiImage:identity.api,passed:!failure,requests:records.length,failure,cleanup,generationsArchived:generation,evidence:output};fs.writeFileSync(output+'/summary.json',JSON.stringify(summary,null,2));summaries.push(summary);
 }
 if(failure)break;
}
console.log(JSON.stringify({runID,results:summaries},null,2));if(summaries.length!==states.length||summaries.some(v=>!v.passed))process.exitCode=1;
