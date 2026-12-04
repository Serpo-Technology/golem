#!/usr/bin/env python3
import base64
import importlib.util
import io
import json
import os
import queue
import socketserver
import struct
import tempfile
import threading
import time
import unittest
from unittest import mock
import urllib.error
import urllib.request
import wave


def load_module(name, rel_path):
    here = os.path.dirname(os.path.abspath(__file__))
    spec = importlib.util.spec_from_file_location(name, os.path.join(here, rel_path))
    mod = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(mod)
    return mod


peer_mod = load_module("golem_peer", "golem-peer.py")
web_mod = load_module("golem_webchat", "golem-webchat.py")
speak_mod = load_module("golem_speak", "golem-speak.py")
vision_mod = load_module("golem_vision", "golem-vision.py")
hear_mod = load_module("golem_hear", "golem-hear.py")
senses_mod = load_module("golem_senses", "golem-senses.py")


def make_tiny_png():
    # Valid 1x1 RGB PNG binary.
    return base64.b64decode(
        "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAIAAACQd1PeAAAADElEQVR4nGP4z8AAAAMBAQDJ/pLvAAAAAElFTkSuQmCC"
    )


def make_tiny_wav():
    buf = io.BytesIO()
    with wave.open(buf, "wb") as w:
        w.setnchannels(1)
        w.setsampwidth(2)
        w.setframerate(16000)
        samples = [int(4000 * ((i % 40) / 40.0)) for i in range(400)]
        w.writeframes(struct.pack(f"<{len(samples)}h", *samples))
    return buf.getvalue()


class FakeHTTPResp:
    def __init__(self, obj):
        self._data = json.dumps(obj).encode("utf-8")

    def read(self):
        return self._data

    def __enter__(self):
        return self

    def __exit__(self, *args):
        return False


class MockDaemonServer(socketserver.ThreadingMixIn, socketserver.TCPServer):
    allow_reuse_address = True
    daemon_threads = True

    def __init__(self):
        self.requests = []
        self.req_lock = threading.Lock()
        self.sub_queues = set()
        self.sub_lock = threading.Lock()
        self.voice_enabled = True
        self.tell_fn = None
        self.concepts = [
            {"id": 1, "gloss": "a gray wolf", "category": "noun", "names": ["wolf(en)", "kurt(tr)"], "grounded": 3},
            {"id": 2, "gloss": "a small cat", "category": "noun", "names": ["cat(en)", "kedi(tr)"], "grounded": 2},
        ]
        self.stop_ev = threading.Event()
        super().__init__(("127.0.0.1", 0), _MockDaemonHandler)

    def push_event(self, ev):
        line = (json.dumps(ev) + "\n").encode("utf-8")
        with self.sub_lock:
            for q in list(self.sub_queues):
                q.put(line)


class _MockDaemonHandler(socketserver.StreamRequestHandler):
    def handle(self):
        line = self.rfile.readline()
        if not line:
            return
        req = json.loads(line.decode("utf-8"))
        srv = self.server
        cmd = req.get("cmd")
        if cmd == "subscribe":
            q = queue.Queue()
            with srv.sub_lock:
                srv.sub_queues.add(q)
            try:
                while not srv.stop_ev.is_set():
                    try:
                        payload = q.get(timeout=0.2)
                        self.wfile.write(payload)
                        self.wfile.flush()
                    except queue.Empty:
                        continue
            except OSError:
                pass
            finally:
                with srv.sub_lock:
                    srv.sub_queues.discard(q)
            return

        with srv.req_lock:
            srv.requests.append(req)

        if cmd == "status":
            resp = {
                "ok": True,
                "status": {"Fragments": 42, "Concepts": 11, "Words": 19, "Nights": 1},
                "chem": {"Dopamine": 0.4, "Serotonin": 0.8},
            }
        elif cmd == "concepts":
            resp = {"ok": True, "concepts": list(srv.concepts)}
        elif cmd == "see":
            resp = {
                "ok": True,
                "say": "I see a tiny form.",
                "percept": {
                    "channel": req.get("channel", "vision"),
                    "caption": "a square bright form",
                    "recognized": "card",
                    "features": ["vis:bright", "vis:square"],
                },
            }
        elif cmd == "hear":
            resp = {
                "ok": True,
                "say": "I hear a steady tone.",
                "percept": {
                    "channel": req.get("channel", "hearing"),
                    "caption": "a steady tonal chime",
                    "audio_summary": "400 Hz tonal peak",
                    "features": ["aud:tonal", "aud:mid_pitch"],
                },
            }
        elif cmd == "tell":
            if srv.tell_fn is not None:
                resp = {"ok": True, "say": srv.tell_fn(req.get("content", ""), req)}
            else:
                resp = {"ok": True, "say": "Noted: " + req.get("content", "")}
        elif cmd == "voice":
            arg = req.get("arg", "status")
            if arg == "on":
                srv.voice_enabled = True
            elif arg == "off":
                srv.voice_enabled = False
            resp = {"ok": True, "voice": {"enabled": srv.voice_enabled}}
        else:
            resp = {"ok": True}
        self.wfile.write((json.dumps(resp) + "\n").encode("utf-8"))
        self.wfile.flush()


