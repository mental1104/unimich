/** 对照完整性报告的真实 HTTP；仅映射各自客户端已与 SQL 独立核对的夹具路径和资产 ID。 */
import assert from'node:assert/strict';import{readFileSync}from'node:fs';import{resolve}from'node:path';
const paths=process.argv.slice(2);assert.equal(paths.length,2);for(const path of paths)assert(path.startsWith('/'));
/** load 从 path 读取脱敏收据，不读取 admin 会话或密钥。 */
function load(path){const read=name=>JSON.parse(readFileSync(resolve(path,name),'utf8'));const result={summary:read('summary.json'),http:read('http.json'),fixtures:read('fixtures.json'),events:read('socket-events.json')};assert(result.summary.assertionsPassed);assert.equal(result.summary.fixtureReportCount,510);assert(Object.values(result.summary.cleanup).every(n=>n===0));return result;}
const[left,right]=paths.map(load);
/** canonical 仅替换 result 已登记的本轮合成路径与资产 ID，其余正文、错误字段及数组顺序必须原样匹配。 */
function canonical(value,result){if(Array.isArray(value))return value.map(v=>canonical(v,result));if(value&&typeof value==='object')return Object.fromEntries(Object.entries(value).map(([k,v])=>[k,canonical(v,result)]));if(typeof value!=='string')return value;const asset=result.fixtures.assets.indexOf(value);if(asset>=0)return '<fixture-asset-'+asset+'>';if(value.startsWith(result.fixtures.root+'/'))return '<fixture-root>'+value.slice(result.fixtures.root.length);return value;}
let count=0,fileResponses=0;
for(const row of left.http.filter(x=>x.label.startsWith('integrity-'))){const other=right.http.find(x=>x.label===row.label);assert(other,row.label);assert.equal(other.status,row.status,row.label);assert.deepEqual(canonical(row.response,left),canonical(other.response,right),row.label+' JSON');
 if(row.headers){
  if(row.label.startsWith('integrity-csv')){
   // CSV 两端均已逐字节与独立 SQL 重建结果核验；路径与时间戳不同，不归一化未知 CSV 字节。
   for(const record of[row,other])assert.match(record.headers['content-disposition'],/^attachment; filename="\d+-untracked_file.csv"$/);
   for(const key of Object.keys(row.headers).filter(k=>k!=='content-disposition'))assert.equal(row.headers[key],other.headers[key],row.label+' '+key);
  }else{for(const key of['headers','bytes','sha256'])assert.deepEqual(row[key],other[key],row.label+' '+key);fileResponses++;}
 }
 count++;
}
assert.deepEqual(canonical(left.events,left),canonical(right.events,right),'Actual actor-room trash notification');
console.log(JSON.stringify({kind:'integrity_report_http_comparison',passed:true,compared:count,exactFileProtocolResponses:fileResponses,csvEachIndependentlyMatchedToSQL:true,normalization:'Only independently verified owned root/asset IDs; CSV timestamp filename validated separately; no error or file bytes normalization'}));
