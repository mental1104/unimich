/** 通过独立 HTTP 客户端验证真实 OCR 识别、原 worker、编辑坐标与权限；只接受归属明确的隔离栈。 */
import assert from 'node:assert/strict';
import {execFileSync} from 'node:child_process';
import {createHash,randomBytes,randomUUID} from 'node:crypto';
import {chmodSync,existsSync,mkdirSync,readFileSync,writeFileSync} from 'node:fs';
import {dirname,resolve} from 'node:path';
import {fileURLToPath} from 'node:url';

const state=resolve(process.argv[2]??'');
assert(process.argv[2]?.startsWith('/'),'Absolute private stack state is required');
const repository=resolve(dirname(fileURLToPath(import.meta.url)),'../../..');
assert(state!==repository&&!state.startsWith(repository+'/'),'Private state must be outside the repository');
const identity=JSON.parse(readFileSync(resolve(state,'identity.json'),'utf8'));
assert.equal(identity.project,`immich-contract-${createHash('sha256').update(state).digest('hex').slice(0,10)}`);
const container=JSON.parse(execFileSync('docker',['inspect',`${identity.project}-api-1`],{encoding:'utf8'}))[0];
assert.equal(container.Image,identity.api);
// 同一客户端允许冻结的 TS 参照和 Go 候选，实际镜像身份写入运行证据。
assert.equal(container.Config.Labels['com.docker.compose.project'],identity.project);
assert(container.Mounts.every(m=>m.Type==='volume'&&m.Name.startsWith(identity.project+'_')));
const network=container.NetworkSettings.Networks[`${identity.project}_default`];
assert(network?.IPAddress);
assert.equal(JSON.parse(execFileSync('docker',['network','inspect',network.NetworkID],{encoding:'utf8'}))[0].Internal,true);
const database=JSON.parse(execFileSync('docker',['inspect',`${identity.project}-database-1`],{encoding:'utf8'}))[0];
assert.equal(database.Config.Labels['com.docker.compose.project'],identity.project);
assert.equal(database.Image,identity.postgres);
assert(database.Mounts.every(m=>m.Type==='volume'&&m.Name.startsWith(identity.project+'_')));
const worker=JSON.parse(execFileSync('docker',['inspect',identity.project+'-worker-1'],{encoding:'utf8'}))[0];
assert.equal(worker.Image,identity.worker||identity.api);assert.equal(worker.Config.Labels['com.docker.compose.project'],identity.project);assert(worker.Mounts.every(m=>m.Type==='volume'&&m.Name.startsWith(identity.project+'_')));
const base=`http://${network.IPAddress}:2283`;
const runID=`ocr1970-${Date.now()}-${randomBytes(3).toString('hex')}`;
const output=resolve(state,'runs',runID);mkdirSync(output,{recursive:true});chmodSync(output,0o700);
const records=[];const users=[];let failure;let cleanup;let adminToken;

/** redact 递归隐藏 value 中的会话和密钥字符串，保留正文结构供独立评审；布尔密码状态保留。 */
function redact(value){if(Array.isArray(value))return value.map(redact);if(value&&typeof value==='object')return Object.fromEntries(Object.entries(value).map(([key,item])=>[key,typeof item==='string'&&/password|secret|token|key$/i.test(key)?'<redacted>':redact(item)]));return value;}

/** 对 method/path 发起实际请求并严格核对 status；body 为协议 DTO，token 为本次内存会话。
 * 返回解析正文和响应头；只保存状态、标签与正文摘要，不把登录或密钥凭据写入证据。
 */
async function request(label,method,path,status,body,token,headers={}){
 const h={...headers};if(token)h.Authorization=`Bearer ${token}`;if(body!==undefined)h['content-type']='application/json';
 const response=await fetch(base+path,{method,headers:h,body:body===undefined?undefined:JSON.stringify(body),redirect:'manual',signal:AbortSignal.timeout(10000)});
 const bytes=Buffer.from(await response.arrayBuffer());const value=bytes.length?JSON.parse(bytes.toString()):null;
 records.push({label,method,path,status:response.status,expectedStatus:status,result:response.status===status?'passed':'failed',bytes:bytes.length,response:redact(value)});
 writeFileSync(resolve(output,'http.json'),JSON.stringify(records,null,2));
 assert.equal(response.status,status,`${label}: unexpected status`);
 if(status===204)assert.equal(bytes.length,0);
 return {body:value,headers:response.headers};
}

