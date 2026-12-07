/** 内部HTTPS拓扑替身：只提供公开发现JSON，记录请求路径与凭据头是否缺失，不运行备份或保存任何会话。 */
import fs from'node:fs';import https from'node:https';import assert from'node:assert/strict';
import {gzipSync,deflateSync,brotliCompressSync} from 'node:zlib';
const root=process.argv[2];assert(root==='/fixture','Fixed fixture root required');
const requests=[],tlsErrors=[];
// 可选固定跳数由所属只读夹具提供；每一跳仍真实经过HTTPS，不在客户端伪造计数。
const redirects=fs.existsSync(root+'/redirects.json')?JSON.parse(fs.readFileSync(root+'/redirects.json')):0;
assert(Number.isInteger(redirects)&&redirects>=0&&redirects<=21);
const encoding=fs.existsSync(root+'/encoding.json')?JSON.parse(fs.readFileSync(root+'/encoding.json')):'';
assert(encoding===''||encoding==='stacked');
/** send 仅最终JSON实体可选三层真实压缩；重定向响应保持原空正文，工件不会执行备份。 */
function send(res,body){if(encoding==='stacked'){res.setHeader('content-encoding','gzip, deflate, br');res.end(brotliCompressSync(deflateSync(gzipSync(body))));}else res.end(body);}
/** save 保存脱敏协议回执，供独立客户端核对实际两跳发现和TLS拒绝。 */
function save(){fs.writeFileSync('/observations/requests.json',JSON.stringify(requests,null,2));fs.writeFileSync('/observations/tls-errors.json',JSON.stringify(tlsErrors,null,2));}
const server=https.createServer({key:fs.readFileSync(root+'/private/key.pem'),cert:fs.readFileSync(root+'/private/cert.pem')},(req,res)=>{
 requests.push({method:req.method,path:req.url,acceptEncoding:req.headers['accept-encoding'],credentialHeadersAbsent:!req.headers.authorization&&!req.headers.cookie&&!req.headers['x-api-key']});save();res.setHeader('content-type','application/json');
 if(req.method!=='GET'){res.writeHead(405);res.end('{}');return;}
 const redirected=req.url.match(/^\/redirect\/(pointer|metadata)\/(\d+)$/);
 const phase=req.url==='/.well-known/yucca.json'?'pointer':req.url==='/topology.json'?'metadata':redirected?.[1];
 const step=redirected?Number(redirected[2]):0;
 if(phase&&step<redirects){res.writeHead(302,{location:`/redirect/${phase}/${step+1}`});res.end();return;}
 if(phase==='pointer'){send(res,JSON.stringify({meta_url:'https://meta.futo.cloud/topology.json'}));return;}
 if(phase==='metadata'){send(res,fs.readFileSync(root+'/topology.json'));return;}
 res.writeHead(404);res.end('{}');
});
// TLS握手未通过时不会产生HTTP请求，单独保存错误码而非证书、远端地址或私密消息。
server.on('tlsClientError',error=>{tlsErrors.push({code:error.code??'unknown'});save();});
server.listen(443,'0.0.0.0',()=>{save();fs.writeFileSync('/observations/ready.json','{"ready":true}');});
// 只关闭本替身；连接回收后保存明确终态，使宿主不得凭docker stop成功猜测日志已落盘。
process.on('SIGTERM',()=>{server.closeAllConnections();server.close(()=>{save();fs.writeFileSync('/observations/stopped.json','{"stopped":true}');process.exit(0);});});
