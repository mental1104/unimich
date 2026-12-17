const { test } = require('node:test');
const assert = require('node:assert/strict');
const vm = require('node:vm');
const fs = require('node:fs');
const source = fs.readFileSync(__dirname + '/Unimich.js', 'utf8');
const id = '11111111-2222-3333-4444-555555555555';
const root = '/demo/Unimich Media';
const dir = root + '/2026-12-17/123-test/Edits/' + id + '/';
const path = dir + '山.jpg';
function run(action, current = path, size = 100, ok = true) {
  const log = [];
  const modules = {
    '/application.js': { Application: { alert() { log.push('error'); } } },
    '/document.js': {
      Document: { current: { path: current, export(file, preset, scope) {
        assert.equal(preset, 'PNG');
        assert.equal(scope, 'document');
        assert.ok(file.startsWith(dir + '.Unimich-'));
        return { count: 1, all: [{ isSuccess: ok }] };
      } } },
      FileExportArea: { createForWholeDocument: () => 'document' },
      FileExportOptions: { createWithPresetName: x => x },
    },
    '/fs.js': {
      fs: { exists: () => false, remove() {}, rename: (_, to) => log.push(to) },
      File: { size: () => size, readAll: () => Buffer.from('山.jpg'),
        create: () => ({ writeString: command => log.push(command), close() {} }) },
    },
  };
  vm.runInNewContext(source.replace('__UNIMICH_ROOT__', root).replace('__UNIMICH_ACTION__', action),
    { require: name => modules[name] });
  return log;
}
test('export only the registered document and publish a complete PNG', () => {
  const [out] = run('save');
  assert.ok(out.startsWith(dir + 'Unimich-') && out.endsWith('.png'));
  for (const p of ['', dir + 'copy.jpg', '/foreign/' + path, dir + '../山.jpg', path.replace('Edits', 'Media')])
    assert.deepEqual(run('save', p), ['error']);
  assert.deepEqual(run('save', path, 33 << 20), ['error']);
  assert.deepEqual(run('save', path, 100, false), ['error']);
});
test('request only the picker or the registered original', () => {
  assert.deepEqual(run('pick', ''), ['pick', root + '/.unimich-action']);
  assert.deepEqual(run('view'), ['view ' + id, root + '/.unimich-action']);
});

test('use real working directories with duplicate filenames and atomic publication', () => {
  const os = require('node:os');
  const path = require('node:path');
  const folder = fs.mkdtempSync(path.join(os.tmpdir(), "Unimich's 选片-"));
  const outputs = [id, 'aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee'].map(uuid =>
    path.join(folder, '2026-12-17/123456-test/Edits', uuid));
  try {
    for (const dir of outputs) {
      fs.mkdirSync(dir, { recursive: true });
      fs.writeFileSync(path.join(dir, '.unimich-source'), '山.jpg');
      fs.writeFileSync(path.join(dir, '山.jpg'), 'original');
    }
    const modules = {
      '/application.js': { Application: { alert(message) { throw Error(message); } } },
      '/document.js': {
        Document: { current: { path: path.join(outputs[1], '山.jpg'), export(file) {
          fs.writeFileSync(file, 'rendered');
          return { count: 1, all: [{ isSuccess: true }] };
        } } },
        FileExportArea: { createForWholeDocument: () => 'document' },
        FileExportOptions: { createWithPresetName: x => x },
      },
      '/fs.js': { fs: { exists: fs.existsSync, rename: fs.renameSync },
        File: { size: file => fs.statSync(file).size, readAll: file => fs.readFileSync(file) } },
    };
    vm.runInNewContext(source.replace("'__UNIMICH_ROOT__'", JSON.stringify(folder)).replace('__UNIMICH_ACTION__', 'save'),
      { require: name => modules[name] });
    assert.equal(fs.readdirSync(outputs[0]).length, 2);
    assert.equal(fs.readdirSync(outputs[1]).length, 3);
    const png = fs.readdirSync(outputs[1]).find(s => /^Unimich-.*\.png$/.test(s));
    assert.equal(fs.readFileSync(path.join(outputs[1], png), 'utf8'), 'rendered');
    assert.equal(fs.readFileSync(path.join(outputs[1], '山.jpg'), 'utf8'), 'original');
  } finally {
    fs.rmSync(folder, { recursive: true });
  }
});
