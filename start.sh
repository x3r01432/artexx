#!/bin/sh
# ARTEX daemon startup script (Linux/macOS/Docker ENTRYPOINT)
#
# Usage:
#   ./start.sh runs in the foreground (Ctrl-C to stop)
#   nohup ./start.sh >artex.log 2>&1 & background resident
#   ./start.sh -addr :9000 Additional parameters are transparently passed to artex as they are
#
# It only does one thing: run artex, and after the process exits, press the exit code to decide whether to start it again.
#
#   0 User normal stop → exit loop
#   75 The program requests restart → rerun immediately (click "One-click update" or "rollback" on the page)
#   Others Crash → Rerun after retreating (1→2→4…up to 60 seconds)
#
# I deliberately do not do downloading, SHA256 verification or reinstallation here: those logics need to be written in two sets on sh and bat.
# And they are precisely the link that cannot go wrong - once replaced with a binary that cannot run, this script will faithfully
# After repeatedly pulling it up, the user can only go to the machine to save it manually. So the verification/replacement are all left in Go (selfupdate package),
# This is done by artex itself on startup, keeping the script dumb.
set -u

cd "$(dirname "$0")" || exit 1

detect_script_lang() {
	override=$(printf '%s' "${ARTEX_LANG:-}" | tr '[:upper:]' '[:lower:]')
	case "$override" in
		zh|zh_*|zh-*) printf 'zh\n'; return 0 ;;
		en|en_*|en-*) printf 'en\n'; return 0 ;;
	esac
	tz=""
	if [ -n "${TZ:-}" ]; then
		tz=${TZ#:}
	elif [ -r /etc/timezone ]; then
		tz=$(tr -d ' \t\r\n' < /etc/timezone 2>/dev/null || true)
	fi
	if [ -z "$tz" ] && [ -L /etc/localtime ]; then
		tz=$(readlink /etc/localtime 2>/dev/null || true)
	fi
	if [ -z "$tz" ] && command -v timedatectl >/dev/null 2>&1; then
		tz=$(timedatectl show -p Timezone --value 2>/dev/null || true)
	fi
	case "$tz" in
		*zoneinfo/*) tz=${tz#*zoneinfo/} ;;
	esac
	tz_lc=$(printf '%s' "$tz" | tr '[:upper:]' '[:lower:]')
	case "$tz_lc" in
		asia/shanghai|asia/chongqing|asia/chungking|asia/harbin|asia/kashgar|asia/urumqi|\
		asia/hong_kong|asia/macau|asia/macao|asia/taipei|\
		prc|roc|hongkong|etc/gmt-8|cst-8|cst-8:*|hkt|hkt-8*)
			printf 'zh\n'
			return 0
			;;
		"")
			abbr=$(date +%Z 2>/dev/null || true)
			offset=$(date +%z 2>/dev/null || true)
			if { [ "$abbr" = "CST" ] && [ "$offset" = "+0800" ]; } || [ "$abbr" = "HKT" ]; then
				printf 'zh\n'
				return 0
			fi
			;;
	esac
	printf 'en\n'
}

ARTEX_SCRIPT_LANG=$(detect_script_lang)
msg() {
	if [ "$ARTEX_SCRIPT_LANG" = "zh" ]; then
		printf '%s' "$1"
	else
		printf '%s' "$2"
	fi
}

BIN=./artex
[ -x "$BIN" ] || { printf '%s\n' "$(msg "[artex] Executable not found: $BIN" "[artex] Executable not found: $BIN")" >&2; exit 1; }
RESTART_CODE=75
MAX_DELAY=60

child=0
stopping=0

# Forward the stop signal to the artex body.
#
# This is necessary under Docker: docker stop only sends SIGTERM to PID 1 (that is, this script),
# Will not be sent to child processes. If it is not forwarded, artex cannot receive the signal and cannot be shut down gracefully. It will be SIGKILL after 10 seconds.
# A hard kill, and the mission he was running was cut off halfway.
forward() {
	stopping=1
	if [ "$child" -ne 0 ]; then
		kill -TERM "$child" 2>/dev/null || true
	fi
}
trap forward INT TERM

delay=1
while :; do
	"$BIN" "$@" &
	child=$!

	# The signal interrupts wait and causes it to return >128. At this time, the child process is actually still shutting down gracefully.
	# You must wait again to get its real exit code.
	wait "$child"
	code=$?
	if [ "$code" -gt 128 ]; then
		wait "$child"
		code=$?
	fi
	child=0

	if [ "$stopping" -eq 1 ]; then
		printf '%s\n' "$(msg "[artex] Stopped" "[artex] Stopped")"
		exit 0
	fi

	case "$code" in
		0)
			printf '%s\n' "$(msg "[artex] Exited cleanly" "[artex] Exited cleanly")"
			exit 0
			;;
		"$RESTART_CODE")
			# Update/rollback ready: artex will complete the reload on boot after re-running (see selfupdate.Bootstrap).
			printf '%s\n' "$(msg "[artex] Restart requested (applying update)..." "[artex] Restart requested (applying update)...")"
			delay=1
			;;
		*)
			printf '%s\n' "$(msg "[artex] Exited unexpectedly (code=$code), restarting in ${delay}s" "[artex] Exited unexpectedly (code=$code), restarting in ${delay}s")" >&2
			sleep "$delay"
			delay=$((delay * 2))
			[ "$delay" -gt "$MAX_DELAY" ] && delay=$MAX_DELAY
			;;
	esac
done
