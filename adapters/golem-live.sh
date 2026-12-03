#!/usr/bin/env bash
# Unified launcher for multi-party GOLEM live workflows:
#   - Private Mobile PWA web chat + vision + hearing + voice gateway (golem-webchat.py)
#   - Active/reactive AI conversation peer (golem-peer.py)
#   - Optional Mac host camera, screen, mic, speaker, and vitals adapters
#   - Optional Cloudflare Tunnel HTTPS endpoint for phone access away from home
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
ADDR="${GOLEM_ADDR:-127.0.0.1:7788}"
WEB_PORT="${GOLEM_WEB_PORT:-8788}"
BACKEND="${PEER_BACKEND:-ollama}"
MODEL="${PEER_MODEL:-}"
SOURCE="${PEER_SOURCE:-ai-peer}"
LANG_TAG="${PEER_LANG:-en}"
TOPIC="${PEER_TOPIC:-}"
INTERVAL="${PEER_INTERVAL:-120}"
RUN_PEER=1
HOST_CAMERA=0
HOST_SCREEN=0
HOST_MIC=0
HOST_SPEAK=0
NO_SPEAK=0
HOST_SENSES=0
HOST_SYSLOG=0
SAVE_MEDIA=0
MAX_LOG_MB="${GOLEM_MAX_LOG_MB:-4}"
CAFFEINATE=0
TUNNEL=0
TUNNEL_TOKEN="${CLOUDFLARE_TUNNEL_TOKEN:-}"

usage() {
  cat <<EOF
Usage: $(basename "$0") [options]

Options:
  --addr HOST:PORT        Daemon signed TCP address (default: 127.0.0.1:7788)
  --web-port PORT         Local webchat port (default: 8788)
  --backend NAME          AI peer backend: ollama|gemini|claude|openai|cmd (default: ollama)
  --model NAME            Model name for AI peer backend
  --source NAME           Peer source name (default: ai-peer)
  --lang TAG              Dialogue language: en|tr|la|es (default: en)
  --topic TEXT            Optional steering topic for active peer turns
  --interval SEC          Seconds between active peer turns (default: 120)
  --no-peer               Run without golem-peer.py
  --host-camera           Stream continuous Mac camera frames via golem-vision.py
  --host-screen           Stream continuous Mac desktop frames via golem-vision.py
  --host-mic              Stream continuous Mac mic audio via golem-hear.py
  --host-speak            Speak GOLEM replies on Mac via golem-speak.py
  --no-speak              Disable host Mac speaker even when --host-all is set
  --host-senses           Feed Mac vitals + frontmost app via golem-senses.py
  --host-syslog           Also include throttled macOS error log stream in host-senses
  --host-all              Enable camera, mic, speaker, and host vitals/app senses
  --save-media            Persist continuous stream camera/mic media on disk (default: buffer-only)
  --max-log-mb MB         Max size in MB per adapter log before rotating (default: 4)
  --caffeinate            Keep macOS awake during idle periods (allows display sleep)
  --tunnel                Start cloudflared Quick Tunnel for HTTPS phone access
  --tunnel-token TOKEN    Run a named Cloudflare Tunnel with the given token
  -h, --help              Show this help
EOF
}

while [ "$#" -gt 0 ]; do
  case "$1" in
    --addr) ADDR="$2"; shift 2 ;;
    --web-port) WEB_PORT="$2"; shift 2 ;;
    --backend) BACKEND="$2"; shift 2 ;;
    --model) MODEL="$2"; shift 2 ;;
    --source) SOURCE="$2"; shift 2 ;;
    --lang) LANG_TAG="$2"; shift 2 ;;
    --topic) TOPIC="$2"; shift 2 ;;
    --interval) INTERVAL="$2"; shift 2 ;;
    --no-peer) RUN_PEER=0; shift ;;
    --host-camera) HOST_CAMERA=1; shift ;;
    --host-screen) HOST_SCREEN=1; shift ;;
    --host-mic) HOST_MIC=1; shift ;;
    --host-speak) HOST_SPEAK=1; NO_SPEAK=0; shift ;;
    --no-speak) HOST_SPEAK=0; NO_SPEAK=1; shift ;;
    --host-senses) HOST_SENSES=1; shift ;;
    --host-syslog) HOST_SENSES=1; HOST_SYSLOG=1; shift ;;
    --host-all)
      HOST_CAMERA=1
      HOST_MIC=1
      if [ "$NO_SPEAK" -eq 0 ]; then
        HOST_SPEAK=1
      fi
      HOST_SENSES=1
      shift
      ;;
    --save-media) SAVE_MEDIA=1; shift ;;
    --max-log-mb) MAX_LOG_MB="$2"; shift 2 ;;
    --caffeinate) CAFFEINATE=1; shift ;;
    --tunnel) TUNNEL=1; shift ;;
    --tunnel-token) TUNNEL=1; TUNNEL_TOKEN="$2"; shift 2 ;;
    -h|--help) usage; exit 0 ;;
    *) echo "Unknown option: $1" >&2; usage >&2; exit 2 ;;
  esac
