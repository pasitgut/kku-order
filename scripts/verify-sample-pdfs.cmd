@echo off
cd /d "%~dp0.."
pwsh.exe -NoLogo -NoProfile -NoExit -ExecutionPolicy Bypass -File "%~dp0verify-sample-pdfs.ps1" %*
if errorlevel 1 pause
