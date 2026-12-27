@echo off
setlocal
cd /d "%~dp0"

set "EXE=%~dp0dist\srtransky-win-x64.exe"
if not exist "%EXE%" set "EXE=%~dp0srtransky-win-x64.exe"
if not exist "%EXE%" set "EXE=%~dp0srtransky.exe"
if not exist "%EXE%" (
  echo [!] 未找到 srtransky 可执行文件。请先运行 scripts\build.ps1，或把 srtransky-win-x64.exe 放到本目录。
  pause
  exit /b 1
)

"%EXE%" %*
pause
