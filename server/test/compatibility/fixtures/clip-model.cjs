/** 仅供隔离验收的 CLIP 协议替身：接收真实 multipart，返回固定512维向量；无转发、磁盘或模型下载能力。
 * 控制面只在本轮内部网络提供，记录仅含合成文字、模型参数和端点行为，不接受任何照片文件。
 */
const http=require('node:http'),assert=require('node:assert/strict');
const records=[],healthRecords=[],vectors={near:'['+[1,0,...Array(510).fill(0)].join(',')+']',far:'['+[0,1,...Array(510).fill(0)].join(',')+']'};
/** read 在固定2MiB内聚合请求；超限关闭当前连接，不保留任意上传内容。 */
async function read(request){const parts=[];let bytes=0;for await(const part of request){bytes+=part.length;assert(bytes<=2*1024*1024);parts.push(part);}return Buffer.concat(parts);}
/** reply 只发送给定状态和JSON，不输出请求内容或运行时环境。 */
function reply(response,status,value){response.writeHead(status,{'content-type':'application/json'});response.end(JSON.stringify(value));}
/** handle 对独立预测端点模拟成功/HTTP故障/非法JSON/缺少向量；每次预测保存实际解析字段。 */
async function handle(request,response){const path=new URL(request.url,'http://fixture.invalid').pathname;if(path==='/records'&&request.method==='GET'){reply(response,200,records);return;}if(path==='/health-records'&&request.method==='GET'){reply(response,200,healthRecords);return;}if(path.endsWith('/ping')){const status=path.includes('unhealthy')?503:200;healthRecords.push({path,status});reply(response,status,{ready:true});return;}if(request.method!=='POST'||!path.endsWith('/predict')){reply(response,404,{message:'Unknown fixture route'});return;}const body=await read(request),form=await new Request('http://fixture.invalid',{method:'POST',headers:request.headers,body}).formData();const names=[...form.keys()].sort();assert.deepEqual(names,['entries','text']);assert.equal(typeof form.get('text'),'string');const entries=JSON.parse(form.get('entries'));assert.equal(typeof entries.clip.textual.modelName,'string');records.push({path,text:form.get('text'),entries});if(path.includes('httpfail')){reply(response,503,{message:'Synthetic unavailable'});return;}if(path.includes('badjson')){response.writeHead(200,{'content-type':'application/json'});response.end('{invalid');return;}if(path.includes('missingclip')){reply(response,200,{});return;}reply(response,200,{clip:form.get('text').includes('far1970')?vectors.far:vectors.near});}
const server=http.createServer((request,response)=>{handle(request,response).catch(()=>reply(response,400,{message:'Invalid synthetic model request'}));});server.listen(3000,'0.0.0.0');
/** stop 只关闭本工具的监听和自有连接，Docker SIGTERM 不生成任何业务结果。 */
function stop(){server.close();server.closeAllConnections();}
process.on('SIGTERM',stop);process.on('SIGINT',stop);
