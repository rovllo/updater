"""ارتباط پنل (Python) با عامل updater از طریق پوشه‌ی تبادل

    u = UpdaterBridge('/var/www/app/.updater')
    u.check_if_stale(10); s = u.status(); u.request('apply', s['latest']['sha'], 'admin')
"""
import json
import os
import secrets
import time
from datetime import datetime, timezone


def _ts(s):
    try:
        return datetime.fromisoformat((s or '').replace('Z', '+00:00')).timestamp()
    except ValueError:
        return 0


class UpdaterBridge:
    def __init__(self, directory):
        self.dir = directory

    def status(self):
        try:
            with open(os.path.join(self.dir, 'status.json'), encoding='utf-8') as f:
                s = json.load(f)
        except (OSError, ValueError):
            return None
        s['agent_online'] = time.time() - _ts(s.get('updated_at')) < 120
        s['request_pending'] = os.path.exists(os.path.join(self.dir, 'request.json'))
        return s

    def request(self, action, sha='', by=''):
        if action not in ('check', 'apply', 'rollback'):
            return False
        tmp = os.path.join(self.dir, f'request.{secrets.token_hex(4)}.tmp')
        body = {'action': action, 'sha': sha, 'by': by,
                'at': datetime.now(timezone.utc).isoformat(timespec='seconds')}
        try:
            with open(tmp, 'w', encoding='utf-8') as f:
                json.dump(body, f, ensure_ascii=False)
            os.replace(tmp, os.path.join(self.dir, 'request.json'))
            return True
        except OSError:
            try:
                os.remove(tmp)
            except OSError:
                pass
            return False

    def check_if_stale(self, minutes=10):
        s = self.status()
        if s and (s['request_pending'] or s.get('phase', 'idle') != 'idle'):
            return False
        last = _ts(s.get('last_check')) if s else 0
        if time.time() - last < minutes * 60:
            return False
        return self.request('check', '', 'panel')