/** 对专属 database 容器执行 sql，返回纯文本；调用者只拼接已验证的测试 UUID 或摘要十六进制。
 * 此入口用于独立持久化核验和精确夹具 teardown，不作为业务 API 成功证据。
 */
function sql(statement){return execFileSync('docker',['exec','-i','-e','PGOPTIONS=-c default_transaction_read_only=on',`${identity.project}-database-1`,'psql','-XAtq','-v','ON_ERROR_STOP=1','-U','postgres','-d','immich'],{input:statement,encoding:'utf8'}).trim();}

/** 验证 value 是本轮可安全用于精确 SQL 清理的 UUID，返回单引号包裹的 SQL UUID 常量。 */
function uuid(value){assert.match(value,/^[a-f0-9]{8}-[a-f0-9]{4}-4[a-f0-9]{3}-[89ab][a-f0-9]{3}-[a-f0-9]{12}$/i);return `'${value}'`;}


const assets=[];const protocolEvidence=[];
/** upload 发起 label 对应的真实 multipart；token 为本轮身份，bytes/filename 为合成媒体，expected 为状态码。
 * extra 覆盖已知表单字段，headers 为可选预判重头；返回解析正文，不保存凭据或媒体原文。
 */
async function upload(label,token,bytes,filename,expected,extra={},headers={}){
 const form=new FormData();for(const [key,value] of Object.entries({fileCreatedAt:'1970-01-02T12:00:00.000Z',fileModifiedAt:'1970-01-02T12:00:00.000Z',...extra}))form.set(key,value);
 form.set('assetData',new Blob([bytes]),filename);
 const response=await fetch(base+'/api/assets',{method:'POST',headers:{Authorization:`Bearer ${token}`,...headers},body:form,signal:AbortSignal.timeout(20000)});const value=await response.json();
 records.push({label,method:'POST',path:'/api/assets',status:response.status,expectedStatus:expected,result:response.status===expected?'passed':'failed',response:redact(value)});writeFileSync(resolve(output,'http.json'),JSON.stringify(records,null,2));assert.equal(response.status,expected,`${label}: unexpected status`);return value;
}
/** metadata 等待 id 在原 worker 实际完成，ownerID 限定本轮资产；返回独立只读查询的状态、尺寸与任务次数。 */
async function metadata(id,ownerID){const deadline=Date.now()+60000;while(true){const rows=JSON.parse(sql(`BEGIN READ ONLY; SELECT COALESCE(json_agg(json_build_object('id',a.id,'width',a.width,'height',a.height,'state',t.status,'attempts',t.attempts,'thumbnail',f.path,'size',e."fileSizeInByte")),'[]'::json) FROM asset a JOIN fork_asset_task_status t ON t."assetId"=a.id AND t."taskName"='metadata-extraction' LEFT JOIN asset_exif e ON e."assetId"=a.id LEFT JOIN asset_file f ON f."assetId"=a.id AND f.type='thumbnail' AND NOT f."isEdited" WHERE a.id=${uuid(id)} AND a."ownerId"=${uuid(ownerID)}; COMMIT;`));const row=rows[0];assert(row?.state!=='failed',JSON.stringify(row));if(row?.state==='completed'){return row};assert(Date.now()<deadline,'Original worker did not complete actual metadata');await new Promise(resolve=>setTimeout(resolve,300));}}

