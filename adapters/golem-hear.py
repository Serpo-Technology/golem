#!/usr/bin/env python3
"""Host hearing transducer for a containerized GOLEM brain.

Supports:
  1. Continuous microphone streaming (`--mic`): opens ONE persistent ffmpeg PCM
     stream (`16kHz` mono `s16le`) into a bounded, TTL-pruned RAM ring buffer.
     Keeps macOS CoreAudio open smoothly (steady mic LED, no repeated open/close
     overhead or hung captures), filters silence in memory via RMS, wraps
     audible windows in an in-memory WAV header, and marks stream chunks
     `ephemeral: true` by default (unless `--save-media`) so raw audio never
     piles up on disk while GOLEM's acoustic memories still persist.
  2. Explicit snapshot file ingestion (`--file`): transcodes audio/video to WAV
     and saves the snapshot cleanly.

    python3 adapters/golem-hear.py --file bell.wav
    python3 adapters/golem-hear.py --file clip.mp4 --channel hearing:video
    python3 adapters/golem-hear.py --mic --chunk-sec 2.0 --buffer-mb 4 --min-send-interval 15
"""
import argparse
import base64
from collections import deque
import io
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

SAMPLE_RATE = 16000
SAMPLE_WIDTH = 2
BYTES_PER_SEC = SAMPLE_RATE * SAMPLE_WIDTH


class AmbientGate:
    """Adaptive RMS noise-floor tracker for continuous microphone streams."""

    def __init__(self, threshold=0.015, snr_mult=2.0, floor_alpha=0.15):
        self.threshold = max(0.0, float(threshold))
        self.snr_mult = max(1.0, float(snr_mult))
        self.floor_alpha = min(1.0, max(0.01, float(floor_alpha)))
        self.noise_floor = None

    def effective_threshold(self):
        if self.noise_floor is None:
            return self.threshold
        return max(self.threshold, self.noise_floor * self.snr_mult)

    def should_send(self, rms):
        rms = max(0.0, float(rms))
        if self.noise_floor is None:
            self.noise_floor = rms if rms < self.threshold * self.snr_mult else self.threshold
        gate = self.effective_threshold()
        if rms < gate:
            self.noise_floor = (1.0 - self.floor_alpha) * self.noise_floor + self.floor_alpha * rms
            return False, gate
        self.noise_floor = 0.98 * self.noise_floor + 0.02 * rms
        return True, gate


class BoundedRingBuffer:
    """In-memory ring buffer bounded by both total byte size and item TTL."""

    def __init__(self, max_bytes=4 * 1024 * 1024, ttl_sec=60.0):
        self.max_bytes = max(0, int(max_bytes))
        self.ttl_sec = max(0.0, float(ttl_sec))
        self._items = deque()
        self._total = 0

    def prune(self, now=None):
        now = time.time() if now is None else now
        if self.ttl_sec > 0:
            cutoff = now - self.ttl_sec
            while self._items and self._items[0][0] < cutoff:
                _, raw = self._items.popleft()
                self._total -= len(raw)
        if self.max_bytes > 0:
            while self._items and self._total > self.max_bytes:
                _, raw = self._items.popleft()
                self._total -= len(raw)

    def append(self, data, now=None):
        now = time.time() if now is None else now
        if self.max_bytes > 0 and len(data) > self.max_bytes:
            self.clear()
            return
        self._items.append((now, data))
        self._total += len(data)
        self.prune(now)

    def clear(self):
        self._items.clear()
        self._total = 0

    @property
    def total_bytes(self):
        return self._total

    def __len__(self):
        return len(self._items)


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


def pcm_rms(pcm_bytes):
    count = len(pcm_bytes) // 2
    if count == 0:
        return 0.0
    samples = struct.unpack(f"<{count}h", pcm_bytes[: count * 2])
    mean_sq = sum((s / 32768.0) ** 2 for s in samples) / count
    return math.sqrt(mean_sq)


def wav_rms(path):
    with wave.open(path, "rb") as w:
        n = w.getnframes()
        sw = w.getsampwidth()
        if n == 0 or sw != 2:
            return 0.0
        raw = w.readframes(n)
    return pcm_rms(raw)


