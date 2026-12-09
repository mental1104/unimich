/** 专属 PG/Valkey/合成模型 HTTP 验证 OCR 消费闭环，不读取图库、不调用实际模型或执行工作流插件。 */
const assert=require('node:assert/strict'),fs=require('node:fs'),http=require('node:http'),crypto=require('node:crypto'),{promisify}=require('node:util'),execFile=promisify(require('node:child_process').execFile),{createRequire}=require('node:module'),r=createRequire('/usr/src/app/server/package.json');
const {Pool}=r('pg'),{Queue}=r('bullmq');
/** id 为合成序号产生固定 UUID，不引用真实资产或用户。 */
function id(n){return '40000000-0000-4000-8000-'+String(n).padStart(12,'0');}
/** main 在专属 loopback 数据库准备初始任务，异步等待 Go 消费，随后独立核验全部持久化与请求。 */
async function main(){
 assert.equal(process.env.UNIMICH_WORKER_OCR_COMPOSITION_TEST,'isolated');const url=new URL(process.env.UNIMICH_WORKER_TEST_DATABASE_URL);assert.equal(url.hostname,'127.0.0.1');assert(url.pathname.startsWith('/unimich_worker_test_'));
 const pool=new Pool({connectionString:url.toString()}),options={prefix:'immich_bull',connection:{host:'127.0.0.1',port:6379}},queue=new Queue('ocr',options),workflow=new Queue('workflow',options),media='/tmp/unimich-worker-ocr-composition.bin',content=Buffer.from('synthetic-image-1970');fs.writeFileSync(media,content);
 const requests=[],result={box:[0,0,1,0,1,1,0,1],boxScore:[1],text:['hello world'],textScore:[1]};
 // 测试模型只提供固定合成结果；真实适配器发送 multipart，业务、数据库与队列不使用替身。
 const server=http.createServer(async(req,res)=>{try{const chunks=[];for await(const chunk of req)chunks.push(chunk);const form=await new Response(Buffer.concat(chunks),{headers:{'content-type':req.headers['content-type']}}).formData();requests.push({path:req.url,entries:JSON.parse(form.get('entries')),image:Buffer.from(await form.get('image').arrayBuffer()).toString('hex')});res.setHeader('content-type','application/json');res.end(JSON.stringify({ocr:result}));}catch(error){res.writeHead(500);res.end(String(error));}});
 try{await new Promise(resolve=>server.listen(0,'127.0.0.1',resolve));
 await pool.query(`CREATE TABLE system_metadata(key text PRIMARY KEY,value jsonb);
 INSERT INTO system_metadata VALUES('system-config','{"machineLearning":{"enabled":true,"ocr":{"enabled":true,"modelName":"PP-OCRv4_mobile","minDetectionScore":0.31,"minRecognitionScore":0.62,"maxResolution":777}}}');
 CREATE TABLE asset(id uuid PRIMARY KEY,"ownerId" uuid,visibility text,"deletedAt" timestamptz);
 CREATE TABLE asset_file("assetId" uuid,type text,path text,"isEdited" bool DEFAULT false);
 CREATE TABLE asset_job_status("assetId" uuid PRIMARY KEY REFERENCES asset(id),"ocrAt" timestamptz,"metadataExtractedAt" timestamptz);
 CREATE TABLE asset_ocr(id uuid DEFAULT gen_random_uuid(),"assetId" uuid NOT NULL REFERENCES asset(id),x1 real NOT NULL,y1 real NOT NULL,x2 real NOT NULL,y2 real NOT NULL,x3 real NOT NULL,y3 real NOT NULL,x4 real NOT NULL,y4 real NOT NULL,"boxScore" real NOT NULL,"textScore" real NOT NULL,text text NOT NULL,"isVisible" bool DEFAULT true,"updatedAt" timestamptz DEFAULT now(),"updateId" uuid DEFAULT gen_random_uuid());
 CREATE TABLE ocr_search("assetId" uuid PRIMARY KEY REFERENCES asset(id),text text NOT NULL);
 CREATE TABLE fork_asset_task_status("assetId" uuid REFERENCES asset(id),"taskName" varchar,status varchar,attempts int DEFAULT 0,generation int DEFAULT 1,"queuedAt" timestamptz,"startedAt" timestamptz,"completedAt" timestamptz,"failedAt" timestamptz,"updatedAt" timestamptz DEFAULT now(),"errorMessage" text,PRIMARY KEY("assetId","taskName"));
 CREATE TABLE workflow(id uuid PRIMARY KEY,"ownerId" uuid,trigger text,enabled bool,"createdAt" timestamptz);
 CREATE TABLE "user"(id uuid,name text,email text,"avatarColor" text,"profileImagePath" text,"profileChangedAt" timestamptz,"clusterGroupId" uuid,"createdAt" timestamptz,"updatedAt" timestamptz,"deletedAt" timestamptz,"isAdmin" bool,status text,"oauthId" text,"shouldChangePassword" bool,"storageLabel" text,"quotaSizeInBytes" bigint,"quotaUsageInBytes" bigint);
 CREATE TABLE user_metadata("userId" uuid,key text,value jsonb);`);
 const owner='20000000-0000-4000-8000-000000000001';
 for(let n=1;n<=3;n++){await pool.query('INSERT INTO asset VALUES($1,$2,\'timeline\',NULL)',[id(n),owner]);await pool.query('INSERT INTO asset_job_status VALUES($1,$2,\'2019-01-01\')',[id(n),n===3?'2020-01-01':null]);if(n<3)await pool.query('INSERT INTO asset_file VALUES($1,\'preview\',$2,false)',[id(n),media]);}
 await pool.query('INSERT INTO workflow VALUES($1,$3,\'AssetOcrExtraction\',true,\'2020-01-02\'),($2,$3,\'AssetOcrExtraction\',false,\'2020-01-01\')',[id(9001),id(9002),owner]);
 // 序列不随失败语句回滚；第一次真实状态写入失败，OCR 文件/行写入则已独立提交。
 await pool.query(`CREATE SEQUENCE fixture_fail_once;CREATE FUNCTION fixture_fail_once()RETURNS trigger LANGUAGE plpgsql AS $$BEGIN IF NEW."assetId"='${id(1)}'::uuid AND nextval('fixture_fail_once')=1 THEN RAISE EXCEPTION 'synthetic one-shot OCR status failure';END IF;RETURN NEW;END$$;CREATE TRIGGER fixture_fail_once BEFORE INSERT OR UPDATE ON asset_job_status FOR EACH ROW EXECUTE FUNCTION fixture_fail_once();`);
 const keep={removeOnComplete:false,removeOnFail:false};await queue.add('OcrQueueAll',{}, {...keep,jobId:'ocr-all'});await queue.add('Ocr',{id:id(3)},{...keep,jobId:'ocr-missing',attempts:3});await queue.add('Ocr',{id:id(1)},{...keep,jobId:'ocr-retry',attempts:2,backoff:{type:'fixed',delay:200}});
 const {stdout}=await execFile('/tmp/worker-ocr-composition.test',['-test.run','^TestWorkerOCRRealComposition$','-test.v'],{encoding:'utf8',timeout:30000,env:{...process.env,UNIMICH_WORKER_OCR_MODEL_URL:'http://127.0.0.1:'+server.address().port+'/'}});process.stdout.write(stdout);
 const counts=await queue.getJobCounts('completed','failed','active','waiting','delayed');assert.equal(counts.completed,2);assert.equal(counts.failed,1);assert.equal(counts.active+counts.waiting+counts.delayed,0);
 const missing=await queue.getJob('ocr-missing');assert.equal(await missing.getState(),'failed');assert.equal(missing.attemptsMade,1);assert.equal(missing.opts.attempts,3);assert.match(missing.failedReason,/Job handler returned failed: Ocr/);const retry=await queue.getJob('ocr-retry');assert.equal(await retry.getState(),'completed');assert.equal(retry.attemptsMade,2);
 assert.deepEqual((await pool.query('SELECT "assetId",status,attempts,generation,"errorMessage" FROM fork_asset_task_status ORDER BY "assetId"')).rows,[{assetId:id(1),status:'completed',attempts:3,generation:1,errorMessage:null},{assetId:id(2),status:'completed',attempts:1,generation:1,errorMessage:null},{assetId:id(3),status:'failed',attempts:1,generation:1,errorMessage:'Job handler returned failed: Ocr'}]);
 assert.deepEqual((await pool.query('SELECT "assetId",text,"isVisible" FROM asset_ocr ORDER BY "assetId"')).rows,[1,2].map(n=>({assetId:id(n),text:'hello world',isVisible:true})));assert.deepEqual((await pool.query('SELECT "assetId",text FROM ocr_search ORDER BY "assetId"')).rows,[1,2].map(n=>({assetId:id(n),text:'hello world'})));
 assert.deepEqual((await pool.query('SELECT "assetId","ocrAt" IS NOT NULL AS marked,"metadataExtractedAt"=\'2019-01-01\'::timestamptz AS preserved FROM asset_job_status ORDER BY "assetId"')).rows,[1,2,3].map(n=>({assetId:id(n),marked:true,preserved:true})));
 const follow=await workflow.getJobs(['waiting'],0,-1,true);assert.equal(follow.length,6);for(const job of follow){assert.equal(job.name,'WorkflowAssetTrigger');assert.equal(job.data.trigger,'AssetOcrExtraction');assert.equal(job.opts.attempts,1);assert.equal(job.opts.removeOnComplete,true);}
 // 核对完整多重集合，不能只按总数/允许范围断言后漏掉全部误发同一工作流。
 assert.deepEqual(follow.map(job=>job.data.assetId+'/'+job.data.workflowId).sort(),[1,1,2].flatMap(n=>[9001,9002].map(w=>id(n)+'/'+id(w))).sort());
 assert.equal(requests.length,4);for(const request of requests){assert.equal(request.path,'/predict');assert.equal(request.image,content.toString('hex'));assert.deepEqual(request.entries,{ocr:{detection:{modelName:'PP-OCRv4_mobile',options:{minScore:0.31,maxResolution:777}},recognition:{modelName:'PP-OCRv4_mobile',options:{minScore:0.62}}}});}assert.equal(crypto.createHash('sha256').update(fs.readFileSync(media)).digest('hex'),crypto.createHash('sha256').update(content).digest('hex'));
 // 生产者可跳过 meta；检查所有隔离队列键，防止额外派发被漏检。
 const Redis=r('ioredis'),client=new Redis({host:'127.0.0.1',port:6379});try{for(const key of await client.keys('immich_bull:*'))assert(key.startsWith('immich_bull:ocr:')||key.startsWith('immich_bull:workflow:'),key);}finally{await client.quit();}
 console.log(JSON.stringify({kind:'worker_ocr_composition_independent_check',initialTasks:3,totalExecutions:6,generatedJobs:2,realOneShotSQLFailure:true,permanentFailureAttempts:1,retryAttempts:2,stageAttempts:[3,1,1],workflowJobs:6,modelHTTPRequests:4,syntheticFilesUnchanged:true,actualModelInference:false,businessStubs:false}));
 }finally{await queue.close();await workflow.close();await pool.end();if(server.listening)await new Promise(resolve=>server.close(resolve));}
}
main().catch(error=>{console.error(error);process.exitCode=1;});
