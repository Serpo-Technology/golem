#!/usr/bin/env python3
"""Private Mobile Web App (PWA) and multimodal gateway for GOLEM.

Binds strictly to loopback (default 127.0.0.1:8788) so a reverse tunnel such as
Cloudflare Tunnel can expose HTTPS safely to a phone while all brain requests
go to the GOLEM container over signed TCP.

Capabilities:
  - Live shared chat feed (You + AI Peer + GOLEM + inline Vision/Hearing percept cards)
  - Phone camera / photo capture -> transcoded if HEIC/WebP -> signed GOLEM `see` or multimodal `tell`
  - Phone sound / audio capture -> transcoded to 16kHz mono WAV via ffmpeg -> signed GOLEM `hear` or `tell`
  - Voice dictation in browser + spoken replies (Web Speech API with /api/tts fallback)
  - Live AI Peer controls synchronized with `golem-peer.py --control-file`
"""
import argparse
import base64
from collections import deque
import hashlib
import hmac
from http.cookies import SimpleCookie
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import json
import os
import queue
import secrets
import select
import shutil
import socket
import subprocess
import sys
import tempfile
import threading
import time

MAX_BODY_BYTES = 16 * 1024 * 1024
SESSION_TTL_SEC = 14 * 24 * 3600

MANIFEST_JSON = json.dumps({
    "name": "GOLEM Live",
    "short_name": "GOLEM",
    "start_url": "/",
    "display": "standalone",
    "background_color": "#0b1120",
    "theme_color": "#0f172a",
    "icons": [
        {"src": "/icon.svg", "sizes": "any", "type": "image/svg+xml"},
    ],
})

ICON_SVG = """<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 128 128">
  <rect width="128" height="128" rx="28" fill="#0f172a"/>
  <circle cx="64" cy="64" r="38" fill="none" stroke="#38bdf8" stroke-width="6"/>
  <circle cx="64" cy="64" r="14" fill="#38bdf8"/>
  <circle cx="64" cy="26" r="5" fill="#a7f3d0"/>
  <circle cx="97" cy="83" r="5" fill="#fbbf24"/>
  <circle cx="31" cy="83" r="5" fill="#f472b6"/>
</svg>
"""

