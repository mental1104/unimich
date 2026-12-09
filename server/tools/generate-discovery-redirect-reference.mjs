/** 在冻结原worker的Node运行时生成真实两跳发现重定向参照；仅使用本进程loopback端口，无账号或持久写入。 */
import assert from 'node:assert/strict';
import {createServer} from 'node:http';
import {createRequire} from 'node:module';
import {dirname} from 'node:path';
import {pathToFileURL} from 'node:url';

const require=createRequire('/usr/src/app/server/package.json');
const entry=require.resolve('@futo-org/backups-orchestrator-api');
const {YuccaWellKnown}=await import(pathToFileURL(dirname(entry)+'/wellKnown.js'));
const results=[];
for(const status of [301,302,303,307,308]) {
  for(const stage of ['pointer','metadata']) {
    for(const redirects of [0,1,9,10,11,20,21]) {
      const paths=[];
      /** handler 提供相对Location链及独立严格拓扑；保存实际到达路径以辨别重定向上限。 */
      const server=createServer((req,res)=>{
        paths.push(req.url);
        const [phase,number]=req.url.slice(1).split('/'),step=Number(number);
        if(phase===stage&&step<redirects){res.writeHead(status,{Location:`/${phase}/${step+1}`});res.end();return;}
        res.setHeader('Content-Type','application/json');
        if(phase==='pointer'){res.end(JSON.stringify({meta_url:`http://127.0.0.1:${server.address().port}/metadata/0`}));return;}
        res.end(JSON.stringify({api_root:'https://cloud.example.invalid/api',config:{connections_math:'4'},default_site:'s',sites:[{code:'s',display_name:'Site',description:'',rest_url:'https://storage.example.invalid',default_cluster:'c',site_config:{},clusters:[{code:'c',display_name:'Cluster',cluster_config:{}}]}]}));
      });
      await new Promise(resolve=>server.listen(0,'127.0.0.1',resolve));
      let accepted=false;
      try{const resolver=new YuccaWellKnown();resolver.configure(`http://127.0.0.1:${server.address().port}/pointer/0`);accepted=await resolver.getBaseUrl()==='https://cloud.example.invalid';}
      catch(error){assert.equal(error.message,'fetch failed');}
      finally{server.closeAllConnections();await new Promise(resolve=>server.close(resolve));}
      assert.equal(accepted,redirects<=20);
      results.push({status,stage,redirects,accepted,paths});
    }
  }
}
process.stdout.write(JSON.stringify({nodeVersion:process.version,packageVersion:'1.18.1',cases:results},null,2)+'\n');
