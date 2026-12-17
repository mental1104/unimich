// Unimich · 只访问素材中心工作区。上传凭据和网络请求都由 Bridge 管理。
(function () {
  const { Application } = require('/application.js');
  const { Document, FileExportArea, FileExportOptions } = require('/document.js');
  const { File, fs } = require('/fs.js');
  const root = '__UNIMICH_ROOT__';
  const action = '__UNIMICH_ACTION__';

  function send(command) {
    const path = root + '/.unimich-action';
    if (fs.exists(path)) throw new Error('请先打开素材中心并等待上一次操作完成。');
    const temp = path + '-' + Date.now();
    const file = File.create(temp, 'wb');
    try {
      file.writeString(command);
    } finally {
      file.close();
    }
    fs.rename(temp, path);
  }

  function main() {
    if (action === 'pick') return send('pick');
    const doc = Document.current;
    const path = doc && doc.path;
    const invalid = '请从素材中心发送照片，并切回原工作文档。';
    if (!path || !path.startsWith(root + '/')) throw new Error(invalid);
    const parts = path.slice(root.length + 1).split('/');
    const [date, batch, edits, id, filename] = parts;
    if (parts.length !== 5 || !/^\d{4}-\d\d-\d\d$/.test(date) || !/^[\w-]+$/.test(batch) ||
        edits !== 'Edits' || !/^[0-9a-f]{8}-(?:[0-9a-f]{4}-){3}[0-9a-f]{12}$/i.test(id) ||
        !filename || /[\r\n\t]/.test(filename) || filename === '.' || filename === '..') throw new Error(invalid);
    const dir = path.slice(0, -filename.length);
    const registered = File.readAll(dir + '.unimich-source').toString();
    if (registered !== filename) throw new Error(invalid);
    if (action === 'view') return send('view ' + id);
    if (action !== 'save') throw new Error(invalid);
    const name = 'Unimich-' + Date.now() + '-' + Math.random().toString(36).slice(2) + '.png';
    const temp = dir + '.' + name;
    if (fs.exists(temp) || fs.exists(dir + name)) throw new Error('请重试。');
    const result = doc.export(temp, FileExportOptions.createWithPresetName('PNG'), FileExportArea.createForWholeDocument());
    if (result.count !== 1 || !result.all[0].isSuccess) throw new Error('PNG 导出失败。');
    const size = File.size(temp);
    if (!size || size > 32 * 1024 * 1024) {
      fs.remove(temp);
      throw new Error('成图为空或超过 32 MiB，请调整尺寸。');
    }
    fs.rename(temp, dir + name);
  }

  try {
    main();
  } catch (error) {
    Application.alert(error.message || String(error), 'Unimich');
  }
})();