done

HOST_BIN="$HOME/.golem/bin/golem"
if [ -n "${GOLEM_BIN:-}" ] && [ -x "${GOLEM_BIN}" ]; then
  HOST_BIN="$GOLEM_BIN"
elif [ ! -x "$HOST_BIN" ] || [ "$ROOT/cmd/golem/main.go" -nt "$HOST_BIN" ]; then
  echo "Building host golem CLI -> $HOST_BIN"
  mkdir -p "$(dirname "$HOST_BIN")"
  go -C "$ROOT" build -o "$HOST_BIN" ./cmd/golem
fi
export GOLEM_BIN="$HOST_BIN"

if [ -z "${GOLEM_PRIVATE_KEY:-}" ] && [ -z "${GOLEM_PRIVATE_KEY_FILE:-}" ]; then
  for cand in "$HOME/.golem/architect.key" "$HOME/.golem/architect.priv" "$HOME/.golem/private.key"; do
    if [ -f "$cand" ]; then
      export GOLEM_PRIVATE_KEY_FILE="$cand"
      break
    fi
  done
fi

if [ -z "${GOLEM_PRIVATE_KEY:-}" ] && [ -z "${GOLEM_PRIVATE_KEY_FILE:-}" ]; then
  echo "Error: GOLEM_PRIVATE_KEY or GOLEM_PRIVATE_KEY_FILE is required to talk to $ADDR over signed TCP." >&2
  echo "Set one of:" >&2
  echo "  export GOLEM_PRIVATE_KEY_FILE=\"\$HOME/.golem/architect.key\"" >&2
  echo "Or generate keys with: go -C gtk run ./cmd/gtk keygen" >&2
  exit 1
fi

BRAIN_HOST="${ADDR%:*}"
BRAIN_PORT="${ADDR##*:}"
if ! python3 -c "import socket,sys; socket.create_connection((sys.argv[1], int(sys.argv[2])), timeout=3).close()" "$BRAIN_HOST" "$BRAIN_PORT" 2>/dev/null; then
  echo "Error: GOLEM daemon is not reachable at $ADDR (is golem-brain running?)" >&2
  exit 1
fi

STATE_DIR="$HOME/.golem"
LOG_DIR="$STATE_DIR/logs"
mkdir -p "$STATE_DIR" "$LOG_DIR"
CONTROL_FILE="$STATE_DIR/peer-control.json"
TOKEN_FILE="$STATE_DIR/webchat.token"

PIDS=()
cleanup() {
  for pid in "${PIDS[@]:-}"; do
    pkill -P "$pid" 2>/dev/null || true
    if kill -0 "$pid" 2>/dev/null; then
      kill "$pid" 2>/dev/null || true
    fi
  done
  wait 2>/dev/null || true
}
trap cleanup INT TERM EXIT

MAX_LOG_BYTES=$((MAX_LOG_MB * 1024 * 1024))

rotate_log_sink() {
  python3 -u -c '
import os, sys
path, cap = sys.argv[1], int(sys.argv[2])
sz = os.path.getsize(path) if os.path.exists(path) else 0
f = open(path, "ab", buffering=0)
try:
    for line in sys.stdin.buffer:
        if cap > 0 and sz + len(line) > cap:
            f.close()
            bak = path + ".1"
            if os.path.exists(bak):
                os.remove(bak)
            if os.path.exists(path):
                os.replace(path, bak)
            f = open(path, "ab", buffering=0)
            sz = 0
        f.write(line)
        sz += len(line)
finally:
    f.close()
' "$1" "$MAX_LOG_BYTES"
}

start_bg() {
  local name="$1"
  shift
  local logfile="$LOG_DIR/${name}.log"
  "$@" > >(rotate_log_sink "$logfile") 2>&1 &
  local pid=$!
  PIDS+=("$pid")
  echo "  started $name (pid $pid, log $logfile, cap ${MAX_LOG_MB}MB)"
}

echo "Starting GOLEM live services (brain=$ADDR)..."
export PYTHONUNBUFFERED=1

if [ "$CAFFEINATE" -eq 1 ] && command -v caffeinate >/dev/null 2>&1; then
  caffeinate -is -w "$$" &
  PIDS+=("$!")
  echo "  started caffeinate (preventing idle sleep)"
