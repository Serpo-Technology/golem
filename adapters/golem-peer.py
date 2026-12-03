#!/usr/bin/env python3
"""Headless signed external peer/teacher bridge for GOLEM.

Subscribes to GOLEM's live event stream over signed TCP using either the
architect key or an enrolled peer Ed25519 keypair. Supports both:
  1. Reactive mode: answers GOLEM's curiosity questions (`ev == "say"`).
  2. Active mode (`--active`): initiates paced conversation turns grounded in
     GOLEM's known concepts while yielding whenever a human speaks on the channel.

Backends: ollama, gemini (API key or `gemini` CLI), claude (API key or `claude`
CLI), openai, or cmd. Live pause/resume, backend switching, topic/language
updates, and single-turn nudges synchronize atomically with `--control-file`.

    export GOLEM_PRIVATE_KEY="$(cat ~/.golem/architect.key)"
    python3 adapters/golem-peer.py --active --source ai-peer --backend ollama --model llama3.2
    python3 adapters/golem-peer.py --source helper --backend gemini --control-file ~/.golem/peer-control.json
"""
import argparse
from collections import deque
import json
import os
import select
import shutil
import socket
import subprocess
import sys
import time
import urllib.request

REGISTER_PROMPT = (
    "You are talking to GOLEM, a symbolic cognitive agent with a compact grammar parser. "
    "Output 1 or 2 VERY SHORT, literal sentences (3 to 7 words each). "
    "Use ONLY simple patterns GOLEM parses directly:\n"
    "  Good: 'a nail is a fastener', 'a hammer hits a nail', 'a wolf is bigger than a fox', "
    "'if a glass falls, it breaks', 'is a hammer a tool?'\n"
    "  Never use: relative clauses ('that/which/who ...'), stacked 'of ... with ...' phrases, "
    "three-adjective chains, markdown, lists, or emojis."
)

ACTIVE_PROMPT = (
    "You are an AI partner teaching GOLEM step by step. Teach ONE concrete fact or rule, "
    "or ask ONE short yes/no or what-is question tied to words GOLEM already knows. "
    "Write 1 or 2 VERY SHORT simple sentences (3 to 7 words each).\n"
    "Good patterns: 'a swan is a bird', 'a swan swims', 'a nail holds wood', "
    "'a hammer is heavier than a nail', 'if iron gets wet, it rusts'.\n"
    "Avoid relative clauses ('that people use...'), long prepositional chains, markdown, or emojis."
)


def _signing_env():
    env = os.environ.copy()
    if "GOLEM_PEER_PRIVATE_KEY" in env and "GOLEM_PRIVATE_KEY" not in env:
        env["GOLEM_PRIVATE_KEY"] = env["GOLEM_PEER_PRIVATE_KEY"]
    if "GOLEM_PEER_PRIVATE_KEY_FILE" in env and "GOLEM_PRIVATE_KEY_FILE" not in env:
        env["GOLEM_PRIVATE_KEY_FILE"] = env["GOLEM_PEER_PRIVATE_KEY_FILE"]
    return env


def sign(req):
    binary = os.environ.get("GOLEM_BIN", "golem")
    out = subprocess.run(
        [binary, "sign"],
        input=json.dumps(req).encode(),
        capture_output=True,
        env=_signing_env(),
    )
    if out.returncode != 0:
        raise OSError(out.stderr.decode().strip() or "golem sign failed")
    return out.stdout.strip()


def send_req(addr, req, timeout=20):
    host, port = addr.rsplit(":", 1)
    with socket.create_connection((host, int(port)), timeout=timeout) as s:
        s.sendall(sign(req) + b"\n")
        with s.makefile("rb") as mf:
            line = mf.readline()
    return json.loads(line.decode("utf-8", errors="replace")) if line else {}


def send_tell(addr, source, content, lang=""):
    req = {"cmd": "tell", "source": source, "content": content}
    if lang:
        req["lang"] = lang
    return send_req(addr, req, timeout=20)


def fetch_concepts(addr, limit=24):
    try:
        resp = send_req(addr, {"cmd": "concepts"}, timeout=10)
    except Exception:
        return []
    if not resp.get("ok") or not resp.get("concepts"):
        return []
    words = []
    for c in resp["concepts"]:
        name = (c.get("name") or c.get("Name") or "").strip()
        if name and name not in words:
            words.append(name)
            if len(words) >= limit:
                break
    return words


