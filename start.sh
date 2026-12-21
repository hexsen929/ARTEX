#!/bin/sh
# OpenAI supervisor start script (Linux / macOS / Docker ENTRYPOINT)
#
# Usage:
#   ./start.sh                       run in the foreground (Ctrl-C to stop)
#   nohup ./start.sh >openai.log 2>&1 &   run persistently in the background
#   ./start.sh -addr :9000           extra arguments are passed through to openai as-is
#
# It does exactly one thing: run openai and, once the process exits, decide by exit code whether to relaunch it.
#
#   0      user stopped normally  -> exit the loop
#   other  crash               -> rerun after backoff (1→2→4... up to 60 seconds)
set -u

cd "$(dirname "$0")" || exit 1

# Expose the installation's verified native and Python tool directory to agent
# shells without shadowing system commands. The local manifest is advisory and
# never executes entries at startup.
if [ -d "$PWD/data/tools" ]; then
	PATH="${PATH:+$PATH:}$PWD/data/tools"
	export PATH
fi
if [ -d /opt/homebrew/bin ]; then
	PATH="${PATH:+$PATH:}/opt/homebrew/bin"
	export PATH
fi

BIN=./openai
[ -x "$BIN" ] || { echo "[openai] executable $BIN not found" >&2; exit 1; }

# A second foreground launch must not crash-loop on an occupied listener.
if command -v lsof >/dev/null 2>&1; then
	existing_pids=$(lsof -nP -t -a -c openai "$PWD/openai" 2>/dev/null | sort -u)
	if [ -n "$existing_pids" ]; then
		printf '[openai] OpenAI is already running (PID: %s).\n' "$existing_pids"
		printf '[openai] Use the existing service. Stop it normally before changing startup arguments.\n'
		exit 0
	fi
fi

# Keep the operator-visible shared browser available unless explicitly disabled.
: "${OPENAI_SHARED_BROWSER:=true}"
export OPENAI_SHARED_BROWSER

MAX_DELAY=60
RESTART_CODE=75

child=0
stopping=0

# Forward stop signals to openai itself.
#
# Under Docker this is required: docker stop sends SIGTERM only to PID 1 (this script),
# never to the child. Without forwarding, openai never sees the signal and cannot shut down gracefully; after 10 seconds it gets
# hard-killed by SIGKILL and any running task is cut off mid-flight.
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

	# A signal interrupts wait and makes it return >128. At that point the child is still shutting down gracefully;
	# wait must be called once more to get its real exit code.
	wait "$child"
	code=$?
	if [ "$code" -gt 128 ] && kill -0 "$child" 2>/dev/null; then
		wait "$child"
		code=$?
	fi
	child=0

	if [ "$stopping" -eq 1 ]; then
		echo "[openai] stopped"
		exit 0
	fi

	case "$code" in
		0)
			echo "[openai] exited normally"
			exit 0
			;;
		"$RESTART_CODE")
			echo "[openai] restart requested"
		delay=1
			;;
		*)
			echo "[openai] abnormal exit (code=$code), restarting in ${delay}s" >&2
			sleep "$delay"
			delay=$((delay * 2))
			[ "$delay" -gt "$MAX_DELAY" ] && delay=$MAX_DELAY
			;;
	esac
done
