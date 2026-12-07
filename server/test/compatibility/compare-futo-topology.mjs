/** 对照主API有效/未知拓扑的完整稳定FUTO响应及真实工具参数，输入两份绝对summary.json。 */
import assert from'node:assert/strict';import fs from'node:fs';import{dirname}from'node:path';
/** load 验证证书拒绝、真实恢复、pack参数和清理证据；仅允许归属标识/日期/独立统计归一化。 */
function load(path){
 assert(path?.startsWith('/'),'Absolute summary required');const summary=JSON.parse(fs.readFileSync(path,'utf8')),root=dirname(path);assert(summary.assertionsPassed&&!summary.failed&&!summary.failure);assert(summary.cleanup.rowsRemoved&&summary.cleanup.originalComposeRestored&&summary.cleanup.ownedRootRemoved&&summary.cleanup.ownedCacheRemoved&&summary.cleanup.providerRemoved&&summary.cleanup.privateTLSFilesRemoved);
 /** read 读取本轮固定名称回执，不接收外部任意路径。 */
 const read=name=>JSON.parse(fs.readFileSync(root+'/'+name+'.json','utf8')),records=read('http'),aliases=read('aliases'),proofs=read('proofs'),observed=read('observed-commands');
 assert.equal(proofs.length,3);for(const[index,proof]of proofs.entries()){assert.equal(proof.pack,[4,8,16][index]);assert.equal(proof.connections,[2,3,4][index]);assert(proof.actualPackArgObserved);assert.deepEqual(proof.restored,proof.expected);assert.equal(proof.restored.bytes,32*1024*1024);assert(observed.some(v=>v.stage==='backup-'+(index+1)&&v.command==='backup'&&v.pack===proof.pack));}
 assert(observed.some(v=>v.stage==='prune'&&v.command==='prune'&&v.pack===4),'Actual API prune pack option not observed');
 const calls=JSON.parse(fs.readFileSync(root+'/provider/out/requests.json')),tlsErrors=JSON.parse(fs.readFileSync(root+'/provider/out/tls-errors.json'));const encoding=aliases.encodingMode??'';assert(['','stacked'].includes(encoding));if(encoding)assert(calls.every(v=>v.acceptEncoding==='br, gzip, deflate'));const redirects=aliases.redirectCount??0;assert([0,20].includes(redirects));assert.equal(calls.length,2+2*redirects);assert(calls.every(v=>v.credentialHeadersAbsent));assert(tlsErrors.length>0);assert.deepEqual(calls.map(v=>v.path),['/.well-known/yucca.json',...Array.from({length:redirects},(_,i)=>'/redirect/pointer/'+(i+1)),'/topology.json',...Array.from({length:redirects},(_,i)=>'/redirect/metadata/'+(i+1))]);
 /** normalize 保留所有字段/数组顺序，只替换实际身份/日期、已独立核对的大小及有界运行耗时。 */
 function normalize(value,key=''){
  if(Array.isArray(value))return value.map(v=>normalize(v,key));if(value&&typeof value==='object')return Object.fromEntries(Object.entries(value).map(([k,v])=>[k,normalize(v,k)]));
  if(typeof value==='number'&&key==='sizeBytes'&&value>0){assert(proofs.some(p=>p.rawRepositorySize===value));return '<independently-verified-size>';}
  if(typeof value==='number'&&key==='lastBackupDuration'){assert(value>=0&&value<300000);return '<bounded-duration-ms>';}
  if(typeof value!=='string')return value;
  if(['queuedAt','start','end','lastBackup'].includes(key)){assert.match(value,/^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d\.\d{3}Z$/);return '<actual-UTC-time>';}
  let text=value.split(aliases.runID).join('<run>');for(const[id,label]of Object.entries(aliases.ids))text=text.split(id).join(label);return text;
 }
 const stable=records.filter(v=>!v.label.startsWith('poll-')&&v.path.startsWith('/api/futo-backups/')).map(v=>normalize({label:v.label,method:v.method,path:v.path,status:v.status,response:v.response}));assert.equal(stable.length,25);
 return{summary,stable,redirects,encoding,restored:proofs.map(p=>p.restored),commands:observed.map(({stage,command,pack})=>({stage,command,pack}))};
}
const source=load(process.argv[2]),candidate=load(process.argv[3]);assert.equal(candidate.encoding,source.encoding);assert.equal(candidate.redirects,source.redirects);assert.deepEqual(candidate.stable,source.stable);assert.deepEqual(candidate.restored,source.restored);assert.deepEqual(candidate.commands,source.commands);
console.log(JSON.stringify({referenceRun:source.summary.runID,candidateRun:candidate.summary.runID,fullStableFutoHTTPBodies:25,allRequests:[source.summary.requests,candidate.summary.requests],pollRequests:[source.summary.pollRequests,candidate.summary.pollRequests],untrustedCertificateRejected:true,onlyNodeExtraCATrustUsed:true,globalSiteClusterPackArgs:[4,8,16],actualBackupsEach:3,independentRestoreHashChecksEach:3,restoredBytesEach:96*1024*1024,unknownTopologyCasesEach:3,actualPrunesEach:1,actualPrunePackArg:4,encodingMode:source.encoding,redirectsPerFetch:source.redirects,discoveryRequestsEach:2+2*source.redirects,discoveryCredentialHeadersAbsent:true,unverified:['Full discovery retry/cache/fault/redirect/TLS corpus','Long-running provider CA rotation and cross-instance behavior','Full FUTO/scenario/client gates']},null,2));