def is_curiosity_question(text):
    t = text.strip().lower()
    if not t:
        return False
    if t.endswith("?"):
        return True
    return "tell me, if you know" in t or t.startswith("what is ") or t.startswith("do you know ")


def _open_request(req, timeout=45):
    if req.full_url.startswith(("http://127.0.0.1", "http://localhost")):
        return urllib.request.build_opener(urllib.request.ProxyHandler({})).open(req, timeout=timeout)
    return urllib.request.urlopen(req, timeout=timeout)


def _post_json(url, payload, headers=None, timeout=45):
    hdrs = {"Content-Type": "application/json"}
    if headers:
        hdrs.update(headers)
    req = urllib.request.Request(url, data=json.dumps(payload).encode(), headers=hdrs)
    with _open_request(req, timeout=timeout) as resp:
        return json.loads(resp.read().decode("utf-8", errors="replace"))


def ask_peer(backend, model, cmd_str, question, lang="en", system_prompt=REGISTER_PROMPT):
    lang_note = ""
    if lang and lang != "en":
        lang_names = {"tr": "Turkish", "la": "Latin", "es": "Spanish"}
        lang_note = f"\nRespond in {lang_names.get(lang, lang)}."
    prompt_full = f"{system_prompt}{lang_note}\n\n{question}".strip()

    if backend == "cmd":
        if not cmd_str:
            raise RuntimeError("--cmd is required for backend=cmd")
        out = subprocess.run(
            cmd_str, shell=True, input=question + "\n",
            text=True, capture_output=True, timeout=45,
        )
        if out.returncode != 0 and not out.stdout.strip():
            raise RuntimeError(out.stderr.strip() or f"cmd exited {out.returncode}")
        return out.stdout.strip()

    if backend == "ollama":
        url = os.environ.get("OLLAMA_URL", "http://127.0.0.1:11434/api/generate")
        data = _post_json(
            url,
            {
                "model": model or "llama3.2",
                "prompt": f"{prompt_full}\nAnswer:",
                "stream": False,
            },
            timeout=60,
        )
        return (data.get("response") or "").strip()

    if backend == "openai":
        key = os.environ.get("OPENAI_API_KEY", "")
        if not key:
            raise RuntimeError("OPENAI_API_KEY is not set")
        url = os.environ.get("OPENAI_URL", "https://api.openai.com/v1/chat/completions")
        data = _post_json(
            url,
            {
                "model": model or "gpt-4o-mini",
                "messages": [
                    {"role": "system", "content": system_prompt + lang_note},
                    {"role": "user", "content": question},
                ],
                "max_tokens": 120,
            },
            headers={"Authorization": f"Bearer {key}"},
            timeout=45,
        )
        return data["choices"][0]["message"]["content"].strip()

    if backend == "gemini":
        key = os.environ.get("GEMINI_API_KEY", "")
        if key:
            m = model or "gemini-2.5-flash"
            url = f"https://generativelanguage.googleapis.com/v1beta/models/{m}:generateContent?key={key}"
            data = _post_json(
                url,
                {"contents": [{"parts": [{"text": prompt_full}]}]},
                timeout=45,
            )
            return data["candidates"][0]["content"]["parts"][0]["text"].strip()
        cli = shutil.which("gemini")
        if cli:
            args = [cli, "-p", prompt_full]
            if model:
                args.extend(["-m", model])
            out = subprocess.run(args, text=True, capture_output=True, timeout=60)
            if out.returncode != 0 and not out.stdout.strip():
                raise RuntimeError(out.stderr.strip() or "gemini CLI failed")
            return out.stdout.strip()
        raise RuntimeError("GEMINI_API_KEY is not set and gemini CLI was not found on PATH")

    if backend == "claude":
        key = os.environ.get("ANTHROPIC_API_KEY", "")
        if key:
            url = os.environ.get("ANTHROPIC_URL", "https://api.anthropic.com/v1/messages")
            data = _post_json(
                url,
                {
                    "model": model or "claude-3-5-haiku-latest",
                    "max_tokens": 120,
                    "system": system_prompt + lang_note,
                    "messages": [{"role": "user", "content": question}],
                },
                headers={
                    "x-api-key": key,
                    "anthropic-version": "2023-06-01",
                },
                timeout=45,
            )
            parts = data.get("content") or []
            return " ".join(p.get("text", "") for p in parts if isinstance(p, dict)).strip()
        cli = shutil.which("claude")
        if cli:
            args = [cli, "-p", prompt_full]
            if model:
                args.extend(["--model", model])
            out = subprocess.run(args, text=True, capture_output=True, timeout=60)
            if out.returncode != 0 and not out.stdout.strip():
                raise RuntimeError(out.stderr.strip() or "claude CLI failed")
            return out.stdout.strip()
        raise RuntimeError("ANTHROPIC_API_KEY is not set and claude CLI was not found on PATH")

    raise RuntimeError(f"unsupported backend: {backend}")