def pcm_to_wav_bytes(pcm_bytes, sample_rate=SAMPLE_RATE):
    buf = io.BytesIO()
    with wave.open(buf, "wb") as w:
        w.setnchannels(1)
        w.setsampwidth(SAMPLE_WIDTH)
        w.setframerate(sample_rate)
        w.writeframes(pcm_bytes)
    return buf.getvalue()


def to_wav_bytes(path):
    if path.lower().endswith(".wav"):
        with open(path, "rb") as f:
            return f.read()
    if not shutil.which("ffmpeg"):
        raise RuntimeError("ffmpeg is required to transcode non-WAV audio files")
    with tempfile.TemporaryDirectory(prefix="golem-aud-") as tmp:
        out_path = os.path.join(tmp, "out.wav")
        subprocess.run(
            ["ffmpeg", "-y", "-i", path, "-vn", "-ac", "1", "-ar", str(SAMPLE_RATE),
             "-t", "20", "-f", "wav", out_path],
            stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, check=True,
        )
        with open(out_path, "rb") as f:
            return f.read()


def send_audio(addr, wav_bytes, channel="hearing", ask="", lang="",
               ephemeral=False, max_bytes=2 * 1024 * 1024):
    if max_bytes > 0 and len(wav_bytes) > max_bytes:
        raise ValueError(f"audio payload {len(wav_bytes)} bytes exceeds max {max_bytes}")
    b64 = base64.b64encode(wav_bytes).decode("ascii")
    if ask:
        req = {
            "cmd": "tell",
            "content": ask,
            "lang": lang,
            "ephemeral": ephemeral,
            "frames": [{
                "kind": "audio",
                "channel": channel,
                "mime": "audio/wav",
                "data": b64,
                "ephemeral": ephemeral,
            }],
        }
    else:
        req = {
            "cmd": "hear",
            "channel": channel,
            "lang": lang,
            "mime": "audio/wav",
            "media": b64,
            "ephemeral": ephemeral,
        }
    return send_req(addr, req)


def _read_exact(stream, size):
    chunks = []
    got = 0
    while got < size:
        part = stream.read(size - got)
        if not part:
            return b""
        chunks.append(part)
        got += len(part)
    return b"".join(chunks)


def _mic_ffmpeg_cmd(device):
    sysname = platform.system()
    if sysname == "Darwin":
        return [
            "ffmpeg", "-y", "-v", "error", "-f", "avfoundation",
            "-i", f":{device}", "-ac", "1", "-ar", str(SAMPLE_RATE), "-f", "s16le", "-",
        ]
    return [
        "ffmpeg", "-y", "-v", "error", "-f", "alsa",
        "-i", device or "default", "-ac", "1", "-ar", str(SAMPLE_RATE), "-f", "s16le", "-",
    ]


