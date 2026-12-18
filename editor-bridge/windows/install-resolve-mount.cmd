@echo off
setlocal
cd /d "%~dp0"
powershell.exe -NoProfile -NonInteractive -Command ^
 "$ErrorActionPreference='Stop';" ^
 "$name='Unimich Resolve Mount'; $user=[Security.Principal.WindowsIdentity]::GetCurrent().Name;" ^
 "$dir=Join-Path $env:LOCALAPPDATA 'UnimichPicker'; $exe=Join-Path $dir 'resolve-mount.exe';" ^
 "$shares=@(Get-ChildItem HKCU:\Network | ForEach-Object { $_.GetValue('RemotePath') } | Where-Object { $_ -match '^\\\\[a-zA-Z0-9.-]+\\home$' } | Sort-Object -Unique);" ^
 "if ($shares.Count -ne 1) {throw 'Expected one persistent SMB home share'};" ^
 "$server=$shares[0].Split('\')[2]; $old=Get-ScheduledTask -TaskName $name -TaskPath '\' -ErrorAction SilentlyContinue;" ^
 "if ($old -and ($old.Actions.Count -ne 1 -or $old.Actions[0].Execute -ne $exe)) {throw 'Task name in use'};" ^
 "if (!(Test-Path $HOME\.config\unimich\resolve.json)) {throw 'Missing resolve.json'};" ^
 "New-Item -ItemType Directory -Force $dir | Out-Null; Copy-Item .\resolve-mount.exe $exe -Force;" ^
 "$action=New-ScheduledTaskAction -Execute $exe -Argument $server;" ^
 "$principal=New-ScheduledTaskPrincipal -UserId $user -LogonType Interactive -RunLevel Limited;" ^
 "$login=New-ScheduledTaskTrigger -AtLogOn -User $user;" ^
 "$retry=New-ScheduledTaskTrigger -Once -At (Get-Date).AddMinutes(1) -RepetitionInterval (New-TimeSpan -Minutes 1);" ^
 "$settings=New-ScheduledTaskSettingsSet -AllowStartIfOnBatteries -DontStopIfGoingOnBatteries -MultipleInstances IgnoreNew -ExecutionTimeLimit (New-TimeSpan -Seconds 50);" ^
 "Register-ScheduledTask -TaskName $name -Action $action -Principal $principal -Trigger @($login,$retry) -Settings $settings -Force | Out-Null; Start-ScheduledTask -TaskName $name"
exit /b %errorlevel%
