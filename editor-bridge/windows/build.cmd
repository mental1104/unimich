@echo off
setlocal
cd /d "%~dp0"
"%SystemRoot%\Microsoft.NET\Framework64\v4.0.30319\csc.exe" /nologo /target:winexe /platform:x64 /codepage:65001 /reference:System.Web.Extensions.dll /out:UnimichPicker.exe Picker.cs || exit /b 1
start "" /wait UnimichPicker.exe --test
exit /b %errorlevel%
