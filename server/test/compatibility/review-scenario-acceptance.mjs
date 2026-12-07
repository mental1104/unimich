/** 将已逐项评审的场景需求绑定到当前镜像真实HTTP证据；未评审场景和跨场景门禁保持开放，不据状态码推算总体完成率。 */
import fs from 'node:fs';
import assert from 'node:assert/strict';
import {createHash} from 'node:crypto';
import {execFileSync,spawnSync} from 'node:child_process';
import {resolve,dirname} from 'node:path';
import {fileURLToPath} from 'node:url';

const [rootArg,manifestArg,outputArg]=process.argv.slice(2);
assert([rootArg,manifestArg,outputArg].every(v=>v?.startsWith('/')),'Absolute evidence paths required');
const root=resolve(rootArg),repository=resolve(dirname(fileURLToPath(import.meta.url)),'../../..');
/** read 只读取给定JSON，不执行证据内的任何命令或脚本。 */
function read(path){return JSON.parse(fs.readFileSync(path));}
/** sha 对当前实际文件字节生成摘要，报告可据此发现客户端、比较器或证据漂移。 */
function sha(path){return createHash('sha256').update(fs.readFileSync(path)).digest('hex');}
const current=read(root+'/go-fresh-state/identity.json'),reference=read(root+'/ts-state/identity.json');
assert.equal(reference.api,'sha256:ef5e7436f168ec59ea40a5d682bd57d4982b2398373bafacaa38280154870166','Frozen original API changed');
assert.equal(reference.worker,'sha256:cbcc339d27998713a88421c80824bdb2b8e91f8a7966f326c1c9c3d301ceb754','Frozen worker changed');assert.equal(current.worker,reference.worker);
assert.equal(current.project,'immich-contract-'+createHash('sha256').update(root+'/go-fresh-state').digest('hex').slice(0,10));
const api=JSON.parse(execFileSync('docker',['inspect',current.project+'-api-1']))[0];
assert.equal(api.Image,current.api);assert.deepEqual(api.Config.Entrypoint,['/immich-api']);assert.equal(api.Config.Labels['com.docker.compose.project'],current.project);
const matrix=read(repository+'/server/docs/go-api-compatibility/matrix.json'),manifest=read(manifestArg);
// 这两个摘要锁定本次人工逐项阅读的原需求。原步骤/断言/边界改变后必须重新评审，不能沿用旧映射自动放行。
const reviewed={
 'AUTH-01':{spec:'1b7ecfce449bf37d1b2561f545238a7aea14c86172d23ab8fed3988af1f54c9d',client:'run-go-admin-signup.mjs',comparer:'compare-admin-signup-responses.mjs',requests:40,
  requirements:{fixture:[['initial-config',200],['minimal-create',201],['minimal-duplicate-empty',400]],
   steps:[[['minimal-create',201]],[['minimal-login',201],['minimal-me',200]],[['minimal-duplicate-empty',400],['overposted-duplicate-empty',400]]],
   assertions:[[['race-0',[201,400,500]],['race-1',[201,400,500]],['race-2',[201,400,500]],['race-winner-me',200],['overposted-me',200]],[['initial-config',200],['minimal-create',201],['minimal-duplicate-empty',400]]],
   edges:[[['invalid-email',400],['missing-password',400],['null-password',400],['minimal-create',201],['empty-password-create',201],['empty-password-login',401],...Array.from({length:8},(_,i)=>['burst-'+i,[201,400,500]]),['burst-winner-me',200],['race-winner-me',200]]]}},
 'AUTH-02':{spec:'116810748a7fe042af8e2d99a5f0285c13c004ed8874e473bc96486b53cdc320',client:'run-go-auth-lifecycle.mjs',comparer:'compare-auth-lifecycle-responses.mjs',requests:186,
  requirements:{fixture:[['positive-default-a',201],['positive-default-b',201]],
   steps:[[['positive-default-a',201]],[['positive-default-validate',200],['positive-default-status',200]],[['positive-default-change',200],['positive-default-old-denied',401],['positive-default-new-valid',201]],[['positive-default-logout',200],['positive-default-old-token-denied',401]]],
   assertions:[[['positive-default-a',201],['positive-default-logout',200],['expiry-status-before',200],['expiry-status-after',401]],[['positive-default-old-denied',401],['positive-default-new-valid',201],['positive-default-old-token-denied',401]]],
   edges:[[['invalid-wrong-old',400],['unknown-account-login',401],['disabled-password-denied',401],['disabled-session-denied',401],['expiry-status-after',401],['expiry-validate-after',401],['expiry-logout-after',401],['positive-default-repeat-logout',401],['concurrent-change-a',200],['concurrent-change-b',200],['concurrent-a-token-denied',401],['concurrent-b-token-denied',401],['concurrent-old-denied',401],['concurrent-new-a',[201,401]],['concurrent-new-b',[201,401]]]]}}
};
assert.deepEqual(Object.keys(manifest).sort(),Object.keys(reviewed).sort(),'Only explicitly reviewed scenarios may be accepted');

