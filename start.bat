@echo off
The rem console switches to UTF-8, otherwise the Chinese in this file will be garbled under the GBK terminal.
chcp 65001 >nul 2>&1
rem ARTEX daemon startup script (Windows)
rem
rem usage:
rem start.bat runs in the foreground (Ctrl-C to stop)
rem start.bat -addr :9000 additional parameters are transparently passed to artex as they are
rem
rem only does one thing: run artex.exe. After the process exits, press the exit code to decide whether to start it again.
rem
rem 0 User stops normally -> exits the loop
rem 75 program requests restart -> rerun immediately (click "One-click update" or "rollback" on the page)
rem other crash -> rerun after retreat (1->2->4...up to 60 seconds)
rem
Rem download, SHA256 verification, and reinstallation are not here, all are completed by artex itself at startup.
rem (selfupdate package). The script is kept dumb, see the instructions at the top of start.sh for details.

setlocal enabledelayedexpansion
cd /d "%~dp0"

set "BIN=artex.exe"
if not exist "%BIN%" (
	echo [artex] Executable file %BIN% not found 1>&2
	exit /b 1
)

set "RESTART_CODE=75"
set "MAX_DELAY=60"
set /a delay=1

:loop
"%BIN%" %*
set "code=!ERRORLEVEL!"

if "!code!"=="0" (
	echo [artex] exit normally
	exit /b 0
)

if "!code!"=="%RESTART_CODE%" (
	rem update/rollback ready: artex will complete the redress on startup after a rerun.
	echo [artex] Request restart (apply new version)…
	set /a delay=1
	goto loop
)

echo [artex] exits abnormally ^(code=!code!^), restarts after !delay!s 1>&2
rem timeout will fail in the redirected console, use ping to avoid it (a delay of N seconds requires N+1 times).
set /a pings=!delay!+1
ping -n !pings! 127.0.0.1 >nul 2>&1
set /a delay=!delay!*2
if !delay! gtr %MAX_DELAY% set /a delay=%MAX_DELAY%
goto loop
