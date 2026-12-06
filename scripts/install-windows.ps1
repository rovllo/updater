# نصب عامل updater روی ویندوز به صورت تسک زمان‌بند که با روشن شدن سرور اجرا می‌شود
# اجرا در PowerShell با دسترسی Administrator:
#   powershell -ExecutionPolicy Bypass -File install-windows.ps1 -Dir C:\updater
param(
  [string]$Dir = "C:\updater",
  [string]$TaskName = "Updater"
)

$exe = Join-Path $Dir "updater.exe"
$cfg = Join-Path $Dir "updater.json"
if (-not (Test-Path $exe)) { Write-Error "updater.exe در $Dir نیست"; exit 1 }
if (-not (Test-Path $cfg)) { Write-Error "updater.json در $Dir نیست"; exit 1 }

# فقط SYSTEM و مدیران به پوشه‌ی عامل (توکن و پشتیبان‌ها) دسترسی داشته باشند
icacls $Dir /inheritance:r /grant:r "SYSTEM:(OI)(CI)F" "Administrators:(OI)(CI)F" | Out-Null

$action   = New-ScheduledTaskAction -Execute $exe -Argument "-c `"$cfg`" watch" -WorkingDirectory $Dir
$trigger  = New-ScheduledTaskTrigger -AtStartup
$settings = New-ScheduledTaskSettingsSet -ExecutionTimeLimit ([TimeSpan]::Zero) -RestartCount 999 `
            -RestartInterval (New-TimeSpan -Minutes 1) -StartWhenAvailable -AllowStartIfOnBatteries
$principal = New-ScheduledTaskPrincipal -UserId "SYSTEM" -RunLevel Highest

Unregister-ScheduledTask -TaskName $TaskName -Confirm:$false -ErrorAction SilentlyContinue
Register-ScheduledTask -TaskName $TaskName -Action $action -Trigger $trigger -Settings $settings -Principal $principal | Out-Null
Start-ScheduledTask -TaskName $TaskName
Write-Host "تسک $TaskName ساخته و اجرا شد."
