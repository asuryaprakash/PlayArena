@echo off
title PlayArena Desktop Launcher
cd /d "%~dp0"
if not exist "playarena.exe" (
  echo Building PlayArena desktop binary...
  go build -o playarena.exe ./cmd/server
)
echo Starting PlayArena Desktop...
playarena.exe -desktop
pause
