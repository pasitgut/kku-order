@echo off
cd /d "%~dp0.."
powershell.exe -NoLogo -NoProfile -NoExit -ExecutionPolicy Bypass -File "%~dp0setup-google-drive.ps1" %*
if errorlevel 1 pause
