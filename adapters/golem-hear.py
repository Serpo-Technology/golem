#!/usr/bin/env python3
"""Host hearing transducer for a containerized GOLEM brain.

Streams audio files, video audio tracks, or RMS-gated microphone chunks as
16kHz mono PCM WAV bytes to GOLEM's in-engine classical DSP hearing pipeline
over signed TCP. Silence stays off the wire; audible events arrive on `hear`.

    python3 adapters/golem-hear.py --file bell.wav
    python3 adapters/golem-hear.py --file clip.mp4 --channel hearing:video
    python3 adapters/golem-hear.py --mic --chunk-sec 2.0
"""
import argparse
import base64
import json
import math
import os
import platform
import shutil
import socket
import struct
import subprocess
import sys
import tempfile
import time
import wave


def sign(req):
    binary = os.environ.get("GOLEM_BIN", "golem")
    out = subprocess.run([binary, "sign"], input=json.dumps(req).encode(),
                         capture_output=True)
    if out.returncode != 0:
        raise OSError(out.stderr.decode().strip() or "golem sign failed")
    return out.stdout.strip()


def send_req(addr, req):
    host, port = addr.rsplit(":", 1)
    payload = sign(req) + b"\n"
    with socket.create_connection((host, int(port)), timeout=30) as s:
        s.sendall(payload)
        line = s.makefile("rb").readline()
    if not line:
        return {"ok": False, "error": "empty reply"}
    return json.loads(line.decode("utf-8", errors="replace"))


def wav_rms(path):
    with wave.open(path, "rb") as w:
        n = w.getnframes()
        sw = w.getsampwidth()
        if n == 0 or sw != 2:
            return 0.0
        raw = w.readframes(n)
    count = len(raw) // 2
    if count == 0:
        return 0.0
    samples = struct.unpack(f"<{count}h", raw)
    mean_sq = sum((s / 32768.0) ** 2 for s in samples) / count
    return math.sqrt(mean_sq)


def to_wav_bytes(path):
    if path.lower().endswith(".wav"):
        with open(path, "rb") as f:
            return f.read()
    if not shutil.which("ffmpeg"):
        raise RuntimeError("ffmpeg is required to transcode non-WAV audio files")
    with tempfile.TemporaryDirectory(prefix="golem-aud-") as tmp:
        out_path = os.path.join(tmp, "out.wav")
        subprocess.run(
            ["ffmpeg", "-y", "-i", path, "-vn", "-ac", "1", "-ar", "16000",
             "-t", "20", "-f", "wav", out_path],
            stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, check=True,
        )
        with open(out_path, "rb") as f:
            return f.read()


def send_audio(addr, wav_bytes, channel="hearing", ask="", lang=""):
    b64 = base64.b64encode(wav_bytes).decode("ascii")
    if ask:
        req = {
            "cmd": "tell",
            "content": ask,
            "lang": lang,
            "frames": [{"kind": "audio", "channel": channel, "mime": "audio/wav", "data": b64}],
        }
    else:
        req = {"cmd": "hear", "channel": channel, "lang": lang, "mime": "audio/wav", "media": b64}
    return send_req(addr, req)


def run_mic(addr, channel, chunk_sec, threshold, device, lang="", min_send_interval=15.0, pause_sec=5.0):
    if not shutil.which("ffmpeg"):
        raise RuntimeError("ffmpeg is required on PATH for microphone capture")
    sysname = platform.system()
    last_sent_at = 0.0
    print(f"golem-hear: listening on mic ({chunk_sec}s chunks, pause={pause_sec}s, rms>={threshold}, cooldown={min_send_interval}s) -> {addr} (Ctrl-C to stop)", flush=True)
    with tempfile.TemporaryDirectory(prefix="golem-mic-") as tmp:
        wav_path = os.path.join(tmp, "chunk.wav")
        while True:
            try:
                if sysname == "Darwin":
                    cmd = ["ffmpeg", "-y", "-f", "avfoundation", "-i", f":{device}",
                           "-t", str(chunk_sec), "-ac", "1", "-ar", "16000", "-f", "wav", wav_path]
                else:
                    cmd = ["ffmpeg", "-y", "-f", "alsa", "-i", device or "default",
                           "-t", str(chunk_sec), "-ac", "1", "-ar", "16000", "-f", "wav", wav_path]
                res = subprocess.run(
                    cmd,
                    stdout=subprocess.DEVNULL,
                    stderr=subprocess.DEVNULL,
                    timeout=chunk_sec + 6.0,
                )
                if res.returncode == 0 and os.path.exists(wav_path):
                    rms = wav_rms(wav_path)
                    now = time.time()
                    if rms >= threshold and not (last_sent_at > 0 and min_send_interval > 0 and (now - last_sent_at) < min_send_interval):
                        last_sent_at = now
                        with open(wav_path, "rb") as fh:
                            wav_data = fh.read()
                        resp = send_audio(addr, wav_data, channel=channel, lang=lang)
                        if resp.get("say"):
                            print(f"[mic rms={rms:.3f}] golem> {resp['say']}", flush=True)
            except KeyboardInterrupt:
                return
            except subprocess.TimeoutExpired:
                print("[mic] ffmpeg capture timed out; retrying after pause", file=sys.stderr, flush=True)
            except Exception as err:
                print(f"[mic] error: {err}", file=sys.stderr, flush=True)
            if pause_sec > 0:
                time.sleep(pause_sec)


def main():
    ap = argparse.ArgumentParser(description="Send audio files or live mic clips to GOLEM's hearing sense")
    ap.add_argument("--addr", default="127.0.0.1:7777", help="daemon TCP address")
    ap.add_argument("--file", default="", help="audio or video file to hear")
    ap.add_argument("--mic", action="store_true", help="continuously stream RMS-gated mic chunks")
    ap.add_argument("--channel", default="", help="sensory channel (default: hearing or hearing:mic)")
    ap.add_argument("--chunk-sec", type=float, default=2.0, help="mic capture chunk length in seconds")
    ap.add_argument("--pause", type=float, default=5.0, help="seconds to sleep between mic capture chunks")
    ap.add_argument("--threshold", type=float, default=0.015, help="minimum RMS loudness to send mic chunk")
    ap.add_argument("--min-send-interval", type=float, default=15.0, help="minimum seconds between sent mic chunks")
    ap.add_argument("--device", default="0", help="audio input device index/name")
    ap.add_argument("--ask", default="", help="optional multimodal chat message with --file")
    ap.add_argument("--lang", default="", help="optional language hint")
    args = ap.parse_args()

    if args.file:
        ch = args.channel or "hearing"
        resp = send_audio(args.addr, to_wav_bytes(args.file), channel=ch, ask=args.ask, lang=args.lang)
        print(resp.get("say") or json.dumps(resp))
    elif args.mic:
        ch = args.channel or "hearing:mic"
        run_mic(args.addr, ch, args.chunk_sec, args.threshold, args.device,
                lang=args.lang, min_send_interval=args.min_send_interval, pause_sec=args.pause)
    else:
        ap.error("specify --file <path> or --mic")


if __name__ == "__main__":
    main()