def clean_sentences(text):
    line = " ".join((text or "").replace("\n", " ").split()).strip()
    if not line:
        return []
    # Preserve simple declarative statements or crisp questions while splitting into at most two sentences.
    out = []
    cur = []
    for ch in line:
        cur.append(ch)
        if ch in ".!?":
            sent = "".join(cur).strip()
            cur = []
            if sent.endswith("!"):
                sent = sent[:-1].strip()
            elif sent.endswith("."):
                sent = sent[:-1].strip()
            sent = sent.strip(' "\'`*-')
            if sent:
                out.append(sent)
            if len(out) >= 2:
                break
    if len(out) < 2 and cur:
        tail = "".join(cur).strip(' ."\'`*-')
        if tail:
            out.append(tail)
    return out[:2]


def _atomic_write_json(path, data):
    parent = os.path.dirname(os.path.abspath(path))
    if parent:
        os.makedirs(parent, exist_ok=True)
    tmp = f"{path}.tmp.{os.getpid()}"
    with open(tmp, "w", encoding="utf-8") as f:
        json.dump(data, f, indent=2)
    os.replace(tmp, path)


def _read_control(path, defaults):
    cfg = dict(defaults)
    if not path or not os.path.exists(path):
        return cfg
    try:
        with open(path, "r", encoding="utf-8") as f:
            raw = json.load(f)
        if isinstance(raw, dict):
            for k in ("paused", "active", "backend", "model", "cmd", "lang",
                      "topic", "interval", "human_yield_sec", "nudge_seq", "human_activity_at"):
                if k in raw and raw[k] is not None:
                    cfg[k] = raw[k]
    except (OSError, json.JSONDecodeError):
        pass
    return cfg


def _status_path(control_file):
    if not control_file:
        return ""
    if control_file.endswith(".json"):
        return control_file[:-5] + ".status.json"
    return control_file + ".status.json"


def _write_status(control_file, source, cfg, state_label, yield_until, turns, last_err=""):
    sp = _status_path(control_file)
    if not sp:
        return
    try:
        _atomic_write_json(sp, {
            "source": source,
            "state": state_label,
            "paused": bool(cfg.get("paused")),
            "active": bool(cfg.get("active")),
            "backend": cfg.get("backend", ""),
            "model": cfg.get("model", ""),
            "lang": cfg.get("lang", "en"),
            "topic": cfg.get("topic", ""),
            "interval": float(cfg.get("interval", 120.0)),
            "yield_until": yield_until,
            "turns": turns,
            "last_error": last_err,
            "updated_at": time.time(),
        })
    except OSError:
        pass


def _build_active_prompt(recent_turns, concepts, topic, recent_self):
    lines = []
    if topic:
        lines.append(f"Current focus topic: {topic}.")
    if concepts:
        lines.append("Concepts GOLEM currently knows: " + ", ".join(concepts[:20]) + ".")
    if recent_turns:
        lines.append("Recent dialogue:")
        for spk, txt in list(recent_turns)[-8:]:
            lines.append(f"  {spk}: {txt}")
        last_golem = next((txt for spk, txt in reversed(recent_turns) if spk == "golem"), "")
        if "did not understand" in last_golem.lower():
            lines.append("Hint: your previous sentence was too complex for GOLEM's parser. Use a simple 4 to 6 word clause like 'a X is a Y' or 'a X <verb>s a Y'.")
    if recent_self:
        lines.append("Do not repeat your recent statements: " + " | ".join(list(recent_self)[-4:]))
    lines.append("Your next turn for GOLEM:")
    return "\n".join(lines)