def run_mic(addr, channel, chunk_sec, threshold, device, lang="", min_send_interval=15.0,
            buffer_mb=4.0, buffer_ttl=60.0, max_bytes=1024 * 1024, buffer_only=True, snr_mult=2.0):
    if not shutil.which("ffmpeg"):
        raise RuntimeError("ffmpeg is required on PATH for continuous microphone capture")
    chunk_bytes = max(SAMPLE_WIDTH * 160, int(chunk_sec * BYTES_PER_SEC))
    chunk_bytes -= chunk_bytes % SAMPLE_WIDTH
    ring = BoundedRingBuffer(max_bytes=int(buffer_mb * 1024 * 1024), ttl_sec=buffer_ttl)
    gate = AmbientGate(threshold=threshold, snr_mult=snr_mult)
    last_sent_at = 0.0
    last_prune_at = time.time()
    print(
        f"golem-hear: continuous mic stream ({chunk_sec}s windows, rms>={threshold}, snr>={snr_mult}x, "
        f"cooldown={min_send_interval}s, ring<={buffer_mb}MB/{buffer_ttl}s, buffer_only={buffer_only}) -> {addr}",
        flush=True,
    )
    while True:
        cmd = _mic_ffmpeg_cmd(device)
        proc = None
        try:
            proc = subprocess.Popen(cmd, stdout=subprocess.PIPE, stderr=subprocess.DEVNULL)
            while True:
                pcm = _read_exact(proc.stdout, chunk_bytes)
                if not pcm:
                    break
                now = time.time()
                ring.append(pcm, now=now)
                if now - last_prune_at >= 10.0:
                    ring.prune(now)
                    last_prune_at = now
                rms = pcm_rms(pcm)
                ok_rms, _ = gate.should_send(rms)
                if not ok_rms:
                    continue
                if last_sent_at > 0 and min_send_interval > 0 and (now - last_sent_at) < min_send_interval:
                    continue
                wav_bytes = pcm_to_wav_bytes(pcm, SAMPLE_RATE)
                if max_bytes > 0 and len(wav_bytes) > max_bytes:
                    continue
                last_sent_at = now
                resp = send_audio(
                    addr, wav_bytes, channel=channel, lang=lang,
                    ephemeral=buffer_only, max_bytes=max_bytes,
                )
                if resp.get("say"):
                    print(f"[mic rms={rms:.3f}] golem> {resp['say']}", flush=True)
        except KeyboardInterrupt:
            return
        except Exception as err:
            print(f"[mic] stream error: {err}", file=sys.stderr, flush=True)
        finally:
            if proc is not None and proc.poll() is None:
                try:
                    proc.terminate()
                    proc.wait(timeout=2)
                except Exception:
                    try:
                        proc.kill()
                    except Exception:
                        pass
            ring.prune()
        time.sleep(2)


def main():
    ap = argparse.ArgumentParser(description="Stream continuous mic audio or send audio snapshots to GOLEM")
    ap.add_argument("--addr", default="127.0.0.1:7788", help="daemon TCP address")
    ap.add_argument("--file", default="", help="audio or video file snapshot to hear (saved)")
    ap.add_argument("--mic", action="store_true", help="continuously stream RMS-gated PCM mic windows")
    ap.add_argument("--channel", default="", help="sensory channel (default: hearing or hearing:mic)")
    ap.add_argument("--chunk-sec", type=float, default=2.0, help="mic analysis window length in seconds")
    ap.add_argument("--threshold", type=float, default=0.015, help="minimum RMS loudness to send window")
    ap.add_argument("--snr-mult", type=float, default=2.0, help="adaptive noise-floor multiplier above ambient RMS")
    ap.add_argument("--min-send-interval", type=float, default=15.0, help="minimum seconds between sent windows")
    ap.add_argument("--buffer-mb", type=float, default=4.0, help="max RAM ring buffer size in MB (default: 4)")
    ap.add_argument("--buffer-ttl", type=float, default=60.0, help="ring buffer window expiry in seconds (default: 60)")
    ap.add_argument("--max-bytes", type=int, default=1024 * 1024, help="max bytes per WAV sent in stream mode")
    ap.add_argument("--buffer-only", dest="buffer_only", action="store_true", default=True,
                    help="keep stream audio in RAM buffer only without writing raw files to GOLEM disk media (default)")
    ap.add_argument("--save-media", dest="buffer_only", action="store_false",
                    help="also persist stream audio clips into GOLEM disk media store")
    ap.add_argument("--device", default="0", help="audio input device index/name")
    ap.add_argument("--ask", default="", help="optional multimodal chat message with --file")
    ap.add_argument("--lang", default="", help="optional language hint")
    args = ap.parse_args()

    if args.file:
        ch = args.channel or "hearing"
        resp = send_audio(
            args.addr, to_wav_bytes(args.file), channel=ch, ask=args.ask,
            lang=args.lang, ephemeral=False, max_bytes=max(args.max_bytes, 8 * 1024 * 1024),
        )
        print(resp.get("say") or json.dumps(resp))
    elif args.mic:
        ch = args.channel or "hearing:mic"
        run_mic(
            args.addr, ch, args.chunk_sec, args.threshold, args.device,
            lang=args.lang, min_send_interval=args.min_send_interval,
            buffer_mb=args.buffer_mb, buffer_ttl=args.buffer_ttl,
            max_bytes=args.max_bytes, buffer_only=args.buffer_only,
            snr_mult=args.snr_mult,
        )
    else:
        ap.error("specify --file <path> or --mic")


if __name__ == "__main__":
    main()
