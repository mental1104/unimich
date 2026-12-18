@echo off
setlocal
cd /d "%~dp0"
"%SystemRoot%\Microsoft.NET\Framework64\v4.0.30319\csc.exe" /nologo /target:winexe /platform:x64 /codepage:65001 /reference:System.Web.Extensions.dll /define:TEST_PICKER /out:Check.exe Picker.cs Check.cs || exit /b 1
set "UNIMICH_TEST_PICKER=%CD%\Check.exe"
tests\test.exe -test.v
exit /b %errorlevel%