def run(
    addr,
    source,
    backend,
    model,
    cmd_str,
    cooldown,
    dry_run,
    max_replies=0,
    active=False,
    interval=120.0,
    lang="en",
    topic="",
    human_yield_sec=180.0,
    control_file="",
):
    host, port = addr.rsplit(":", 1)
    defaults = {
        "paused": False,
        "active": active,
        "backend": backend,
        "model": model,
        "cmd": cmd_str,
        "lang": lang or "en",
        "topic": topic,
        "interval": float(interval),
        "human_yield_sec": float(human_yield_sec),
        "nudge_seq": 0,
        "human_activity_at": 0.0,
    }
    if control_file and not os.path.exists(control_file):
        try:
            _atomic_write_json(control_file, defaults)
        except OSError:
            pass

    answered = {}
    recent_turns = deque(maxlen=20)
    recent_self = deque(maxlen=10)
    replies = 0
    yield_until = 0.0
    last_human_activity_seen = 0.0
    last_nudge_seq = _read_control(control_file, defaults).get("nudge_seq", 0)
    last_active_at = 0.0
    cached_concepts = []
    last_concepts_at = 0.0
    last_status_at = 0.0
    last_err = ""

    print(
        f"golem-peer: watching {addr} as source={source!r} via {backend}"
        + (f" (active every {interval}s)" if active else " (reactive)"),
        flush=True,
    )

    def send_lines(sents, active_cfg):
        nonlocal replies, last_active_at
        if not sents:
            return False
        sent_any = False
        cur_lang = active_cfg.get("lang") or "en"
        for sent in sents:
            if not sent:
                continue
            print(f"{source}> {sent}", flush=True)
            recent_self.append(sent)
            recent_turns.append((source, sent))
            if not dry_run:
                resp = send_tell(addr, source, sent, lang="" if cur_lang == "en" else cur_lang)
                if resp.get("error"):
                    print(f"[peer] tell error: {resp['error']}", file=sys.stderr, flush=True)
                elif resp.get("say"):
                    print(f"golem> {resp['say']}", flush=True)
                    recent_turns.append(("golem", resp["say"]))
            sent_any = True
        if sent_any:
            replies += 1
            last_active_at = time.time()
        return sent_any

    while True:
        try:
            with socket.create_connection((host, int(port)), timeout=20) as s:
                s.settimeout(None)
                s.sendall(sign({"cmd": "subscribe", "source": source}) + b"\n")
                buf = bytearray()
                while True:
                    now = time.time()
                    cfg = _read_control(control_file, defaults)
                    cur_nudge = int(cfg.get("nudge_seq") or 0)
                    nudged = cur_nudge > last_nudge_seq
                    if nudged:
                        last_nudge_seq = cur_nudge

                    ext_human_at = float(cfg.get("human_activity_at") or 0.0)
                    if ext_human_at > last_human_activity_seen:
                        last_human_activity_seen = ext_human_at
                        yield_sec = max(0.0, float(cfg.get("human_yield_sec") or 0.0))
                        yield_until = max(yield_until, ext_human_at + yield_sec)

                    # Read any available socket lines without blocking active timers.
                    ready, _, _ = select.select([s], [], [], 1.0)
                    if ready:
                        chunk = s.recv(4096)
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
                            ev_type = ev.get("ev")
                            text = (ev.get("tpl") or ev.get("cue") or "").strip()
                            if not text:
                                continue
                            if ev_type == "heard":
                                speaker = (ev.get("cue") or "operator").strip()
                                tpl = (ev.get("tpl") or "").strip()
                                if tpl:
                                    recent_turns.append((speaker, tpl))
                                if speaker != source:
                                    yield_sec = max(0.0, float(cfg.get("human_yield_sec") or 0.0))
                                    if yield_sec > 0:
                                        yield_until = max(yield_until, time.time() + yield_sec)
                                continue
                            if ev_type != "say":
                                continue
                            recent_turns.append(("golem", text))
                            if cfg.get("paused"):
                                continue
                            if not is_curiosity_question(text):
                                continue
                            now = time.time()
                            if now < yield_until and not nudged:
                                continue
                            if now - answered.get(text, 0) < cooldown:
                                continue
                            answered[text] = now
                            print(f"golem> {text}", flush=True)
                            try:
                                raw_ans = ask_peer(
                                    cfg["backend"], cfg["model"], cfg["cmd"],
                                    f"GOLEM asks: {text}\nAnswer:",
                                    lang=cfg["lang"], system_prompt=REGISTER_PROMPT,
                                )
                                sents = clean_sentences(raw_ans)
                                last_err = ""
                                send_lines(sents, cfg)
                            except Exception as berr:
                                last_err = str(berr)
                                print(f"[peer] backend error: {berr}", file=sys.stderr, flush=True)
                            if max_replies > 0 and replies >= max_replies:
                                _write_status(control_file, source, cfg, "done", yield_until, replies, last_err)
                                return

                    # Active conversation turn (or explicit single-turn nudge from UI).
                    now = time.time()
                    interval_sec = max(10.0, float(cfg.get("interval") or 120.0))
                    due_active = (
                        bool(cfg.get("active"))
                        and not cfg.get("paused")
                        and now >= yield_until
                        and (now - last_active_at >= interval_sec)
                    )
                    if nudged or due_active:
                        if nudged:
                            yield_until = 0.0
                        if now - last_concepts_at >= 60.0:
                            cached_concepts = fetch_concepts(addr)
                            last_concepts_at = now
                        prompt_text = _build_active_prompt(recent_turns, cached_concepts, cfg.get("topic", ""), recent_self)
                        try:
                            raw_turn = ask_peer(
                                cfg["backend"], cfg["model"], cfg["cmd"],
                                prompt_text, lang=cfg["lang"], system_prompt=ACTIVE_PROMPT,
                            )
                            sents = clean_sentences(raw_turn)
                            last_err = ""
                            send_lines(sents, cfg)
                        except Exception as berr:
                            last_err = str(berr)
                            last_active_at = time.time()
                            print(f"[peer] active turn error: {berr}", file=sys.stderr, flush=True)
                        if max_replies > 0 and replies >= max_replies:
                            _write_status(control_file, source, cfg, "done", yield_until, replies, last_err)
                            return

                    if now - last_status_at >= 3.0:
                        state_label = "paused" if cfg.get("paused") else ("yielding" if now < yield_until else ("active" if cfg.get("active") else "reactive"))
                        _write_status(control_file, source, cfg, state_label, yield_until, replies, last_err)
                        last_status_at = now
                time.sleep(1)
        except KeyboardInterrupt:
            return
        except Exception as err:
            last_err = str(err)
            cfg = _read_control(control_file, defaults)
            _write_status(control_file, source, cfg, "reconnecting", yield_until, replies, last_err)
            print(f"[peer] reconnecting after error: {err}", file=sys.stderr, flush=True)
            time.sleep(3)


