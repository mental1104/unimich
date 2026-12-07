/** 通过 curl 验收真实 HLS 请求，凭据只从既有私有文件读取并经 stdin 交给 curl。 */
const fs = require('node:fs');
const assert = require('node:assert/strict');
const { spawnSync } = require('node:child_process');
const root = '/proof/playback-hardware-20261201';
fs.mkdirSync(root, { recursive: true });
const access = JSON.parse(fs.readFileSync(root + '/access.json'));
const origin = 'http://127.0.0.1:2283';
const mode = process.argv[2] || 'baseline';

/**
 * 请求受限的本地 API 并保存响应，不向日志写入密钥。
 * @param method HTTP 方法。
 * @param route 本机 /api 下的路径。
 * @param name 本次响应文件名。
 * @param body 可选 JSON 请求体。
 * @returns HTTP 状态码、响应文件与 UTF-8 文本；传输失败时抛错。
 */
function request(method, route, name, body) {
  const file = root + '/' + name;
  const args = ['--silent', '--show-error', '--max-time', '35', '--config', '-', '--request', method, '--url', origin + '/api' + route, '--output', file, '--write-out', '%{http_code}'];
  if (body) args.push('--header', 'content-type: application/json', '--data-binary', JSON.stringify(body));
  const result = spawnSync('curl', args, { input: 'header = ' + JSON.stringify('x-api-key: ' + access.token) + '\n', encoding: 'utf8' });
  assert.equal(result.status, 0, 'HTTP transport failed: ' + result.stderr);
  return { status: Number(result.stdout), file, text: fs.readFileSync(file, 'utf8') };
}

/** @returns 指定阶段完成；每个创建的 HLS 会话在 finally 中释放。 */
async function main() {
  const config = request('GET', '/system-config', mode + '-config.json');
  assert.equal(config.status, 200, 'Config read failed');
  assert.equal(JSON.parse(config.text).ffmpeg.accel, 'disabled', 'Background acceleration must stay disabled');
  if (mode === 'baseline') {
    const timeline = request('GET', '/admin/fork/timeline-date', 'timeline-before.json');
    assert.equal(timeline.status, 200);
    console.log('BASELINE_PASSED: background acceleration disabled');
    return;
  }
  if (mode === 'pause' || mode === 'restore') {
    const before = JSON.parse(fs.readFileSync(root + '/timeline-before.json'));
    const command = mode === 'pause' || before.state === 'paused' ? 'pause' : 'resume';
    const response = request('PUT', '/admin/fork/timeline-date', mode + '-timeline.json', { command });
    assert.equal(response.status, 200);
    if (mode === 'pause') {
      for (let attempt = 0; attempt < 45; attempt++) {
        const status = request('GET', '/admin/fork/timeline-date', 'timeline-drained.json');
        assert.equal(status.status, 200);
        if (JSON.parse(status.text).running === 0) {
          console.log('TIMELINE_PAUSED_AND_DRAINED');
          return;
        }
        await new Promise(resolve => setTimeout(resolve, 2000));
      }
      throw new Error('Timeline writes did not drain');
    }
    console.log('TIMELINE_STATE_RESTORED');
    return;
  }

  const videos = request('POST', '/search/metadata', 'videos.json', { type: 'VIDEO', size: 20 });
  assert.equal(videos.status, 200);
  const items = JSON.parse(videos.text).assets.items;
  let asset;
  let master;
  // 有些历史视频尚未建立流元数据；选择接口实际支持的资产，不补建后台任务。
  for (const video of items) {
    const candidate = request('GET', '/assets/' + video.id + '/video/stream/main.m3u8', 'manual-main.m3u8');
    if (candidate.status === 200) { asset = video; master = candidate; break; }
  }
  assert.ok(asset, 'No video with HLS metadata found');
  const results = [];
  for (const preview of [false, true]) {
    const label = preview ? 'preview' : 'manual';
    if (preview) master = request('GET', '/assets/' + asset.id + '/video/stream/main.m3u8?preview=true', label + '-main.m3u8');
    assert.equal(master.status, 200);
    const variants = master.text.trim().split('\n').filter(line => line && !line.startsWith('#'));
    const variant = variants.find(line => line.includes(preview ? '/17/' : '/2/')) || variants[0];
    const sessionId = variant.split('/')[0];
    const base = '/assets/' + asset.id + '/video/stream/';
    try {
      const playlist = request('GET', base + variant, label + '-playlist.m3u8');
      assert.equal(playlist.status, 200);
      const directory = variant.slice(0, variant.lastIndexOf('/') + 1);
      const initName = /URI="([^"]+)"/.exec(playlist.text)[1];
      const segment = playlist.text.split('\n').find(line => /^seg_\d+\.m4s$/.test(line));
      const init = request('GET', base + directory + initName, label + '-init.mp4');
      const media = request('GET', base + directory + segment, label + '-seg.m4s');
      assert.equal(init.status, 200);
      assert.equal(media.status, 200);
      assert.ok(fs.statSync(init.file).size > 100);
      assert.ok(fs.statSync(media.file).size > 100);
      fs.writeFileSync(root + '/' + label + '-combined.mp4', Buffer.concat([fs.readFileSync(init.file), fs.readFileSync(media.file)]));
      results.push({ label, assetId: asset.id, sessionId, variant, initStatus: init.status, segmentStatus: media.status });
    } finally {
      const ended = request('DELETE', '/assets/' + asset.id + '/video/stream/' + sessionId, label + '-ended.json');
      assert.ok([200, 204].includes(ended.status));
    }
  }
  fs.writeFileSync(root + '/api-results.json', JSON.stringify(results, null, 2));
  console.log('MANUAL_AND_PREVIEW_HTTP_HLS_PASSED');
}
main().catch(error => { console.error(error.message); process.exitCode = 1; });
