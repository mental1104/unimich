/** 独立 Node 观察真实 Go 用户删除的数据库终态及 Socket.IO 全客户端广播；只操作合成专属库。 */
const assert=require('node:assert/strict'),fs=require('node:fs');
const {createRequire}=require('node:module'),r=createRequire('/usr/src/app/server/package.json'),{Pool}=r('pg'),Redis=r('ioredis'),{setTimeout:delay}=require('node:timers/promises');
const parser=createRequire(r.resolve('@socket.io/redis-adapter'))('notepack.io');
/** main 先确认 Redis 订阅再放行 Go；回读数据库并验证没有 owner 房间限制，所有客户端最终关闭。 */
async function main(){
 assert.equal(process.env.UNIMICH_WORKER_USER_DELETION_TRANSPORT,'isolated');const url=new URL(process.env.UNIMICH_WORKER_TEST_DATABASE_URL);assert.equal(url.hostname,'127.0.0.1');assert(url.pathname.startsWith('/unimich_worker_test_'));
 const reference=JSON.parse(fs.readFileSync('/tmp/worker-user-delete-original.json','utf8')),fixture=reference.cases.find(f=>f.name==='normal');assert(fixture);
 const pool=new Pool({connectionString:url.toString()}),subscriber=new Redis({host:'127.0.0.1',port:6379}),control=new Redis({host:'127.0.0.1',port:6379}),notifications=[];let failure;
 try{
  await pool.query(fixture.setup);await pool.query('CREATE TABLE system_metadata(key text PRIMARY KEY,value jsonb NOT NULL)');
  subscriber.on('pmessageBuffer',(_pattern,channel,raw)=>{try{assert.equal(channel.toString(),'socket.io#/#');const packet=parser.decode(raw);assert.equal(packet[1].type,2);assert.equal(packet[1].nsp,'/');assert.deepEqual(packet[2].rooms,[]);assert.deepEqual(packet[2].except,[]);notifications.push({event:packet[1].data[0],data:packet[1].data.slice(1)});}catch(error){failure=error;}});
  await subscriber.psubscribe('socket.io#/#*');await control.set('unimich-user-deletion-transport-ready','1');
  const deadline=Date.now()+15000;let done=false;
  while(Date.now()<deadline){if(failure)throw failure;if(await control.get('unimich-user-deletion-transport-done')==='1'&&notifications.length===1){done=true;break;}await delay(25);}
  assert(done,'User deletion transport incomplete');assert.deepEqual(notifications,fixture.steps[0].notifications);assert.deepEqual((await pool.query(reference.stateSQL)).rows[0].state,fixture.steps[0].state);
  console.log(JSON.stringify({kind:'worker_user_delete_real_transport',notifications,independentDatabaseState:true,physicalFilesCheckedByGo:true}));
 }finally{await control.quit();await subscriber.quit();await pool.end();}
}
main().catch(error=>{console.error(error);process.exitCode=1;});
