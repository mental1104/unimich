/** 独立S3 HTTP夹具：验证SigV4并保存真实加密对象；仅支持小对象/列表/Range，不模拟Restic任务或公网S3。 */
import assert from 'node:assert/strict';
import {createHash,createHmac,timingSafeEqual} from 'node:crypto';
import {createServer} from 'node:http';

/** hash 对正文计算SHA-256，供真实请求签名和分块链校验；返回小写十六进制。 */
function hash(bytes){return createHash('sha256').update(bytes).digest('hex');}
/** hmac 根据本轮私有key签名message；返回Buffer，调用方不将密钥或中间结果写入证据。 */
function hmac(key,message){return createHmac('sha256',key).update(message).digest();}
/** encode 保留AWS查询编码规则，空格使用%20而非加号；输入为已解码查询名称或值。 */
function encode(value){return encodeURIComponent(value).replace(/[!'()*]/g,c=>'%'+c.charCodeAt(0).toString(16).toUpperCase());}
/** xml 对受控对象名/前缀转义，避免夹具把XML结构误当文件名。 */
function xml(value){return String(value).replaceAll('&','&amp;').replaceAll('<','&lt;').replaceAll('>','&gt;').replaceAll('"','&quot;');}

/** S3StorageFixture 持有单一合成bucket的内存对象和脱敏审计；凭据仅存在本进程，close负责关闭连接。 */
export class S3StorageFixture {
 /** constructor 接收本轮bucket及合成access/secret，绝不使用NAS真实环境凭据。 */
 constructor(bucket,access,secret){this.bucket=bucket;this.access=access;this.secret=secret;this.objects=new Map();this.requests=[];this.failure=undefined;this.server=createServer((req,res)=>{this.handle(req,res).catch(error=>{this.failure=error.message;if(!res.headersSent)res.writeHead(500);res.end();});});}

 /** listen 只绑定所属隔离网络gateway，返回临时地址；端口不发布到容器或公网。 */
 async listen(gateway){await new Promise((yes,no)=>{this.server.once('error',no);this.server.listen(0,gateway,yes)});return 'http://'+gateway+':'+this.server.address().port;}

 /** authenticate 验证真实SigV4及可选流式分块签名，返回解码正文；失败抛出不含凭据的固定错误。 */
 authenticate(req,url,raw){
  const match=/^AWS4-HMAC-SHA256 Credential=([^/]+)\/([^,]+),\s*SignedHeaders=([^,]+),\s*Signature=([0-9a-f]{64})$/.exec(req.headers.authorization??'');
  assert(match&&match[1]===this.access,'Invalid synthetic S3 credential');
  const [, ,scope,signed,signature]=match,[date,region,service,terminal]=scope.split('/');assert(service==='s3'&&terminal==='aws4_request'&&date===String(req.headers['x-amz-date']).slice(0,8),'Invalid synthetic S3 scope');
  const headers=signed.split(';').map(key=>key+':'+String(req.headers[key]??'').trim().replace(/\s+/g,' ')+'\n').join('');
  const query=[...url.searchParams].map(([key,value])=>[encode(key),encode(value)]).sort((a,b)=>a[0]<b[0]?-1:a[0]>b[0]?1:a[1]<b[1]?-1:a[1]>b[1]?1:0).map(([key,value])=>key+'='+value).join('&');
  const payload=req.headers['x-amz-content-sha256'];assert(payload,'Missing synthetic payload digest');
  const canonical=[req.method,url.pathname,query,headers,signed,payload].join('\n');
  const signingKey=hmac(hmac(hmac(hmac('AWS4'+this.secret,date),region),'s3'),'aws4_request');
  const expected=hmac(signingKey,['AWS4-HMAC-SHA256',req.headers['x-amz-date'],scope,hash(canonical)].join('\n')).toString('hex');
  assert(timingSafeEqual(Buffer.from(expected,'hex'),Buffer.from(signature,'hex')),'Invalid synthetic S3 signature');
  if(payload==='STREAMING-AWS4-HMAC-SHA256-PAYLOAD'){
   const parts=[];let cursor=0,previous=signature,ended=false;
   while(cursor<raw.length){const end=raw.indexOf('\r\n',cursor);assert(end>=cursor,'Invalid synthetic chunk header');const part=/^([0-9a-f]+);chunk-signature=([0-9a-f]{64})$/.exec(raw.subarray(cursor,end).toString());assert(part,'Invalid synthetic chunk');const length=parseInt(part[1],16);cursor=end+2;const bytes=raw.subarray(cursor,cursor+length);assert.equal(bytes.length,length);assert.equal(raw.subarray(cursor+length,cursor+length+2).toString(),'\r\n');const calculated=hmac(signingKey,['AWS4-HMAC-SHA256-PAYLOAD',req.headers['x-amz-date'],scope,previous,hash(''),hash(bytes)].join('\n')).toString('hex');assert.equal(calculated,part[2],'Invalid synthetic chunk signature');previous=part[2];parts.push(bytes);cursor+=length+2;if(length===0){ended=true;break;}}
   assert(ended&&cursor===raw.length,'Incomplete synthetic chunk stream');const decoded=Buffer.concat(parts);assert.equal(decoded.length,Number(req.headers['x-amz-decoded-content-length']));return decoded;
  }
  assert(payload==='UNSIGNED-PAYLOAD'||payload===hash(raw),'Invalid synthetic payload digest');return raw;
 }

 /** handle 执行单bucket对象协议，记录鉴权结果及请求形状；不记录Authorization、密钥、原正文或XML响应内容。 */
 async handle(req,res){
  const chunks=[];for await(const bytes of req)chunks.push(bytes);const raw=Buffer.concat(chunks),url=new URL(req.url,'http://synthetic.invalid');
  const payloadMode=req.headers['x-amz-content-sha256'];
  const audit={method:req.method,path:url.pathname,queryKeys:[...url.searchParams.keys()].sort(),authenticated:false,bytes:raw.length,range:req.headers.range??null,payloadMode:/^[0-9a-f]{64}$/.test(payloadMode??'')?'sha256':payloadMode??null};this.requests.push(audit);
  let body;try{body=this.authenticate(req,url,raw);audit.authenticated=true;}catch(error){audit.authenticationFailure=error.message.split('\n')[0];res.writeHead(403);res.end('<Error><Code>SignatureDoesNotMatch</Code></Error>');return;}
  assert(url.pathname==='/'+this.bucket||url.pathname.startsWith('/'+this.bucket+'/'),'Unexpected synthetic bucket');
  const key=decodeURIComponent(url.pathname.slice(this.bucket.length+2));res.setHeader('last-modified','Fri, 02 Jan 1970 00:00:00 GMT');
  if(!key){
   if(req.method==='HEAD'||req.method==='PUT'){res.end();return;}
   if(req.method==='GET'&&url.searchParams.has('location')){res.end('<LocationConstraint xmlns="http://s3.amazonaws.com/doc/2006-03-01/">us-east-1</LocationConstraint>');return;}
   assert.equal(req.method,'GET','Unsupported synthetic bucket operation');const prefix=url.searchParams.get('prefix')??'';
   const contents=[...this.objects].filter(([name])=>name.startsWith(prefix)).sort(([a],[b])=>a.localeCompare(b)).map(([name,value])=>'<Contents><Key>'+xml(name)+'</Key><LastModified>1970-01-02T00:00:00.000Z</LastModified><ETag>"'+createHash('md5').update(value).digest('hex')+'"</ETag><Size>'+value.length+'</Size><StorageClass>STANDARD</StorageClass></Contents>').join('');
   res.setHeader('content-type','application/xml');res.end('<ListBucketResult xmlns="http://s3.amazonaws.com/doc/2006-03-01/"><Name>'+xml(this.bucket)+'</Name><Prefix>'+xml(prefix)+'</Prefix><KeyCount>'+[...this.objects.keys()].filter(k=>k.startsWith(prefix)).length+'</KeyCount><MaxKeys>1000</MaxKeys><IsTruncated>false</IsTruncated>'+contents+'</ListBucketResult>');return;
  }
  if(req.method==='PUT'){assert(!url.searchParams.has('uploadId'),'Multipart is outside this fixture');this.objects.set(key,body);res.setHeader('etag','"'+createHash('md5').update(body).digest('hex')+'"');res.end();return;}
  if(req.method==='DELETE'){this.objects.delete(key);res.writeHead(204);res.end();return;}
  const bytes=this.objects.get(key);if(!bytes){res.writeHead(404);res.end('<Error><Code>NoSuchKey</Code></Error>');return;}
  assert(['GET','HEAD'].includes(req.method),'Unsupported synthetic object operation');res.setHeader('etag','"'+createHash('md5').update(bytes).digest('hex')+'"');res.setHeader('content-type','application/octet-stream');
  if(req.headers.range){const match=/^bytes=(\d+)-(\d*)$/.exec(req.headers.range);assert(match,'Unsupported synthetic range');const start=Number(match[1]),end=match[2]?Number(match[2]):bytes.length-1;assert(start<=end&&end<bytes.length,'Invalid synthetic range');const part=bytes.subarray(start,end+1);res.setHeader('content-length',part.length);res.setHeader('content-range',`bytes ${start}-${end}/${bytes.length}`);res.writeHead(206);res.end(part);return;}
  res.setHeader('content-length',bytes.length);res.end(req.method==='HEAD'?undefined:bytes);
 }

 /** close 结束所有本轮HTTP连接；内存对象仅供调用者核验后自然释放，不写入持久图库。 */
 async close(){this.server.closeAllConnections();await new Promise(done=>this.server.close(done));}
}