INDEX_HTML = r"""<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1,maximum-scale=1,viewport-fit=cover">
<meta name="apple-mobile-web-app-capable" content="yes">
<meta name="apple-mobile-web-app-status-bar-style" content="black-translucent">
<meta name="theme-color" content="#0f172a">
<link rel="manifest" href="/manifest.webmanifest">
<link rel="icon" href="/icon.svg">
<title>GOLEM Live</title>
<style>
:root {
  --bg: #0b1120;
  --panel: #111827;
  --panel2: #1e293b;
  --border: #263244;
  --text: #f1f5f9;
  --muted: #94a3b8;
  --accent: #38bdf8;
  --human: #1d4ed8;
  --peer: #065f46;
  --golem: #1e293b;
  --percept: #172554;
  --danger: #ef4444;
  --ok: #22c55e;
}
@media (prefers-color-scheme: light) {
  :root {
    --bg: #f8fafc;
    --panel: #ffffff;
    --panel2: #e2e8f0;
    --border: #cbd5e1;
    --text: #0f172a;
    --muted: #475569;
    --accent: #0284c7;
    --human: #2563eb;
    --peer: #059669;
    --golem: #ffffff;
    --percept: #eff6ff;
  }
}
* { box-sizing: border-box; }
html, body {
  margin: 0; padding: 0; height: 100%; background: var(--bg); color: var(--text);
  font-family: -apple-system, BlinkMacSystemFont, "Segoe UI", Roboto, sans-serif;
  -webkit-font-smoothing: antialiased;
}
button, input, select { font: inherit; color: inherit; }
.hidden { display: none !important; }

/* Login overlay */
.auth-wrap {
  min-height: 100%; display: flex; align-items: center; justify-content: center; padding: 20px;
}
.auth-card {
  width: 100%; max-width: 380px; background: var(--panel); border: 1px solid var(--border);
  border-radius: 16px; padding: 24px; box-shadow: 0 12px 32px rgba(0,0,0,0.25);
}
.auth-card h1 { margin: 0 0 8px; font-size: 20px; }
.auth-card p { margin: 0 0 16px; color: var(--muted); font-size: 14px; line-height: 1.4; }
.auth-card input {
  width: 100%; padding: 12px 14px; border-radius: 10px; border: 1px solid var(--border);
  background: var(--bg); margin-bottom: 12px; font-size: 16px;
}
.auth-card button {
  width: 100%; padding: 12px; border-radius: 10px; border: 0; background: var(--accent);
  color: #0b1120; font-weight: 600; cursor: pointer; font-size: 16px;
}
.auth-err { color: var(--danger); font-size: 13px; margin-top: 8px; min-height: 18px; }

/* App layout */
.app {
  display: flex; flex-direction: column; height: 100dvh; max-width: 820px; margin: 0 auto;
  background: var(--bg);
}
header {
  display: flex; align-items: center; gap: 8px; padding: 10px 12px;
  padding-top: max(10px, env(safe-area-inset-top));
  background: var(--panel); border-bottom: 1px solid var(--border);
}
.title-grp { display: flex; align-items: center; gap: 8px; flex: 1; min-width: 0; }
.dot { width: 10px; height: 10px; border-radius: 50%; background: var(--muted); flex-shrink: 0; }
.dot.online { background: var(--ok); }
.dot.err { background: var(--danger); }
.title-txt { font-weight: 700; font-size: 16px; white-space: nowrap; }
.peer-pill {
  font-size: 11px; padding: 2px 8px; border-radius: 999px; background: var(--panel2);
  color: var(--muted); white-space: nowrap; overflow: hidden; text-overflow: ellipsis;
}
.hdr-btn, .lang-sel {
  background: var(--panel2); border: 1px solid var(--border); border-radius: 10px;
  padding: 6px 10px; font-size: 13px; cursor: pointer; min-height: 36px;
}
.hdr-btn.active { border-color: var(--accent); color: var(--accent); font-weight: 600; }

/* Chat feed */
.feed {
  flex: 1; overflow-y: auto; padding: 12px; display: flex; flex-direction: column; gap: 10px;
}
.msg {
  max-width: 86%; padding: 10px 13px; border-radius: 14px; line-height: 1.42; font-size: 15px;
  border: 1px solid var(--border); word-wrap: break-word;
}
.msg.human {
  align-self: flex-end; background: var(--human); color: #ffffff; border-color: transparent;
}
.msg.peer {
  align-self: flex-start; background: var(--peer); color: #ecfdf5; border-color: transparent;
}
.msg.golem {
  align-self: flex-start; background: var(--golem);
}
.msg.percept {
  align-self: flex-start; background: var(--percept); border-color: var(--accent); max-width: 92%;
}
.msg.thought {
  align-self: flex-start; background: transparent; border-style: dashed;
  color: var(--muted); font-style: italic; font-size: 13px; max-width: 82%;
}
.msg-meta {
  font-size: 11px; opacity: 0.78; margin-bottom: 4px; display: flex; justify-content: space-between; gap: 10px;
}
.msg img.thumb {
  display: block; max-width: 220px; max-height: 180px; border-radius: 8px; margin-top: 6px;
}
.feat-list {
  display: flex; flex-wrap: wrap; gap: 4px; margin-top: 6px;
}
.feat-chip {
  font-size: 11px; padding: 2px 6px; border-radius: 6px; background: rgba(56,189,248,0.16);
}

/* Pending attachment strip */
.attach-bar {
  display: flex; align-items: center; gap: 10px; padding: 8px 12px; background: var(--panel2);
  border-top: 1px solid var(--border); font-size: 13px;
}
.attach-bar img { width: 42px; height: 42px; object-fit: cover; border-radius: 6px; }
.attach-bar .spacer { flex: 1; }
.attach-bar button {
  background: transparent; border: 1px solid var(--border); border-radius: 8px;
  padding: 4px 8px; cursor: pointer;
}

/* Composer */
.composer {
  display: flex; align-items: center; gap: 6px; padding: 8px 10px;
  padding-bottom: max(10px, env(safe-area-inset-bottom));
  background: var(--panel); border-top: 1px solid var(--border);
}
.icon-btn {
  width: 42px; height: 42px; border-radius: 11px; border: 1px solid var(--border);
  background: var(--panel2); display: inline-flex; align-items: center; justify-content: center;
  cursor: pointer; flex-shrink: 0;
}
.icon-btn.recording {
  background: var(--danger); border-color: var(--danger); color: #ffffff;
}
.composer input[type=text] {
  flex: 1; min-width: 0; height: 42px; border-radius: 11px; border: 1px solid var(--border);
  background: var(--bg); padding: 0 12px; font-size: 16px;
}
.send-btn {
  height: 42px; padding: 0 14px; border-radius: 11px; border: 0; background: var(--accent);
  color: #0b1120; font-weight: 700; cursor: pointer; flex-shrink: 0;
}

/* Controls drawer */
.drawer-backdrop {
  position: fixed; inset: 0; background: rgba(0,0,0,0.45); display: flex; justify-content: flex-end; z-index: 40;
}
.drawer {
  width: min(380px, 92vw); height: 100%; background: var(--panel); border-left: 1px solid var(--border);
  padding: 16px; padding-top: max(16px, env(safe-area-inset-top)); overflow-y: auto;
  display: flex; flex-direction: column; gap: 14px;
}
.drawer h2 { margin: 0; font-size: 17px; display: flex; justify-content: space-between; align-items: center; }
.card {
  background: var(--bg); border: 1px solid var(--border); border-radius: 12px; padding: 12px;
  display: flex; flex-direction: column; gap: 8px; font-size: 13px;
}
.card label { font-size: 12px; color: var(--muted); display: flex; flex-direction: column; gap: 4px; }
.card input, .card select {
  padding: 8px 10px; border-radius: 8px; border: 1px solid var(--border); background: var(--panel);
  font-size: 14px;
}
.row { display: flex; gap: 8px; flex-wrap: wrap; }
.btn {
  padding: 8px 12px; border-radius: 8px; border: 1px solid var(--border); background: var(--panel2);
  cursor: pointer; font-weight: 600; font-size: 13px;
}
.btn.primary { background: var(--accent); color: #0b1120; border-color: transparent; }
.stat-grid { display: grid; grid-template-columns: 1fr 1fr; gap: 6px; font-size: 12px; }
.stat-box { background: var(--panel); padding: 6px 8px; border-radius: 8px; border: 1px solid var(--border); }
</style>
</head>
<body>
<div id="authView" class="auth-wrap hidden">
  <div class="auth-card">
    <h1>GOLEM Live</h1>
    <p>Enter your private access token to connect from this phone.</p>
    <form id="loginForm">
      <input id="tokenInput" type="password" placeholder="Access token" autocomplete="current-password" required>
      <button type="submit">Connect</button>
    </form>
    <div id="authErr" class="auth-err"></div>
  </div>
</div>

<div id="appView" class="app hidden">
  <header>
    <div class="title-grp">
      <span id="connDot" class="dot" title="Stream status"></span>
      <span class="title-txt">GOLEM</span>
      <span id="peerPill" class="peer-pill">peer: idle</span>
    </div>
    <select id="langSel" class="lang-sel" aria-label="Language">
      <option value="en">EN</option>
      <option value="tr">TR</option>
      <option value="la">LA</option>
      <option value="es">ES</option>
    </select>
    <button id="masterVoiceBtn" class="hdr-btn" type="button" title="Enable or disable speaking persistently on Mac and phone">Voice: ON</button>
    <button id="stopSpeakBtn" class="hdr-btn" type="button" title="Stop speaking now on phone and Mac">Stop</button>
    <button id="drawerBtn" class="hdr-btn" type="button">Controls</button>
  </header>

  <main id="feed" class="feed"></main>

  <div id="attachBar" class="attach-bar hidden">
    <img id="attachPreview" alt="Preview">
    <span id="attachLabel">Photo attached (add optional question below)</span>
    <span class="spacer"></span>
    <button id="clearAttachBtn" type="button">Clear</button>
  </div>

  <form id="composer" class="composer">
    <input id="photoInput" type="file" accept="image/*" capture="environment" class="hidden">
    <button id="camBtn" class="icon-btn" type="button" title="Camera or Photo">
      <svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
        <path d="M23 19a2 2 0 0 1-2 2H3a2 2 0 0 1-2-2V8a2 2 0 0 1 2-2h4l2-3h6l2 3h4a2 2 0 0 1 2 2z"/>
        <circle cx="12" cy="13" r="4"/>
      </svg>
    </button>
    <button id="earBtn" class="icon-btn" type="button" title="Record sound clip for GOLEM hearing">
      <svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
        <path d="M2 10v3m4-6v9m4-13v17m4-13v9m4-6v3m4-2v1"/>
      </svg>
    </button>
    <button id="micBtn" class="icon-btn" type="button" title="Voice dictation to chat">
      <svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
        <rect x="9" y="2" width="6" height="12" rx="3"/>
        <path d="M5 10a7 7 0 0 0 14 0"/>
        <line x1="12" y1="19" x2="12" y2="22"/>
      </svg>
    </button>
    <input id="msgInput" type="text" placeholder="Talk or ask GOLEM..." autocomplete="off">
    <button class="send-btn" type="submit">Send</button>
  </form>
</div>

<div id="drawerBackdrop" class="drawer-backdrop hidden">
  <aside class="drawer">
    <h2>
      <span>Brain &amp; AI Peer</span>
      <button id="closeDrawerBtn" class="btn" type="button">Close</button>
    </h2>
    <div class="card">
      <strong>Brain Snapshot</strong>
      <div id="statGrid" class="stat-grid"></div>
      <div class="row">
        <button id="refreshStateBtn" class="btn" type="button">Refresh</button>
        <button id="logoutBtn" class="btn" type="button">Sign out</button>
      </div>
    </div>
    <div class="card">
      <strong>Voice &amp; Speech</strong>
      <div id="voiceStatusLine">Mac speaker: on | Phone TTS: off | Brain voice: on</div>
      <div class="row">
        <button id="drawerStopSpeakBtn" class="btn primary" type="button">Stop Speaking Now</button>
        <button id="hostSpeakToggleBtn" class="btn" type="button">Mute Mac Speaker</button>
        <button id="ttsBtn" class="btn" type="button">Phone TTS: OFF</button>
        <button id="brainVoiceToggleBtn" class="btn" type="button">Turn Brain Voice Off</button>
      </div>
    </div>
    <div class="card">
      <strong>AI Peer Conversation</strong>
      <div id="peerStatusLine">Waiting for peer status...</div>
      <div class="row">
        <button id="peerToggleBtn" class="btn primary" type="button">Pause Peer</button>
        <button id="peerNudgeBtn" class="btn" type="button">Nudge 1 Turn</button>
      </div>
      <label>Backend
        <select id="peerBackend">
          <option value="ollama">ollama</option>
          <option value="gemini">gemini</option>
          <option value="claude">claude</option>
          <option value="openai">openai</option>
          <option value="cmd">cmd</option>
        </select>
      </label>
      <label>Model (optional)
        <input id="peerModel" type="text" placeholder="llama3.2 / gemini-2.5-flash">
      </label>
      <label>Topic focus
        <input id="peerTopic" type="text" placeholder="animals, tools, everyday physics...">
      </label>
      <label>Turn interval (seconds)
        <input id="peerInterval" type="number" min="15" step="15" value="120">
      </label>
      <div class="row">
        <button id="peerSaveBtn" class="btn primary" type="button">Save Peer Settings</button>
      </div>
    </div>
  </aside>
</div>

<script>
const $ = (id) => document.getElementById(id);
let pendingImage = null;
let speakEnabled = localStorage.getItem("golem_speak") === "1";
let currentLang = localStorage.getItem("golem_lang") || "en";
let eventSrc = null;
let mediaRec = null;
let recChunks = [];
let recStream = null;
let speechRec = null;
let currentPeerPaused = false;
let hostSpeakMuted = false;
let brainVoiceOn = true;
let activeAudio = null;
const seenKeys = new Set();

$("langSel").value = currentLang;

function syncMasterVoiceUI() {
  const anyOn = (!hostSpeakMuted && brainVoiceOn) || speakEnabled;
  $("masterVoiceBtn").textContent = anyOn ? "Voice: ON" : "Voice: OFF";
  $("masterVoiceBtn").classList.toggle("active", anyOn);
  $("ttsBtn").textContent = speakEnabled ? "Phone TTS: ON" : "Phone TTS: OFF";
  $("ttsBtn").classList.toggle("active", speakEnabled);
}
syncMasterVoiceUI();

function showAuth(msg) {
  $("authView").classList.remove("hidden");
  $("appView").classList.add("hidden");
  $("authErr").textContent = msg || "";
}

function showApp() {
  $("authView").classList.add("hidden");
  $("appView").classList.remove("hidden");
}

function cancelLocalAudio() {
  if ("speechSynthesis" in window) {
    try { window.speechSynthesis.cancel(); } catch (_) {}
  }
  if (activeAudio) {
    try { activeAudio.pause(); } catch (_) {}
    activeAudio = null;
  }
}

function speakText(text) {
  if (!speakEnabled || !text) return;
  if ("speechSynthesis" in window) {
    try {
      const u = new SpeechSynthesisUtterance(text);
      const map = { en: "en-US", tr: "tr-TR", la: "la", es: "es-ES" };
      u.lang = map[currentLang] || "en-US";
      window.speechSynthesis.cancel();
      window.speechSynthesis.speak(u);
      return;
    } catch (_) {}
  }
  fetch("/api/tts", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ text, lang: currentLang }),
  }).then((r) => r.ok ? r.blob() : null).then((blob) => {
    if (!blob) return;
    cancelLocalAudio();
    const url = URL.createObjectURL(blob);
    const a = new Audio(url);
    activeAudio = a;
    a.onended = () => {
      if (activeAudio === a) activeAudio = null;
      URL.revokeObjectURL(url);
    };
    a.play().catch(() => {});
  }).catch(() => {});
}

function updateVoiceUI(v) {
  if (!v) return;
  if (typeof v.host_muted === "boolean") hostSpeakMuted = v.host_muted;
  if (typeof v.brain_voice === "boolean") brainVoiceOn = v.brain_voice;
  if (v.stop) cancelLocalAudio();
  $("voiceStatusLine").textContent =
    "Mac speaker: " + (hostSpeakMuted ? "muted" : "on") +
    " | Phone TTS: " + (speakEnabled ? "on" : "off") +
    " | Brain voice: " + (brainVoiceOn ? "on" : "off");
  $("hostSpeakToggleBtn").textContent = hostSpeakMuted ? "Unmute Mac Speaker" : "Mute Mac Speaker";
  $("brainVoiceToggleBtn").textContent = brainVoiceOn ? "Turn Brain Voice Off" : "Turn Brain Voice On";
  syncMasterVoiceUI();
}

function msgKey(item) {
  if (item.id) return "id:" + item.id;
  return (item.role || "") + "|" + (item.speaker || "") + "|" + (item.text || "");
}

function appendMessage(item, allowSpeak) {
  const key = msgKey(item);
  if (seenKeys.has(key)) return;
  seenKeys.add(key);

  const el = document.createElement("div");
  const role = item.role || "golem";
  el.className = "msg " + role;

  const meta = document.createElement("div");
  meta.className = "msg-meta";
  const who = document.createElement("span");
  who.textContent = item.speaker || (role === "human" ? "You" : (role === "percept" ? "Perception" : "GOLEM"));
  const ts = document.createElement("span");
  const dt = item.ts ? new Date(item.ts * 1000) : new Date();
  ts.textContent = dt.toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" });
  meta.appendChild(who);
  meta.appendChild(ts);
  el.appendChild(meta);

  if (item.text) {
    const body = document.createElement("div");
    body.textContent = item.text;
    el.appendChild(body);
  }
  if (item.thumbUrl) {
    const img = document.createElement("img");
    img.className = "thumb";
    img.src = item.thumbUrl;
    el.appendChild(img);
  }
  if (item.percept) {
    const p = item.percept;
    if (p.recognized) {
      const rec = document.createElement("div");
      rec.style.marginTop = "4px";
      rec.textContent = "Recognized: " + p.recognized;
      el.appendChild(rec);
    }
    if (p.audio_summary) {
      const aud = document.createElement("div");
      aud.style.marginTop = "4px";
      aud.textContent = p.audio_summary;
      el.appendChild(aud);
    }
    if (Array.isArray(p.features) && p.features.length) {
      const fl = document.createElement("div");
      fl.className = "feat-list";
      p.features.slice(0, 8).forEach((f) => {
        const ch = document.createElement("span");
        ch.className = "feat-chip";
        ch.textContent = f;
        fl.appendChild(ch);
      });
      el.appendChild(fl);
    }
  }
  const feed = $("feed");
  feed.appendChild(el);
  feed.scrollTop = feed.scrollHeight;

  if (allowSpeak && role === "golem" && item.text) {
    speakText(item.text);
  }
}

function updatePeerUI(ctrl, st) {
  const paused = !!(ctrl && ctrl.paused);
  currentPeerPaused = paused;
  $("peerToggleBtn").textContent = paused ? "Resume Peer" : "Pause Peer";
  const label = st && st.state ? st.state : (paused ? "paused" : "idle");
  const bk = (ctrl && ctrl.backend) || (st && st.backend) || "";
  $("peerPill").textContent = "peer: " + label + (bk ? " (" + bk + ")" : "");
  $("peerStatusLine").textContent = st
    ? "Status: " + st.state + " | Turns: " + (st.turns || 0) + (st.last_error ? " | Error: " + st.last_error : "")
    : "Peer adapter offline or waiting for heartbeat.";
  if (ctrl) {
    if (ctrl.backend) $("peerBackend").value = ctrl.backend;
    $("peerModel").value = ctrl.model || "";
    $("peerTopic").value = ctrl.topic || "";
    $("peerInterval").value = ctrl.interval || 120;
  }
}

function updateStats(status, chem) {
  const grid = $("statGrid");
  grid.innerHTML = "";
  const items = [];
  if (status) {
    items.push(["Concepts", status.Concepts ?? status.concepts ?? "?"]);
    items.push(["Words", status.Words ?? status.words ?? "?"]);
    items.push(["Fragments", status.Fragments ?? status.fragments ?? "?"]);
    items.push(["Nights", status.Nights ?? status.nights ?? "?"]);
  }
  if (chem) {
    items.push(["Dopamine", Number(chem.Dopamine ?? 0).toFixed(2)]);
    items.push(["Serotonin", Number(chem.Serotonin ?? 0).toFixed(2)]);
  }
  items.forEach(([k, v]) => {
    const b = document.createElement("div");
    b.className = "stat-box";
    b.textContent = k + ": " + v;
    grid.appendChild(b);
  });
}

async function loadState() {
  const res = await fetch("/api/state");
  if (res.status === 401) {
    showAuth("");
    return false;
  }
  const data = await res.json();
  showApp();
  $("feed").innerHTML = "";
  seenKeys.clear();
  (data.history || []).forEach((it) => appendMessage(it, false));
  updateStats(data.status, data.chem);
  updatePeerUI(data.peer_control, data.peer_status);
  updateVoiceUI(data.voice);
  connectStream();
  return true;
}

function connectStream() {
  if (eventSrc) eventSrc.close();
  eventSrc = new EventSource("/api/stream");
  eventSrc.onopen = () => {
    $("connDot").className = "dot online";
  };
  eventSrc.onerror = () => {
    $("connDot").className = "dot err";
  };
  eventSrc.addEventListener("chat", (e) => {
    try {
      appendMessage(JSON.parse(e.data), true);
    } catch (_) {}
  });
  eventSrc.addEventListener("peer", (e) => {
    try {
      const p = JSON.parse(e.data);
      updatePeerUI(p.peer_control, p.peer_status);
    } catch (_) {}
  });
  eventSrc.addEventListener("voice", (e) => {
    try {
      updateVoiceUI(JSON.parse(e.data));
    } catch (_) {}
  });
}

$("loginForm").addEventListener("submit", async (e) => {
  e.preventDefault();
  $("authErr").textContent = "";
  const res = await fetch("/api/login", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ token: $("tokenInput").value }),
  });
  if (!res.ok) {
    const err = await res.json().catch(() => ({}));
    $("authErr").textContent = err.error || "Invalid token";
    return;
  }
  $("tokenInput").value = "";
  await loadState();
});

$("logoutBtn").addEventListener("click", async () => {
  await fetch("/api/logout", { method: "POST" });
  if (eventSrc) eventSrc.close();
  $("drawerBackdrop").classList.add("hidden");
  showAuth("Signed out.");
});

$("langSel").addEventListener("change", () => {
  currentLang = $("langSel").value;
  localStorage.setItem("golem_lang", currentLang);
});

$("ttsBtn").addEventListener("click", () => {
  speakEnabled = !speakEnabled;
  localStorage.setItem("golem_speak", speakEnabled ? "1" : "0");
  if (!speakEnabled) cancelLocalAudio();
  updateVoiceUI({});
});

$("masterVoiceBtn").addEventListener("click", async () => {
  const currentlyOn = (!hostSpeakMuted && brainVoiceOn) || speakEnabled;
  if (currentlyOn) {
    speakEnabled = false;
    localStorage.setItem("golem_speak", "0");
    cancelLocalAudio();
    await postVoice({ host_muted: true });
  } else {
    speakEnabled = true;
    localStorage.setItem("golem_speak", "1");
    await postVoice({ host_muted: false, brain_voice: true });
  }
});

$("camBtn").addEventListener("click", () => $("photoInput").click());
$("clearAttachBtn").addEventListener("click", () => {
  pendingImage = null;
  $("attachBar").classList.add("hidden");
  $("photoInput").value = "";
});

$("photoInput").addEventListener("change", () => {
  const file = $("photoInput").files && $("photoInput").files[0];
  if (!file) return;
  const reader = new FileReader();
  reader.onload = () => {
    const dataUrl = String(reader.result || "");
    const b64 = dataUrl.includes(",") ? dataUrl.split(",", 2)[1] : dataUrl;
    pendingImage = { data_b64: b64, mime: file.type || "image/jpeg", thumbUrl: dataUrl };
    $("attachPreview").src = dataUrl;
    $("attachBar").classList.remove("hidden");
  };
  reader.readAsDataURL(file);
});

async function sendText(text) {
  const res = await fetch("/api/tell", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ content: text, lang: currentLang }),
  });
  if (res.status === 401) return showAuth("Session expired.");
  const data = await res.json();
  if (data.human_item) appendMessage(data.human_item, false);
  if (data.golem_item) appendMessage(data.golem_item, true);
}

async function sendPendingImage(askText) {
  const img = pendingImage;
  pendingImage = null;
  $("attachBar").classList.add("hidden");
  $("photoInput").value = "";
  appendMessage({
    id: "local-" + Date.now(),
    role: "human",
    speaker: "You",
    text: askText || "Shown image",
    thumbUrl: img.thumbUrl,
    ts: Date.now() / 1000,
  }, false);
  const res = await fetch("/api/see", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({
      data_b64: img.data_b64,
      mime: img.mime,
      ask: askText,
      lang: currentLang,
    }),
  });
  if (res.status === 401) return showAuth("Session expired.");
  const data = await res.json();
  if (data.percept_item) appendMessage(data.percept_item, false);
  if (data.golem_item) appendMessage(data.golem_item, true);
}

$("composer").addEventListener("submit", async (e) => {
  e.preventDefault();
  const text = $("msgInput").value.trim();
  $("msgInput").value = "";
  if (pendingImage) {
    await sendPendingImage(text);
    return;
  }
  if (!text) return;
  await sendText(text);
});

// Sound clip recorder -> GOLEM DSP hearing
$("earBtn").addEventListener("click", async () => {
  if (mediaRec && mediaRec.state === "recording") {
    mediaRec.stop();
    $("earBtn").classList.remove("recording");
    return;
  }
  if (!navigator.mediaDevices || !navigator.mediaDevices.getUserMedia) {
    alert("Audio recording is not supported in this browser context.");
    return;
  }
  try {
    recStream = await navigator.mediaDevices.getUserMedia({ audio: true });
    recChunks = [];
    mediaRec = new MediaRecorder(recStream);
    mediaRec.ondataavailable = (ev) => { if (ev.data.size > 0) recChunks.push(ev.data); };
    mediaRec.onstop = async () => {
      if (recStream) recStream.getTracks().forEach((t) => t.stop());
      const mime = mediaRec.mimeType || "audio/webm";
      const blob = new Blob(recChunks, { type: mime });
      const reader = new FileReader();
      reader.onload = async () => {
        const dataUrl = String(reader.result || "");
        const b64 = dataUrl.includes(",") ? dataUrl.split(",", 2)[1] : dataUrl;
        const ask = $("msgInput").value.trim();
        $("msgInput").value = "";
        const res = await fetch("/api/hear", {
          method: "POST",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify({ data_b64: b64, mime, ask, lang: currentLang }),
        });
        const data = await res.json();
        if (data.percept_item) appendMessage(data.percept_item, false);
        if (data.golem_item) appendMessage(data.golem_item, true);
      };
      reader.readAsDataURL(blob);
    };
    mediaRec.start();
    $("earBtn").classList.add("recording");
  } catch (err) {
    alert("Microphone access failed: " + err.message);
  }
});

// Speech dictation -> text chat
$("micBtn").addEventListener("click", () => {
  const SR = window.SpeechRecognition || window.webkitSpeechRecognition;
  if (!SR) {
    alert("Speech recognition is not supported in this browser; use the sound button or keyboard dictation.");
    return;
  }
  if (speechRec) {
    speechRec.stop();
    speechRec = null;
    $("micBtn").classList.remove("recording");
    return;
  }
  speechRec = new SR();
  const map = { en: "en-US", tr: "tr-TR", la: "la", es: "es-ES" };
  speechRec.lang = map[currentLang] || "en-US";
  speechRec.interimResults = false;
  speechRec.onresult = (ev) => {
    const t = ev.results && ev.results[0] && ev.results[0][0] && ev.results[0][0].transcript;
    if (t) sendText(t.trim());
  };
  speechRec.onend = () => {
    speechRec = null;
    $("micBtn").classList.remove("recording");
  };
  $("micBtn").classList.add("recording");
  speechRec.start();
});

$("drawerBtn").addEventListener("click", () => $("drawerBackdrop").classList.remove("hidden"));
$("closeDrawerBtn").addEventListener("click", () => $("drawerBackdrop").classList.add("hidden"));
$("drawerBackdrop").addEventListener("click", (e) => {
  if (e.target === $("drawerBackdrop")) $("drawerBackdrop").classList.add("hidden");
});
$("refreshStateBtn").addEventListener("click", () => loadState());

async function postPeer(patch) {
  const res = await fetch("/api/peer", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(patch),
  });
  const data = await res.json();
  updatePeerUI(data.peer_control, data.peer_status);
}

$("peerToggleBtn").addEventListener("click", () => postPeer({ paused: !currentPeerPaused }));
$("peerNudgeBtn").addEventListener("click", () => postPeer({ nudge: true }));
$("peerSaveBtn").addEventListener("click", () => postPeer({
  backend: $("peerBackend").value,
  model: $("peerModel").value.trim(),
  topic: $("peerTopic").value.trim(),
  interval: Number($("peerInterval").value) || 120,
  lang: currentLang,
}));

async function postVoice(payload) {
  const res = await fetch("/api/voice", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(payload),
  });
  const data = await res.json();
  updateVoiceUI(data.voice);
}

async function stopAllSpeech() {
  cancelLocalAudio();
  await postVoice({ action: "stop" });
}

$("stopSpeakBtn").addEventListener("click", stopAllSpeech);
$("drawerStopSpeakBtn").addEventListener("click", stopAllSpeech);
$("hostSpeakToggleBtn").addEventListener("click", () => postVoice({ host_muted: !hostSpeakMuted }));
$("brainVoiceToggleBtn").addEventListener("click", () => postVoice({ brain_voice: !brainVoiceOn }));

loadState();
</script>
</body>
</html>
"""


