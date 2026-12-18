@echo off
setlocal
cd /d "%~dp0"
if not exist editor-bridge.exe exit /b 1
call build.cmd || exit /b 1
powershell.exe -NoProfile -NonInteractive -Command ^
 "$ErrorActionPreference='Stop';" ^
 "$dir=Join-Path $env:LOCALAPPDATA 'UnimichPicker';" ^
 "$exe=Join-Path $dir 'UnimichPicker.exe';" ^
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
 "if ((Get-Item $cmd).GetValue('') -ne $value) {throw 'Registration failed'}"
exit /b %errorlevel%
