#!/usr/bin/env python3
"""Host vision transducer for a containerized GOLEM brain.

Supports two ways of seeing:
  1. Continuous sensory streams (`--mode camera` / `--mode screen`): opens ONE
     persistent ffmpeg pipe reading raw RGB frames into a bounded, TTL-pruned
     RAM ring buffer. Keeps hardware sensors open (steady privacy LED, stable
     exposure, zero disk temp files), drops static/dark frames locally, and
     marks sent frames `ephemeral: true` (unless `--save-media`) so GOLEM keeps
     its memories and features without piling up raw media files on disk.
  2. Explicit snapshots (`--mode image`, `--mode video`, or `--once`): sends the
     captured image/keyframes as persisted snapshots.

    python3 adapters/golem-vision.py --mode image photo.png
    python3 adapters/golem-vision.py --mode video clip.mp4 --ask "what happened?"
    python3 adapters/golem-vision.py --mode camera --fps 1 --change-threshold 16 --buffer-mb 8
    python3 adapters/golem-vision.py --mode screen --fps 0.5 --change-threshold 6 --buffer-mb 8
"""
import argparse
import base64
from collections import deque
import hashlib
import json
import mimetypes
import os
import platform
import re
import shutil
import socket
import struct
import subprocess
import sys
import tempfile
import time
import zlib

STREAM_W = 320
STREAM_H = 180
FRAME_BYTES = STREAM_W * STREAM_H * 3


class BoundedRingBuffer:
    """In-memory ring buffer bounded by both total byte size and item TTL."""

    def __init__(self, max_bytes=8 * 1024 * 1024, ttl_sec=60.0):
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


def b64_file(path):
    with open(path, "rb") as f:
        return base64.b64encode(f.read()).decode("ascii")


def frontmost_context():
    sysname = platform.system()
    try:
        if sysname == "Darwin":
            script = (
                'tell application "System Events"\n'
                '  set p to first application process whose frontmost is true\n'
                '  set aname to name of p\n'
                '  set wtitle to ""\n'
                '  try\n'
                '    set wtitle to name of front window of p\n'
                '  end try\n'
                '  return aname & " | " & wtitle\n'
                'end tell'
            )
            out = subprocess.run(["osascript", "-e", script], capture_output=True, text=True, timeout=3)
            return out.stdout.strip(" |\n")
        if sysname == "Linux" and shutil.which("xdotool"):
            out = subprocess.run(["xdotool", "getactivewindow", "getwindowname"],
                                 capture_output=True, text=True, timeout=3)
            return out.stdout.strip()
    except (OSError, subprocess.SubprocessError):
        return ""
    return ""


def _png_chunk(tag, payload):
    return (
        struct.pack(">I", len(payload))
        + tag
        + payload
        + struct.pack(">I", zlib.crc32(tag + payload) & 0xFFFFFFFF)
    )


def encode_rgb_png(width, height, rgb):
    """Encode raw rgb24 pixels into a valid PNG in memory using stdlib zlib."""
    stride = width * 3
    if len(rgb) < stride * height:
        raise ValueError(f"rgb buffer too small: {len(rgb)} < {stride * height}")
    rows = bytearray((stride + 1) * height)
    for y in range(height):
        src_off = y * stride
        dst_off = y * (stride + 1)
        rows[dst_off] = 0
        rows[dst_off + 1 : dst_off + 1 + stride] = rgb[src_off : src_off + stride]
    ihdr = struct.pack(">IIBBBBB", width, height, 8, 2, 0, 0, 0)
    idat = zlib.compress(bytes(rows), level=6)
    return (
        b"\x89PNG\r\n\x1a\n"
        + _png_chunk(b"IHDR", ihdr)
        + _png_chunk(b"IDAT", idat)
        + _png_chunk(b"IEND", b"")
    )


def send_image_bytes(addr, data_bytes, mime="image/png", channel="vision", lang="",
                     ask="", caption="", ephemeral=False, max_bytes=2 * 1024 * 1024):
    if max_bytes > 0 and len(data_bytes) > max_bytes:
        raise ValueError(f"image payload {len(data_bytes)} bytes exceeds max {max_bytes}")
    data_b64 = base64.b64encode(data_bytes).decode("ascii")
    if ask:
        req = {
            "cmd": "tell",
            "content": ask,
            "lang": lang,
            "ephemeral": ephemeral,
            "frames": [{
                "kind": "image",
                "channel": channel,
                "mime": mime,
                "data": data_b64,
                "caption": caption,
                "ephemeral": ephemeral,
            }],
        }
    else:
        req = {
            "cmd": "see",
            "channel": channel,
            "mime": mime,
            "lang": lang,
            "content": caption,
            "media": data_b64,
            "ephemeral": ephemeral,
        }
    return send_req(addr, req)


