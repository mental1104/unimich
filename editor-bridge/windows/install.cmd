@echo off
setlocal
cd /d "%~dp0"
if not exist editor-bridge.exe exit /b 1
call build.cmd || exit /b 1
powershell.exe -NoProfile -NonInteractive -Command ^
 "$ErrorActionPreference='Stop';" ^
 "$dir=Join-Path $env:LOCALAPPDATA 'UnimichPicker';" ^
 "$exe=Join-Path $dir 'UnimichPicker.exe';" ^
 "$name='Unimich Resolve Mount'; $user=[Security.Principal.WindowsIdentity]::GetCurrent().Name;" ^
 "$old=Get-ScheduledTask -TaskName $name -TaskPath '\' -ErrorAction SilentlyContinue;" ^
 "if ($old -and ($old.Actions.Count -ne 1 -or $old.Actions[0].Execute -notin @($exe,(Join-Path $dir 'resolve-mount.exe')))) {throw 'Task name in use'};" ^
 "if (Get-Process UnimichPicker,editor-bridge -ErrorAction SilentlyContinue | Where-Object { $_.Path -in @($exe,(Join-Path $dir 'editor-bridge.exe')) }) {throw 'Close Unimich Picker before upgrading'};" ^
 "$key='HKCU:\Software\Classes\unimich'; $cmd=$key+'\shell\open\command';" ^
 "$q=[char]34; $value=$q+$exe+$q+' '+$q+'%%1'+$q;" ^
 "if ((Test-Path $key) -and (!(Test-Path $cmd) -or (Get-Item $cmd).GetValue('') -ne $value)) {throw 'Protocol already in use'};" ^
 "New-Item -Type Directory -Force $dir|Out-Null;" ^
 "Copy-Item UnimichPicker.exe,editor-bridge.exe $dir -Force;" ^
 "New-Item -Force $cmd|Out-Null; Set-Item $key 'URL:Unimich Picker';" ^
 "New-ItemProperty -Path $key -Name 'URL Protocol' -Value '' -Force|Out-Null; Set-Item $cmd $value;" ^
 "$link=Join-Path ([Environment]::GetFolderPath('Desktop')) 'Unimich Picker.lnk';" ^
 "$ln=(New-Object -ComObject WScript.Shell).CreateShortcut($link);" ^
 "if (!(Test-Path $link) -or $ln.TargetPath -eq $exe) {$ln.TargetPath=$exe; $ln.Save()};" ^
 "if ((Get-Item $cmd).GetValue('') -ne $value) {throw 'Registration failed'};" ^
 "$action=New-ScheduledTaskAction -Execute $exe -Argument '--resolve-mount';" ^
 "$principal=New-ScheduledTaskPrincipal -UserId $user -LogonType Interactive -RunLevel Limited;" ^
 "$login=New-ScheduledTaskTrigger -AtLogOn -User $user;" ^
 "$retry=New-ScheduledTaskTrigger -Once -At (Get-Date).AddMinutes(1) -RepetitionInterval (New-TimeSpan -Minutes 1);" ^
 "$settings=New-ScheduledTaskSettingsSet -AllowStartIfOnBatteries -DontStopIfGoingOnBatteries -MultipleInstances IgnoreNew -ExecutionTimeLimit (New-TimeSpan -Seconds 50);" ^
 "Register-ScheduledTask -TaskName $name -Action $action -Principal $principal -Trigger @($login,$retry) -Settings $settings -Force | Out-Null; Start-ScheduledTask -TaskName $name"
exit /b %errorlevel%