const keys=[],originalFiles=[],workflowIDs=[];let originalConfig;let originalConfigDigest;
const engine=JSON.parse(execFileSync('docker',['inspect','immich-contract-ocr-engine-20261204'],{encoding:'utf8'}))[0];
assert.equal(engine.Image,'sha256:e1abc3a59f856602b8e3dbe55158d66a5977646c67b721ae36d196e9f751506d');assert.equal(engine.Config.Labels['immich.contract.purpose'],'ocr-20261204');assert(engine.Mounts.every(m=>m.Destination==='/cache/ocr'&&!m.RW));assert.deepEqual(engine.HostConfig.PortBindings,{});const engineIP=engine.NetworkSettings.Networks[identity.project+'_default']?.IPAddress;assert(engineIP);
/** waitFor 等待 predicate 证明阶段完成；timeout 覆盖实际模型首次载入，超时保留 label。 */
async function waitFor(label,predicate,timeout=120000){const deadline=Date.now()+timeout;while(!await predicate()){assert(Date.now()<deadline,label);await new Promise(resolve=>setTimeout(resolve,200));}}
/** originalHash 为本轮 owned path 计算真实原片 SHA-1，不使用数据库 checksum 代替磁盘字节。 */
function originalHash(path){assert(originalFiles.includes(path));return execFileSync('docker',['exec',identity.project+'-worker-1','sha1sum',path],{encoding:'utf8'}).split(' ')[0];}
/** expectedEdited 将原 box 独立映射到 crop(800x180)+90deg+horizontal，保留源四角旋转次序，不调用被测变换函数。 */
function expectedEdited(box){const result={...box},order=[4,1,2,3];for(let index=0;index<4;index++){const from=order[index];result['x'+(index+1)]=box['y'+from]*400/180;result['y'+(index+1)]=box['x'+from];}return result;}
/** assertBox 核对 actual/expected 的语义和八个坐标；tolerance 只覆盖同一变换的浮点运算舍入。 */
function assertBox(actual,expected,tolerance=1e-12){for(const key of ['id','assetId','text','boxScore','textScore'])assert.equal(actual[key],expected[key],key);for(let i=1;i<=4;i++)for(const axis of ['x','y'])assert(Math.abs(actual[axis+i]-expected[axis+i])<=tolerance,axis+i+' coordinate differs');}

