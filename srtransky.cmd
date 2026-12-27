@echo off
rem Go version of srtransky. Forwards all arguments to the Windows binary.
set "EXE=%~dp0dist\srtransky-win-x64.exe"
if not exist "%EXE%" set "EXE=%~dp0srtransky-win-x64.exe"
if not exist "%EXE%" set "EXE=%~dp0srtransky.exe"
"%EXE%" %*