/** load 核对summary属于受管栈的真实运行目录、镜像和相同客户端版本；原比较器进一步校验Cookie、SQL状态、清理及并发实际发生。 */
function load(path,image,client,count){
 assert(path.startsWith(root+'/')&&path.endsWith('/summary.json'),'Evidence outside owned root');
 const summary=read(path),directory=dirname(path),state=dirname(dirname(directory)),identity=read(state+'/identity.json');
 assert.equal(identity.project,'immich-contract-'+createHash('sha256').update(state).digest('hex').slice(0,10));
 assert.equal(resolve(summary.evidence),directory);assert.equal(summary.runID,directory.split('/').at(-1));
 assert.equal(summary.apiImage,image,'Evidence image differs from expected frozen/current image');assert.equal(summary.workerImage,current.worker);assert.equal(summary.requests,count);
 assert(summary.assertionsPassed&&summary.executionCompleted&&!summary.fatal,'Incomplete/failed evidence');
 assert.equal(summary.clientSHA256,sha(repository+'/server/test/compatibility/'+client),'Client changed since evidence capture');
 return {summary,rows:read(directory+'/http.json'),path,state,identity};
}

/** freshInstall 核对首次注册使用本轮新建的数据库/媒体卷及初始空状态；保留卷的真实Docker创建时间，不能用空账号旧库替代。 */
function freshInstall(run){
 const path=run.state+'/fresh-volume-boundary.json';assert(fs.existsSync(path),'Fresh install boundary missing');const boundary=read(path);
 assert.equal(boundary.project,run.identity.project,'Fresh install evidence project mismatch');assert.equal(boundary.initialUserAssetAlbumPersonCounts,'0|0|0|0');assert(boundary.firstAdminRequestNotYetSent&&boundary.originalSchemaPreparedByFrozenStack);assert.equal(boundary.volumes.length,2);
 const floor=Number(read(manifest['AUTH-02'].candidate).runID.split('-')[1]),started=Number(run.summary.runID.split('-')[1]);
 for(const volume of boundary.volumes){assert(volume.name.startsWith(run.identity.project+'_'));const actual=JSON.parse(execFileSync('docker',['volume','inspect',volume.name]))[0];assert.equal(actual.Labels['com.docker.compose.project'],run.identity.project);assert.equal(actual.CreatedAt,volume.createdAt);assert(Date.parse(actual.CreatedAt)>=floor&&Date.parse(actual.CreatedAt)<=started,'Volume was not created in this acceptance run');}
 return boundary;
}

