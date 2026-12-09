/** 独立 Node 核验真实 Go HTTP→元数据→Redis 广播链路，仅私有 loopback 和本轮合成数据库。 */
const assert=require('node:assert/strict'),fs=require('node:fs'),http=require('node:http');
const {createRequire}=require('node:module'),r=createRequire('/usr/src/app/server/package.json'),{Pool}=r('pg'),Redis=r('ioredis'),{setTimeout:delay}=require('node:timers/promises');
const parser=createRequire(r.resolve('@socket.io/redis-adapter'))('notepack.io');
/** main 先启动真实发布响应和订阅，再放行 Go；独立核对 HTTP 查询、数据库及广播 DTO。 */
async function main(){
 assert.equal(process.env.UNIMICH_WORKER_VERSION_TRANSPORT,'isolated');const url=new URL(process.env.UNIMICH_WORKER_TEST_DATABASE_URL);assert.equal(url.hostname,'127.0.0.1');assert(url.pathname.startsWith('/unimich_worker_test_'));
 const reference=JSON.parse(fs.readFileSync('/tmp/worker-version-check-original.json','utf8')),fixture=reference.cases.find(row=>row.name==='new-stable');assert(fixture);
 const pool=new Pool({connectionString:url.toString()}),subscriber=new Redis({host:'127.0.0.1',port:6379}),control=new Redis({host:'127.0.0.1',port:6379}),notifications=[],requests=[];let failure;
 const server=http.createServer((request,response)=>{const u=new URL(request.url,'http://fixture');requests.push({method:request.method,path:u.pathname,query:Object.fromEntries([...new Set(u.searchParams.keys())].sort().map(key=>[key,u.searchParams.getAll(key)]))});response.writeHead(200,{'content-type':'application/json'});response.end(JSON.stringify({version:'3.4.3',published_at:'2026-12-01T00:00:00Z'}));});
 try{
  await pool.query(fixture.setup);await new Promise(resolve=>server.listen(0,'127.0.0.1',resolve));
  subscriber.on('pmessageBuffer',(_pattern,channel,raw)=>{try{assert.equal(channel.toString(),'socket.io#/#');const packet=parser.decode(raw);assert.equal(packet[1].type,2);assert.equal(packet[1].nsp,'/');assert.deepEqual(packet[2].rooms,[]);assert.deepEqual(packet[2].except,[]);notifications.push({event:packet[1].data[0],data:packet[1].data.slice(1)});}catch(error){failure=error;}});
  await subscriber.psubscribe('socket.io#/#*');await control.set('unimich-version-transport-ready',JSON.stringify({endpoint:'http://127.0.0.1:'+server.address().port+'/version?existing=1'}));
  let done=false;const deadline=Date.now()+15000;
  while(Date.now()<deadline){if(failure)throw failure;if(await control.get('unimich-version-transport-done')==='1'&&notifications.length===1){done=true;break;}await delay(25);}
  assert(done,'Version transport did not finish');assert.deepEqual(notifications,fixture.steps[0].notifications);assert.deepEqual(requests,fixture.steps[0].requests);assert.deepEqual((await pool.query(reference.stateSQL)).rows[0].state,fixture.steps[0].state);
  console.log(JSON.stringify({kind:'worker_version_check_real_transport',httpRequests:requests,notifications,independentDatabaseState:true}));
 }finally{await new Promise(resolve=>server.close(resolve));await control.quit();await subscriber.quit();await pool.end();}
}
main().catch(error=>{console.error(error);process.exitCode=1;});
