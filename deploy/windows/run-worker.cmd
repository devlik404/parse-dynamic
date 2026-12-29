@echo off
setlocal
cd /d "%~dp0" || exit /b 1
if not exist ".env" (
  echo Salin worker.env.example menjadi .env dan isi koneksi SQL Server.
  exit /b 1
)
set "MODE=worker"
"%~dp0parse-dynamic.exe"
exit /b %errorlevel%
