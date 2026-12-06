<?php
/**
 * ارتباط پنل مدیریت (PHP) با عامل updater از طریق پوشه‌ی تبادل.
 *
 *   $u = new UpdaterBridge(__DIR__ . '/.updater');
 *   $u->checkIfStale(10);          // هنگام باز شدن پنل
 *   $s = $u->status();             // برای نمایش
 *   $u->request('apply', $s['latest']['sha'], 'admin');   // پس از تأیید مدیر
 *
 * فقط مدیر ارشد باید به request دسترسی داشته باشد.
 */
final class UpdaterBridge
{
    public function __construct(private string $dir) {}

    /** وضعیت فعلی یا null اگر عامل هنوز چیزی ننوشته */
    public function status(): ?array
    {
        $f = $this->dir . '/status.json';
        if (!is_file($f)) return null;
        $s = json_decode((string)@file_get_contents($f), true);
        if (!is_array($s)) return null;
        $upd = strtotime($s['updated_at'] ?? '') ?: 0;
        $s['agent_online'] = (time() - $upd) < 120;
        $s['request_pending'] = is_file($this->dir . '/request.json');
        return $s;
    }

    /** ارسال درخواست به عامل: check | apply | rollback */
    public function request(string $action, string $sha = '', string $by = ''): bool
    {
        if (!in_array($action, ['check', 'apply', 'rollback'], true)) return false;
        if (!is_dir($this->dir)) return false;
        $body = json_encode(['action' => $action, 'sha' => $sha, 'by' => $by, 'at' => gmdate('c')], JSON_UNESCAPED_UNICODE);
        $tmp = $this->dir . '/request.' . bin2hex(random_bytes(4)) . '.tmp';
        if (@file_put_contents($tmp, $body) === false) return false;
        $ok = @rename($tmp, $this->dir . '/request.json');
        if (!$ok) @unlink($tmp);
        return $ok;
    }

    /** اگر آخرین بررسی کهنه است، درخواست بررسی بفرست */
    public function checkIfStale(int $minutes = 10): bool
    {
        $s = $this->status();
        if ($s && ($s['request_pending'] || ($s['phase'] ?? 'idle') !== 'idle')) return false;
        $last = $s ? (strtotime($s['last_check'] ?? '') ?: 0) : 0;
        if (time() - $last < $minutes * 60) return false;
        return $this->request('check', '', 'panel');
    }
}
