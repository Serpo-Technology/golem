#!/usr/bin/env python3
"""Headless signed external peer/teacher bridge for GOLEM.

Subscribes to GOLEM's live event stream over signed TCP using an enrolled peer
Ed25519 keypair (manageable right inside GTK's Identity panel). Whenever GOLEM
voices a curiosity question (`ev == "say"`), this bridge asks a configured
external peer (Ollama, OpenAI, Gemini, or any local command) to answer in
GOLEM's clean declarative register, then sends the signed reply back with
`source=<peer-name>` so GOLEM weighs it by earned RelTrust.

    export GOLEM_PRIVATE_KEY="$(cat peer-teacher.key)"
    python3 adapters/golem-peer.py --source teacher --backend ollama --model llama3.2
    python3 adapters/golem-peer.py --source helper --backend cmd --cmd "python3 my_peer.py"
"""
import argparse
import json
import os
import socket
import subprocess
import sys
import time
import urllib.request

REGISTER_PROMPT = (
    "You are answering a curious symbolic cognitive agent named GOLEM. "
    "Reply with ONE or TWO short, plain declarative sentences in simple present tense. "
    "Use clear subject-verb-object or is-a forms like 'a lynx is a mammal' or "
    "'a lynx hunts rabbits'. Avoid metaphors, lists, markdown, or extra commentary."
)


def sign(req):
    binary = os.environ.get("GOLEM_BIN", "golem")
    env = os.environ.copy()
    if "GOLEM_PEER_PRIVATE_KEY" in env and "GOLEM_PRIVATE_KEY" not in env:
        env["GOLEM_PRIVATE_KEY"] = env["GOLEM_PEER_PRIVATE_KEY"]
    if "GOLEM_PEER_PRIVATE_KEY_FILE" in env and "GOLEM_PRIVATE_KEY_FILE" not in env:
        env["GOLEM_PRIVATE_KEY_FILE"] = env["GOLEM_PEER_PRIVATE_KEY_FILE"]
    out = subprocess.run([binary, "sign"], input=json.dumps(req).encode(),
                         capture_output=True, env=env)
    if out.returncode != 0:
        raise OSError(out.stderr.decode().strip() or "golem sign failed")
    return out.stdout.strip()


def send_tell(addr, source, content, lang=""):
    host, port = addr.rsplit(":", 1)
    req = {"cmd": "tell", "source": source, "content": content}
    if lang:
        req["lang"] = lang
    with socket.create_connection((host, int(port)), timeout=20) as s:
        s.sendall(sign(req) + b"\n")
        with s.makefile("rb") as mf:
            line = mf.readline()
    return json.loads(line.decode("utf-8", errors="replace")) if line else {}


def is_curiosity_question(text):
    t = text.strip().lower()
    if not t:
        return False
    if t.endswith("?"):
        return True
    return "tell me, if you know" in t or t.startswith("what is ") or t.startswith("do you know ")


def ask_peer(backend, model, cmd_str, question):
    if backend == "cmd":
        if not cmd_str:
            raise RuntimeError("--cmd is required for backend=cmd")
        out = subprocess.run(cmd_str, shell=True, input=question + "\n",
                             text=True, capture_output=True, timeout=30)
        return out.stdout.strip()
    if backend == "ollama":
        url = os.environ.get("OLLAMA_URL", "http://127.0.0.1:11434/api/generate")
        body = json.dumps({
            "model": model or "llama3.2",
            "prompt": f"{REGISTER_PROMPT}\n\nGOLEM asks: {question}\nAnswer:",
            "stream": False,
        }).encode()
        req = urllib.request.Request(url, data=body, headers={"Content-Type": "application/json"})
        with urllib.request.urlopen(req, timeout=45) as resp:
            data = json.loads(resp.read().decode())
        return (data.get("response") or "").strip()
    if backend == "openai":
        key = os.environ.get("OPENAI_API_KEY", "")
        if not key:
            raise RuntimeError("OPENAI_API_KEY is not set")
        url = os.environ.get("OPENAI_URL", "https://api.openai.com/v1/chat/completions")
        body = json.dumps({
            "model": model or "gpt-4o-mini",
            "messages": [
                {"role": "system", "content": REGISTER_PROMPT},
                {"role": "user", "content": question},
            ],
            "max_tokens": 80,
        }).encode()
        req = urllib.request.Request(url, data=body, headers={
            "Content-Type": "application/json",
            "Authorization": f"Bearer {key}",
        })
        with urllib.request.urlopen(req, timeout=30) as resp:
            data = json.loads(resp.read().decode())
        return data["choices"][0]["message"]["content"].strip()
    if backend == "gemini":
        key = os.environ.get("GEMINI_API_KEY", "")
        if not key:
            raise RuntimeError("GEMINI_API_KEY is not set")
        m = model or "gemini-2.5-flash"
        url = f"https://generativelanguage.googleapis.com/v1beta/models/{m}:generateContent?key={key}"
        body = json.dumps({
            "contents": [{"parts": [{"text": f"{REGISTER_PROMPT}\n\nGOLEM asks: {question}"}]}],
        }).encode()
        req = urllib.request.Request(url, data=body, headers={"Content-Type": "application/json"})
        with urllib.request.urlopen(req, timeout=30) as resp:
            data = json.loads(resp.read().decode())
        return data["candidates"][0]["content"]["parts"][0]["text"].strip()
    raise RuntimeError(f"unsupported backend: {backend}")


