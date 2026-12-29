@echo off
powershell -NoProfile -ExecutionPolicy Bypass -File "%~dp0clone-new.ps1"
if %errorlevel% neq 0 pause