class PeerAdapterTests(unittest.TestCase):
    def test_clean_sentences(self):
        got = peer_mod.clean_sentences('  * "A lynx is a wild cat." It hunts rabbits! Extra sentence? ')
        self.assertEqual(got, ["A lynx is a wild cat", "It hunts rabbits"])
        self.assertEqual(peer_mod.clean_sentences("What is a wolf?"), ["What is a wolf?"])

    def test_all_backends(self):
        # ollama
        with mock.patch.object(peer_mod, "_open_request", return_value=FakeHTTPResp({"response": "A crow is smart."})) as m:
            out = peer_mod.ask_peer("ollama", "llama3.2", "", "What is a crow?")
        self.assertEqual(out, "A crow is smart.")
        self.assertIn("/api/generate", m.call_args[0][0].full_url)

        # openai
        with mock.patch.dict(os.environ, {"OPENAI_API_KEY": "sk-test"}):
            with mock.patch.object(peer_mod, "_open_request", return_value=FakeHTTPResp({"choices": [{"message": {"content": "A crow is a bird."}}]})):
                out = peer_mod.ask_peer("openai", "", "", "What is a crow?")
        self.assertEqual(out, "A crow is a bird.")

        # gemini REST
        with mock.patch.dict(os.environ, {"GEMINI_API_KEY": "gem-test"}):
            with mock.patch.object(peer_mod, "_open_request", return_value=FakeHTTPResp({"candidates": [{"content": {"parts": [{"text": "A fox is cunning."}]}}]})):
                out = peer_mod.ask_peer("gemini", "", "", "What is a fox?")
        self.assertEqual(out, "A fox is cunning.")

        # gemini CLI fallback when key is empty
        with mock.patch.dict(os.environ, {"GEMINI_API_KEY": ""}):
            with mock.patch.object(peer_mod.shutil, "which", return_value="/usr/bin/gemini"):
                with mock.patch.object(peer_mod.subprocess, "run", return_value=mock.Mock(returncode=0, stdout="A falcon flies fast.", stderr="")):
                    out = peer_mod.ask_peer("gemini", "", "", "What is a falcon?")
        self.assertEqual(out, "A falcon flies fast.")

        # claude REST + CLI fallback
        with mock.patch.dict(os.environ, {"ANTHROPIC_API_KEY": "ant-test"}):
            with mock.patch.object(peer_mod, "_open_request", return_value=FakeHTTPResp({"content": [{"type": "text", "text": "An owl hunts mice."}]})):
                out = peer_mod.ask_peer("claude", "", "", "What is an owl?")
        self.assertEqual(out, "An owl hunts mice.")

        with mock.patch.dict(os.environ, {"ANTHROPIC_API_KEY": ""}):
            with mock.patch.object(peer_mod.shutil, "which", return_value="/usr/bin/claude"):
                with mock.patch.object(peer_mod.subprocess, "run", return_value=mock.Mock(returncode=0, stdout="An eagle sees far.", stderr="")):
                    out = peer_mod.ask_peer("claude", "", "", "What is an eagle?")
        self.assertEqual(out, "An eagle sees far.")

    def test_reactive_and_nudge_with_control_file(self):
        srv = MockDaemonServer()
        srv_t = threading.Thread(target=srv.serve_forever, daemon=True)
        srv_t.start()
        addr = f"127.0.0.1:{srv.server_address[1]}"

        with tempfile.TemporaryDirectory() as tmp:
            ctrl = os.path.join(tmp, "peer-control.json")
            with open(ctrl, "w", encoding="utf-8") as f:
                json.dump({
                    "paused": False,
                    "active": True,
                    "backend": "cmd",
                    "cmd": "cat",
                    "lang": "en",
                    "topic": "animals",
                    "interval": 3600,
                    "human_yield_sec": 300,
                    "nudge_seq": 0,
                }, f)

            def fake_sign(req):
                return json.dumps(req).encode("utf-8")

            with mock.patch.object(peer_mod, "sign", side_effect=fake_sign):
                with mock.patch.object(peer_mod, "ask_peer", return_value="A lynx hunts hares."):
                    runner = threading.Thread(
                        target=peer_mod.run,
                        args=(addr, "ai-peer", "cmd", "", "cat", 1.0, False),
                        kwargs={
                            "max_replies": 2,
                            "active": True,
                            "interval": 3600.0,
                            "control_file": ctrl,
                            "human_yield_sec": 300.0,
                        },
                        daemon=True,
                    )
                    runner.start()
                    time.sleep(0.3)

                    # 1. Reactive reply to curiosity question
                    srv.push_event({"ev": "say", "tpl": "what is a lynx?"})
                    deadline = time.time() + 5.0
                    while time.time() < deadline:
                        with srv.req_lock:
                            if any(r.get("cmd") == "tell" for r in srv.requests):
                                break
                        time.sleep(0.05)

                    # 2. Human speaks -> active interval suppressed, but nudge triggers turn
                    srv.push_event({"ev": "heard", "cue": "architect", "tpl": "hi golem"})
                    time.sleep(0.2)
                    with open(ctrl, "r", encoding="utf-8") as f:
                        cur = json.load(f)
                    cur["nudge_seq"] = 1
                    peer_mod._atomic_write_json(ctrl, cur)

                    runner.join(timeout=6.0)
                    self.assertFalse(runner.is_alive())
                    with srv.req_lock:
                        tells = [r for r in srv.requests if r.get("cmd") == "tell"]
                    self.assertGreaterEqual(len(tells), 2)
                    self.assertEqual(tells[0]["source"], "ai-peer")
                    self.assertTrue(os.path.exists(os.path.join(tmp, "peer-control.status.json")))

        srv.stop_ev.set()
        srv.shutdown()
        srv.server_close()

    def test_concept_rotation_samples_beyond_top_20(self):
        srv = MockDaemonServer()
        srv.concepts = (
            [
                {"id": 1000, "gloss": "a tall gray form", "category": "noun", "grounded": 90},
                {"id": 1001, "gloss": "syslog", "category": "noun", "grounded": 50},
                {"id": 1002, "gloss": "chase", "category": "relation", "names": ["chase(en)"], "grounded": 10},
            ]
            + [
                {
                    "id": i,
                    "gloss": f"gloss {i:02d}",
                    "category": "noun",
                    "names": [f"concept{i:02d}(en)", f"kavram{i:02d}(tr)"],
                    "grounded": i % 5,
                }
                for i in range(40)
            ]
        )
        srv_t = threading.Thread(target=srv.serve_forever, daemon=True)
        srv_t.start()
        addr = f"127.0.0.1:{srv.server_address[1]}"
        try:
            with mock.patch.object(peer_mod, "sign", side_effect=lambda req: json.dumps(req).encode("utf-8")):
                entries = peer_mod.fetch_concept_entries(addr, lang="en")
            names = [e["name"] for e in entries]
            self.assertEqual(len(names), 40)
            self.assertNotIn("a tall gray form", names)
            self.assertNotIn("syslog", names)
            self.assertNotIn("chase", names)

            seen = set()
            sampled_union = set()
            rng = peer_mod.random.Random(42)
            for _ in range(3):
                batch = peer_mod.sample_concept_focus(entries, seen, k=14, rng=rng)
                self.assertEqual(len(batch), 14)
                sampled_union.update(batch)
            self.assertGreater(len(sampled_union), 25)
            self.assertTrue(any(n >= "concept20" for n in sampled_union))
        finally:
            srv.stop_ev.set()
            srv.shutdown()
            srv.server_close()

    def test_immediate_repair_skips_duplicates_and_logs_journal(self):
        srv = MockDaemonServer()
        def _tell_reply(text, _req):
            if "fast" in text:
                return "I did not understand that."
            return "I see."
        srv.tell_fn = _tell_reply
        srv_t = threading.Thread(target=srv.serve_forever, daemon=True)
        srv_t.start()
        addr = f"127.0.0.1:{srv.server_address[1]}"

        with tempfile.TemporaryDirectory() as tmp:
            ctrl = os.path.join(tmp, "peer-control.json")
            journal = os.path.join(tmp, "peer-journal.jsonl")
            with open(ctrl, "w", encoding="utf-8") as f:
                json.dump({
                    "paused": False,
                    "active": True,
                    "backend": "cmd",
                    "cmd": "cat",
                    "lang": "en",
                    "topic": "",
                    "interval": 10,
                    "human_yield_sec": 45,
                    "nudge_seq": 1,
                }, f)

            calls = []
            def _fake_ask(backend, model, cmd_str, question, lang="en", system_prompt=""):
                calls.append((system_prompt, question))
                if len(calls) == 1:
                    return "Wet iron rusts fast. Trailing clause."
                if len(calls) == 2:
                    # Article-only tweak should be rejected as duplicate normalized clause.
                    return "a wet iron rusts fast."
                return "Wet iron rusts."

            with mock.patch.object(peer_mod, "sign", side_effect=lambda req: json.dumps(req).encode("utf-8")):
                with mock.patch.object(peer_mod, "ask_peer", side_effect=_fake_ask):
                    peer_mod.run(
                        addr, "ai-peer", "cmd", "", "cat", 1.0, False,
                        max_replies=1, active=True, interval=10.0,
                        control_file=ctrl, journal_file=journal, quiz_every=0,
                        max_repairs=3, repair_delay=0.0,
                    )
            with srv.req_lock:
                sent_texts = [r["content"] for r in srv.requests if r.get("cmd") == "tell"]
            self.assertEqual(sent_texts, ["Wet iron rusts fast", "Wet iron rusts"])
            with open(os.path.join(tmp, "peer-control.status.json"), "r", encoding="utf-8") as f:
                st = json.load(f)
            self.assertEqual(st["misunderstood"], 1)
            self.assertEqual(st["repaired"], 1)
            self.assertEqual(st["understood"], 1)
            with open(journal, "r", encoding="utf-8") as f:
                recs = [json.loads(line) for line in f]
            self.assertEqual([r["kind"] for r in recs], ["teach", "repair"])
            self.assertEqual([r["outcome"] for r in recs], ["misunderstood", "understood"])

        srv.stop_ev.set()
        srv.shutdown()
        srv.server_close()

    def test_quiz_grading_rejects_naming_fallback(self):
        self.assertEqual(
            peer_mod.grade_quiz_reply("Bird have feathers names have. I have seen it 73 times."),
            "fallback_misread",
        )
        self.assertEqual(peer_mod.grade_quiz_reply("Yes, a nail is metal."), "retained_firm")
        self.assertEqual(peer_mod.grade_quiz_reply("Probably, a swan is a bird."), "retained_hedged")

    def test_retention_quiz_and_human_mention_wakeup(self):
        srv = MockDaemonServer()
        def _tell_reply(text, _req):
            if text.endswith("?"):
                return "Yes."
            return "I see."
        srv.tell_fn = _tell_reply
        srv_t = threading.Thread(target=srv.serve_forever, daemon=True)
        srv_t.start()
        addr = f"127.0.0.1:{srv.server_address[1]}"

        with tempfile.TemporaryDirectory() as tmp:
            ctrl = os.path.join(tmp, "peer-control.json")
            journal = os.path.join(tmp, "peer-journal.jsonl")
            for fact in ("A nail is metal", "Iron is strong", "A hammer is a tool"):
                peer_mod.journal_append(journal, {
                    "ts": 1.0, "kind": "teach", "sent": fact, "reply": "I see.", "outcome": "understood", "focus": "iron",
                })
            with open(ctrl, "w", encoding="utf-8") as f:
                json.dump({
                    "paused": False,
                    "active": True,
                    "backend": "cmd",
                    "cmd": "cat",
                    "lang": "en",
                    "topic": "",
                    "interval": 10,
                    "human_yield_sec": 300,
                    "nudge_seq": 0,
                }, f)

            def _fake_ask(backend, model, cmd_str, question, lang="en", system_prompt=""):
                if "Taught fact to verify:" in question:
                    return "Is a nail metal?"
                return "Iron bends when heated."

            with mock.patch.object(peer_mod, "sign", side_effect=lambda req: json.dumps(req).encode("utf-8")):
                with mock.patch.object(peer_mod, "ask_peer", side_effect=_fake_ask):
                    runner = threading.Thread(
                        target=peer_mod.run,
                        args=(addr, "ai-peer", "cmd", "", "cat", 1.0, False),
                        kwargs={
                            "max_replies": 2,
                            "active": True,
                            "interval": 10.0,
                            "control_file": ctrl,
                            "journal_file": journal,
                            "quiz_every": 1,
                            "human_yield_sec": 300.0,
                        },
                        daemon=True,
                    )
                    runner.start()
                    deadline = time.time() + 5.0
                    while time.time() < deadline:
                        with srv.req_lock:
                            if any(r.get("cmd") == "tell" for r in srv.requests):
                                break
                        time.sleep(0.05)

                    # Direct mention from human must wake ai-peer immediately despite 300s human_yield_sec.
                    srv.push_event({"ev": "heard", "cue": "architect", "tpl": "hey ai, explain iron"})
                    runner.join(timeout=5.0)
                    self.assertFalse(runner.is_alive())

            with srv.req_lock:
                sent_texts = [r["content"] for r in srv.requests if r.get("cmd") == "tell"]
            self.assertIn("Is a nail metal?", sent_texts)
            self.assertIn("Iron bends when heated", sent_texts)
            with open(os.path.join(tmp, "peer-control.status.json"), "r", encoding="utf-8") as f:
                st = json.load(f)
            self.assertEqual(st["quizzes"], 1)
            self.assertEqual(st["quiz_hits"], 1)

        srv.stop_ev.set()
        srv.shutdown()
        srv.server_close()


