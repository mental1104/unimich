/** 专属向量 PG/Valkey 上验证重复检测真实消费闭环；合成分组、一过性 SQL 错误和缺失向量不接触媒体。 */
const assert=require('node:assert/strict'),{execFileSync}=require('node:child_process'),{createRequire}=require('node:module'),r=createRequire('/usr/src/app/server/package.json');
const {Pool}=r('pg'),{Queue}=r('bullmq');
/** id 将本轮小序号映射到固定合成 UUID，不引用真实用户或资产。 */
function id(n){return '40000000-0000-4000-8000-'+String(n).padStart(12,'0');}
/** main 在 loopback 隔离库准备三个初始任务；Go 消费后独立核验分组、账本、重试和无额外派发。 */
async function main(){
 assert.equal(process.env.UNIMICH_WORKER_DUPLICATE_COMPOSITION_TEST,'isolated');
 const url=new URL(process.env.UNIMICH_WORKER_TEST_DATABASE_URL);assert.equal(url.hostname,'127.0.0.1');assert(url.pathname.startsWith('/unimich_worker_test_'));
 const pool=new Pool({connectionString:url.toString()}),queue=new Queue('duplicateDetection',{prefix:'immich_bull',connection:{host:'127.0.0.1',port:6379}});
 try{
 await pool.query(`CREATE EXTENSION vchord CASCADE;
 CREATE TABLE system_metadata(key text PRIMARY KEY,value jsonb);
 INSERT INTO system_metadata VALUES('system-config','{"machineLearning":{"enabled":true,"clip":{"enabled":true},"duplicateDetection":{"enabled":true,"maxDistance":0.01}}}');
 CREATE TABLE asset(id uuid PRIMARY KEY,type text,"ownerId" uuid,"duplicateId" uuid,"stackId" uuid,visibility text,"deletedAt" timestamptz);
 CREATE TABLE smart_search("assetId" uuid PRIMARY KEY,embedding vector(16));
 CREATE TABLE asset_job_status("assetId" uuid PRIMARY KEY REFERENCES asset(id),"duplicatesDetectedAt" timestamptz,"metadataExtractedAt" timestamptz,"facesRecognizedAt" timestamptz,"ocrAt" timestamptz);
 CREATE TABLE fork_asset_task_status("assetId" uuid REFERENCES asset(id),"taskName" varchar,status varchar,attempts int DEFAULT 0,generation int DEFAULT 1,"queuedAt" timestamptz,"startedAt" timestamptz,"completedAt" timestamptz,"failedAt" timestamptz,"updatedAt" timestamptz DEFAULT now(),"errorMessage" text,PRIMARY KEY("assetId","taskName"));
 CREATE TABLE "user"(id uuid,name text,email text,"avatarColor" text,"profileImagePath" text,"profileChangedAt" timestamptz,"clusterGroupId" uuid,"createdAt" timestamptz,"updatedAt" timestamptz,"deletedAt" timestamptz,"isAdmin" bool,status text,"oauthId" text,"shouldChangePassword" bool,"storageLabel" text,"quotaSizeInBytes" bigint,"quotaUsageInBytes" bigint);
 CREATE TABLE user_metadata("userId" uuid,key text,value jsonb);
 CREATE SEQUENCE fixture_fail_once;
 -- 序列不会随失败语句回滚，确保只有第一次状态写入失败，真实消费者负责有界重试。
 CREATE FUNCTION fixture_fail_once()RETURNS trigger LANGUAGE plpgsql AS $$BEGIN IF NEW."assetId"='${id(1)}'::uuid AND nextval('fixture_fail_once')=1 THEN RAISE EXCEPTION 'synthetic one-shot duplicate status failure';END IF;RETURN NEW;END$$;
 CREATE TRIGGER fixture_fail_once BEFORE INSERT OR UPDATE ON asset_job_status FOR EACH ROW EXECUTE FUNCTION fixture_fail_once();`);
 const group='30000000-0000-4000-8000-000000000001',owner='20000000-0000-4000-8000-000000000001';
 for(let n=1;n<=3;n++)await pool.query('INSERT INTO asset VALUES($1,\'IMAGE\',$2,$3,NULL,\'timeline\',NULL)',[id(n),owner,n===2?group:null]);
 for(let n=1;n<=2;n++)await pool.query('INSERT INTO smart_search VALUES($1,$2::vector)',[id(n),JSON.stringify([1,n*0.001,...Array(14).fill(0)])]);
 const keep={removeOnComplete:false,removeOnFail:false};
 await queue.add('AssetDetectDuplicatesQueueAll',{force:true}, {...keep,jobId:'duplicate-all'});
 await queue.add('AssetDetectDuplicates',{id:id(3)},{...keep,jobId:'duplicate-missing',attempts:3});
 await queue.add('AssetDetectDuplicates',{id:id(1)},{...keep,jobId:'duplicate-retry',attempts:2,backoff:{type:'fixed',delay:200}});
 process.stdout.write(execFileSync('/tmp/worker-duplicate-composition.test',['-test.run','^TestWorkerDuplicateRealComposition$','-test.v'],{encoding:'utf8',timeout:30000,env:process.env}));
 const counts=await queue.getJobCounts('completed','failed','active','waiting','delayed');assert.equal(counts.completed,2);assert.equal(counts.failed,1);assert.equal(counts.active+counts.waiting+counts.delayed,0);
 const missing=await queue.getJob('duplicate-missing');assert.equal(await missing.getState(),'failed');assert.equal(missing.attemptsMade,1);assert.equal(missing.opts.attempts,3);assert.match(missing.failedReason,/Job handler returned failed: AssetDetectDuplicates/);
 const retry=await queue.getJob('duplicate-retry');assert.equal(await retry.getState(),'completed');assert.equal(retry.attemptsMade,2);
 assert.deepEqual((await pool.query('SELECT id,"duplicateId" FROM asset ORDER BY id')).rows,[{id:id(1),duplicateId:group},{id:id(2),duplicateId:group},{id:id(3),duplicateId:null}]);
 assert.deepEqual((await pool.query('SELECT "assetId",status,attempts,generation,"errorMessage" FROM fork_asset_task_status ORDER BY "assetId"')).rows,[{assetId:id(1),status:'completed',attempts:3,generation:1,errorMessage:null},{assetId:id(2),status:'completed',attempts:1,generation:1,errorMessage:null},{assetId:id(3),status:'failed',attempts:1,generation:1,errorMessage:'Job handler returned failed: AssetDetectDuplicates'}]);
 assert.deepEqual((await pool.query('SELECT "assetId","duplicatesDetectedAt" IS NOT NULL AS marked,"metadataExtractedAt","facesRecognizedAt","ocrAt" FROM asset_job_status ORDER BY "assetId"')).rows,[1,2].map(n=>({assetId:id(n),marked:true,metadataExtractedAt:null,facesRecognizedAt:null,ocrAt:null})));
 // SkipMetasUpdate 生产者可投递而不创建 meta；核对全部隔离键，不能只查 meta 推断没有下游。
 const Redis=r('ioredis'),client=new Redis({host:'127.0.0.1',port:6379});try{const keys=await client.keys('immich_bull:*');assert(keys.length>0);for(const key of keys)assert(key.startsWith('immich_bull:duplicateDetection:'),key);}finally{await client.quit();}
 const lock=await pool.connect();try{assert.equal((await lock.query('SELECT pg_try_advisory_lock(1000) AS ok')).rows[0].ok,true);await lock.query('SELECT pg_advisory_unlock(1000)');}finally{lock.release();}
 console.log(JSON.stringify({kind:'worker_duplicate_composition_independent_check',initialTasks:3,totalExecutions:6,generatedJobs:2,realOneShotSQLFailure:true,permanentFailureAttempts:1,retryAttempts:2,stageAttempts:[3,1,1],noDownstreamQueues:true,vectorSQL:true,businessStubs:false}));
 }finally{await queue.close();await pool.end();}
}
main().catch(error=>{console.error(error);process.exitCode=1;});
