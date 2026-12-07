/** 在冻结原worker内实测发现HTTP解码语义，生成不含凭据的响应字节与终态参照；不写容器文件。 */
import assert from 'node:assert/strict';
import {createServer} from 'node:http';
import {createRequire} from 'node:module';
import {dirname} from 'node:path';
import {pathToFileURL} from 'node:url';
import {gzipSync,deflateSync,deflateRawSync,brotliCompressSync,zstdCompressSync} from 'node:zlib';
const require=createRequire('/usr/src/app/server/package.json');
const {YuccaWellKnown}=await import(pathToFileURL(dirname(require.resolve('@futo-org/backups-orchestrator-api'))+'/wellKnown.js'));
const results=[];
for(const stage of ['pointer','metadata']) {
  for(const mode of ['plain','gzip','x-gzip','deflate','raw-deflate','br','zstd','upper-gzip','unknown-plain','identity-plain','unknown-gzip','mixed-unknown','stacked','five','six','gzip-no-trailer','gzip-bad-checksum','gzip-partial','deflate-no-trailer','raw-partial','br-partial','zstd-partial','bad-gzip','bad-deflate','bad-br','bad-zstd']) {
    const requests=[];let wire;
    /** handler 只在选定发现阶段压缩，保留原真实Accept-Encoding及请求路径，另一跳返回普通公开JSON。 */
    const server=createServer((req,res)=>{
      const phase=req.url==='/pointer'?'pointer':'metadata';requests.push({path:req.url,acceptEncoding:req.headers['accept-encoding']});
      const value=phase==='pointer'?{meta_url:`http://127.0.0.1:${server.address().port}/metadata`}:{api_root:'https://cloud.example.invalid/api',config:{connections_math:'4'},default_site:'s',sites:[{code:'s',display_name:'Site',description:'',rest_url:'https://storage.example.invalid',default_cluster:'c',site_config:{},clusters:[{code:'c',display_name:'Cluster',cluster_config:{}}]}]};
      // 固定占位符使参照可在不同端口重放；编码发生在替换实际端口之后。
      const json=Buffer.from(JSON.stringify(value));let body=json,encoding='';
      if(phase===stage){
        if(['gzip','x-gzip','upper-gzip','gzip-no-trailer','gzip-bad-checksum','gzip-partial','unknown-gzip','mixed-unknown'].includes(mode)){body=gzipSync(json);encoding=mode==='upper-gzip'?'GZIP':mode==='x-gzip'?'x-gzip':mode==='unknown-gzip'?'unknown':mode==='mixed-unknown'?'gzip, unknown':'gzip';}
        if(mode==='gzip-no-trailer')body=body.subarray(0,-8);
        if(mode==='gzip-bad-checksum'){body=Buffer.from(body);body[body.length-8]^=1;}
        if(mode==='gzip-partial')body=body.subarray(0,Math.floor(body.length/2));
        if(mode==='deflate'||mode==='deflate-no-trailer'){body=deflateSync(json);encoding='deflate';if(mode==='deflate-no-trailer')body=body.subarray(0,-4);}
        if(mode==='raw-deflate'||mode==='raw-partial'){body=deflateRawSync(json);encoding='deflate';if(mode==='raw-partial')body=body.subarray(0,Math.floor(body.length/2));}
        if(mode==='br'||mode==='br-partial'){body=brotliCompressSync(json);encoding='br';if(mode==='br-partial')body=body.subarray(0,Math.floor(body.length/2));}
        if(mode==='zstd'||mode==='zstd-partial'){body=zstdCompressSync(json);encoding='zstd';if(mode==='zstd-partial')body=body.subarray(0,Math.floor(body.length/2));}
        if(mode==='unknown-plain')encoding='unknown';if(mode==='identity-plain')encoding='identity';
        if(mode==='stacked'){body=brotliCompressSync(deflateSync(gzipSync(json)));encoding='gzip, deflate, br';}
        if(mode==='five'||mode==='six'){const count=mode==='five'?5:6;for(let i=0;i<count;i++)body=gzipSync(body);encoding=Array(count).fill('gzip').join(', ');}
        if(mode.startsWith('bad-')){body=Buffer.from('invalid compressed response');encoding=mode.slice(4);}
        wire={encoding,bytes:body.toString('base64'),json:JSON.stringify(value).replaceAll(String(server.address().port),'<port>')};
      }
      if(encoding)res.setHeader('Content-Encoding',encoding);res.setHeader('Content-Type','application/json');res.end(body);
    });
    await new Promise(resolve=>server.listen(0,'127.0.0.1',resolve));let accepted=false,errorName;
    try{const resolver=new YuccaWellKnown();resolver.configure(`http://127.0.0.1:${server.address().port}/pointer`);accepted=await resolver.getBaseUrl()==='https://cloud.example.invalid';}
    catch(error){errorName=error.name;}
    finally{server.closeAllConnections();await new Promise(resolve=>server.close(resolve));}
    assert(wire);results.push({stage,mode,accepted,errorName,requests,wire});
  }
}
process.stdout.write(JSON.stringify({nodeVersion:process.version,packageVersion:'1.18.1',cases:results},null,2)+'\n');
