#!/usr/bin/env python3
"""Host vision transducer for a containerized GOLEM brain.

Captures images, camera frames, desktop screens (with deterministic window/app
context), or video files (keyframes + synchronized audio track via ffmpeg) on
the host and sends raw media bytes to the brain's in-engine vision and hearing
pipeline over signed TCP.

No external vision captioner runs here: GOLEM measures colour, shape, texture,
HSV histograms, Sobel edges, multi-region layout, motion trajectories, and
acoustic DSP descriptors inside its own Go engine.

    python3 adapters/golem-vision.py --mode image photo.png
    python3 adapters/golem-vision.py --mode video clip.mp4 --ask "what happened?"
    python3 adapters/golem-vision.py --mode screen --interval 4
    python3 adapters/golem-vision.py --mode camera --interval 2
"""
import argparse
import base64
import hashlib
import json
import mimetypes
import os
import platform
import shutil
import socket
import subprocess
import sys
import tempfile
import time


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


def send_image(addr, path, channel="vision", lang="", ask="", caption=""):
    mime, _ = mimetypes.guess_type(path)
    mime = mime or "image/png"
    data_b64 = b64_file(path)
    if ask:
        req = {
            "cmd": "tell",
            "content": ask,
            "lang": lang,
            "frames": [{"kind": "image", "channel": channel, "mime": mime, "data": data_b64, "caption": caption}],
        }
    else:
        req = {
            "cmd": "see",
            "channel": channel,
            "mime": mime,
            "lang": lang,
            "content": caption,
            "media": data_b64,
        }
    return send_req(addr, req)


def send_video(addr, path, fps=0.5, max_frames=8, lang="", ask=""):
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
                })
        # Extract mono 16kHz WAV audio track if the video carries audio.
        wav_path = os.path.join(tmp, "audio.wav")
        aud = subprocess.run(
            ["ffmpeg", "-y", "-i", path, "-vn", "-ac", "1", "-ar", "16000",
             "-t", "15", "-f", "wav", wav_path],
            stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
        )
        if aud.returncode == 0 and os.path.exists(wav_path) and os.path.getsize(wav_path) > 44:
            frames.append({
                "kind": "audio",
                "channel": "hearing:video",
                "mime": "audio/wav",
                "data": b64_file(wav_path),
            })
        if not frames:
            raise RuntimeError("no frames or audio could be extracted from video")
        if ask:
            req = {"cmd": "tell", "content": ask, "lang": lang, "frames": frames}
        else:
            req = {"cmd": "see", "channel": "vision:video", "lang": lang, "frames": frames}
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
            stdout=subprocess.DEVNULL,
            stderr=subprocess.DEVNULL,
            check=True,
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
            capture_output=True,
            timeout=5,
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


def run_stream(addr, mode, interval, device, lang, once=False,
               change_threshold=16.0, min_send_interval=30.0):
    last_hash = ""
    ref_thumb = b""
    last_sent_at = 0.0
    print(
        f"golem-vision: streaming {mode} every {interval}s "
        f"(change>={change_threshold}, cooldown={min_send_interval}s) -> {addr} (Ctrl-C to stop)",
        flush=True,
    )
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
                        change_threshold=change_threshold,
                        min_send_interval=min_send_interval,
                        once=once,
                    )
                    if send:
                        last_hash = h
                        if thumb:
                            ref_thumb = thumb
                        last_sent_at = now
                        caption = frontmost_context() if mode == "screen" else ""
                        resp = send_image(addr, out_path, channel=f"vision:{mode}", lang=lang, caption=caption)
                        if resp.get("say"):
                            print(f"[{mode}] golem> {resp['say']}", flush=True)
            except KeyboardInterrupt:
                return
            except Exception as err:
                print(f"[{mode}] error: {err}", file=sys.stderr, flush=True)
            if once:
                return
            time.sleep(interval)


def main():
    ap = argparse.ArgumentParser(description="Send image, video, screen, or camera frames to GOLEM")
    ap.add_argument("--addr", default="127.0.0.1:7777", help="daemon TCP address")
    ap.add_argument("--mode", choices=["image", "video", "screen", "camera"], required=True)
    ap.add_argument("path", nargs="?", default="", help="file path for image or video mode")
    ap.add_argument("--lang", default="", help="optional language hint")
    ap.add_argument("--ask", default="", help="optional multimodal chat message accompanying image/video")
    ap.add_argument("--fps", type=float, default=0.5, help="keyframe sample rate for video mode")
    ap.add_argument("--max-frames", type=int, default=8, help="max video keyframes to extract")
    ap.add_argument("--interval", type=float, default=5.0, help="seconds between captures in screen/camera mode")
    ap.add_argument("--change-threshold", type=float, default=-1.0, help="min mean pixel diff (0-255) to send frame (default: 16 camera, 6 screen)")
    ap.add_argument("--min-send-interval", type=float, default=30.0, help="minimum seconds between sent frames in screen/camera mode")
    ap.add_argument("--device", default="0", help="camera device index/path")
    ap.add_argument("--once", action="store_true", help="capture and send a single screen/camera frame then exit")
    args = ap.parse_args()

    threshold = args.change_threshold
    if threshold < 0:
        threshold = 6.0 if args.mode == "screen" else 16.0

    if args.mode == "image":
        if not args.path:
            ap.error("image mode requires a file path")
        resp = send_image(args.addr, args.path, lang=args.lang, ask=args.ask)
        print(resp.get("say") or json.dumps(resp))
    elif args.mode == "video":
        if not args.path:
            ap.error("video mode requires a file path")
        resp = send_video(args.addr, args.path, fps=args.fps, max_frames=args.max_frames,
                          lang=args.lang, ask=args.ask)
        print(resp.get("say") or json.dumps(resp))
    else:
        run_stream(
            args.addr, args.mode, args.interval, args.device, args.lang,
            once=args.once, change_threshold=threshold, min_send_interval=args.min_send_interval,
        )


if __name__ == "__main__":
    main()
