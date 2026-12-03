#!/usr/bin/env python3
"""Feed the host's senses to a containerized brain. Sample this machine's vital
signs, system log, and frontmost window, and pipe each as an observation over
TCP. The brain in the container cannot see the host, so this adapter is how it
gets the host's senses, the same way golem-listen gives it ears.

The readings and bands mirror the in-binary senses, so the brain sees the same
shapes whether it sensed itself natively or was fed from here. Cross-platform:
load and disk from the standard library, memory / log / window per OS.

    python3 golem-senses.py [--addr 127.0.0.1:7777] [--only vitals,screen,syslog]
"""
import argparse
import json
import os
import platform
import shutil
import socket
import subprocess
import threading
import time


def sign(req):
    """Sign a request through the golem CLI (reads GOLEM_PRIVATE_KEY). Every
    request over the network transport must be signed; GOLEM_BIN points at the
    binary when it is not on PATH."""
    binary = os.environ.get("GOLEM_BIN", "golem")
    out = subprocess.run([binary, "sign"], input=json.dumps(req).encode(),
                         capture_output=True)
    if out.returncode != 0:
        raise OSError(out.stderr.decode().strip() or "golem sign failed")
    return out.stdout.strip()


def observe(addr, channel, text):
    host, port = addr.rsplit(":", 1)
    try:
        with socket.create_connection((host, int(port)), timeout=10) as s:
            s.sendall(sign({"cmd": "observe", "channel": channel, "content": text}) + b"\n")
            s.makefile("rb").readline()
    except OSError as err:
        print("send failed:", err)


def load_band(load1, cpus):
    per = load1 / max(cpus, 1)
    return "cpu load normal" if per < 0.7 else "cpu load elevated" if per < 1.5 else "cpu load high"


def disk_band(free_pct):
    return "disk space normal" if free_pct > 20 else "disk space low" if free_pct > 10 else "disk space critical"


def mem_band():
    sysname = platform.system()
    if sysname == "Linux":
        try:
            info = {}
            for line in open("/proc/meminfo"):
                f = line.split()
                if len(f) >= 2:
                    info[f[0].rstrip(":")] = float(f[1])
            total, avail = info.get("MemTotal"), info.get("MemAvailable")
            if total:
                pct = 100 * avail / total
                return "memory pressure normal" if pct > 20 else "memory pressure warning" if pct > 10 else "memory pressure critical"
        except (OSError, ValueError, ZeroDivisionError):
            pass
    elif sysname == "Darwin":
        try:
            lvl = subprocess.run(["sysctl", "-n", "kern.memorystatus_vm_pressure_level"],
                                 capture_output=True, text=True).stdout.strip()
            return {"1": "memory pressure normal", "2": "memory pressure warning",
                    "4": "memory pressure critical"}.get(lvl, "")
        except OSError:
            pass
    return ""


def vitals_loop(addr):
    last = {}
    cpus = os.cpu_count() or 1
    while True:
        bands = {}
        if hasattr(os, "getloadavg"):
            bands["load"] = load_band(os.getloadavg()[0], cpus)
        total, _, free = shutil.disk_usage("/")
        if total:
            bands["disk"] = disk_band(100 * free / total)
        m = mem_band()
        if m:
            bands["memory"] = m
        for key, band in bands.items():
            if band and last.get(key) != band:
                last[key] = band
                observe(addr, "vitals", band)
        time.sleep(30)


def frontmost():
    sysname = platform.system()
    try:
        if sysname == "Darwin":
            return subprocess.run(["osascript", "-e",
                "tell application \"System Events\" to get name of first application process whose frontmost is true"],
                capture_output=True, text=True).stdout.strip()
        if sysname == "Linux":
            return subprocess.run(["xdotool", "getactivewindow", "getwindowname"],
                capture_output=True, text=True).stdout.strip()
    except OSError:
        return ""
    return ""


def screen_loop(addr, screen_interval=15.0):
    last = ""
    while True:
        name = frontmost()
        if name and name != last:
            last = name
            observe(addr, "screen", "frontmost app " + name)
        time.sleep(screen_interval)


def syslog_cmd():
    sysname = platform.system()
    if sysname == "Darwin":
        return ["log", "stream", "--style", "compact",
                "--predicate", "messageType == error OR messageType == fault"]
    if sysname == "Linux":
        return ["journalctl", "-f", "-n", "0", "-p", "err", "-o", "cat"]
    return None


def should_emit_syslog(line, now, last_sent_at, recent_lines, min_interval=10.0, dedup_window=60.0):
    clean = (line or "").strip()
    if not clean or clean.startswith(("Filtering the log data", "Timestamp")):
        return False, clean
    if min_interval > 0 and last_sent_at > 0 and (now - last_sent_at) < min_interval:
        return False, clean
    # Normalize leading timestamp token when present so identical repeating errors dedup.
    key = clean[:160]
    prev = recent_lines.get(key)
    if prev is not None and (now - prev) < dedup_window:
        return False, clean
    recent_lines[key] = now
    if len(recent_lines) > 256:
        cutoff = now - dedup_window
        for k in [kk for kk, ts in recent_lines.items() if ts < cutoff]:
            del recent_lines[k]
    return True, clean


def syslog_loop(addr, syslog_min_interval=10.0):
    cmd = syslog_cmd()
    if not cmd:
        return
    last_sent_at = 0.0
    recent_lines = {}
    while True:
        proc = None
        try:
            proc = subprocess.Popen(cmd, stdout=subprocess.PIPE, text=True)
            for line in proc.stdout:
                now = time.time()
                ok, clean = should_emit_syslog(
                    line, now, last_sent_at, recent_lines, min_interval=syslog_min_interval,
                )
                if ok:
                    last_sent_at = now
                    observe(addr, "syslog", clean[:240])
        except OSError:
            return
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
        time.sleep(5)


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--addr", default="127.0.0.1:7777", help="brain TCP address")
    ap.add_argument("--only", default="vitals,screen,syslog",
                    help="comma-separated subset of senses to feed")
    ap.add_argument("--screen-interval", type=float, default=15.0,
                    help="seconds between frontmost app checks")
    ap.add_argument("--syslog-min-interval", type=float, default=10.0,
                    help="minimum seconds between sent syslog error lines")
    args = ap.parse_args()
    want = {s.strip() for s in args.only.split(",") if s.strip()}
    threads = []
    if "vitals" in want:
        threads.append(threading.Thread(target=vitals_loop, args=(args.addr,), daemon=True))
    if "screen" in want:
        threads.append(threading.Thread(target=screen_loop, args=(args.addr, args.screen_interval), daemon=True))
    if "syslog" in want:
        threads.append(threading.Thread(target=syslog_loop, args=(args.addr, args.syslog_min_interval), daemon=True))
    for t in threads:
        t.start()
    print("feeding host senses to", args.addr, "::", ", ".join(sorted(want)), flush=True)
    try:
        while True:
            time.sleep(3600)
    except KeyboardInterrupt:
        pass


if __name__ == "__main__":
    main()