def default_sign(req):
    binary = os.environ.get("GOLEM_BIN", "golem")
    out = subprocess.run(
        [binary, "sign"],
        input=json.dumps(req).encode(),
        capture_output=True,
    )
    if out.returncode != 0:
        raise OSError(out.stderr.decode().strip() or "golem sign failed")
    return out.stdout.strip()


def _atomic_write_json(path, data):
    parent = os.path.dirname(os.path.abspath(path))
    if parent:
        os.makedirs(parent, exist_ok=True)
    tmp = f"{path}.tmp.{os.getpid()}.{threading.get_ident()}"
    with open(tmp, "w", encoding="utf-8") as f:
        json.dump(data, f, indent=2)
    os.replace(tmp, path)


def _strip_data_url(b64_str):
    s = (b64_str or "").strip()
    if s.startswith("data:") and "," in s:
        s = s.split(",", 1)[1]
    return base64.b64decode(s)


def transcode_image_to_png(raw_bytes, mime):
    low = (mime or "").lower().split(";")[0].strip()
    if low in ("image/png", "image/jpeg", "image/jpg"):
        out_mime = "image/jpeg" if low == "image/jpg" else low
        return raw_bytes, out_mime
    with tempfile.TemporaryDirectory(prefix="golem-webimg-") as tmp:
        src = os.path.join(tmp, "in.bin")
        dst = os.path.join(tmp, "out.png")
        with open(src, "wb") as f:
            f.write(raw_bytes)
        if shutil.which("sips"):
            r = subprocess.run(["sips", "-s", "format", "png", src, "--out", dst],
                               stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
            if r.returncode == 0 and os.path.exists(dst):
                with open(dst, "rb") as f:
                    return f.read(), "image/png"
        if shutil.which("ffmpeg"):
            subprocess.run(["ffmpeg", "-y", "-i", src, dst],
                           stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, check=True)
            with open(dst, "rb") as f:
                return f.read(), "image/png"
    raise RuntimeError(f"cannot transcode image mime {mime!r}: install ffmpeg or sips")


def transcode_audio_to_wav(raw_bytes, mime):
    low = (mime or "").lower().split(";")[0].strip()
    if low in ("audio/wav", "audio/wave", "audio/x-wav"):
        return raw_bytes
    if not shutil.which("ffmpeg"):
        raise RuntimeError(f"ffmpeg is required to transcode audio mime {mime!r} to WAV")
    ext = ".webm"
    if "mp4" in low or "m4a" in low or "aac" in low:
        ext = ".m4a"
    elif "ogg" in low:
        ext = ".ogg"
    elif "mpeg" in low or "mp3" in low:
        ext = ".mp3"
    with tempfile.TemporaryDirectory(prefix="golem-webaud-") as tmp:
        src = os.path.join(tmp, "in" + ext)
        dst = os.path.join(tmp, "out.wav")
        with open(src, "wb") as f:
            f.write(raw_bytes)
        subprocess.run(
            ["ffmpeg", "-y", "-i", src, "-vn", "-ac", "1", "-ar", "16000",
             "-t", "20", "-f", "wav", dst],
            stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, check=True,
        )
        with open(dst, "rb") as f:
            return f.read()


def synthesize_tts_wav(text, lang="en"):
    if not text:
        return b""
    clean = " ".join(text.split())[:300]
    with tempfile.TemporaryDirectory(prefix="golem-webtts-") as tmp:
        if shutil.which("say") and shutil.which("ffmpeg"):
            aiff = os.path.join(tmp, "say.aiff")
            wav = os.path.join(tmp, "say.wav")
            subprocess.run(["say", "-o", aiff, clean],
                           stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, check=True)
            subprocess.run(["ffmpeg", "-y", "-i", aiff, "-ac", "1", "-ar", "16000", "-f", "wav", wav],
                           stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, check=True)
            with open(wav, "rb") as f:
                return f.read()
    raise RuntimeError("server TTS requires macOS say and ffmpeg")


class WebChatState:
    def __init__(self, daemon_addr, token, control_file="", signer=None):
        self.daemon_addr = daemon_addr
        self.token = token
        self.session_secret = hashlib.sha256(("golem-web:" + token).encode()).digest()
        self.control_file = control_file
        self.signer = signer or default_sign
        self.lock = threading.Lock()
        self.history = deque(maxlen=120)
        self.seq = 0
        self.subscribers = set()
        self.login_failures = {}
        self.stop_event = threading.Event()
        self._recent_dedup = {}

    def send_daemon(self, req, timeout=30):
        host, port = self.daemon_addr.rsplit(":", 1)
        payload = self.signer(req) + b"\n"
        with socket.create_connection((host, int(port)), timeout=timeout) as s:
            s.sendall(payload)
            line = s.makefile("rb").readline()
        if not line:
            return {"ok": False, "error": "empty reply from daemon"}
        return json.loads(line.decode("utf-8", errors="replace"))

    def make_session_cookie_value(self):
        exp = int(time.time()) + SESSION_TTL_SEC
        msg = f"{exp}".encode()
        sig = hmac.new(self.session_secret, msg, hashlib.sha256).hexdigest()
        return f"{exp}.{sig}"

    def verify_session_cookie_value(self, val):
        if not val or "." not in val:
            return False
        exp_str, sig = val.split(".", 1)
        try:
            exp = int(exp_str)
        except ValueError:
            return False
        if exp < int(time.time()):
            return False
        want = hmac.new(self.session_secret, exp_str.encode(), hashlib.sha256).hexdigest()
        return hmac.compare_digest(sig, want)

    def check_auth(self, headers):
        auth = headers.get("Authorization", "")
        if auth.startswith("Bearer "):
            tok = auth[7:].strip()
            if tok and hmac.compare_digest(tok, self.token):
                return True
        raw_cookie = headers.get("Cookie", "")
        if raw_cookie:
            c = SimpleCookie()
            try:
                c.load(raw_cookie)
            except Exception:
                return False
            if "golem_session" in c and self.verify_session_cookie_value(c["golem_session"].value):
                return True
        return False

    def record_chat(self, role, speaker, text, percept=None):
        now = time.time()
        dedup_key = (role, speaker, (text or "").strip())
        with self.lock:
            prev_ts = self._recent_dedup.get(dedup_key, 0.0)
            if text and not percept and (now - prev_ts) < 2.5:
                return None
            self._recent_dedup[dedup_key] = now
            self.seq += 1
            item = {
                "id": f"m-{self.seq}",
                "role": role,
                "speaker": speaker,
                "text": text,
                "ts": now,
            }
            if percept:
                item["percept"] = percept
            self.history.append(item)
            subs = list(self.subscribers)
        self._fanout(subs, "chat", item)
        return item

    def broadcast_peer(self):
        ctrl, st = self.read_peer()
        with self.lock:
            subs = list(self.subscribers)
        self._fanout(subs, "peer", {"peer_control": ctrl, "peer_status": st})

    def _fanout(self, subs, event_name, payload):
        for q in subs:
            try:
                q.put_nowait((event_name, payload))
            except queue.Full:
                pass

    def subscribe_queue(self):
        q = queue.Queue(maxsize=200)
        with self.lock:
            self.subscribers.add(q)
        return q

    def unsubscribe_queue(self, q):
        with self.lock:
            self.subscribers.discard(q)

    def read_peer(self):
        ctrl = {}
        st = None
        if self.control_file and os.path.exists(self.control_file):
            try:
                with open(self.control_file, "r", encoding="utf-8") as f:
                    ctrl = json.load(f)
            except (OSError, json.JSONDecodeError):
                ctrl = {}
        sp = ""
        if self.control_file:
            sp = self.control_file[:-5] + ".status.json" if self.control_file.endswith(".json") else self.control_file + ".status.json"
        if sp and os.path.exists(sp):
            try:
                with open(sp, "r", encoding="utf-8") as f:
                    st = json.load(f)
            except (OSError, json.JSONDecodeError):
                st = None
        return ctrl, st

    def update_peer(self, patch):
        if not self.control_file:
            return {}, None
        ctrl, _ = self.read_peer()
        for k in ("paused", "active", "backend", "model", "lang", "topic", "interval",
                  "human_activity_at", "host_speak_muted"):
            if k in patch and patch[k] is not None:
                ctrl[k] = patch[k]
        if patch.get("nudge"):
            ctrl["nudge_seq"] = int(ctrl.get("nudge_seq") or 0) + 1
        if patch.get("stop_speak"):
            ctrl["stop_speak_seq"] = int(ctrl.get("stop_speak_seq") or 0) + 1
        _atomic_write_json(self.control_file, ctrl)
        self.broadcast_peer()
        return self.read_peer()

    def broadcast_voice(self, voice_obj):
        with self.lock:
            subs = list(self.subscribers)
        self._fanout(subs, "voice", voice_obj)

    def read_voice_state(self, status_resp=None):
        ctrl, _ = self.read_peer()
        host_muted = bool(ctrl.get("host_speak_muted", False))
        brain_voice = True
        if status_resp and isinstance(status_resp.get("voice"), dict):
            v = status_resp["voice"]
            if "enabled" in v:
                brain_voice = bool(v["enabled"])
            elif "Enabled" in v:
                brain_voice = bool(v["Enabled"])
        return {"host_muted": host_muted, "brain_voice": brain_voice}

    def mark_human_activity(self):
        if self.control_file:
            self.update_peer({"human_activity_at": time.time()})

    def start_daemon_stream(self):
        t = threading.Thread(target=self._daemon_stream_loop, daemon=True)
        t.start()
        return t

    def _daemon_stream_loop(self):
        while not self.stop_event.is_set():
            try:
                host, port = self.daemon_addr.rsplit(":", 1)
                with socket.create_connection((host, int(port)), timeout=15) as s:
                    s.settimeout(None)
                    s.sendall(self.signer({"cmd": "subscribe"}) + b"\n")
                    buf = bytearray()
                    while not self.stop_event.is_set():
                        ready, _, _ = select.select([s], [], [], 1.0)
                        if not ready:
                            continue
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
                            ev_type = ev.get("ev")
                            text = (ev.get("tpl") or ev.get("cue") or "").strip()
                            if not text:
                                continue
                            if ev_type == "heard":
                                spk = (ev.get("cue") or "You").strip()
                                role = "human" if spk in ("", "architect", "operator", "You") else "peer"
                                label = "You" if role == "human" else spk
                                self.record_chat(role, label, text)
                            elif ev_type == "say":
                                ch = (ev.get("channel") or "").strip().lower()
                                if ch == "thought" or text.lower().startswith("i was thinking:"):
                                    self.record_chat("thought", "GOLEM (thought)", text)
                                elif ch == "percept" or ch.startswith(("vision:", "hearing:")):
                                    self.record_chat("percept", "Perception", text)
                                else:
                                    self.record_chat("golem", "GOLEM", text)
            except Exception:
                self.stop_event.wait(2.0)


class _Handler(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def log_message(self, format, *args):
        # Suppress default HTTP access logging so tokens/headers never leak into logs.
        pass

    @property
    def state(self):
        return self.server.web_state

    def _send_bytes(self, code, ctype, data, extra_headers=None):
        self.send_response(code)
        self.send_header("Content-Type", ctype)
        self.send_header("Content-Length", str(len(data)))
        self.send_header("Cache-Control", "no-store")
        if extra_headers:
            for k, v in extra_headers.items():
                self.send_header(k, v)
        self.end_headers()
        self.wfile.write(data)

    def _send_json(self, code, obj, extra_headers=None):
        self._send_bytes(code, "application/json; charset=utf-8", json.dumps(obj).encode("utf-8"), extra_headers)

    def _read_json(self):
        try:
            length = int(self.headers.get("Content-Length", "0"))
        except ValueError:
            raise ValueError("invalid content-length")
        if length < 0 or length > MAX_BODY_BYTES:
            raise ValueError("request body too large")
        raw = self.rfile.read(length) if length > 0 else b"{}"
        return json.loads(raw.decode("utf-8"))

    def _require_auth(self):
        if not self.state.check_auth(self.headers):
            self._send_json(401, {"ok": False, "error": "unauthorized"})
            return False
        return True

    def do_GET(self):
        path = self.path.split("?", 1)[0]
        if path == "/" or path == "/index.html":
            self._send_bytes(200, "text/html; charset=utf-8", INDEX_HTML.encode("utf-8"))
            return
        if path == "/manifest.webmanifest":
            self._send_bytes(200, "application/manifest+json; charset=utf-8", MANIFEST_JSON.encode("utf-8"))
            return
        if path == "/icon.svg":
            self._send_bytes(200, "image/svg+xml", ICON_SVG.encode("utf-8"))
            return
        if path == "/api/health":
            self._send_json(200, {"ok": True})
            return
        if not self._require_auth():
            return

        if path == "/api/state":
            status_resp = {}
            try:
                status_resp = self.state.send_daemon({"cmd": "status"}, timeout=10)
            except Exception as err:
                status_resp = {"ok": False, "error": str(err)}
            ctrl, st = self.state.read_peer()
            voice_state = self.state.read_voice_state(status_resp)
            with self.state.lock:
                hist = list(self.state.history)
            self._send_json(200, {
                "ok": True,
                "status": status_resp.get("status"),
                "chem": status_resp.get("chem"),
                "voice": voice_state,
                "history": hist,
                "peer_control": ctrl,
                "peer_status": st,
            })
            return

        if path == "/api/peer":
            ctrl, st = self.state.read_peer()
            self._send_json(200, {"ok": True, "peer_control": ctrl, "peer_status": st})
            return

        if path == "/api/stream":
            self.send_response(200)
            self.send_header("Content-Type", "text/event-stream")
            self.send_header("Cache-Control", "no-cache")
            self.send_header("Connection", "keep-alive")
            self.end_headers()
            q = self.state.subscribe_queue()
            try:
                self.wfile.write(b": connected\n\n")
                self.wfile.flush()
                while not self.state.stop_event.is_set():
                    try:
                        ev_name, payload = q.get(timeout=20.0)
                        msg = f"event: {ev_name}\ndata: {json.dumps(payload)}\n\n".encode("utf-8")
                        self.wfile.write(msg)
                        self.wfile.flush()
                    except queue.Empty:
                        self.wfile.write(b": ping\n\n")
                        self.wfile.flush()
            except (BrokenPipeError, ConnectionResetError, OSError):
                pass
            finally:
                self.state.unsubscribe_queue(q)
            return

        self._send_json(404, {"ok": False, "error": "not found"})

    def do_POST(self):
        path = self.path.split("?", 1)[0]
        if path == "/api/login":
            ip = self.client_address[0]
            now = time.time()
            with self.state.lock:
                fails = [t for t in self.state.login_failures.get(ip, []) if now - t < 60.0]
                self.state.login_failures[ip] = fails
                if len(fails) >= 12:
                    self._send_json(429, {"ok": False, "error": "too many failed attempts"})
                    return
            try:
                body = self._read_json()
            except Exception:
                self._send_json(400, {"ok": False, "error": "invalid json"})
                return
            tok = str(body.get("token") or "").strip()
            if not tok or not hmac.compare_digest(tok, self.state.token):
                with self.state.lock:
                    self.state.login_failures.setdefault(ip, []).append(now)
                self._send_json(401, {"ok": False, "error": "invalid access token"})
                return
            val = self.state.make_session_cookie_value()
            cookie = f"golem_session={val}; Path=/; HttpOnly; SameSite=Strict; Max-Age={SESSION_TTL_SEC}"
            if self.headers.get("X-Forwarded-Proto", "").lower() == "https":
                cookie += "; Secure"
            self._send_json(200, {"ok": True}, {"Set-Cookie": cookie})
            return

        if path == "/api/logout":
            self._send_json(200, {"ok": True}, {
                "Set-Cookie": "golem_session=; Path=/; HttpOnly; SameSite=Strict; Max-Age=0",
            })
            return

        if not self._require_auth():
            return

        try:
            body = self._read_json()
        except Exception as err:
            self._send_json(400, {"ok": False, "error": str(err)})
            return

        if path == "/api/tell":
            content = str(body.get("content") or "").strip()
            lang = str(body.get("lang") or "").strip()
            if not content:
                self._send_json(400, {"ok": False, "error": "content is required"})
                return
            self.state.mark_human_activity()
            human_item = self.state.record_chat("human", "You", content)
            req = {"cmd": "tell", "content": content}
            if lang and lang != "en":
                req["lang"] = lang
            try:
                resp = self.state.send_daemon(req, timeout=30)
            except Exception as err:
                self._send_json(502, {"ok": False, "error": str(err)})
                return
            golem_item = None
            if resp.get("say"):
                golem_item = self.state.record_chat("golem", "GOLEM", resp["say"], resp.get("percept"))
            self._send_json(200, {"ok": bool(resp.get("ok")), "say": resp.get("say", ""), "human_item": human_item, "golem_item": golem_item, "error": resp.get("error", "")})
            return

        if path == "/api/see":
            try:
                raw = _strip_data_url(body.get("data_b64"))
                mime = str(body.get("mime") or "image/png")
                raw, mime = transcode_image_to_png(raw, mime)
            except Exception as err:
                self._send_json(400, {"ok": False, "error": str(err)})
                return
            b64 = base64.b64encode(raw).decode("ascii")
            ask = str(body.get("ask") or "").strip()
            caption = str(body.get("caption") or "").strip()
            lang = str(body.get("lang") or "").strip()
            channel = str(body.get("channel") or "vision").strip()
            lang_arg = "" if lang in ("", "en") else lang
            if ask:
                req = {
                    "cmd": "tell",
                    "content": ask,
                    "lang": lang_arg,
                    "frames": [{"kind": "image", "channel": channel, "mime": mime, "data": b64, "caption": caption}],
                }
            else:
                req = {"cmd": "see", "channel": channel, "mime": mime, "lang": lang_arg, "content": caption, "media": b64}
            self.state.mark_human_activity()
            try:
                resp = self.state.send_daemon(req, timeout=30)
            except Exception as err:
                self._send_json(502, {"ok": False, "error": str(err)})
                return
            percept = resp.get("percept")
            percept_item = None
            if percept:
                percept_item = self.state.record_chat("percept", "Vision", percept.get("caption") or "Observed image", percept)
            golem_item = None
            if resp.get("say"):
                golem_item = self.state.record_chat("golem", "GOLEM", resp["say"])
            self._send_json(200, {"ok": bool(resp.get("ok")), "say": resp.get("say", ""), "percept": percept, "percept_item": percept_item, "golem_item": golem_item, "error": resp.get("error", "")})
            return

        if path == "/api/hear":
            try:
                raw = _strip_data_url(body.get("data_b64"))
                mime = str(body.get("mime") or "audio/webm")
                wav_bytes = transcode_audio_to_wav(raw, mime)
            except Exception as err:
                self._send_json(400, {"ok": False, "error": str(err)})
                return
            b64 = base64.b64encode(wav_bytes).decode("ascii")
            ask = str(body.get("ask") or "").strip()
            lang = str(body.get("lang") or "").strip()
            channel = str(body.get("channel") or "hearing").strip()
            lang_arg = "" if lang in ("", "en") else lang
            if ask:
                req = {
                    "cmd": "tell",
                    "content": ask,
                    "lang": lang_arg,
                    "frames": [{"kind": "audio", "channel": channel, "mime": "audio/wav", "data": b64}],
                }
            else:
                req = {"cmd": "hear", "channel": channel, "lang": lang_arg, "mime": "audio/wav", "media": b64}
            self.state.mark_human_activity()
            try:
                resp = self.state.send_daemon(req, timeout=30)
            except Exception as err:
                self._send_json(502, {"ok": False, "error": str(err)})
                return
            percept = resp.get("percept")
            percept_item = None
            if percept:
                percept_item = self.state.record_chat("percept", "Hearing", percept.get("caption") or percept.get("audio_summary") or "Heard audio", percept)
            golem_item = None
            if resp.get("say"):
                golem_item = self.state.record_chat("golem", "GOLEM", resp["say"])
            self._send_json(200, {"ok": bool(resp.get("ok")), "say": resp.get("say", ""), "percept": percept, "percept_item": percept_item, "golem_item": golem_item, "error": resp.get("error", "")})
            return

        if path == "/api/tts":
            text = str(body.get("text") or "").strip()
            lang = str(body.get("lang") or "en").strip()
            try:
                wav_bytes = synthesize_tts_wav(text, lang)
            except Exception as err:
                self._send_json(501, {"ok": False, "error": str(err)})
                return
            self._send_bytes(200, "audio/wav", wav_bytes)
            return

        if path == "/api/peer":
            if "trust_weight" in body and body.get("source"):
                try:
                    self.state.send_daemon({
                        "cmd": "trust",
                        "query": str(body["source"]),
                        "weight": float(body["trust_weight"]),
                    }, timeout=10)
                except Exception as err:
                    self._send_json(502, {"ok": False, "error": str(err)})
                    return
            ctrl, st = self.state.update_peer(body)
            self._send_json(200, {"ok": True, "peer_control": ctrl, "peer_status": st})
            return

        if path == "/api/voice":
            voice_info = self.state.read_voice_state()
            if body.get("action") == "stop":
                self.state.update_peer({"stop_speak": True})
                voice_info["stop"] = True
            if "host_muted" in body:
                muted = bool(body["host_muted"])
                patch = {"host_speak_muted": muted}
                if muted:
                    patch["stop_speak"] = True
                self.state.update_peer(patch)
                voice_info["host_muted"] = muted
                if muted:
                    voice_info["stop"] = True
            if "brain_voice" in body:
                want = bool(body["brain_voice"])
                try:
                    vresp = self.state.send_daemon({
                        "cmd": "voice",
                        "arg": "on" if want else "off",
                    }, timeout=10)
                    voice_info["brain_voice"] = want
                    if isinstance(vresp.get("voice"), dict) and "enabled" in vresp["voice"]:
                        voice_info["brain_voice"] = bool(vresp["voice"]["enabled"])
                except Exception as err:
                    self._send_json(502, {"ok": False, "error": str(err)})
                    return
            else:
                try:
                    vresp = self.state.send_daemon({"cmd": "voice", "arg": "status"}, timeout=5)
                    if isinstance(vresp.get("voice"), dict) and "enabled" in vresp["voice"]:
                        voice_info["brain_voice"] = bool(vresp["voice"]["enabled"])
                except Exception:
                    pass
            self.state.broadcast_voice(voice_info)
            self._send_json(200, {"ok": True, "voice": voice_info})
            return

        self._send_json(404, {"ok": False, "error": "not found"})


class GolemWebServer(ThreadingHTTPServer):
    allow_reuse_address = True
    daemon_threads = True

    def __init__(self, server_address, web_state):
        self.web_state = web_state
        super().__init__(server_address, _Handler)


def ensure_token(token_file):
    env_tok = os.environ.get("GOLEM_WEB_TOKEN", "").strip()
    if env_tok:
        return env_tok
    if token_file and os.path.exists(token_file):
        with open(token_file, "r", encoding="utf-8") as f:
            tok = f.read().strip()
        if tok:
            return tok
    tok = secrets.token_urlsafe(24)
    if token_file:
        parent = os.path.dirname(os.path.abspath(token_file))
        if parent:
            os.makedirs(parent, exist_ok=True)
        fd = os.open(token_file, os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600)
        with os.fdopen(fd, "w", encoding="utf-8") as f:
            f.write(tok + "\n")
    return tok


def make_server(listen_host, listen_port, daemon_addr, token, control_file="", signer=None):
    state = WebChatState(daemon_addr, token, control_file=control_file, signer=signer)
    srv = GolemWebServer((listen_host, listen_port), state)
    return srv, state


def main():
    ap = argparse.ArgumentParser(description="Private Mobile PWA gateway for GOLEM")
    ap.add_argument("--listen", default="127.0.0.1:8788", help="local HTTP listen address (default 127.0.0.1:8788)")
    ap.add_argument("--addr", default="127.0.0.1:7788", help="GOLEM daemon signed TCP address")
    ap.add_argument("--token-file", default=os.path.expanduser("~/.golem/webchat.token"), help="path storing the access token (mode 0600)")
    ap.add_argument("--control-file", default=os.path.expanduser("~/.golem/peer-control.json"), help="shared AI peer control JSON file")
    args = ap.parse_args()

    host, port_str = args.listen.rsplit(":", 1)
    token = ensure_token(args.token_file)
    srv, state = make_server(host, int(port_str), args.addr, token, control_file=args.control_file)
    state.start_daemon_stream()
    print(f"golem-webchat: listening on http://{args.listen} (brain {args.addr}, token file {args.token_file})", flush=True)
    try:
        srv.serve_forever()
    except KeyboardInterrupt:
        pass
    finally:
        state.stop_event.set()
        srv.shutdown()
        srv.server_close()


if __name__ == "__main__":
    main()
