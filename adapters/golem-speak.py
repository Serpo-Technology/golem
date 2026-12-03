#!/usr/bin/env python3
"""Voice what GOLEM says. Subscribe to the brain's event stream over TCP and
render each "say" event through whatever the host speaks with.

Reconnects automatically across laptop sleep or brain restarts, and watches
`--control-file` so the phone/web UI can mute the host speaker or terminate an
in-progress utterance immediately (`host_speak_muted`, `stop_speak_seq`).

    python3 golem-speak.py [--addr 127.0.0.1:7788] [--cmd "espeak"] [--control-file ~/.golem/peer-control.json]
"""
import argparse
import json
import os
import select
import shutil
import socket
import subprocess
import sys
import time


def detect_tts():
    for cmd in (["say"], ["espeak"], ["spd-say", "-w"], ["festival", "--tts"]):
        if shutil.which(cmd[0]):
            return cmd
    return None


def sign(req):
    binary = os.environ.get("GOLEM_BIN", "golem")
    out = subprocess.run([binary, "sign"], input=json.dumps(req).encode(), capture_output=True)
    if out.returncode != 0:
        raise OSError(out.stderr.decode().strip() or "golem sign failed")
    return out.stdout.strip()


def read_voice_control(control_file):
    if not control_file or not os.path.exists(control_file):
        return False, 0
    try:
        with open(control_file, "r", encoding="utf-8") as f:
            raw = json.load(f)
        if isinstance(raw, dict):
            return bool(raw.get("host_speak_muted", False)), int(raw.get("stop_speak_seq") or 0)
    except (OSError, json.JSONDecodeError, ValueError):
        pass
    return False, 0


def speak_utterance(tts, text, control_file="", last_stop_seq=0, popen_fn=subprocess.Popen):
    muted, stop_seq = read_voice_control(control_file)
    if muted:
        return max(last_stop_seq, stop_seq), True
    last_stop_seq = max(last_stop_seq, stop_seq)
    proc = popen_fn(tts + [text])
    stopped = False
    while proc.poll() is None:
        muted, stop_seq = read_voice_control(control_file)
        if muted or stop_seq > last_stop_seq:
            last_stop_seq = max(last_stop_seq, stop_seq)
            try:
                proc.terminate()
                proc.wait(timeout=1.5)
            except Exception:
                try:
                    proc.kill()
                except Exception:
                    pass
            stopped = True
            break
        time.sleep(0.15)
    return last_stop_seq, stopped


def is_audible_speech(ev):
    ch = (ev.get("channel") or "").strip().lower()
    if ch in ("thought", "percept") or ch.startswith(("vision:", "hearing:")):
        return False
    tpl = (ev.get("tpl") or "").strip()
    if not tpl or tpl.lower().startswith("i was thinking:"):
        return False
    return True


def should_skip_repeat(last_spoken, text, now, repeat_cooldown):
    if repeat_cooldown <= 0:
        return False
    prev = last_spoken.get(text)
    if prev is not None and (now - prev) < repeat_cooldown:
        return True
    last_spoken[text] = now
    return False


def run(addr, tts, control_file="", max_events=0, repeat_cooldown=45.0):
    host, port = addr.rsplit(":", 1)
    _, last_stop_seq = read_voice_control(control_file)
    last_spoken = {}
    spoken = 0
    while True:
        try:
            signed_subscribe = sign({"cmd": "subscribe"}) + b"\n"
            with socket.create_connection((host, int(port)), timeout=20) as sock:
                sock.settimeout(None)
                sock.sendall(signed_subscribe)
                buf = bytearray()
                while True:
                    ready, _, _ = select.select([sock], [], [], 0.5)
                    if not ready:
                        continue
                    chunk = sock.recv(4096)
                    if not chunk:
                        break
                    buf.extend(chunk)
                    while b"\n" in buf:
                        idx = buf.index(b"\n")
                        raw = bytes(buf[:idx])
                        del buf[:idx + 1]
                        try:
                            ev = json.loads(raw.decode("utf-8", errors="replace"))
                        except json.JSONDecodeError:
                            continue
                        if ev.get("error"):
                            raise RuntimeError(ev["error"])
                        if ev.get("ev") == "say" and ev.get("tpl"):
                            text = ev["tpl"]
                            if not is_audible_speech(ev):
                                ch = (ev.get("channel") or "thought").strip()
                                print(f"say [{ch}]:", text, flush=True)
                                continue
                            muted, cur_seq = read_voice_control(control_file)
                            last_stop_seq = max(last_stop_seq, cur_seq)
                            if muted:
                                print("say [muted]:", text, flush=True)
                            elif should_skip_repeat(last_spoken, text, time.time(), repeat_cooldown):
                                print("say [dedup]:", text, flush=True)
                            else:
                                print("say:", text, flush=True)
                                last_stop_seq, _ = speak_utterance(tts, text, control_file, last_stop_seq)
                            spoken += 1
                            if max_events > 0 and spoken >= max_events:
                                return
            time.sleep(1)
        except KeyboardInterrupt:
            return
        except Exception as err:
            print(f"[speak] reconnecting after error: {err}", file=sys.stderr, flush=True)
            time.sleep(3)


def main():
    ap = argparse.ArgumentParser(description="Host voice speaker adapter for GOLEM")
    ap.add_argument("--addr", default="127.0.0.1:7788", help="brain TCP address")
    ap.add_argument("--cmd", default="", help="text-to-speech command; auto-detected when empty")
    ap.add_argument("--control-file", default="", help="shared control JSON path for mute/stop signals")
    ap.add_argument("--repeat-cooldown", type=float, default=45.0, help="seconds before repeating the identical utterance aloud")
    args = ap.parse_args()

    tts = args.cmd.split() if args.cmd else detect_tts()
    if not tts:
        sys.exit("no text-to-speech command found; install one or pass --cmd")

    run(args.addr, tts, control_file=args.control_file, repeat_cooldown=args.repeat_cooldown)


if __name__ == "__main__":
    main()
