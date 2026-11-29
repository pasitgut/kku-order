@echo off
cd /d "%~dp0.."
powershell.exe -NoLogo -NoProfile -NoExit -ExecutionPolicy Bypass -File "%~dp0start-frontend.ps1" %*
if errorlevel 1 pause