def clean_sentences(text):
    line = " ".join(text.replace("\n", " ").split()).strip()
    # Split into up to two short declarative sentences so GOLEM parses each clause cleanly.
    parts = [p.strip(" !?") for p in line.replace("!", ".").split(".") if p.strip(" !?")]
    return parts[:2]


def run(addr, source, backend, model, cmd_str, cooldown, dry_run, max_replies=0):
    host, port = addr.rsplit(":", 1)
    answered = {}
    replies = 0
    print(f"golem-peer: watching {addr} as source={source!r} via {backend}", flush=True)
    while True:
        try:
            with socket.create_connection((host, int(port)), timeout=20) as s:
                s.settimeout(None)
                s.sendall(sign({"cmd": "subscribe", "source": source}) + b"\n")
                with s.makefile("rb") as mf:
                    for raw in mf:
                        try:
                            ev = json.loads(raw.decode("utf-8", errors="replace"))
                        except json.JSONDecodeError:
                            continue
                        if ev.get("error"):
                            raise RuntimeError(ev["error"])
                        if ev.get("ev") != "say":
                            continue
                        text = (ev.get("tpl") or ev.get("cue") or "").strip()
                        if not is_curiosity_question(text):
                            continue
                        now = time.time()
                        if now - answered.get(text, 0) < cooldown:
                            continue
                        answered[text] = now
                        print(f"golem> {text}", flush=True)
                        sents = clean_sentences(ask_peer(backend, model, cmd_str, text))
                        if not sents:
                            continue
                        for sent in sents:
                            print(f"{source}> {sent}", flush=True)
                            if not dry_run:
                                resp = send_tell(addr, source, sent)
                                if resp.get("error"):
                                    print(f"[peer] tell error: {resp['error']}", file=sys.stderr, flush=True)
                                elif resp.get("say"):
                                    print(f"golem> {resp['say']}", flush=True)
                        replies += 1
                        if max_replies > 0 and replies >= max_replies:
                            return
                # EOF from daemon without an explicit error: back off before reconnecting.
                time.sleep(1)
        except KeyboardInterrupt:
            return
        except Exception as err:
            print(f"[peer] reconnecting after error: {err}", file=sys.stderr, flush=True)
            time.sleep(3)


def main():
    ap = argparse.ArgumentParser(description="Signed external peer/teacher bridge for GOLEM")
    ap.add_argument("--addr", default="127.0.0.1:7777", help="daemon TCP address")
    ap.add_argument("--source", required=True, help="enrolled peer source name")
    ap.add_argument("--backend", choices=["ollama", "openai", "gemini", "cmd"], default="ollama")
    ap.add_argument("--model", default="", help="model name for ollama/openai/gemini")
    ap.add_argument("--cmd", default="", help="shell command for --backend cmd")
    ap.add_argument("--cooldown", type=float, default=120.0, help="seconds before answering the same question again")
    ap.add_argument("--max-replies", type=int, default=0, help="stop after answering N curiosity questions (0 = unlimited)")
    ap.add_argument("--dry-run", action="store_true", help="print peer answers without sending to GOLEM")
    args = ap.parse_args()
    run(args.addr, args.source, args.backend, args.model, args.cmd, args.cooldown, args.dry_run, args.max_replies)


if __name__ == "__main__":
    main()