class WebChatServerTests(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.ctrl = os.path.join(self.tmp.name, "peer-control.json")
        self.daemon = MockDaemonServer()
        threading.Thread(target=self.daemon.serve_forever, daemon=True).start()
        daddr = f"127.0.0.1:{self.daemon.server_address[1]}"
        self.token = "secret-phone-token"
        self.srv, self.state = web_mod.make_server(
            "127.0.0.1", 0, daddr, self.token, control_file=self.ctrl,
            signer=lambda req: json.dumps(req).encode("utf-8"),
        )
        self.state.start_daemon_stream()
        threading.Thread(target=self.srv.serve_forever, daemon=True).start()
        self.base = f"http://127.0.0.1:{self.srv.server_address[1]}"

    def tearDown(self):
        self.state.stop_event.set()
        self.srv.shutdown()
        self.srv.server_close()
        self.daemon.stop_ev.set()
        self.daemon.shutdown()
        self.daemon.server_close()
        self.tmp.cleanup()

    def _req(self, path, method="GET", obj=None, headers=None):
        hdrs = dict(headers or {})
        data = None
        if obj is not None:
            data = json.dumps(obj).encode("utf-8")
            hdrs["Content-Type"] = "application/json"
        opener = urllib.request.build_opener(urllib.request.ProxyHandler({}))
        r = urllib.request.Request(self.base + path, data=data, headers=hdrs, method=method)
        try:
            with opener.open(r, timeout=5) as resp:
                return resp.status, dict(resp.headers), json.loads(resp.read().decode("utf-8"))
        except urllib.error.HTTPError as e:
            raw = e.read().decode("utf-8", errors="replace")
            try:
                return e.code, dict(e.headers), json.loads(raw)
            except Exception:
                return e.code, dict(e.headers), {"raw": raw}

    def test_auth_tell_see_hear_peer_and_sse(self):
        # Unauthenticated API requests rejected
        code, _, _ = self._req("/api/state")
        self.assertEqual(code, 401)
        code, _, _ = self._req("/api/tell", method="POST", obj={"content": "hi"})
        self.assertEqual(code, 401)

        # Login sets HttpOnly session cookie
        code, _, _ = self._req("/api/login", method="POST", obj={"token": "wrong"})
        self.assertEqual(code, 401)
        code, hdrs, body = self._req("/api/login", method="POST", obj={"token": self.token})
        self.assertEqual(code, 200)
        cookie_hdr = hdrs.get("Set-Cookie", "")
        self.assertIn("golem_session=", cookie_hdr)
        self.assertIn("HttpOnly", cookie_hdr)
        cookie_kv = cookie_hdr.split(";", 1)[0]

        # Authenticated /api/state via cookie
        code, _, st = self._req("/api/state", headers={"Cookie": cookie_kv})
        self.assertEqual(code, 200)
        self.assertEqual(st["status"]["Concepts"], 11)

        # /api/tell works via Bearer and records human activity
        auth = {"Authorization": f"Bearer {self.token}"}
        code, _, res = self._req("/api/tell", method="POST", obj={"content": "a dog is an animal", "lang": "en"}, headers=auth)
        self.assertEqual(code, 200)
        self.assertIn("Noted: a dog is an animal", res["say"])

        # /api/see forwards image and returns Vision percept
        png_b64 = base64.b64encode(make_tiny_png()).decode("ascii")
        code, _, see_res = self._req("/api/see", method="POST", obj={"data_b64": png_b64, "mime": "image/png"}, headers=auth)
        self.assertEqual(code, 200)
        self.assertEqual(see_res["percept"]["recognized"], "card")

        # /api/hear forwards WAV audio and returns Hearing percept
        wav_b64 = base64.b64encode(make_tiny_wav()).decode("ascii")
        code, _, hear_res = self._req("/api/hear", method="POST", obj={"data_b64": wav_b64, "mime": "audio/wav"}, headers=auth)
        self.assertEqual(code, 200)
        self.assertIn("400 Hz", hear_res["percept"]["audio_summary"])

        # /api/peer updates control file
        code, _, p_res = self._req("/api/peer", method="POST", obj={"paused": True, "backend": "gemini", "topic": "music", "nudge": True}, headers=auth)
        self.assertEqual(code, 200)
        self.assertTrue(p_res["peer_control"]["paused"])
        self.assertEqual(p_res["peer_control"]["nudge_seq"], 1)

        # /api/voice stop/mute + daemon voice off/on
        code, _, v_res = self._req("/api/voice", method="POST", obj={"action": "stop", "host_muted": True, "brain_voice": False}, headers=auth)
        self.assertEqual(code, 200)
        self.assertTrue(v_res["voice"]["stop"])
        self.assertTrue(v_res["voice"]["host_muted"])
        self.assertFalse(v_res["voice"]["brain_voice"])
        self.assertFalse(self.daemon.voice_enabled)

        code, _, v_res2 = self._req("/api/voice", method="POST", obj={"host_muted": False, "brain_voice": True}, headers=auth)
        self.assertEqual(code, 200)
        self.assertFalse(v_res2["voice"]["host_muted"])
        self.assertTrue(v_res2["voice"]["brain_voice"])
        self.assertTrue(self.daemon.voice_enabled)

        # SSE /api/stream receives pushed daemon say events split across speech vs thought
        opener = urllib.request.build_opener(urllib.request.ProxyHandler({}))
        sse_req = urllib.request.Request(self.base + "/api/stream", headers={"Cookie": cookie_kv})
        with opener.open(sse_req, timeout=5) as resp:
            first_line = resp.readline()
            self.assertEqual(first_line.strip(), b": connected")
            self.daemon.push_event({"ev": "say", "channel": "thought", "tpl": "quiet inner thought"})
            self.daemon.push_event({"ev": "say", "channel": "speech", "tpl": "I hear wind outside."})
            collected = []
            for _ in range(15):
                line = resp.readline().decode("utf-8", errors="replace").strip()
                collected.append(line)
                if "I hear wind outside." in line:
                    break
            joined = "\n".join(collected)
            self.assertIn('"role": "thought"', joined)
            self.assertIn('"role": "golem"', joined)
            self.assertIn("I hear wind outside.", joined)


class SpeakAdapterTests(unittest.TestCase):
    def test_speak_utterance_stops_when_control_increments(self):
        with tempfile.TemporaryDirectory() as tmp:
            ctrl = os.path.join(tmp, "ctrl.json")
            with open(ctrl, "w", encoding="utf-8") as f:
                json.dump({"host_speak_muted": False, "stop_speak_seq": 0}, f)

            class FakeProc:
                def __init__(self):
                    self.terminated = False

                def poll(self):
                    return 0 if self.terminated else None

                def terminate(self):
                    self.terminated = True

                def wait(self, timeout=None):
                    return 0

            proc = FakeProc()

            def bump_stop():
                time.sleep(0.2)
                with open(ctrl, "w", encoding="utf-8") as f:
                    json.dump({"host_speak_muted": False, "stop_speak_seq": 1}, f)

            threading.Thread(target=bump_stop, daemon=True).start()
            new_seq, stopped = speak_mod.speak_utterance(["say"], "Hello world", control_file=ctrl, last_stop_seq=0, popen_fn=lambda cmd: proc)
            self.assertTrue(stopped)
            self.assertTrue(proc.terminated)
            self.assertEqual(new_seq, 1)

    def test_repeat_cooldown_skips_identical_utterances(self):
        hist = {}
        self.assertFalse(speak_mod.should_skip_repeat(hist, "I see a boulder.", 100.0, 45.0))
        self.assertTrue(speak_mod.should_skip_repeat(hist, "I see a boulder.", 120.0, 45.0))
        self.assertFalse(speak_mod.should_skip_repeat(hist, "I see a wolf.", 121.0, 45.0))
        self.assertFalse(speak_mod.should_skip_repeat(hist, "I see a boulder.", 150.0, 45.0))

    def test_is_audible_speech_filters_thoughts_and_percepts(self):
        self.assertTrue(speak_mod.is_audible_speech({"ev": "say", "tpl": "Yes, a dog is an animal."}))
        self.assertTrue(speak_mod.is_audible_speech({"ev": "say", "channel": "speech", "tpl": "Yes."}))
        self.assertFalse(speak_mod.is_audible_speech({"ev": "say", "channel": "thought", "tpl": "a cat is a pet"}))
        self.assertFalse(speak_mod.is_audible_speech({"ev": "say", "channel": "percept", "tpl": "I see a round red form."}))
        self.assertFalse(speak_mod.is_audible_speech({"ev": "say", "channel": "vision:camera", "tpl": "I see a form."}))
        self.assertFalse(speak_mod.is_audible_speech({"ev": "say", "tpl": "I was thinking: quiet topic"}))


class VisionGatingTests(unittest.TestCase):
    def test_static_dark_and_cooldown_gating(self):
        dark_thumb = bytes([2] * 768)
        bright_a = bytes([100] * 768)
        bright_noisy = bytes([104] * 768)
        bright_changed = bytes([140] * 768)

        send, reason, _ = vision_mod.should_send_frame(
            "camera", b"raw-dark", dark_thumb, "", b"", 0.0, 10.0,
            change_threshold=16.0, min_send_interval=30.0,
        )
        self.assertFalse(send)
        self.assertEqual(reason, "dark")

        send, reason, h1 = vision_mod.should_send_frame(
            "camera", b"raw-a", bright_a, "", b"", 0.0, 10.0,
            change_threshold=16.0, min_send_interval=30.0,
        )
        self.assertTrue(send)
        self.assertEqual(reason, "changed")

        # Slight sensor noise under MAD threshold is dropped even after cooldown.
        send, reason, _ = vision_mod.should_send_frame(
            "camera", b"raw-noisy", bright_noisy, h1, bright_a, 10.0, 60.0,
            change_threshold=16.0, min_send_interval=30.0,
        )
        self.assertFalse(send)
        self.assertEqual(reason, "static")

        # Large visual change within min_send_interval waits for cooldown.
        send, reason, _ = vision_mod.should_send_frame(
            "camera", b"raw-chg", bright_changed, h1, bright_a, 10.0, 20.0,
            change_threshold=16.0, min_send_interval=30.0,
        )
        self.assertFalse(send)
        self.assertEqual(reason, "cooldown")

        # Large change past cooldown is sent.
        send, reason, _ = vision_mod.should_send_frame(
            "camera", b"raw-chg", bright_changed, h1, bright_a, 10.0, 45.0,
            change_threshold=16.0, min_send_interval=30.0,
        )
        self.assertTrue(send)
        self.assertEqual(reason, "changed")


class SensesThrottleTests(unittest.TestCase):
    def test_syslog_rate_limit_and_dedup(self):
        recent = {}
        ok, _ = senses_mod.should_emit_syslog("Timestamp ... header", 10.0, 0.0, recent)
        self.assertFalse(ok)
        ok, clean = senses_mod.should_emit_syslog("E disk full", 10.0, 0.0, recent, min_interval=10.0)
        self.assertTrue(ok)
        self.assertEqual(clean, "E disk full")
        # Too soon after previous send -> dropped.
        ok, _ = senses_mod.should_emit_syslog("E other error", 12.0, 10.0, recent, min_interval=10.0)
        self.assertFalse(ok)
        # Identical line within dedup_window -> dropped even after min_interval.
        ok, _ = senses_mod.should_emit_syslog("E disk full", 25.0, 10.0, recent, min_interval=10.0, dedup_window=60.0)
        self.assertFalse(ok)
        # Distinct line after min_interval -> allowed.
        ok, _ = senses_mod.should_emit_syslog("E other error", 25.0, 10.0, recent, min_interval=10.0, dedup_window=60.0)
        self.assertTrue(ok)


class ContinuousStreamBufferTests(unittest.TestCase):
    def test_vision_ring_buffer_png_and_rgb_gating(self):
        ring = vision_mod.BoundedRingBuffer(max_bytes=20, ttl_sec=5.0)
        ring.append(b"12345678", now=10.0)
        ring.append(b"abcdefgh", now=12.0)
        ring.append(b"ijklmnop", now=13.0)
        self.assertLessEqual(ring.total_bytes, 20)
        self.assertEqual(len(ring), 2)
        ring.prune(now=17.5)  # cutoff=12.5 drops t=12.0
        self.assertEqual(len(ring), 1)

        rgb = bytes([20, 80, 140] * (4 * 4))
        png = vision_mod.encode_rgb_png(4, 4, rgb)
        self.assertTrue(png.startswith(b"\x89PNG\r\n\x1a\n"))

        dark = bytes([2] * (8 * 8 * 3))
        frame_a = bytes([100] * (8 * 8 * 3))
        frame_noisy = bytes([104] * (8 * 8 * 3))
        frame_diff = bytes([160] * (8 * 8 * 3))

        self.assertEqual(vision_mod.should_send_rgb_frame("camera", dark, b"", 0.0, 10.0), (False, "dark"))
        self.assertEqual(vision_mod.should_send_rgb_frame("camera", frame_a, b"", 0.0, 10.0), (True, "changed"))
        self.assertEqual(vision_mod.should_send_rgb_frame("camera", frame_noisy, frame_a, 10.0, 50.0, change_threshold=16.0), (False, "static"))
        self.assertEqual(vision_mod.should_send_rgb_frame("camera", frame_diff, frame_a, 10.0, 20.0, change_threshold=16.0, min_send_interval=30.0), (False, "cooldown"))
        self.assertEqual(vision_mod.should_send_rgb_frame("camera", frame_diff, frame_a, 10.0, 45.0, change_threshold=16.0, min_send_interval=30.0), (True, "changed"))

    def test_hearing_pcm_rms_wav_and_ring_buffer(self):
        ring = hear_mod.BoundedRingBuffer(max_bytes=100, ttl_sec=10.0)
        ring.append(b"a" * 60, now=1.0)
        ring.append(b"b" * 60, now=2.0)
        self.assertEqual(len(ring), 1)
        self.assertEqual(ring.total_bytes, 60)

        silence = struct.pack("<20h", *([0] * 20))
        tone = struct.pack("<20h", *([12000, -12000] * 10))
        self.assertAlmostEqual(hear_mod.pcm_rms(silence), 0.0, places=5)
        self.assertGreater(hear_mod.pcm_rms(tone), 0.25)

        wav_bytes = hear_mod.pcm_to_wav_bytes(tone, sample_rate=16000)
        self.assertTrue(wav_bytes.startswith(b"RIFF"))
        with wave.open(io.BytesIO(wav_bytes), "rb") as w:
            self.assertEqual(w.getframerate(), 16000)
            self.assertEqual(w.getnchannels(), 1)
            self.assertEqual(w.getnframes(), 20)

    def test_ambient_noise_gate_adapts_and_triggers(self):
        gate = hear_mod.AmbientGate(threshold=0.015, snr_mult=2.0, floor_alpha=0.15)
        for _ in range(10):
            ok, thr = gate.should_send(0.020)
            self.assertFalse(ok)
            self.assertGreaterEqual(thr, 0.035)
        ok_spike, _ = gate.should_send(0.060)
        self.assertTrue(ok_spike)


if __name__ == "__main__":
    unittest.main()