def send_image(addr, path, channel="vision", lang="", ask="", caption="",
               ephemeral=False, max_bytes=8 * 1024 * 1024):
    mime, _ = mimetypes.guess_type(path)
    mime = mime or "image/png"
    with open(path, "rb") as f:
        raw = f.read()
    return send_image_bytes(
        addr, raw, mime=mime, channel=channel, lang=lang,
        ask=ask, caption=caption, ephemeral=ephemeral, max_bytes=max_bytes,
    )


def send_video(addr, path, fps=0.5, max_frames=8, lang="", ask="", ephemeral=False):
    if not shutil.which("ffmpeg"):
        raise RuntimeError("ffmpeg is required on PATH to extract video keyframes and audio")
    with tempfile.TemporaryDirectory(prefix="golem-vid-") as tmp:
        pattern = os.path.join(tmp, "frame_%03d.png")
        subprocess.run(
            ["ffmpeg", "-y", "-i", path, "-vf", f"fps={fps},scale=320:-1",
             "-frames:v", str(max_frames), pattern],
            stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, check=True,
        )
        frames = []
        for fn in sorted(os.listdir(tmp)):
            if fn.endswith(".png"):
                frames.append({
                    "kind": "image",
                    "channel": "vision:video",
                    "mime": "image/png",
                    "data": b64_file(os.path.join(tmp, fn)),
                    "ephemeral": ephemeral,
                })
        wav_path = os.path.join(tmp, "audio.wav")
        aud = subprocess.run(
            ["ffmpeg", "-y", "-i", path, "-vn", "-ac", "1", "-ar", "16000",
             "-t", "20", "-f", "wav", wav_path],
            stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
        )
        if aud.returncode == 0 and os.path.exists(wav_path) and os.path.getsize(wav_path) > 44:
            frames.append({
                "kind": "audio",
                "channel": "hearing:video",
                "mime": "audio/wav",
                "data": b64_file(wav_path),
                "ephemeral": ephemeral,
            })
        if not frames:
            raise RuntimeError("no frames or audio could be extracted from video")
        if ask:
            req = {"cmd": "tell", "content": ask, "lang": lang, "ephemeral": ephemeral, "frames": frames}
        else:
            req = {"cmd": "see", "channel": "vision:video", "lang": lang, "ephemeral": ephemeral, "frames": frames}
        return send_req(addr, req)


