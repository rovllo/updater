// ارتباط پنل (Node.js) با عامل updater از طریق پوشه‌ی تبادل
//   const u = require('./updater-bridge')('/var/www/app/.updater');
//   u.checkIfStale(10); const s = u.status(); u.request('apply', s.latest.sha, 'admin');
const fs = require('fs');
const path = require('path');
const crypto = require('crypto');

module.exports = function (dir) {
  function status() {
    try {
      const s = JSON.parse(fs.readFileSync(path.join(dir, 'status.json'), 'utf8'));
      s.agent_online = Date.now() - Date.parse(s.updated_at || 0) < 120000;
      s.request_pending = fs.existsSync(path.join(dir, 'request.json'));
      return s;
    } catch { return null; }
  }
  function request(action, sha = '', by = '') {
    if (!['check', 'apply', 'rollback'].includes(action)) return false;
    const tmp = path.join(dir, `request.${crypto.randomBytes(4).toString('hex')}.tmp`);
    try {
      fs.writeFileSync(tmp, JSON.stringify({ action, sha, by, at: new Date().toISOString() }));
      fs.renameSync(tmp, path.join(dir, 'request.json'));
      return true;
    } catch { try { fs.unlinkSync(tmp); } catch {} return false; }
  }
  function checkIfStale(minutes = 10) {
    const s = status();
    if (s && (s.request_pending || (s.phase || 'idle') !== 'idle')) return false;
    const last = s ? Date.parse(s.last_check || 0) || 0 : 0;
    if (Date.now() - last < minutes * 60000) return false;
    return request('check', '', 'panel');
  }
  return { status, request, checkIfStale };
};