/** obligation 将text原需求逐一对应到source/candidate真实请求；每个标签必须唯一且状态符合显式预期，不修改比较器正文规则。 */
function obligation(text,checks,source,candidate){
 const evidence={requirement:text,sourceLabels:[],candidateLabels:[]};
 for(const [label,expected] of checks){for(const [name,run] of [['sourceLabels',source],['candidateLabels',candidate]]){
  const matches=run.rows.filter(v=>v.label===label);assert.equal(matches.length,1,'Missing/duplicate required case: '+label);
  assert((Array.isArray(expected)?expected:[expected]).includes(matches[0].status),'Required case status mismatch: '+label);
  evidence[name].push(label);
 }}return evidence;
}

const scenarios=matrix.scenarios.filter(v=>!['FORK-04','FORK-05'].includes(v.id)).map(story=>{
 const review=reviewed[story.id];if(!review)return {id:story.id,title:story.title,status:'pending_requirement_review',reason:'Existing evidence not yet mapped to every original fixture/step/assertion/edge'};
 const specification={...story};for(const key of ['implementationStatus','baselineStatus','candidateStatus'])delete specification[key];
 assert.equal(createHash('sha256').update(JSON.stringify(specification)).digest('hex'),review.spec,'Original scenario changed; review required');
 const input=manifest[story.id],source=load(input.source,reference.api,review.client,review.requests),candidate=load(input.candidate,current.api,review.client,review.requests);
 const requirements={fixture:obligation(story.fixture,review.requirements.fixture,source,candidate)};
 for(const section of ['steps','assertions','edges']){assert.equal(story[section].length,review.requirements[section].length,'Unmapped requirement section');requirements[section]=story[section].map((text,index)=>obligation(text,review.requirements[section][index],source,candidate));}
 const comparison=spawnSync(process.execPath,[repository+'/server/test/compatibility/'+review.comparer,source.path,candidate.path],{encoding:'utf8',maxBuffer:4*1024*1024});assert.equal(comparison.status,0,'Full response comparison failed: '+story.id);
 const compared=JSON.parse(comparison.stdout);assert(compared.passed&&compared.differences.length===0,'Full response comparison failed');
 const freshInstallEvidence=story.id==='AUTH-01'?{source:freshInstall(source),candidate:freshInstall(candidate)}:undefined;
 return {id:story.id,title:story.title,status:'business_requirements_passed',specificationSHA256:review.spec,requirements,comparison:compared,
  freshInstallEvidence,
  evidence:{source:source.path,candidate:candidate.path,sourceSummarySHA256:sha(source.path),candidateSummarySHA256:sha(candidate.path),clientSHA256:sha(repository+'/server/test/compatibility/'+review.client),comparerSHA256:sha(repository+'/server/test/compatibility/'+review.comparer)},
  limit:'Original listed business requirements only; cross-cutting gates and overall refactor completion remain open'};
});
const accepted=scenarios.filter(v=>v.status==='business_requirements_passed').length;
assert.equal(scenarios.length,79);assert.equal(accepted,2);
const previousAcceptance=read(repository+'/server/docs/go-api/acceptance-status-20261203.json');
const report={kind:'requirement_traced_business_scenario_acceptance',generatedAt:new Date().toISOString(),apiImage:current.api,workerImage:current.worker,
 reviewerSHA256:sha(fileURLToPath(import.meta.url)),
 businessScenarios:{passed:accepted,total:scenarios.length,rate:(100*accepted/scenarios.length).toFixed(1)+'%',pending:scenarios.length-accepted},
 // 保留原Web门禁在旧镜像的通过记录；本轮没有重验门禁，不能降为历史失败或冒充当前通过。
 crossCuttingGates:matrix.crossCuttingGates.map(v=>({...v,status:'not_revalidated_in_this_run',...(previousAcceptance.webGateAuditSupplement?.gate===v.id?{historicalAcceptance:previousAcceptance.webGateAuditSupplement}:{})})),fullyAcceptedContracts:0,overallCompletionPercent:null,goalAchieved:false,scenarios};
fs.writeFileSync(outputArg,JSON.stringify(report,null,2)+'\n');console.log(JSON.stringify({businessScenarios:report.businessScenarios,crossCuttingRevalidatedThisRun:0,goalAchieved:false,output:outputArg}));
