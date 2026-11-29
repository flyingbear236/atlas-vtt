@echo off
setlocal
pushd "%~dp0" || exit /b 1
python scripts\build-portable.py %*
set "BUILD_RESULT=%ERRORLEVEL%"
popd
echo.
pause
exit /b %BUILD_RESULT%