fi

start_bg webchat python3 "$ROOT/adapters/golem-webchat.py" \
  --listen "127.0.0.1:${WEB_PORT}" \
  --addr "$ADDR" \
  --token-file "$TOKEN_FILE" \
  --control-file "$CONTROL_FILE"

if [ "$RUN_PEER" -eq 1 ]; then
  PEER_ARGS=(
    python3 "$ROOT/adapters/golem-peer.py"
    --addr "$ADDR"
    --source "$SOURCE"
    --backend "$BACKEND"
    --lang "$LANG_TAG"
    --interval "$INTERVAL"
    --active
    --control-file "$CONTROL_FILE"
  )
  if [ -n "$MODEL" ]; then
    PEER_ARGS+=(--model "$MODEL")
  fi
  if [ -n "$TOPIC" ]; then
    PEER_ARGS+=(--topic "$TOPIC")
  fi
  start_bg peer "${PEER_ARGS[@]}"
fi

STREAM_MEDIA_FLAG="--buffer-only"
if [ "$SAVE_MEDIA" -eq 1 ]; then
  STREAM_MEDIA_FLAG="--save-media"
fi

if [ "$HOST_CAMERA" -eq 1 ]; then
  start_bg vision-cam python3 "$ROOT/adapters/golem-vision.py" --addr "$ADDR" --mode camera --fps 1.0 --change-threshold 16 --min-send-interval 30 --buffer-mb 8 --buffer-ttl 60 "$STREAM_MEDIA_FLAG"
fi
if [ "$HOST_SCREEN" -eq 1 ]; then
  start_bg vision-screen python3 "$ROOT/adapters/golem-vision.py" --addr "$ADDR" --mode screen --fps 0.5 --change-threshold 6 --min-send-interval 30 --buffer-mb 8 --buffer-ttl 60 "$STREAM_MEDIA_FLAG"
fi
if [ "$HOST_MIC" -eq 1 ]; then
  start_bg hearing-mic python3 "$ROOT/adapters/golem-hear.py" --addr "$ADDR" --mic --chunk-sec 2.0 --min-send-interval 15 --buffer-mb 4 --buffer-ttl 60 "$STREAM_MEDIA_FLAG" --channel hearing:mic
fi
if [ "$HOST_SPEAK" -eq 1 ]; then
  start_bg speak python3 "$ROOT/adapters/golem-speak.py" --addr "$ADDR" --control-file "$CONTROL_FILE"
fi
if [ "$HOST_SENSES" -eq 1 ]; then
  SENSE_LIST="vitals,screen"
  if [ "$HOST_SYSLOG" -eq 1 ]; then
    SENSE_LIST="vitals,screen,syslog"
  fi
  start_bg host-senses python3 "$ROOT/adapters/golem-senses.py" --addr "$ADDR" --only "$SENSE_LIST" --screen-interval 15 --syslog-min-interval 10
fi

TUNNEL_URL=""
if [ "$TUNNEL" -eq 1 ]; then
  if ! command -v cloudflared >/dev/null 2>&1; then
    echo "Error: cloudflared not found on PATH (brew install cloudflared)." >&2
    exit 1
  fi
  if [ -n "$TUNNEL_TOKEN" ]; then
    start_bg cloudflared cloudflared tunnel --no-autoupdate run --token "$TUNNEL_TOKEN"
  else
    : > "$LOG_DIR/cloudflared.log"
    start_bg cloudflared cloudflared tunnel --no-autoupdate --url "http://127.0.0.1:${WEB_PORT}"
    for _ in $(seq 1 30); do
      TUNNEL_URL="$(grep -Eo 'https://[a-zA-Z0-9.-]+\.trycloudflare\.com' "$LOG_DIR/cloudflared.log" 2>/dev/null | tail -n 1 || true)"
      if [ -n "$TUNNEL_URL" ]; then
        break
      fi
      sleep 0.5
    done
  fi
fi

echo ""
echo "GOLEM Live Workflow Ready"
echo "  Local Mobile/Desktop URL : http://127.0.0.1:${WEB_PORT}"
if [ -n "$TUNNEL_URL" ]; then
  echo "  Phone HTTPS URL (Tunnel) : $TUNNEL_URL"
elif [ "$TUNNEL" -eq 1 ]; then
  echo "  Phone HTTPS Tunnel       : check $LOG_DIR/cloudflared.log"
fi
echo "  Access Token File        : $TOKEN_FILE (read with: cat \"$TOKEN_FILE\")"
echo "  Shared AI Control File   : $CONTROL_FILE"
echo "Press Ctrl-C to stop all adapters."

wait
