/** 按X-05原始标准复核当前镜像：实际Web工件、真实浏览器登录/刷新和同镜像HTTP参照。 */
import assert from 'node:assert/strict';
import fs from 'node:fs';
import path from 'node:path';
import {createHash,randomBytes} from 'node:crypto';
import {execFileSync} from 'node:child_process';
import {fileURLToPath} from 'node:url';
import {crossCuttingGates} from './scenarios.mjs';

const[stateArg,manifestArg,browserArg,sourceArg,candidateArg]=process.argv.slice(2);
assert.equal(process.argv.length,7,'Expected owned state, approved manifest, browser evidence and two protocol evidence directories');
assert([stateArg,manifestArg,browserArg,sourceArg,candidateArg].every(value=>value?.startsWith('/')));
const state=path.resolve(stateArg),manifestPath=path.resolve(manifestArg),browserPath=path.resolve(browserArg),sourcePath=path.resolve(sourceArg),candidatePath=path.resolve(candidateArg);
const repository=path.resolve(path.dirname(fileURLToPath(import.meta.url)),'../../..');
assert(!state.startsWith(repository+'/'));assert(browserPath.startsWith(state+'/runs/'));assert(candidatePath.startsWith(state+'/runs/'));assert.notEqual(sourcePath,candidatePath);
/** read 读取固定path的JSON证据，不能以解析失败替代验收通过。 */
function read(value){return JSON.parse(fs.readFileSync(value,'utf8'));}
const identity=read(state+'/identity.json');assert.equal(identity.project,'immich-contract-'+createHash('sha256').update(state).digest('hex').slice(0,10));
const api=JSON.parse(execFileSync('docker',['inspect',identity.project+'-api-1']))[0];assert.equal(api.Image,identity.api);assert.equal(api.Config.Labels['com.docker.compose.project'],identity.project);assert.equal(api.State.Running,true);assert.equal(api.Path,'/immich-api');assert(api.Mounts.every(m=>m.Type==='volume'&&m.Name.startsWith(identity.project+'_')&&m.Destination!=='/build/www'));
assert.equal(JSON.parse(execFileSync('docker',['network','inspect',identity.project+'_default']))[0].Internal,true);
const gate=crossCuttingGates.find(value=>value.id==='X-05');
assert.equal(gate.acceptance,'明确 Go 容器是否继续承接现有 SSR/静态入口；未改网页在原入口加载、深链刷新、登录及资源请求必须正常。','Gate changed; review audit scope before reuse');
const runID='webgate1970-'+Date.now()+'-'+randomBytes(3).toString('hex'),output=state+'/runs/'+runID;fs.mkdirSync(output,{recursive:true,mode:0o700});
// 直接读取当前容器的实际目录，不把宿主构建目录或较早镜像的清单当作运行工件。
execFileSync('docker',['cp',identity.project+'-api-1:/build/www',output+'/image-www'],{stdio:'pipe'});
const manifest=read(manifestPath);assert.equal(manifest.kind,'existing_web_static_build');assert(manifest.files.length>0);
const actual=[];
/** walk 对relative下实际普通文件计算摘要，拒绝符号链接，不读取Web目录以外的路径。 */
function walk(relative=''){const absolute=path.join(output,'image-www',relative),stat=fs.lstatSync(absolute);assert(!stat.isSymbolicLink());if(stat.isDirectory()){for(const name of fs.readdirSync(absolute).sort())walk(path.join(relative,name));return;}assert(stat.isFile());const bytes=fs.readFileSync(absolute);actual.push({name:relative,bytes:bytes.length,sha256:createHash('sha256').update(bytes).digest('hex')});}
walk();assert.deepEqual(actual,manifest.files);assert.equal(actual.reduce((sum,file)=>sum+file.bytes,0),manifest.totalBytes);
const source=read(sourcePath+'/summary.json'),candidate=read(candidatePath+'/summary.json');assert.equal(candidate.apiImage,api.Image);assert.equal(source.apiImage,'sha256:ef5e7436f168ec59ea40a5d682bd57d4982b2398373bafacaa38280154870166');assert.equal(source.runID,candidate.runID);
const protocol=JSON.parse(execFileSync(process.execPath,[repository+'/server/test/compatibility/compare-web-responses.mjs',sourcePath,candidatePath],{encoding:'utf8'}));assert.equal(protocol.completeBodyDigestsAndSelectedHeaders,true);assert.equal(protocol.cleanupVerified,true);
const browser=read(browserPath+'/summary.json');assert.equal(browser.passed,true);assert.equal(browser.apiImage,api.Image);assert.equal(browser.cleanup.ownedUserRemoved,true);const result=browser.result;assert.equal(result.passed,true);assert.match(result.browserVersion,/^[0-9]+\.[0-9]+\.[0-9]+\.[0-9]+$/);
const album=read(browserPath+'/owned-album.json'),user=read(browserPath+'/owned-user.json');assert.equal(album.userID,user.userID);assert.match(album.albumID,/^[a-f0-9-]{36}$/i);
assert.deepEqual(result.errors,[]);assert.deepEqual(result.failures,[]);assert.deepEqual(result.networkFailures,[]);
for(const expected of['/photos','/albums','/albums/'+album.albumID]){const page=result.pages.find(value=>value.path===expected);assert(page);assert.equal(page.openedDirectly,true);assert.equal(page.documentStatus,200);assert.equal(page.reloaded,true);assert.equal(page.reloadStatus,200);assert.match(page.title,/Unimich/i);}
assert(result.resources.some(value=>value.path==='/api/auth/login'&&value.status===201));
for(const kind of['script','stylesheet','font'])assert(result.resources.some(value=>value.type===kind&&value.status===200),'Missing browser resource class '+kind);
const db=JSON.parse(execFileSync('docker',['inspect',identity.project+'-database-1']))[0],worker=JSON.parse(execFileSync('docker',['inspect',identity.project+'-worker-1']))[0];for(const c of[db,worker]){assert.equal(c.Config.Labels['com.docker.compose.project'],identity.project);assert.equal(c.State.Running,true);assert(c.Mounts.every(m=>m.Type==='volume'&&m.Name.startsWith(identity.project+'_')));}assert.equal(db.Image,identity.postgres);assert.equal(worker.Image,identity.worker);assert.equal(worker.State.Health.Status,'healthy');
const cleanup=execFileSync('docker',['exec','-i',identity.project+'-database-1','psql','-XAtq','-v','ON_ERROR_STOP=1','-U','postgres','-d','immich'],{input:'BEGIN READ ONLY; SELECT (SELECT count(*) FROM asset),(SELECT count(*) FROM album),(SELECT count(*) FROM shared_link),(SELECT count(*) FROM "user" WHERE NOT "isAdmin"),(SELECT count(*) FROM stack); COMMIT;',encoding:'utf8'}).trim();assert.equal(cleanup,'0|0|0|0|0');
const after=JSON.parse(execFileSync('docker',['inspect',identity.project+'-api-1']))[0];assert.equal(after.Id,api.Id);assert.equal(after.State.StartedAt,api.State.StartedAt);assert.equal(after.State.Running,true);
const production=JSON.parse(execFileSync('docker',['inspect','immich_server']))[0];assert.equal(production.Image,'sha256:c3812a3c3f288313b684ca371234c89e2d4dc3335afd3a72227ea8115349ee90');assert.equal(production.State.Health.Status,'healthy');
const audit={kind:'web_entry_gate_audit',runID,gate:gate.id,status:'passed_for_documented_gate',acceptance:gate.acceptance,acceptanceSHA256:createHash('sha256').update(gate.acceptance).digest('hex'),apiImage:api.Image,nativeProcess:api.Path,approvedManifest:manifestPath,approvedManifestSHA256:createHash('sha256').update(fs.readFileSync(manifestPath)).digest('hex'),staticBuild:{files:actual.length,totalBytes:manifest.totalBytes,allFilesMatchApprovedBuild:true},protocolSourcePath:sourcePath,protocolCandidatePath:candidatePath,protocol,browserRunID:browser.runID,browserEvidence:browserPath,browserVersion:result.browserVersion,pages:result.pages,browserRuntimeErrors:0,browserFailedSameOriginResponses:0,browserNetworkFailures:0,cleanup,productionUnchanged:true,scope:'X-05 existing Web entry, static artifacts, UI login, direct deep links and real reload only. X-04 global HTTP and X-06 full official/own client workflows remain independent; not overall acceptance.',goalAchieved:false};
fs.writeFileSync(output+'/summary.json',JSON.stringify(audit,null,2));console.log(JSON.stringify({gate:audit.gate,status:audit.status,apiImage:audit.apiImage,files:actual.length,bytes:manifest.totalBytes,matchedHTTP:protocol.matched,browserVersion:result.browserVersion,reloadedPages:3,cleanupVerified:true,evidence:output+'/summary.json'}));
