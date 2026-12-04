#!/usr/bin/env python3
"""Headless signed external peer/teacher bridge for GOLEM.

Subscribes to GOLEM's live event stream over signed TCP using either the
architect key or an enrolled peer Ed25519 keypair. Supports:
  1. Reactive mode: answers GOLEM's curiosity questions (`ev == "say"`).
  2. Active mode (`--active`): teaches across rotated concept clusters, repairs
     misunderstood or unknown utterances immediately with simpler phrasing, runs
     periodic retention quizzes logged to a JSONL journal, and participates in
     three-way room conversation with human speakers.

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
import random
import re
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
    "You are an AI partner sharing a room with a human and GOLEM, a symbolic cognitive agent. "
    "Teach ONE concrete fact or rule around the current focus concepts, answer a participant, "
    "or ask ONE short yes/no or what-is question tied to GOLEM's concepts or recent perceptions. "
    "Write 1 or 2 VERY SHORT simple sentences (3 to 6 words each).\n"
    "Good patterns: 'a swan is a bird', 'a swan swims', 'a nail holds wood', "
    "'a hammer is heavier than a nail', 'if iron gets wet, it rusts'.\n"
    "Never use adverbs ('fast', 'easily', 'faster'), 'when' clauses, relative clauses, "
    "long prepositional chains, markdown, or emojis."
)

REPAIR_PROMPT = (
    "GOLEM could not parse or did not know your previous sentence. "
    "Break that ONE idea into ONE tiny 3 to 5 word simple clause GOLEM parses directly, "
    "or directly define the missing word.\n"
    "Good: 'wet iron rusts', 'iron is a metal', 'a nail is thin'.\n"
    "Do NOT use adverbs ('fast', 'easily', 'faster'), 'when' clauses, or multi-clause chains. "
    "Output ONLY 1 short sentence."
)

QUIZ_PROMPT = (
    "Ask GOLEM ONE short verification question (4 to 7 words), preferring 'Is a X a Y?' "
    "or 'What is a X?', to test whether it remembers the given taught fact. Output ONLY the question."
)

_NOISY_CONCEPT_WORDS = {
    "form", "burst", "sound", "tone", "syslog", "frontmost", "http", "https",
    "com.apple", "messages dropped",
}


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


def is_teachable_concept(name):
    t = (name or "").strip().lower()
    if len(t) < 2 or len(t) > 36:
        return False
    if any(ch in t for ch in (":", "=", "<", ">", "/", "\\", "[", "]")):
        return False
    if any(tok in t for tok in _NOISY_CONCEPT_WORDS):
        return False
    return True


def _strip_lang_tag(entry):
    s = (entry or "").strip()
    if s.endswith(")") and "(" in s:
        base, tag = s.rsplit("(", 1)
        return base.strip(), tag[:-1].strip().lower()
    return s, ""


def _pick_concept_label(raw_obj, lang="en"):
    want = (lang or "en").strip().lower()
    names = raw_obj.get("names") or raw_obj.get("Names") or []
    if isinstance(names, list) and names:
        fallback = ""
        for item in names:
            word, tag = _strip_lang_tag(str(item))
            if not is_teachable_concept(word):
                continue
            if tag == want or (not want and word):
                return word
            if not fallback:
                fallback = word
        if fallback:
            return fallback
    legacy = (raw_obj.get("name") or raw_obj.get("Name") or "").strip()
    if legacy and is_teachable_concept(legacy):
        return legacy
    gloss = (raw_obj.get("gloss") or raw_obj.get("Gloss") or "").strip()
    if not names and gloss and is_teachable_concept(gloss):
        return gloss
    return ""


def fetch_concept_entries(addr, lang="en"):
    try:
        resp = send_req(addr, {"cmd": "concepts"}, timeout=10)
    except Exception:
        return []
    if not resp.get("ok") or not resp.get("concepts"):
        return []
    entries = []
    seen = set()
    for c in resp["concepts"]:
        cat = (c.get("category") or c.get("Category") or "").strip().lower()
        if cat == "relation":
            continue
        name = _pick_concept_label(c, lang=lang)
        key = name.lower()
        if not name or key in seen or not is_teachable_concept(name):
            continue
        seen.add(key)
        count = c.get("grounded")
        if count is None:
            count = c.get("Grounded")
        if count is None:
            count = c.get("count")
        if count is None:
            count = c.get("Count")
        if count is None:
            count = c.get("mentions", 0)
        entries.append({"name": name, "count": int(count or 0)})
    return entries


def fetch_concepts(addr, limit=0, lang="en"):
    words = [e["name"] for e in fetch_concept_entries(addr, lang=lang)]
    return words[:limit] if limit and limit > 0 else words


def sample_concept_focus(entries, seen_focus, k=14, rng=None):
    """Rotate across the full concept list, favoring unvisited and thinner nodes."""
    if not entries:
        return []
    rng = rng or random
    norm_entries = []
    for item in entries:
        if isinstance(item, dict):
            nm = (item.get("name") or "").strip()
            cnt = int(item.get("count") or 0)
        else:
            nm = str(item).strip()
            cnt = 0
        if nm:
            norm_entries.append((nm, cnt))
    if not norm_entries:
        return []

    unseen = [it for it in norm_entries if it[0].lower() not in seen_focus]
    if len(unseen) < min(k, len(norm_entries)):
        seen_focus.clear()
        unseen = list(norm_entries)

    rng.shuffle(unseen)
    unseen.sort(key=lambda it: it[1])
    pool = unseen[: max(k * 2, len(unseen) // 3)]
    rng.shuffle(pool)
    picked = [nm for nm, _ in pool[:k]]
    for nm in picked:
        seen_focus.add(nm.lower())
    return picked


def is_curiosity_question(text):
    t = text.strip().lower()
    if not t:
        return False
    if t.endswith("?"):
        return True
    return "tell me, if you know" in t or t.startswith("what is ") or t.startswith("do you know ")


def is_misunderstood(text):
    return "did not understand" in (text or "").lower()


def is_unknown_reply(text):
    t = (text or "").lower()
    return "i do not know" in t or "do not know " in t


def needs_repair(reply):
    return is_misunderstood(reply) or is_unknown_reply(reply)


def classify_teach_reply(reply):
    if not (reply or "").strip():
        return "empty"
    if is_misunderstood(reply):
        return "misunderstood"
    if is_unknown_reply(reply):
        return "unknown"
    return "understood"


def _norm_clause(text):
    t = re.sub(r"[.!?,\"'`]+", "", (text or "").strip().lower())
    t = " ".join(t.split())
    for art in ("a ", "an ", "the "):
        if t.startswith(art):
            return t[len(art):].strip()
    return t


def grade_quiz_reply(reply):
    t = (reply or "").strip().lower()
    if not t:
        return "empty"
    if is_misunderstood(t):
        return "misunderstood"
    if is_unknown_reply(t):
        return "unknown"
    if " names " in t and ("i have seen it" in t or "seen it " in t):
        return "fallback_misread"
    if any(w in t for w in ("probably", "perhaps", "maybe", "might")):
        return "retained_hedged"
    return "retained_firm"


def addresses_ai_peer(text, source="ai-peer"):
    t = (text or "").strip().lower()
    if not t:
        return False
    src = (source or "ai-peer").strip().lower()
    if src and src in t:
        return True
    if re.search(r"(^|\s)(@ai|hey\s+ai|ai\s+peer|hey\s+peer)\b", t):
        return True
    return bool(re.match(r"^ai[,:\s]+", t))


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


def _default_journal_path(control_file, journal_file):
    if journal_file:
        return journal_file
    if not control_file:
        return ""
    return os.path.join(os.path.dirname(os.path.abspath(control_file)), "peer-journal.jsonl")


def journal_append(path, entry):
    if not path:
        return
    try:
        parent = os.path.dirname(os.path.abspath(path))
        if parent:
            os.makedirs(parent, exist_ok=True)
        with open(path, "a", encoding="utf-8") as f:
            f.write(json.dumps(entry, ensure_ascii=False) + "\n")
    except OSError:
        pass


def load_taught_facts(journal_path, limit=200):
    facts = deque(maxlen=limit)
    if not journal_path or not os.path.exists(journal_path):
        return facts
    seen = set()
    try:
        with open(journal_path, "r", encoding="utf-8") as f:
            lines = f.readlines()[-limit * 3 :]
        for raw in lines:
            try:
                rec = json.loads(raw)
            except json.JSONDecodeError:
                continue
            if rec.get("kind") not in ("teach", "repair", "reteach"):
                continue
            if rec.get("outcome") != "understood":
                continue
            sent = (rec.get("sent") or "").strip()
            if not sent or sent.endswith("?"):
                continue
            key = sent.lower()
            if key in seen:
                continue
            seen.add(key)
            facts.append({"fact": sent, "asked_count": 0, "last_quizzed_at": 0.0})
    except OSError:
        pass
    return facts


def select_quiz_fact(taught_facts):
    if not taught_facts:
        return None
    return min(taught_facts, key=lambda x: (x.get("asked_count", 0), x.get("last_quizzed_at", 0.0)))


def _write_status(control_file, source, cfg, state_label, yield_until, turns, last_err="", extra_metrics=None):
    sp = _status_path(control_file)
    if not sp:
        return
    payload = {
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
    }
    if extra_metrics:
        payload.update(extra_metrics)
    try:
        _atomic_write_json(sp, payload)
    except OSError:
        pass


def _build_active_prompt(recent_turns, focus_concepts, topic, recent_self):
    lines = []
    if topic:
        lines.append(f"Current focus topic: {topic}.")
    if focus_concepts:
        lines.append("Focus concepts in GOLEM's graph: " + ", ".join(focus_concepts[:16]) + ".")
    if recent_turns:
        lines.append("Recent room dialogue and perceptions:")
        for spk, txt in list(recent_turns)[-14:]:
            lines.append(f"  {spk}: {txt}")
    if recent_self:
        lines.append("Do not repeat your recent statements: " + " | ".join(list(recent_self)[-6:]))
    lines.append("Your next turn:")
    return "\n".join(lines)


def _build_repair_prompt(failed_sent, golem_reply, recent_turns, tried=None):
    lines = [
        f"Your sentence: {failed_sent}",
        f"GOLEM replied: {golem_reply}",
    ]
    if tried:
        lines.append("Do not repeat or merely swap articles on: " + " | ".join(tried[-4:]))
    if recent_turns:
        lines.append("Recent context:")
        for spk, txt in list(recent_turns)[-6:]:
            lines.append(f"  {spk}: {txt}")
    lines.append("Write ONE genuinely simpler 3 to 5 word fact or define the unknown noun/verb directly:")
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
    human_yield_sec=45.0,
    control_file="",
    journal_file="",
    quiz_every=5,
    max_repairs=2,
    repair_delay=None,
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

    if repair_delay is None:
        repair_delay = 0.0 if max_replies > 0 else 2.0
    jpath = _default_journal_path(control_file, journal_file)
    taught_facts = load_taught_facts(jpath)
    taught_set = {f["fact"].lower() for f in taught_facts}

    answered = {}
    recent_turns = deque(maxlen=28)
    recent_self = deque(maxlen=12)
    replies = 0
    active_turns_done = 0
    yield_until = 0.0
    last_human_activity_seen = 0.0
    last_nudge_seq = _read_control(control_file, defaults).get("nudge_seq", 0)
    last_active_at = 0.0
    cached_entries = []
    last_concepts_at = 0.0
    focus_concepts = []
    seen_focus = set()
    last_percept_note = ""
    last_status_at = 0.0
    last_err = ""
    metrics = {
        "understood": 0,
        "misunderstood": 0,
        "repaired": 0,
        "repair_failed": 0,
        "quizzes": 0,
        "quiz_hits": 0,
    }

    print(
        f"golem-peer: watching {addr} as source={source!r} via {backend}"
        + (f" (active every {interval}s)" if active else " (reactive)"),
        flush=True,
    )

    def record_taught(sent):
        s = (sent or "").strip()
        if not s or s.endswith("?") or s.lower() in taught_set:
            return
        taught_set.add(s.lower())
        taught_facts.append({"fact": s, "asked_count": 0, "last_quizzed_at": 0.0})

    def status_snapshot():
        return {
            **metrics,
            "current_focus": ", ".join(focus_concepts[:5]),
        }

    def repair_utterance(failed_sent, reply_text, active_cfg, focus_label):
        nonlocal last_err
        cur_lang = active_cfg.get("lang") or "en"
        cur_sent, cur_reply = failed_sent, reply_text
        tried = {_norm_clause(failed_sent)}
        tried_raw = [failed_sent]
        for attempt in range(max_repairs):
            if repair_delay > 0:
                time.sleep(repair_delay)
            try:
                raw_rep = ask_peer(
                    active_cfg["backend"],
                    active_cfg["model"],
                    active_cfg["cmd"],
                    _build_repair_prompt(cur_sent, cur_reply, recent_turns, tried_raw),
                    lang=cur_lang,
                    system_prompt=REPAIR_PROMPT,
                )
            except Exception as err:
                last_err = str(err)
                print(f"[peer] repair backend error: {err}", file=sys.stderr, flush=True)
                metrics["repair_failed"] += 1
                return
            rep_sents = clean_sentences(raw_rep)
            if not rep_sents:
                continue
            cand = rep_sents[0]
            norm_cand = _norm_clause(cand)
            if not norm_cand or norm_cand in tried:
                continue
            tried.add(norm_cand)
            tried_raw.append(cand)
            print(f"{source} [repair {attempt + 1}]> {cand}", flush=True)
            recent_self.append(cand)
            recent_turns.append((source, cand))
            resp = send_tell(addr, source, cand, lang="" if cur_lang == "en" else cur_lang)
            if resp.get("error"):
                print(f"[peer] tell error: {resp['error']}", file=sys.stderr, flush=True)
                journal_append(jpath, {"ts": time.time(), "kind": "repair", "sent": cand, "reply": resp["error"], "outcome": "error", "focus": focus_label})
                continue
            rep_reply = resp.get("say") or ""
            if rep_reply:
                print(f"golem> {rep_reply}", flush=True)
                recent_turns.append(("golem", rep_reply))
            outcome = classify_teach_reply(rep_reply)
            journal_append(jpath, {"ts": time.time(), "kind": "repair", "sent": cand, "reply": rep_reply, "outcome": outcome, "focus": focus_label})
            if not needs_repair(rep_reply):
                metrics["repaired"] += 1
                if outcome == "understood":
                    metrics["understood"] += 1
                    record_taught(cand)
                return
            cur_sent, cur_reply = cand, rep_reply
        metrics["repair_failed"] += 1

    def send_lines(sents, active_cfg, allow_repair=True, kind="teach"):
        nonlocal replies, last_active_at
        if not sents:
            return False
        sent_any = False
        cur_lang = active_cfg.get("lang") or "en"
        focus_label = active_cfg.get("topic") or ", ".join(focus_concepts[:4])
        for sent in sents:
            if not sent:
                continue
            print(f"{source}> {sent}", flush=True)
            recent_self.append(sent)
            recent_turns.append((source, sent))
            sent_any = True
            if not dry_run:
                resp = send_tell(addr, source, sent, lang="" if cur_lang == "en" else cur_lang)
                if resp.get("error"):
                    print(f"[peer] tell error: {resp['error']}", file=sys.stderr, flush=True)
                    journal_append(jpath, {"ts": time.time(), "kind": kind, "sent": sent, "reply": resp["error"], "outcome": "error", "focus": focus_label})
                    continue
                reply = resp.get("say") or ""
                if reply:
                    print(f"golem> {reply}", flush=True)
                    recent_turns.append(("golem", reply))
                outcome = classify_teach_reply(reply)
                journal_append(jpath, {"ts": time.time(), "kind": kind, "sent": sent, "reply": reply, "outcome": outcome, "focus": focus_label})
                if outcome == "misunderstood":
                    metrics["misunderstood"] += 1
                elif outcome == "understood":
                    metrics["understood"] += 1
                    record_taught(sent)
                if allow_repair and needs_repair(reply):
                    if max_repairs > 0:
                        repair_utterance(sent, reply, active_cfg, focus_label)
                    break
        if sent_any:
            replies += 1
            last_active_at = time.time()
        return sent_any

    def run_retention_quiz(active_cfg):
        nonlocal replies, last_active_at, last_err
        fact_obj = select_quiz_fact(taught_facts)
        if not fact_obj:
            return False
        fact_obj["asked_count"] = fact_obj.get("asked_count", 0) + 1
        fact_obj["last_quizzed_at"] = time.time()
        cur_lang = active_cfg.get("lang") or "en"
        raw_q = ask_peer(
            active_cfg["backend"],
            active_cfg["model"],
            active_cfg["cmd"],
            f"Taught fact to verify: {fact_obj['fact']}\nQuestion:",
            lang=cur_lang,
            system_prompt=QUIZ_PROMPT,
        )
        qs = clean_sentences(raw_q)
        if not qs:
            return False
        q = qs[0]
        if not q.endswith("?"):
            q += "?"
        print(f"{source} [quiz]> {q}", flush=True)
        recent_self.append(q)
        recent_turns.append((source, q))
        replies += 1
        last_active_at = time.time()
        if dry_run:
            return True
        resp = send_tell(addr, source, q, lang="" if cur_lang == "en" else cur_lang)
        reply = resp.get("say") or resp.get("error") or ""
        if reply:
            print(f"golem> {reply}", flush=True)
            recent_turns.append(("golem", reply))
        grade = grade_quiz_reply(reply)
        metrics["quizzes"] += 1
        if grade in ("retained_firm", "retained_hedged"):
            metrics["quiz_hits"] += 1
        journal_append(jpath, {
            "ts": time.time(),
            "kind": "quiz",
            "fact": fact_obj["fact"],
            "sent": q,
            "reply": reply,
            "outcome": grade,
            "focus": active_cfg.get("topic") or ", ".join(focus_concepts[:4]),
        })
        if grade == "unknown":
            send_lines([fact_obj["fact"]], active_cfg, allow_repair=True, kind="reteach")
        return True

    def refresh_focus(now, active_cfg, force_rotate=False):
        nonlocal cached_entries, last_concepts_at, focus_concepts
        cur_lang = active_cfg.get("lang", "en")
        if now - last_concepts_at >= 60.0 or not cached_entries:
            cached_entries = fetch_concept_entries(addr, lang=cur_lang)
            last_concepts_at = now
        if active_cfg.get("topic"):
            focus_concepts = []
            return
        if force_rotate or not focus_concepts:
            focus_concepts = sample_concept_focus(cached_entries, seen_focus, k=14)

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
                    mention_wake = False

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
                                    if not cfg.get("paused") and addresses_ai_peer(tpl, source):
                                        yield_until = 0.0
                                        mention_wake = True
                                    else:
                                        yield_sec = max(0.0, float(cfg.get("human_yield_sec") or 0.0))
                                        if yield_sec > 0:
                                            yield_until = max(yield_until, time.time() + yield_sec)
                                continue
                            if ev_type != "say":
                                continue
                            if ev.get("channel") == "percept":
                                if text != last_percept_note:
                                    last_percept_note = text
                                    recent_turns.append(("golem-percept", text))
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
                                send_lines(sents, cfg, allow_repair=True, kind="answer")
                            except Exception as berr:
                                last_err = str(berr)
                                print(f"[peer] backend error: {berr}", file=sys.stderr, flush=True)
                            if max_replies > 0 and replies >= max_replies:
                                _write_status(control_file, source, cfg, "done", yield_until, replies, last_err, status_snapshot())
                                return

                    # Active conversation turn (explicit nudge, direct human mention, or timer).
                    now = time.time()
                    interval_sec = max(10.0, float(cfg.get("interval") or 120.0))
                    due_active = (
                        bool(cfg.get("active"))
                        and not cfg.get("paused")
                        and now >= yield_until
                        and (now - last_active_at >= interval_sec)
                    )
                    if nudged or mention_wake or due_active:
                        if nudged or mention_wake:
                            yield_until = 0.0
                        active_turns_done += 1
                        refresh_focus(now, cfg, force_rotate=(active_turns_done % 5 == 1))
                        try:
                            ran_quiz = False
                            if (
                                quiz_every > 0
                                and not nudged
                                and not mention_wake
                                and active_turns_done % quiz_every == 0
                                and len(taught_facts) >= 3
                            ):
                                ran_quiz = run_retention_quiz(cfg)
                            if not ran_quiz:
                                prompt_text = _build_active_prompt(
                                    recent_turns, focus_concepts, cfg.get("topic", ""), recent_self
                                )
                                raw_turn = ask_peer(
                                    cfg["backend"], cfg["model"], cfg["cmd"],
                                    prompt_text, lang=cfg["lang"], system_prompt=ACTIVE_PROMPT,
                                )
                                sents = clean_sentences(raw_turn)
                                last_err = ""
                                send_lines(sents, cfg, allow_repair=True, kind="teach")
                            else:
                                last_err = ""
                        except Exception as berr:
                            last_err = str(berr)
                            last_active_at = time.time()
                            print(f"[peer] active turn error: {berr}", file=sys.stderr, flush=True)
                        if max_replies > 0 and replies >= max_replies:
                            _write_status(control_file, source, cfg, "done", yield_until, replies, last_err, status_snapshot())
                            return

                    if now - last_status_at >= 3.0:
                        state_label = "paused" if cfg.get("paused") else ("yielding" if now < yield_until else ("active" if cfg.get("active") else "reactive"))
                        _write_status(control_file, source, cfg, state_label, yield_until, replies, last_err, status_snapshot())
                        last_status_at = now
                time.sleep(1)
        except KeyboardInterrupt:
            return
        except Exception as err:
            last_err = str(err)
            cfg = _read_control(control_file, defaults)
            _write_status(control_file, source, cfg, "reconnecting", yield_until, replies, last_err, status_snapshot())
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
    ap.add_argument("--human-yield", type=float, default=45.0, help="seconds to stay quiet after human activity (default: 45)")
    ap.add_argument("--control-file", default="", help="shared JSON control file path synced with webchat UI")
    ap.add_argument("--journal-file", default="", help="JSONL learning journal path (default: sibling peer-journal.jsonl)")
    ap.add_argument("--quiz-every", type=int, default=5, help="run a closed-loop retention quiz every N active turns (0 disables)")
    ap.add_argument("--max-repairs", type=int, default=2, help="immediate rephrase retries when GOLEM misunderstands")
    ap.add_argument("--repair-delay", type=float, default=None, help="seconds to pause before a repair retry")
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
        journal_file=args.journal_file,
        quiz_every=args.quiz_every,
        max_repairs=args.max_repairs,
        repair_delay=args.repair_delay,
    )


if __name__ == "__main__":
    main()