def capture_screen_png(out_path):
    sysname = platform.system()
    if sysname == "Darwin":
        subprocess.run(["screencapture", "-x", "-t", "png", out_path], check=True)
        if shutil.which("sips"):
            subprocess.run(["sips", "-Z", "320", out_path],
                           stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
        return True
    if sysname == "Linux" and shutil.which("scrot"):
        subprocess.run(["scrot", "-o", out_path], check=True)
        return True
    return False


def capture_camera_png(out_path, device="0"):
    sysname = platform.system()
    if sysname == "Darwin" and shutil.which("imagesnap"):
        subprocess.run(
            ["imagesnap", "-q", "-w", "1.0", out_path],
            stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, check=True,
        )
        if shutil.which("sips"):
            subprocess.run(["sips", "-Z", "320", out_path],
                           stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
        return True
    if shutil.which("ffmpeg"):
        if sysname == "Darwin":
            cmd = ["ffmpeg", "-y", "-f", "avfoundation", "-framerate", "30",
                   "-i", f"{device}:none", "-frames:v", "1", "-vf", "scale=320:-1", out_path]
        else:
            dev = device if device.startswith("/") else f"/dev/video{device}"
            cmd = ["ffmpeg", "-y", "-f", "v4l2", "-i", dev,
                   "-frames:v", "1", "-vf", "scale=320:-1", out_path]
        res = subprocess.run(cmd, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
        return res.returncode == 0 and os.path.exists(out_path)
    return False


def frame_gray_thumb(path):
    if not shutil.which("ffmpeg"):
        return b""
    try:
        res = subprocess.run(
            ["ffmpeg", "-y", "-v", "error", "-i", path,
             "-vf", "scale=32:24,format=gray", "-f", "rawvideo", "-"],
            capture_output=True, timeout=5,
        )
        if res.returncode == 0 and res.stdout:
            return res.stdout
    except (OSError, subprocess.SubprocessError):
        pass
    return b""


def frame_mean_luma(thumb):
    if not thumb:
        return 255.0
    return sum(thumb) / len(thumb)


def frame_mad(a, b):
    if not a or not b or len(a) != len(b):
        return 255.0
    return sum(abs(x - y) for x, y in zip(a, b)) / len(a)


def rgb_mean_luma(rgb, step=96):
    if not rgb:
        return 255.0
    mv = memoryview(rgb)
    sample = mv[::max(3, step)]
    return sum(sample) / max(1, len(sample))


def rgb_mad(a, b, step=48):
    if not a or not b or len(a) != len(b):
        return 255.0
    ma = memoryview(a)[::max(1, step)]
    mb = memoryview(b)[::max(1, step)]
    return sum(abs(x - y) for x, y in zip(ma, mb)) / max(1, len(ma))


def should_send_frame(mode, raw, thumb, last_hash, ref_thumb, last_sent_at, now,
                      change_threshold=16.0, min_send_interval=30.0, once=False):
    if mode == "camera" and thumb and frame_mean_luma(thumb) < 8.0:
        return False, "dark", last_hash
    cur_hash = hashlib.sha256(raw).hexdigest()
    if cur_hash == last_hash:
        return False, "identical", cur_hash
    if ref_thumb and thumb and change_threshold > 0 and frame_mad(ref_thumb, thumb) < change_threshold:
        return False, "static", cur_hash
    if not once and last_sent_at > 0 and min_send_interval > 0 and (now - last_sent_at) < min_send_interval:
        return False, "cooldown", cur_hash
    return True, "changed", cur_hash


def should_send_rgb_frame(mode, rgb, ref_rgb, last_sent_at, now,
                          change_threshold=16.0, min_send_interval=30.0, once=False):
    if mode == "camera" and rgb and rgb_mean_luma(rgb) < 8.0:
        return False, "dark"
    if ref_rgb and change_threshold > 0 and rgb_mad(ref_rgb, rgb) < change_threshold:
        return False, "static"
    if not once and last_sent_at > 0 and min_send_interval > 0 and (now - last_sent_at) < min_send_interval:
        return False, "cooldown"
    return True, "changed"


def detect_macos_screen_device():
    try:
        res = subprocess.run(
            ["ffmpeg", "-f", "avfoundation", "-list_devices", "true", "-i", ""],
            capture_output=True, text=True, timeout=5,
        )
        txt = (res.stdout or "") + "\n" + (res.stderr or "")
        for line in txt.splitlines():
            m = re.search(r"\[(\d+)\]\s+Capture screen", line)
            if m:
                return m.group(1)
    except (OSError, subprocess.SubprocessError):
        pass
    return ""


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


def _stream_ffmpeg_cmd(mode, device, stream_fps):
    sysname = platform.system()
    vf = f"fps={stream_fps},scale={STREAM_W}:{STREAM_H}:force_original_aspect_ratio=disable"
    if sysname == "Darwin":
        if mode == "screen":
            src_dev = detect_macos_screen_device() or "1"
            return [
                "ffmpeg", "-y", "-v", "error", "-f", "avfoundation",
                "-framerate", "5", "-i", f"{src_dev}:none",
                "-vf", vf, "-pix_fmt", "rgb24", "-f", "rawvideo", "-",
            ]
        return [
            "ffmpeg", "-y", "-v", "error", "-f", "avfoundation",
            "-framerate", "30", "-pixel_format", "uyvy422", "-i", f"{device}:none",
            "-vf", vf, "-pix_fmt", "rgb24", "-f", "rawvideo", "-",
        ]
    if mode == "screen":
        return [
            "ffmpeg", "-y", "-v", "error", "-f", "x11grab",
            "-framerate", str(stream_fps), "-i", os.environ.get("DISPLAY", ":0.0"),
            "-vf", f"scale={STREAM_W}:{STREAM_H}", "-pix_fmt", "rgb24", "-f", "rawvideo", "-",
        ]
    dev = device if device.startswith("/") else f"/dev/video{device}"
    return [
        "ffmpeg", "-y", "-v", "error", "-f", "v4l2",
        "-framerate", "15", "-i", dev,
        "-vf", vf, "-pix_fmt", "rgb24", "-f", "rawvideo", "-",
    ]


def run_once_snapshot(addr, mode, device, lang, max_bytes=4 * 1024 * 1024):
    with tempfile.TemporaryDirectory(prefix="golem-vis-") as tmp:
        out_path = os.path.join(tmp, "frame.png")
        ok = capture_screen_png(out_path) if mode == "screen" else capture_camera_png(out_path, device)
        if not ok or not os.path.exists(out_path):
            raise RuntimeError(f"failed to capture single {mode} snapshot")
        caption = frontmost_context() if mode == "screen" else ""
        resp = send_image(
            addr, out_path, channel=f"vision:{mode}", lang=lang,
            caption=caption, ephemeral=False, max_bytes=max_bytes,
        )
        if resp.get("say"):
            print(f"[{mode}] golem> {resp['say']}", flush=True)


def run_snapshot_poll(addr, mode, interval, device, lang, change_threshold=6.0,
                      min_send_interval=30.0, buffer_only=True, max_bytes=2 * 1024 * 1024):
    last_hash = ""
    ref_thumb = b""
    last_sent_at = 0.0
    print(f"golem-vision: polling {mode} every {interval}s -> {addr} (Ctrl-C to stop)", flush=True)
    with tempfile.TemporaryDirectory(prefix="golem-vis-") as tmp:
        out_path = os.path.join(tmp, "frame.png")
        while True:
            try:
                ok = capture_screen_png(out_path) if mode == "screen" else capture_camera_png(out_path, device)
                if ok and os.path.exists(out_path):
                    with open(out_path, "rb") as fh:
                        raw = fh.read()
                    thumb = frame_gray_thumb(out_path)
                    now = time.time()
                    send, _, h = should_send_frame(
                        mode, raw, thumb, last_hash, ref_thumb, last_sent_at, now,
                        change_threshold=change_threshold, min_send_interval=min_send_interval,
                    )
                    if send:
                        last_hash = h
                        if thumb:
                            ref_thumb = thumb
                        last_sent_at = now
                        caption = frontmost_context() if mode == "screen" else ""
                        resp = send_image_bytes(
                            addr, raw, mime="image/png", channel=f"vision:{mode}", lang=lang,
                            caption=caption, ephemeral=buffer_only, max_bytes=max_bytes,
                        )
                        if resp.get("say"):
                            print(f"[{mode}] golem> {resp['say']}", flush=True)
            except KeyboardInterrupt:
                return
            except Exception as err:
                print(f"[{mode}] error: {err}", file=sys.stderr, flush=True)
            time.sleep(interval)


def run_continuous_stream(addr, mode, stream_fps, device, lang, change_threshold=16.0,
                          min_send_interval=30.0, buffer_mb=8.0, buffer_ttl=60.0,
                          max_bytes=2 * 1024 * 1024, buffer_only=True):
    ring = BoundedRingBuffer(max_bytes=int(buffer_mb * 1024 * 1024), ttl_sec=buffer_ttl)
    ref_rgb = b""
    last_sent_at = 0.0
    last_prune_at = time.time()
    print(
        f"golem-vision: continuous {mode} stream {STREAM_W}x{STREAM_H} @ {stream_fps}fps "
        f"(change>={change_threshold}, cooldown={min_send_interval}s, "
        f"ring<={buffer_mb}MB/{buffer_ttl}s, buffer_only={buffer_only}) -> {addr}",
        flush=True,
    )
    failures = 0
    while True:
        cmd = _stream_ffmpeg_cmd(mode, device, stream_fps)
        proc = None
        got_any_frame = False
        try:
            proc = subprocess.Popen(cmd, stdout=subprocess.PIPE, stderr=subprocess.DEVNULL)
            while True:
                rgb = _read_exact(proc.stdout, FRAME_BYTES)
                if not rgb:
                    break
                got_any_frame = True
                failures = 0
                now = time.time()
                ring.append(rgb, now=now)
                if now - last_prune_at >= 10.0:
                    ring.prune(now)
                    last_prune_at = now
                send, _ = should_send_rgb_frame(
                    mode, rgb, ref_rgb, last_sent_at, now,
                    change_threshold=change_threshold, min_send_interval=min_send_interval,
                )
                if send:
                    png_bytes = encode_rgb_png(STREAM_W, STREAM_H, rgb)
                    if max_bytes > 0 and len(png_bytes) > max_bytes:
                        continue
                    ref_rgb = rgb
                    last_sent_at = now
                    caption = frontmost_context() if mode == "screen" else ""
                    resp = send_image_bytes(
                        addr, png_bytes, mime="image/png", channel=f"vision:{mode}", lang=lang,
                        caption=caption, ephemeral=buffer_only, max_bytes=max_bytes,
                    )
                    if resp.get("say"):
                        print(f"[{mode}] golem> {resp['say']}", flush=True)
        except KeyboardInterrupt:
            return
        except Exception as err:
            print(f"[{mode}] stream error: {err}", file=sys.stderr, flush=True)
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
        if not got_any_frame:
            failures += 1
            if mode == "screen" and failures >= 2:
                print("[screen] ffmpeg continuous capture unavailable; falling back to snapshot poll", flush=True)
                run_snapshot_poll(
                    addr, mode, max(4.0, 1.0 / max(stream_fps, 0.1)), device, lang,
                    change_threshold=change_threshold, min_send_interval=min_send_interval,
                    buffer_only=buffer_only, max_bytes=max_bytes,
                )
                return
        time.sleep(2)


def main():
    ap = argparse.ArgumentParser(description="Stream camera/screen or send snapshots to GOLEM")
    ap.add_argument("--addr", default="127.0.0.1:7788", help="daemon TCP address")
    ap.add_argument("--mode", choices=["image", "video", "screen", "camera"], required=True)
    ap.add_argument("path", nargs="?", default="", help="file path for image or video mode")
    ap.add_argument("--lang", default="", help="optional language hint")
    ap.add_argument("--ask", default="", help="optional multimodal chat message accompanying image/video")
    ap.add_argument("--fps", type=float, default=-1.0, help="sample rate in frames/sec (default: 1.0 camera, 0.5 screen/video)")
    ap.add_argument("--max-frames", type=int, default=8, help="max video keyframes to extract")
    ap.add_argument("--interval", type=float, default=0.0, help="legacy poll interval (used for fallback poll only)")
    ap.add_argument("--change-threshold", type=float, default=-1.0, help="min mean pixel diff (0-255) to emit frame (default: 16 camera, 6 screen)")
    ap.add_argument("--min-send-interval", type=float, default=30.0, help="minimum seconds between frames sent to brain")
    ap.add_argument("--buffer-mb", type=float, default=8.0, help="max RAM ring buffer size in MB (default: 8)")
    ap.add_argument("--buffer-ttl", type=float, default=60.0, help="ring buffer frame expiry in seconds (default: 60)")
    ap.add_argument("--max-bytes", type=int, default=2 * 1024 * 1024, help="max bytes per encoded image sent to brain")
    ap.add_argument("--buffer-only", dest="buffer_only", action="store_true", default=True,
                    help="keep stream frames in RAM buffer only without writing raw images to GOLEM disk media (default)")
    ap.add_argument("--save-media", dest="buffer_only", action="store_false",
                    help="also persist stream frames into GOLEM disk media store")
    ap.add_argument("--device", default="0", help="camera device index/path")
    ap.add_argument("--once", action="store_true", help="capture and send a single snapshot (saved) then exit")
    args = ap.parse_args()

    threshold = args.change_threshold
    if threshold < 0:
        threshold = 6.0 if args.mode == "screen" else 16.0
    stream_fps = args.fps
    if stream_fps <= 0:
        stream_fps = 1.0 if args.mode == "camera" else 0.5

    if args.mode == "image":
        if not args.path:
            ap.error("image mode requires a file path")
        resp = send_image(args.addr, args.path, lang=args.lang, ask=args.ask,
                          ephemeral=False, max_bytes=max(args.max_bytes, 8 * 1024 * 1024))
        print(resp.get("say") or json.dumps(resp))
    elif args.mode == "video":
        if not args.path:
            ap.error("video mode requires a file path")
        resp = send_video(args.addr, args.path, fps=stream_fps, max_frames=args.max_frames,
                          lang=args.lang, ask=args.ask, ephemeral=False)
        print(resp.get("say") or json.dumps(resp))
    elif args.once:
        run_once_snapshot(args.addr, args.mode, args.device, args.lang, max_bytes=max(args.max_bytes, 4 * 1024 * 1024))
    else:
        if args.interval > 0 and args.fps <= 0:
            stream_fps = min(1.0, max(0.1, 1.0 / args.interval))
        run_continuous_stream(
            args.addr, args.mode, stream_fps, args.device, args.lang,
            change_threshold=threshold, min_send_interval=args.min_send_interval,
            buffer_mb=args.buffer_mb, buffer_ttl=args.buffer_ttl,
            max_bytes=args.max_bytes, buffer_only=args.buffer_only,
        )


if __name__ == "__main__":
    main()
