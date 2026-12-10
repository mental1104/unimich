#!/usr/bin/env node
// 将 NAS 已鉴权的请求转发给仅监听回环地址的编辑器；仅信任预先获取的 Pomerium 公钥。
const http = require('node:http');
const fs = require('node:fs');
const crypto = require('node:crypto');
const config = JSON.parse(fs.readFileSync(process.argv[2], 'utf8'));
const keys = config.keys.map(key => ({ kid: key.kid, key: crypto.createPublicKey({ key, format: 'jwk' }) }));
if (!keys.length || !config.domain) throw new Error('Missing gateway trust configuration');

/** 验证签名、签发者、受众与有效期；参数 req 为请求，返回是否持有当前站点的身份凭据。 */
function authorized(req) {
  try {
    const token = req.headers['x-pomerium-jwt-assertion'];
    if (typeof token !== 'string' || token.length > 16384) return false;
    const parts = token.split('.');
    if (parts.length !== 3) return false;
    const header = JSON.parse(Buffer.from(parts[0], 'base64url'));
    if (header.alg !== 'ES256' || header.crit) return false;
    const trusted = keys.find(key => key.kid === header.kid);
    if (!trusted || !crypto.verify('sha256', Buffer.from(parts[0] + '.' + parts[1]), { key: trusted.key, dsaEncoding: 'ieee-p1363' }, Buffer.from(parts[2], 'base64url'))) return false;
    const claims = JSON.parse(Buffer.from(parts[1], 'base64url'));
    const now = Date.now() / 1000;
    return claims.iss === config.domain && [claims.aud].flat().includes(config.domain)
      && typeof claims.exp === 'number' && claims.exp > now
      && (claims.nbf === undefined || (typeof claims.nbf === 'number' && claims.nbf <= now))
      && typeof claims.sub === 'string' && claims.sub.length > 0;
  } catch { return false; }
}

/** 克隆转发头并移除身份令牌；参数 req 为原请求，返回编辑器需要的请求头。 */
function headers(req) {
  const result = { ...req.headers };
  delete result['x-pomerium-jwt-assertion'];
  return result;
}

// 普通请求和 WebSocket 升级都执行同一鉴权，避免终端绕过统一登录入口。
const server = http.createServer((req, res) => {
  if (!authorized(req)) { res.writeHead(403); res.end('Forbidden'); return; }
  const upstream = http.request({ host: '127.0.0.1', port: 18443, path: req.url, method: req.method, headers: headers(req) }, (reply) => {
    res.writeHead(reply.statusCode, reply.headers);
    reply.pipe(res);
  });
  upstream.on('error', () => { if (!res.headersSent) res.writeHead(502); res.end('Upstream unavailable'); });
  req.on('aborted', () => upstream.destroy());
  res.on('close', () => upstream.destroy());
  req.pipe(upstream);
});
server.on('upgrade', (req, socket, head) => {
  if (!authorized(req)) { socket.end('HTTP/1.1 403 Forbidden\r\nConnection: close\r\n\r\n'); return; }
  const upstream = http.request({ host: '127.0.0.1', port: 18443, path: req.url, headers: headers(req) });
  upstream.on('upgrade', (reply, peer, remainder) => {
    socket.write(`HTTP/1.1 ${reply.statusCode} ${reply.statusMessage}\r\n`);
    for (let i = 0; i < reply.rawHeaders.length; i += 2) socket.write(`${reply.rawHeaders[i]}: ${reply.rawHeaders[i + 1]}\r\n`);
    socket.write('\r\n');
    if (remainder.length) socket.write(remainder);
    if (head.length) peer.write(head);
    peer.pipe(socket).pipe(peer);
    peer.on('error', () => socket.destroy());
    socket.on('close', () => peer.destroy());
  });
  upstream.on('response', (reply) => { socket.end(`HTTP/1.1 ${reply.statusCode} Upstream rejected\r\nConnection: close\r\n\r\n`); reply.resume(); });
  upstream.on('error', () => socket.destroy());
  socket.on('error', () => upstream.destroy());
  upstream.end();
});
server.listen(18444, '0.0.0.0', () => console.log('Editor gateway listening on port 18444'));