try{
 await waitFor('Independent OCR engine not ready',async()=>{try{return(await fetch('http://'+engineIP+':3003/ping',{headers:{Connection:'close'},signal:AbortSignal.timeout(2000)})).ok}catch{return false}},60000);
 const credentials=JSON.parse(readFileSync(resolve(state,'admin.json'),'utf8'));adminToken=(await request('admin-login','POST','/api/auth/login',201,credentials)).body.accessToken;
 const actors=[];for(const suffix of ['a','b']){const credentials={email:`${runID}-${suffix}@example.invalid`,password:randomBytes(20).toString('hex'),name:suffix,shouldChangePassword:false};const user=(await request('user-create-'+suffix,'POST','/api/admin/users',201,credentials,adminToken)).body;users.push({id:user.id});actors.push({...((await request('user-login-'+suffix,'POST','/api/auth/login',201,credentials)).body),id:user.id});}const[a,b]=actors;
 originalConfig=(await request('config-before','GET','/api/admin/config',200,undefined,adminToken)).body;originalConfigDigest=createHash('sha256').update(JSON.stringify(originalConfig)).digest('hex');
 const config=structuredClone(originalConfig);config.machineLearning.enabled=true;config.machineLearning.urls=['http://ocr-engine:3003'];config.machineLearning.availabilityChecks.enabled=false;config.machineLearning.clip.enabled=false;config.machineLearning.facialRecognition.enabled=false;config.machineLearning.duplicateDetection.enabled=false;config.machineLearning.ocr.enabled=true;config.machineLearning.ocr.modelName='PP-OCRv5_mobile';
 await request('enable-isolated-real-ocr','PUT','/api/admin/config',200,config,adminToken);
 const workflow=(await request('ocr-workflow-create','POST','/api/workflows',201,{trigger:'AssetOcrExtraction',logging:true,steps:[{method:'immich-plugin-core#assetFavorite',config:{}}]},a.accessToken)).body;workflowIDs.push(workflow.id);
 const media=[];for(const[name,actor,blank]of [['text',a,false],['blank',a,true],['foreign',b,false]]){
 const bytes=execFileSync('docker',['exec','-w','/usr/src/app/server',identity.project+'-worker-1','node','-e','const sharp=require("sharp");const blank=process.argv[1]==="blank";const svg=Buffer.from(`<svg xmlns="http://www.w3.org/2000/svg" width="800" height="400"><rect width="800" height="400" fill="white"/>${blank?"":`<text x="40" y="120" font-family="DejaVu Sans" font-size="52" fill="black">HELLO WORLD</text><text x="40" y="280" font-family="DejaVu Sans" font-size="52" fill="black">SAFE TEST 1970</text>`}</svg>`);sharp(svg).withExif({IFD2:{DateTimeOriginal:"1970:01:02 12:00:00",OffsetTimeOriginal:"+00:00"}}).jpeg({quality:95}).toBuffer().then(bytes=>process.stdout.write(bytes));',blank?'blank':'text']);
 const asset=await upload('upload-'+name,actor.accessToken,bytes,'1970-'+name+'.jpg',201);assets.push(asset.id);await metadata(asset.id,actor.id);const path=sql(`SELECT "originalPath" FROM asset WHERE id=${uuid(asset.id)};`);originalFiles.push(path);media.push({...asset,path,bytes,owner:actor});
 await waitFor('Actual OCR worker did not finish',()=>sql(`SELECT count(*) FROM asset_job_status WHERE "assetId"=${uuid(asset.id)} AND "ocrAt" IS NOT NULL;`)==='1');}
 const[text,blank,foreign]=media;
 const boxes=(await request('ocr-original','GET','/api/assets/'+text.id+'/ocr',200,undefined,a.accessToken)).body;assert(boxes.length>=2);assert(boxes.some(x=>x.text.toUpperCase().includes('HELLO')));assert(boxes.some(x=>x.text.includes('1970')));for(const box of boxes){assert.equal(box.assetId,text.id);assert(box.boxScore>0.5&&box.textScore>0.5);for(let i=1;i<=4;i++)for(const axis of ['x','y'])assert(box[axis+i]>=0&&box[axis+i]<=1)}
 assert.deepEqual((await request('ocr-blank','GET','/api/assets/'+blank.id+'/ocr',200,undefined,a.accessToken)).body,[]);
 // 从精确 preview 路径读取本轮字节，独立调用真实 /predict，比对落库文字、分数和框，绝不插入 OCR 行。
 const preview=sql(`SELECT path FROM asset_file WHERE "assetId"=${uuid(text.id)} AND type='preview' AND NOT "isEdited";`);assert(preview.startsWith('/data/thumbs/'+a.id+'/'));const previewBytes=execFileSync('docker',['exec',identity.project+'-worker-1','cat',preview]);const form=new FormData();form.set('image',new Blob([previewBytes]));const settings=config.machineLearning.ocr;form.set('entries',JSON.stringify({ocr:{detection:{modelName:settings.modelName,options:{minScore:settings.minDetectionScore,maxResolution:settings.maxResolution}},recognition:{modelName:settings.modelName,options:{minScore:settings.minRecognitionScore}}}}));const predicted=await fetch('http://'+engineIP+':3003/predict',{method:'POST',headers:{Connection:'close'},body:form,signal:AbortSignal.timeout(120000)});assert.equal(predicted.status,200);const oracle=await predicted.json();writeFileSync(resolve(output,'ml-oracle.json'),JSON.stringify({engineImage:engine.Image,previewSHA256:createHash('sha256').update(previewBytes).digest('hex'),response:oracle},null,2));assert.equal(oracle.ocr.text.length,boxes.length);
 for(let index=0;index<boxes.length;index++){const box=boxes[index];assert.equal(box.text,oracle.ocr.text[index]);assert(Math.abs(box.boxScore-oracle.ocr.boxScore[index])<1e-6);assert(Math.abs(box.textScore-oracle.ocr.textScore[index])<1e-6);for(let corner=1;corner<=4;corner++){assert(Math.abs(box['x'+corner]-oracle.ocr.box[index*8+(corner-1)*2])<1e-6);assert(Math.abs(box['y'+corner]-oracle.ocr.box[index*8+(corner-1)*2+1])<1e-6)}}
 await waitFor('OCR workflow logs missing',()=>sql(`SELECT count(*) FROM workflow_log WHERE "workflowId"=${uuid(workflow.id)} AND result='completed';`)==='2');assert.equal(sql(`SELECT count(*) FROM asset WHERE id IN (${uuid(text.id)},${uuid(blank.id)}) AND "isFavorite";`),'2');assert.equal(sql(`SELECT "isFavorite"::text FROM asset WHERE id=${uuid(foreign.id)};`),'false');
 const logs=(await request('ocr-workflow-logs','GET','/api/workflows/'+workflow.id+'/logs',200,undefined,a.accessToken)).body;assert.equal(logs.length,2);assert.deepEqual(logs.map(x=>x.triggerDataId).sort(),[text.id,blank.id].sort());
 await request('foreign-denied','GET','/api/assets/'+text.id+'/ocr',400,undefined,b.accessToken);await request('admin-no-bypass','GET','/api/assets/'+text.id+'/ocr',400,undefined,adminToken);await request('uppercase-denied','GET','/api/assets/'+text.id.toUpperCase()+'/ocr',400,undefined,a.accessToken);await request('invalid-id','GET','/api/assets/bad/ocr',400,undefined,a.accessToken);await request('missing-denied','GET','/api/assets/'+randomUUID()+'/ocr',400,undefined,a.accessToken);
 const album=(await request('shared-album','POST','/api/albums',201,{albumName:runID,albumUsers:[{userId:b.id,role:'viewer'}]},a.accessToken)).body;await request('album-add','PUT','/api/albums/'+album.id+'/assets',200,{ids:[text.id]},a.accessToken);assert.deepEqual((await request('album-member-ocr','GET','/api/assets/'+text.id+'/ocr',200,undefined,b.accessToken)).body,boxes);
 const edits=[{action:'crop',parameters:{x:0,y:0,width:800,height:180}},{action:'rotate',parameters:{angle:90}},{action:'mirror',parameters:{axis:'horizontal'}}];await request('apply-edits','PUT','/api/assets/'+text.id+'/edits',200,{edits},a.accessToken);
 await waitFor('Edited OCR visibility did not settle',()=>sql(`SELECT count(*) FROM asset a WHERE a.id=${uuid(text.id)} AND a.width=180 AND a.height=800 AND EXISTS(SELECT 1 FROM asset_ocr o WHERE o."assetId"=a.id AND NOT o."isVisible");`)==='1');
 const visible=boxes.filter(x=>Math.max(x.y1,x.y2,x.y3,x.y4)*400<180);assert(visible.length>0&&visible.length<boxes.length);const edited=(await request('ocr-edited','GET','/api/assets/'+text.id+'/ocr',200,undefined,a.accessToken)).body;assert.equal(edited.length,visible.length);for(const box of edited)assertBox(box,expectedEdited(visible.find(x=>x.id===box.id)));
 assert.deepEqual((await request('album-member-edited-ocr','GET','/api/assets/'+text.id+'/ocr',200,undefined,b.accessToken)).body,edited);
 await request('remove-edits','DELETE','/api/assets/'+text.id+'/edits',204,undefined,a.accessToken);await waitFor('Original OCR visibility did not return',()=>sql(`SELECT count(*) FROM asset_ocr WHERE "assetId"=${uuid(text.id)} AND "isVisible";`)===String(boxes.length));const restoredBoxes=(await request('ocr-restored','GET','/api/assets/'+text.id+'/ocr',200,undefined,a.accessToken)).body;assert.equal(restoredBoxes.length,boxes.length);for(const box of restoredBoxes){const prior=boxes.find(x=>x.id===box.id);assertBox(box,prior);assert.equal(box.isVisible,true);assert(Date.parse(box.updatedAt)>=Date.parse(prior.updatedAt));}
 for(const permission of ['asset.read','asset.view']){const key=(await request('key-create-'+permission,'POST','/api/api-keys',201,{name:runID,permissions:[permission]},a.accessToken)).body;keys.push({id:key.id,token:a.accessToken});await request('key-ocr-'+permission,'GET','/api/assets/'+text.id+'/ocr',permission==='asset.read'?200:403,undefined,undefined,{'x-api-key':key.secret});}
 await request('lock-shared-asset-source-response','PUT','/api/assets/'+text.id,200,{visibility:'locked'},a.accessToken);assert.equal(sql(`SELECT visibility FROM asset WHERE id=${uuid(text.id)};`),'locked');await request('locked-shared-album-ocr','GET','/api/assets/'+text.id+'/ocr',200,undefined,b.accessToken);await request('detach-locked-album-asset','DELETE','/api/albums/'+album.id+'/assets',200,{ids:[text.id]},a.accessToken);await request('locked-owner-ocr-denied','GET','/api/assets/'+text.id+'/ocr',400,undefined,a.accessToken);await request('locked-album-ocr-denied','GET','/api/assets/'+text.id+'/ocr',400,undefined,b.accessToken);
 await request('pin-create','POST','/api/auth/pin-code',204,{pinCode:'123456'},a.accessToken);await request('pin-unlock','POST','/api/auth/session/unlock',204,{pinCode:'123456'},a.accessToken);for(const box of (await request('unlocked-owner-ocr','GET','/api/assets/'+text.id+'/ocr',200,undefined,a.accessToken)).body)assertBox(box,boxes.find(x=>x.id===box.id));
 for(const asset of media){assert.equal(originalHash(asset.path),createHash('sha1').update(asset.bytes).digest('hex'));assert.equal(sql(`SELECT count(*) FROM asset WHERE id=${uuid(asset.id)} AND "fileCreatedAt">='1970-01-01T00:00:00Z' AND "fileCreatedAt"<'1971-01-01T00:00:00Z';`),'1');}
 await request('anonymous-ocr','GET','/api/assets/'+text.id+'/ocr',401);
 protocolEvidence.push({routes:1,engine:'Original v3.4.2 PP-OCRv5_mobile CPU, mounted models read-only',realHTTPMedia:3,neuralNonemptyText:true,blankOCR:true,independentPredictOracle:true,visibleOnly:true,cropRotateMirrorQuadProjection:true,deleteEditsRestoresHiddenOCR:true,albumReadAndLockedPIN:true,ocrWorkflowForTextAndEmptyResult:true,foreignOwnerWorkflowIsolated:true,originalSHA1Unchanged:true});
}catch(error){failure={message:error.message,stack:error.stack,cause:error.cause?.code??error.cause?.message};}
finally{
 try{
 if(originalConfig){await request('restore-config','PUT','/api/admin/config',200,originalConfig,adminToken);const restored=(await request('verify-restored-config','GET','/api/admin/config',200,undefined,adminToken)).body;assert.equal(createHash('sha256').update(JSON.stringify(restored)).digest('hex'),originalConfigDigest);}
 for(const key of keys)await request('cleanup-key','DELETE','/api/api-keys/'+key.id,204,undefined,key.token);
 for(const user of users){await request('cleanup-user','DELETE','/api/admin/users/'+user.id,200,{force:true},adminToken);await waitFor('User cleanup timed out',()=>sql(`SELECT count(*) FROM "user" WHERE id=${uuid(user.id)};`)==='0',60000);}
 if(assets.length){const ids=assets.map(uuid).join(',');assert.equal(sql(`SELECT count(*) FROM asset_ocr WHERE "assetId" IN (${ids});`),'0');assert.equal(sql(`SELECT count(*) FROM ocr_search WHERE "assetId" IN (${ids});`),'0');}
 if(users.length){const ids=users.map(u=>uuid(u.id)).join(',');assert.equal(sql(`SELECT count(*) FROM asset WHERE "ownerId" IN (${ids});`),'0');assert.equal(sql(`SELECT count(*) FROM workflow WHERE "ownerId" IN (${ids});`),'0');}
 if(keys.length)assert.equal(sql(`SELECT count(*) FROM api_key WHERE id IN (${keys.map(k=>uuid(k.id)).join(',')});`),'0');for(const path of originalFiles)execFileSync('docker',['exec',identity.project+'-worker-1','sh','-c','test ! -f "$1"','ocr-file-check',path]);
 cleanup={remainingUsers:0,remainingAssets:0,remainingOCR:0,remainingSearch:0,remainingWorkflows:0,remainingKeys:0,remainingCapturedOriginals:0,effectiveConfigRestored:true};
 }catch(error){failure??={message:error.message};cleanup={error:error.message};}
 writeFileSync(resolve(output,'http.json'),JSON.stringify(records,null,2));const summary={kind:'ocr_real_model_http_worker_subset',apiImage:identity.api,engineImage:engine.Image,runID,requests:records.length,passed:records.filter(r=>r.result==='passed').length,failed:records.filter(r=>r.result==='failed').length,assertionsPassed:!failure,failure,cleanup,protocolEvidence,scope:'OCR read API with real original OCR engine, persisted rows, original worker visibility and edits, independent inference oracle, PIN/album/scopes and OCR workflow. Full model/language corpus, multi-image races, nonfinite/zero-size edited HTTP setup, fault/concurrency/client acceptance remain open',evidence:output};writeFileSync(resolve(output,'summary.json'),JSON.stringify(summary,null,2));console.log(JSON.stringify(summary,null,2));if(failure)process.exitCode=1;
}

