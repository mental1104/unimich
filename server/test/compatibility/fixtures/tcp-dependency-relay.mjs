/** 隔离测试专用透明TCP中继：只连接同一项目的database/redis，不读取、解析或记录协议凭据。 */
import net from 'node:net';
import http from 'node:http';

const links={db:{port:15432,host:'database',target:5432},redis:{port:16379,host:'redis',target:6379}};
const states=Object.fromEntries(Object.keys(links).map(name=>[name,{blocked:false,accepted:0,rejected:0,closedByFault:0,sockets:new Set()}]));

/** snapshot 只返回各链路的控制状态和连接计数，永不回显任何客户端数据或地址。 */
function snapshot(){return Object.fromEntries(Object.entries(states).map(([name,v])=>[name,{blocked:v.blocked,accepted:v.accepted,rejected:v.rejected,closedByFault:v.closedByFault,active:v.sockets.size}]));}

/** bridge 把name链路上的client透明转给固定依赖；任一端关闭时回收另一端，故障态直接拒绝新连接。 */
function bridge(name,client){
 const state=states[name],link=links[name];if(state.blocked){state.rejected++;client.destroy();return;}
 state.accepted++;const upstream=net.connect({host:link.host,port:link.target}),pair={client,upstream};state.sockets.add(pair);
 /** close 只回收本条管道，不影响同项目其他连接；重复调用安全。 */
 function close(){state.sockets.delete(pair);client.destroy();upstream.destroy();}
 client.on('error',close);upstream.on('error',close);client.on('close',close);upstream.on('close',close);client.pipe(upstream);upstream.pipe(client);
}

/** control 仅接受固定链路的断开/恢复命令；断开必须实际销毁存量连接，不用配置标记冒充故障。 */
function control(request,response){
 const match=request.url?.match(/^\/(drop|restore)\/(db|redis)$/);
 if(request.method==='GET'&&request.url==='/status'){response.setHeader('content-type','application/json');response.end(JSON.stringify(snapshot()));return;}
 if(request.method!=='POST'||!match){response.statusCode=404;response.end();return;}
 const state=states[match[2]];state.blocked=match[1]==='drop';
 if(state.blocked){for(const pair of [...state.sockets]){state.closedByFault++;pair.client.destroy();pair.upstream.destroy();state.sockets.delete(pair);}}
 response.setHeader('content-type','application/json');response.end(JSON.stringify(snapshot()));
}

const servers=Object.entries(links).map(([name,link])=>net.createServer(client=>bridge(name,client)).listen(link.port,'0.0.0.0'));
servers.push(http.createServer(control).listen(18181,'0.0.0.0'));
/** stop 响应测试容器TERM，先销毁自有管道再停止监听，不保留脱离本轮控制的后台连接。 */
function stop(){for(const state of Object.values(states))for(const pair of state.sockets){pair.client.destroy();pair.upstream.destroy();}for(const server of servers)server.close();}
process.on('SIGTERM',stop);process.on('SIGINT',stop);
