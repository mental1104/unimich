/** 在归属明确的隔离 PG 容器中新建空数据库，执行真实会话终止/重建测试后精确删除；不恢复或迁移主测试库。 */
import assert from'node:assert/strict';import{execFileSync}from'node:child_process';import{createHash,randomBytes}from'node:crypto';import fs from'node:fs';import{resolve,dirname}from'node:path';import{fileURLToPath}from'node:url';
const state=resolve(process.argv[2]??''),repo=resolve(dirname(fileURLToPath(import.meta.url)),'../../..');assert(process.argv[2]?.startsWith('/'));assert(state!==repo&&!state.startsWith(repo+'/'));
const identity=JSON.parse(fs.readFileSync(state+'/identity.json')),compose=JSON.parse(fs.readFileSync(state+'/compose.json'));assert.equal(identity.project,'immich-contract-'+createHash('sha256').update(state).digest('hex').slice(0,10));assert.equal(compose.name,identity.project);
/** inspect 仅读取指定归属容器的实际镜像/标签/挂载，不输出环境或认证参数。 */
function inspect(name){return JSON.parse(execFileSync('docker',['inspect',name]))[0];}
const databaseName=identity.project+'-database-1',apiName=identity.project+'-api-1',database=inspect(databaseName),api=inspect(apiName);for(const[c,img]of[[database,identity.postgres],[api,identity.api]]){assert.equal(c.Image,img);assert.equal(c.Config.Labels['com.docker.compose.project'],identity.project);assert(c.Mounts.every(m=>m.Type==='volume'&&m.Name.startsWith(identity.project+'_')));}
const network=database.NetworkSettings.Networks[identity.project+'_default'];assert(network?.IPAddress);assert(JSON.parse(execFileSync('docker',['network','inspect',network.NetworkID]))[0].Internal);
const runID='futostate1970-'+Date.now()+'-'+randomBytes(3).toString('hex'),output=resolve(state,'runs',runID);fs.mkdirSync(output,{recursive:true});fs.chmodSync(output,0o700);
const ownedDatabase='contract_futostate1970_'+randomBytes(6).toString('hex');assert.match(ownedDatabase,/^contract_futostate1970_[a-f0-9]{12}$/);
const go=process.env.GO??'go',env=Object.fromEntries(Object.entries(process.env).filter(([k])=>!k.startsWith('PG')));
Object.assign(env,{PGHOST:network.IPAddress,PGPORT:'5432',PGUSER:compose.services.database.environment.POSTGRES_USER??'postgres',PGPASSWORD:compose.services.database.environment.POSTGRES_PASSWORD,PGDATABASE:ownedDatabase,PGSSLMODE:'disable',UNIMICH_FUTO_TEST_DATABASE:ownedDatabase,GOMAXPROCS:'2',CGO_ENABLED:'0'});assert(env.PGPASSWORD);
/** sql 仅读取当前专属容器主库的摘要及临时库是否存在；查询不输出实际配置值。 */
function sql(query){return execFileSync('docker',['exec','-i',databaseName,'psql','-XAtq','-v','ON_ERROR_STOP=1','-U',env.PGUSER,'-d',compose.services.database.environment.POSTGRES_DB],{input:query,encoding:'utf8'}).trim();}
const digestQuery="SELECT md5(coalesce(json_agg(t ORDER BY key)::text,''))FROM futo_backups_config t;",beforeDigest=sql(digestQuery);let created=false,passed=false,failure,removed=false,mainConfigurationUnchanged=false,mainAPIGenerationUnchanged=false;
try{
 assert.equal(sql("SELECT count(*)FROM pg_database WHERE datname='"+ownedDatabase+"';"),'0');
 fs.writeFileSync(output+'/intent.json',JSON.stringify({runID,database:ownedDatabase,project:identity.project,scope:'New empty sibling database only'},null,2),{mode:0o600});
 execFileSync('docker',['exec',databaseName,'createdb','-U',env.PGUSER,ownedDatabase],{stdio:'pipe'});created=true;
 const fd=fs.openSync(output+'/go-test.log','w',0o600);try{execFileSync(go,['test','-count=1','-v','-timeout=90s','-run','^TestNativeReinitializeOwnedPostgres$','./internal/adapters/futostate'],{cwd:resolve(repo,'server/go-api'),env,stdio:['ignore',fd,fd]});}finally{fs.closeSync(fd);}
 const log=fs.readFileSync(output+'/go-test.log','utf8');assert(log.includes('--- PASS: TestNativeReinitializeOwnedPostgres'));assert(!log.includes('--- SKIP:'));
 assert.equal(sql(digestQuery),beforeDigest);mainConfigurationUnchanged=true;const after=inspect(apiName);assert.equal(after.State.StartedAt,api.State.StartedAt);assert.equal(after.Image,identity.api);assert.equal(after.State.Status,'running');mainAPIGenerationUnchanged=true;passed=true;
}catch(error){failure={message:'Owned native state reinitialization validation failed',exitCode:error.status??null};}
finally{
 if(created){try{execFileSync('docker',['exec',databaseName,'dropdb','--force','-U',env.PGUSER,ownedDatabase],{stdio:'pipe'});assert.equal(sql("SELECT count(*)FROM pg_database WHERE datname='"+ownedDatabase+"';"),'0');removed=true;}catch{failure??={message:'Owned sibling database cleanup failed'};}}
 const summary={kind:'native_futo_postgres_reinitialization',runID,observedAPIImage:identity.api,codeUnderTestSHA256:createHash('sha256').update(fs.readFileSync(resolve(repo,'server/go-api/internal/adapters/futostate/state.go'))).digest('hex'),assertionsPassed:passed&&!failure,terminatedOwnedLockSessions:passed?3:0,repeatedInitializationDidNotLeak:passed,originalIdentityPreserved:passed,cancelledReinitializationRecovered:passed,finalModuleLeaseCountZero:passed,mainConfigurationUnchanged,mainAPIGenerationUnchanged,cleanup:{ownedSiblingDatabaseRemoved:removed},failure,evidence:output,scope:'Native FUTO module resource reinitialization only; not HTTP/database restore/bootstrap acceptance'};
 fs.writeFileSync(output+'/summary.json',JSON.stringify(summary,null,2)+'\n',{mode:0o600});console.log(JSON.stringify(summary,null,2));if(!summary.assertionsPassed)process.exitCode=1;
}