def main():
    ap = argparse.ArgumentParser(description="Signed external peer/teacher bridge for GOLEM")
    ap.add_argument("--addr", default="127.0.0.1:7788", help="daemon TCP address")
    ap.add_argument("--source", required=True, help="peer source name")
    ap.add_argument("--backend", choices=["ollama", "openai", "gemini", "claude", "cmd"], default="ollama")
    ap.add_argument("--model", default="", help="model name for ollama/openai/gemini/claude")
    ap.add_argument("--cmd", default="", help="shell command for --backend cmd")
    ap.add_argument("--cooldown", type=float, default=120.0, help="seconds before answering the same question again")
    ap.add_argument("--active", action="store_true", help="periodically initiate grounded turns in addition to answering questions")
    ap.add_argument("--interval", type=float, default=120.0, help="seconds between active peer turns")
    ap.add_argument("--lang", default="en", help="dialogue language tag (en, tr, la, es)")
    ap.add_argument("--topic", default="", help="optional steering topic for active turns")
    ap.add_argument("--human-yield", type=float, default=180.0, help="seconds to stay quiet after human activity")
    ap.add_argument("--control-file", default="", help="shared JSON control file path synced with webchat UI")
    ap.add_argument("--max-replies", type=int, default=0, help="stop after N turns (0 = unlimited)")
    ap.add_argument("--dry-run", action="store_true", help="print peer answers without sending to GOLEM")
    args = ap.parse_args()
    run(
        args.addr,
        args.source,
        args.backend,
        args.model,
        args.cmd,
        args.cooldown,
        args.dry_run,
        max_replies=args.max_replies,
        active=args.active,
        interval=args.interval,
        lang=args.lang,
        topic=args.topic,
        human_yield_sec=args.human_yield,
        control_file=args.control_file,
    )


if __name__ == "__main__":
    main()
