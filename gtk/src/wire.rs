#![allow(dead_code)]

use base64::{Engine as _, engine::general_purpose::STANDARD as B64};
use ed25519_dalek::{Signer, SigningKey};
use rand::rngs::OsRng;
use serde::{Deserialize, Serialize, Serializer};
use std::collections::HashMap;
use std::fs;
use std::io::{BufRead, BufReader, Write};
use std::net::TcpStream;
use std::os::unix::net::UnixStream;
use std::path::PathBuf;
use std::sync::{
    Arc, Mutex,
    atomic::{AtomicBool, Ordering},
};
use std::time::{Duration, SystemTime, UNIX_EPOCH};

fn is_zero_u64(v: &u64) -> bool {
    *v == 0
}
fn is_zero_i64(v: &i64) -> bool {
    *v == 0
}
fn is_false(v: &bool) -> bool {
    !*v
}
fn is_zero_f64(v: &f64) -> bool {
    *v == 0.0
}

fn serialize_go_f64<S: Serializer>(v: &f64, s: S) -> Result<S::Ok, S::Error> {
    if v.fract() == 0.0 && v.is_finite() && *v >= i64::MIN as f64 && *v <= i64::MAX as f64 {
        s.serialize_i64(*v as i64)
    } else {
        s.serialize_f64(*v)
    }
}

/// Request mirrors Go's `wire.Request` in exact field declaration order so
/// canonical JSON bytes match `wire.CanonicalBytes` byte-for-byte for Ed25519 signing.
#[derive(Debug, Clone, Default, Serialize)]
pub struct Request {
    pub cmd: String,
    #[serde(skip_serializing_if = "String::is_empty")]
    pub channel: String,
    #[serde(skip_serializing_if = "String::is_empty")]
    pub content: String,
    #[serde(skip_serializing_if = "String::is_empty")]
    pub query: String,
    #[serde(skip_serializing_if = "String::is_empty")]
    pub command: String,
    #[serde(skip_serializing_if = "String::is_empty")]
    pub lang: String,
    #[serde(skip_serializing_if = "String::is_empty")]
    pub source: String,
    #[serde(skip_serializing_if = "String::is_empty")]
    pub sig: String,
    #[serde(skip_serializing_if = "is_zero_i64")]
    pub ts: i64,
    #[serde(skip_serializing_if = "is_false")]
    pub mind: bool,
    #[serde(skip_serializing_if = "is_false")]
    pub say: bool,
    #[serde(skip_serializing_if = "is_false")]
    pub inflect: bool,
    #[serde(skip_serializing_if = "is_false")]
    pub force: bool,
    #[serde(skip_serializing_if = "String::is_empty")]
    pub arg: String,
    #[serde(skip_serializing_if = "is_zero_u64")]
    pub id: u64,
    #[serde(skip_serializing_if = "is_zero_f64", serialize_with = "serialize_go_f64")]
    pub weight: f64,
    #[serde(skip_serializing_if = "String::is_empty")]
    pub media: String,
    #[serde(skip_serializing_if = "String::is_empty")]
    pub mime: String,
    #[serde(skip_serializing_if = "Vec::is_empty")]
    pub frames: Vec<MediaPart>,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
pub struct MediaPart {
    #[serde(skip_serializing_if = "String::is_empty", default)]
    pub kind: String,
    #[serde(skip_serializing_if = "String::is_empty", default)]
    pub channel: String,
    #[serde(skip_serializing_if = "String::is_empty", default)]
    pub mime: String,
    #[serde(skip_serializing_if = "String::is_empty", default)]
    pub data: String,
    #[serde(skip_serializing_if = "String::is_empty", default)]
    pub caption: String,
}

#[derive(Debug, Clone, Default, Deserialize)]
pub struct Chem {
    #[serde(rename = "Dopamine", default)]
    pub dopamine: f64,
    #[serde(rename = "Noradrenaline", default)]
    pub noradrenaline: f64,
    #[serde(rename = "Serotonin", default)]
    pub serotonin: f64,
    #[serde(rename = "Oxytocin", default)]
    pub oxytocin: f64,
    #[serde(rename = "Adenosine", default)]
    pub adenosine: f64,
}

fn null_to_default<'de, D, T>(d: D) -> Result<T, D::Error>
where
    T: Default + Deserialize<'de>,
    D: serde::Deserializer<'de>,
{
    Ok(Option::<T>::deserialize(d)?.unwrap_or_default())
}

#[derive(Debug, Clone, Default, Deserialize)]
pub struct Response {
    #[serde(default)]
    pub ok: bool,
    #[serde(default, deserialize_with = "null_to_default")]
    pub error: String,
    pub status: Option<StatusInfo>,
    pub chem: Option<Chem>,
    #[serde(default, deserialize_with = "null_to_default")]
    pub fragments: Vec<FragmentInfo>,
    #[serde(default, deserialize_with = "null_to_default")]
    pub links: Vec<LinkInfo>,
    pub observe: Option<ObserveResult>,
    pub decision: Option<DecisionInfo>,
    #[serde(default, deserialize_with = "null_to_default")]
    pub audit: Vec<AuditInfo>,
    #[serde(default, deserialize_with = "null_to_default")]
    pub concepts: Vec<ConceptInfo>,
    pub cognition: Option<CognitionInfo>,
    pub health: Option<Health>,
    #[serde(default, deserialize_with = "null_to_default")]
    pub say: String,
    pub voice: Option<VoiceInfo>,
    #[serde(default, deserialize_with = "null_to_default")]
    pub senses: Vec<SenseInfo>,
    pub percept: Option<PerceptInfo>,
}

#[derive(Debug, Clone, Default, Deserialize)]
pub struct VoiceInfo {
    #[serde(default)]
    pub enabled: bool,
    #[serde(default, deserialize_with = "null_to_default")]
    pub name: String,
}

#[derive(Debug, Clone, Default, Deserialize)]
pub struct StatusInfo {
    #[serde(default)]
    pub pid: i32,
    #[serde(default)]
    pub uptime_sec: f64,
    #[serde(default)]
    pub fragments: i64,
    #[serde(default)]
    pub hot_fragments: i64,
    #[serde(default)]
    pub concepts: i64,
    #[serde(default)]
    pub words: i64,
    #[serde(default)]
    pub sleeps: i64,
    #[serde(default)]
    pub chem: Chem,
    #[serde(default, deserialize_with = "null_to_default")]
    pub channels: HashMap<String, ChannelStat>,
    #[serde(default)]
    pub execute_enabled: bool,
    #[serde(default)]
    pub voice_enabled: bool,
    #[serde(default, deserialize_with = "null_to_default")]
    pub voice_name: String,
    #[serde(default)]
    pub runtime_enabled: bool,
    #[serde(default, deserialize_with = "null_to_default")]
    pub goal: String,
}

#[derive(Debug, Clone, Default, Deserialize)]
pub struct ChannelStat {
    #[serde(default)]
    pub observed: i64,
    #[serde(default)]
    pub conscious: i64,
    #[serde(default)]
    pub subliminal: i64,
    #[serde(default)]
    pub suppressed: i64,
    #[serde(default)]
    pub dropped: i64,
}

#[derive(Debug, Clone, Default, Deserialize)]
pub struct FragmentInfo {
    #[serde(default)]
    pub id: u64,
    #[serde(default)]
    pub channel: String,
    #[serde(default)]
    pub content: String,
    #[serde(default)]
    pub template: String,
    #[serde(default)]
    pub surprise: f64,
    #[serde(default)]
    pub at_unix: i64,
    #[serde(default)]
    pub weight: f64,
    #[serde(default)]
    pub count: i64,
    #[serde(default)]
    pub kind: String,
    #[serde(default)]
    pub lang: String,
    #[serde(default)]
    pub category: String,
    #[serde(default)]
    pub activation: f64,
    #[serde(default)]
    pub links: i64,
    #[serde(default)]
    pub edited: bool,
}

#[derive(Debug, Clone, Default, Deserialize)]
pub struct LinkInfo {
    #[serde(default)]
    pub from: u64,
    #[serde(default)]
    pub to: u64,
    #[serde(default)]
    pub rel: String,
    #[serde(default)]
    pub weight: f64,
}

#[derive(Debug, Clone, Default, Deserialize)]
pub struct ConceptInfo {
    #[serde(default)]
    pub id: u64,
    #[serde(default, deserialize_with = "null_to_default")]
    pub gloss: String,
    #[serde(default, deserialize_with = "null_to_default")]
    pub category: String,
    #[serde(default, deserialize_with = "null_to_default")]
    pub names: Vec<String>,
    #[serde(default)]
    pub grounded: i64,
    #[serde(default)]
    pub heat: f64,
    #[serde(default, deserialize_with = "null_to_default")]
    pub features: Vec<String>,
}

#[derive(Debug, Clone, Default, Deserialize)]
pub struct CognitionInfo {
    #[serde(default)]
    pub concepts: i64,
    #[serde(default)]
    pub features: i64,
    #[serde(default)]
    pub floor: f64,
    #[serde(default)]
    pub above_floor: i64,
    #[serde(default, deserialize_with = "null_to_default")]
    pub universal: Vec<String>,
    #[serde(default, deserialize_with = "null_to_default")]
    pub held: Vec<BeliefInfo>,
    #[serde(default, deserialize_with = "null_to_default")]
    pub promoted: Vec<BeliefInfo>,
}

#[derive(Debug, Clone, Default, Deserialize)]
pub struct BeliefInfo {
    #[serde(default, deserialize_with = "null_to_default")]
    pub agent: String,
    #[serde(default, deserialize_with = "null_to_default")]
    pub rel: String,
    #[serde(default, deserialize_with = "null_to_default")]
    pub patient: String,
    #[serde(default)]
    pub conf: f64,
    #[serde(default)]
    pub status: String,
}

#[derive(Debug, Clone, Default, Deserialize)]
pub struct Health {
    #[serde(default)]
    pub concepts: i64,
    #[serde(default, deserialize_with = "null_to_default")]
    pub duplicates: Vec<DupConcept>,
    #[serde(default, deserialize_with = "null_to_default")]
    pub promiscuous: Vec<LooseWord>,
}

#[derive(Debug, Clone, Default, Deserialize)]
pub struct DupConcept {
    #[serde(default)]
    pub gloss: String,
    #[serde(default)]
    pub category: String,
    #[serde(default)]
    pub ids: Vec<u64>,
}

#[derive(Debug, Clone, Default, Deserialize)]
pub struct LooseWord {
    #[serde(default)]
    pub word: String,
    #[serde(default)]
    pub lang: String,
}

#[derive(Debug, Clone, Default, Deserialize)]
pub struct AuditInfo {
    #[serde(default)]
    pub at_unix: i64,
    #[serde(default)]
    pub cue: String,
    #[serde(default)]
    pub action: String,
    #[serde(default)]
    pub outcome: String,
}

#[derive(Debug, Clone, Default, Deserialize)]
pub struct ObserveResult {
    #[serde(default)]
    pub bits: f64,
    #[serde(default)]
    pub conscious: bool,
    #[serde(default)]
    pub fragment_id: u64,
}

#[derive(Debug, Clone, Default, Deserialize)]
pub struct DecisionInfo {
    #[serde(default)]
    pub cue: String,
    #[serde(default)]
    pub proposed: String,
    #[serde(default)]
    pub status: String,
}

#[derive(Debug, Clone, Default, Deserialize)]
pub struct SenseInfo {
    #[serde(default)]
    pub name: String,
    #[serde(default)]
    pub channel: String,
    #[serde(default)]
    pub kind: String,
    #[serde(default)]
    pub trusted: bool,
    #[serde(default)]
    pub running: bool,
    #[serde(default)]
    pub emitted: i64,
    #[serde(default)]
    pub dropped: i64,
    #[serde(default)]
    pub last_at: String,
    #[serde(default)]
    pub last_error: String,
}

#[derive(Debug, Clone, Default, Deserialize)]
pub struct PerceptInfo {
    #[serde(default)]
    pub channel: String,
    #[serde(default)]
    pub caption: String,
    #[serde(default)]
    pub recognized: String,
    #[serde(default)]
    pub features: Vec<String>,
    #[serde(default)]
    pub motion_events: Vec<String>,
    #[serde(default)]
    pub audio_summary: String,
    #[serde(default)]
    pub frame_count: i64,
}

#[derive(Debug, Clone, Default, Deserialize)]
pub struct LiveEvent {
    #[serde(default)]
    pub at: i64,
    #[serde(default)]
    pub ev: String,
    #[serde(default)]
    pub channel: String,
    #[serde(default)]
    pub cue: String,
    #[serde(default)]
    pub tpl: String,
    #[serde(default)]
    pub outcome: String,
}

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct ToolkitConfig {
    pub net: String,
    pub addr: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub key_file: String,
    #[serde(default = "default_theme")]
    pub theme: String,
}

fn default_theme() -> String {
    "system".to_string()
}

impl Default for ToolkitConfig {
    fn default() -> Self {
        Self {
            net: "tcp".to_string(),
            addr: "127.0.0.1:7788".to_string(),
            key_file: golem_home()
                .join("architect.key")
                .to_string_lossy()
                .to_string(),
            theme: "system".to_string(),
        }
    }
}

pub fn golem_home() -> PathBuf {
    if let Ok(h) = std::env::var("GOLEM_HOME")
        && !h.trim().is_empty()
    {
        return PathBuf::from(h);
    }
    if let Ok(home) = std::env::var("HOME") {
        return PathBuf::from(home).join(".golem");
    }
    PathBuf::from(".golem")
}

pub fn config_path() -> PathBuf {
    golem_home().join("gtk.json")
}

pub fn load_config() -> ToolkitConfig {
    let path = config_path();
    if let Ok(raw) = fs::read_to_string(&path)
        && let Ok(mut cfg) = serde_json::from_str::<ToolkitConfig>(&raw)
    {
        if cfg.theme.trim().is_empty() {
            cfg.theme = "system".to_string();
        }
        return cfg;
    }
    ToolkitConfig::default()
}

pub fn save_config(cfg: &ToolkitConfig) -> Result<(), String> {
    let path = config_path();
    if let Some(parent) = path.parent() {
        let _ = fs::create_dir_all(parent);
    }
    let json = serde_json::to_string_pretty(cfg).map_err(|e| e.to_string())?;
    fs::write(path, format!("{json}\n")).map_err(|e| e.to_string())
}

pub fn generate_keypair() -> (String, String) {
    let sk = SigningKey::generate(&mut OsRng);
    let pk = sk.verifying_key();
    let mut go_priv = Vec::with_capacity(64);
    go_priv.extend_from_slice(&sk.to_bytes());
    go_priv.extend_from_slice(&pk.to_bytes());
    (B64.encode(pk.to_bytes()), B64.encode(go_priv))
}

fn load_private_key(key_source: &str) -> Result<Option<SigningKey>, String> {
    let mut src = key_source.trim().to_string();
    if src.is_empty() {
        if let Ok(v) = std::env::var("GOLEM_PRIVATE_KEY")
            && !v.trim().is_empty()
        {
            src = v.trim().to_string();
        } else if let Ok(p) = std::env::var("GOLEM_PRIVATE_KEY_FILE")
            && !p.trim().is_empty()
        {
            src = p.trim().to_string();
        }
    }
    if src.is_empty() {
        return Ok(None);
    }
    let b64 = if PathBuf::from(&src).exists() {
        fs::read_to_string(&src)
            .map_err(|e| format!("failed to read key file: {e}"))?
            .trim()
            .to_string()
    } else {
        src
    };
    let raw = B64
        .decode(b64.trim())
        .map_err(|e| format!("invalid base64 key: {e}"))?;
    if raw.len() != 64 && raw.len() != 32 {
        return Err(format!("expected 64-byte Ed25519 key, got {} bytes", raw.len()));
    }
    let mut seed = [0u8; 32];
    seed.copy_from_slice(&raw[..32]);
    Ok(Some(SigningKey::from_bytes(&seed)))
}

/// Produce Go `encoding/json`-compatible canonical JSON bytes for signing.
pub fn canonical_json_bytes(req: &Request) -> Result<Vec<u8>, String> {
    let mut copy = req.clone();
    copy.sig.clear();
    let s = serde_json::to_string(&copy).map_err(|e| e.to_string())?;
    let escaped = s
        .replace('<', "\\u003c")
        .replace('>', "\\u003e")
        .replace('&', "\\u0026");
    Ok(escaped.into_bytes())
}

pub fn sign_request(key: &SigningKey, req: &mut Request) -> Result<(), String> {
    if req.ts == 0 {
        req.ts = SystemTime::now()
            .duration_since(UNIX_EPOCH)
            .map_err(|e| e.to_string())?
            .as_nanos() as i64;
    }
    let msg = canonical_json_bytes(req)?;
    let sig = key.sign(&msg);
    req.sig = B64.encode(sig.to_bytes());
    Ok(())
}

#[derive(Clone)]
pub struct WireClient {
    inner: Arc<Mutex<ClientState>>,
}

struct ClientState {
    cfg: ToolkitConfig,
    key: Option<SigningKey>,
}

impl WireClient {
    pub fn from_saved() -> Self {
        let cfg = load_config();
        let key = load_private_key(&cfg.key_file).ok().flatten();
        Self {
            inner: Arc::new(Mutex::new(ClientState { cfg, key })),
        }
    }

    pub fn config(&self) -> ToolkitConfig {
        self.inner.lock().unwrap().cfg.clone()
    }

    pub fn is_signed(&self) -> bool {
        self.inner.lock().unwrap().key.is_some()
    }

    pub fn update_theme(&self, theme: &str) {
        let mut st = self.inner.lock().unwrap();
        st.cfg.theme = theme.to_string();
        let _ = save_config(&st.cfg);
    }

    pub fn reconfigure(&self, net: String, addr: String, key_file: String) -> Result<ToolkitConfig, String> {
        let key = load_private_key(&key_file)?;
        let mut st = self.inner.lock().unwrap();
        st.cfg.net = if net.trim().is_empty() {
            "tcp".to_string()
        } else {
            net.trim().to_string()
        };
        st.cfg.addr = addr.trim().to_string();
        st.cfg.key_file = key_file.trim().to_string();
        st.key = key;
        save_config(&st.cfg)?;
        Ok(st.cfg.clone())
    }

    pub fn call(&self, mut req: Request) -> Result<Response, String> {
        let (net, addr, key) = {
            let st = self.inner.lock().unwrap();
            (st.cfg.net.clone(), st.cfg.addr.clone(), st.key.clone())
        };
        if let Some(k) = key.as_ref() {
            sign_request(k, &mut req)?;
        }
        let mut line = serde_json::to_string(&req).map_err(|e| e.to_string())?;
        line = line
            .replace('<', "\\u003c")
            .replace('>', "\\u003e")
            .replace('&', "\\u0026");
        line.push('\n');

        let reply = if net == "unix" {
            let mut stream =
                UnixStream::connect(&addr).map_err(|e| format!("unix connect {addr}: {e}"))?;
            let _ = stream.set_read_timeout(Some(Duration::from_secs(30)));
            let _ = stream.set_write_timeout(Some(Duration::from_secs(15)));
            stream
                .write_all(line.as_bytes())
                .map_err(|e| format!("write error: {e}"))?;
            let mut reader = BufReader::new(stream);
            let mut buf = String::new();
            reader
                .read_line(&mut buf)
                .map_err(|e| format!("read error: {e}"))?;
            buf
        } else {
            let mut stream =
                TcpStream::connect(&addr).map_err(|e| format!("tcp connect {addr}: {e}"))?;
            let _ = stream.set_read_timeout(Some(Duration::from_secs(30)));
            let _ = stream.set_write_timeout(Some(Duration::from_secs(15)));
            stream
                .write_all(line.as_bytes())
                .map_err(|e| format!("write error: {e}"))?;
            let mut reader = BufReader::new(stream);
            let mut buf = String::new();
            reader
                .read_line(&mut buf)
                .map_err(|e| format!("read error: {e}"))?;
            buf
        };

        if reply.trim().is_empty() {
            return Err("daemon returned an empty reply".to_string());
        }
        let resp: Response =
            serde_json::from_str(&reply).map_err(|e| format!("decode reply: {e}"))?;
        if !resp.ok && !resp.error.is_empty() {
            return Err(resp.error);
        }
        Ok(resp)
    }

    pub fn spawn_event_subscriber(
        &self,
        stop: Arc<AtomicBool>,
        events: Arc<Mutex<Vec<LiveEvent>>>,
        connected: Arc<AtomicBool>,
    ) {
        let client = self.clone();
        std::thread::spawn(move || {
            while !stop.load(Ordering::Relaxed) {
                let (net, addr, key) = {
                    let st = client.inner.lock().unwrap();
                    (st.cfg.net.clone(), st.cfg.addr.clone(), st.key.clone())
                };
                let mut req = Request {
                    cmd: "subscribe".to_string(),
                    ..Default::default()
                };
                if let Some(k) = key.as_ref()
                    && sign_request(k, &mut req).is_err()
                {
                    connected.store(false, Ordering::Relaxed);
                    std::thread::sleep(Duration::from_secs(2));
                    continue;
                }
                let Ok(mut line) = serde_json::to_string(&req) else {
                    std::thread::sleep(Duration::from_secs(2));
                    continue;
                };
                line.push('\n');

                let read_loop = |reader: &mut dyn BufRead| {
                    connected.store(true, Ordering::Relaxed);
                    let mut buf = String::new();
                    while !stop.load(Ordering::Relaxed) {
                        buf.clear();
                        match reader.read_line(&mut buf) {
                            Ok(0) => break,
                            Ok(_) => {
                                if let Ok(ev) = serde_json::from_str::<LiveEvent>(&buf)
                                    && !ev.ev.is_empty()
                                {
                                    let mut q = events.lock().unwrap();
                                    q.push(ev);
                                }
                            }
                            Err(_) => break,
                        }
                    }
                    connected.store(false, Ordering::Relaxed);
                };

                if net == "unix" {
                    if let Ok(mut s) = UnixStream::connect(&addr)
                        && s.write_all(line.as_bytes()).is_ok()
                    {
                        let mut r = BufReader::new(s);
                        read_loop(&mut r);
                    }
                } else if let Ok(mut s) = TcpStream::connect(&addr)
                    && s.write_all(line.as_bytes()).is_ok()
                {
                    let mut r = BufReader::new(s);
                    read_loop(&mut r);
                }
                connected.store(false, Ordering::Relaxed);
                std::thread::sleep(Duration::from_secs(2));
            }
        });
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn canonical_bytes_matches_go_json_order_and_escaping() {
        let req = Request {
            cmd: "tell".to_string(),
            content: "a < b & c > d".to_string(),
            ts: 123456789,
            weight: 1.0,
            ..Default::default()
        };
        let bytes = canonical_json_bytes(&req).unwrap();
        let got = String::from_utf8(bytes).unwrap();
        assert_eq!(
            got,
            r#"{"cmd":"tell","content":"a \u003c b \u0026 c \u003e d","ts":123456789,"weight":1}"#
        );
    }

    #[test]
    fn keypair_signs_cleanly() {
        let (pub_b64, priv_b64) = generate_keypair();
        assert_eq!(B64.decode(pub_b64).unwrap().len(), 32);
        let key = load_private_key(&priv_b64).unwrap().unwrap();
        let mut req = Request {
            cmd: "status".to_string(),
            ..Default::default()
        };
        sign_request(&key, &mut req).unwrap();
        assert!(!req.sig.is_empty());
        assert_eq!(B64.decode(&req.sig).unwrap().len(), 64);
    }

    #[test]
    fn decodes_go_status_with_float_uptime_and_null_collections() {
        let raw = r#"{"ok":true,"status":{"pid":1,"uptime_sec":31371.904030951,"fragments":11544,"hot_fragments":256,"concepts":1880,"words":2270,"channels":null,"sleeps":0,"chem":{"Dopamine":0.2,"Noradrenaline":0.1,"Serotonin":0.5,"Oxytocin":0.5,"Adenosine":0.04},"voice_enabled":true},"fragments":null,"concepts":null}"#;
        let resp: Response = serde_json::from_str(raw).unwrap();
        assert!(resp.ok);
        let st = resp.status.unwrap();
        assert!((st.uptime_sec - 31371.904).abs() < 0.01);
        assert!(st.voice_enabled);
        assert_eq!(st.concepts, 1880);
    }

    #[test]
    #[ignore]
    fn live_daemon_all_endpoints_decode() {
        let c = WireClient::from_saved();
        for cmd in ["status", "senses", "concepts", "cognition", "health", "audit", "dump"] {
            let r = c.call(Request {
                cmd: cmd.to_string(),
                ..Default::default()
            });
            assert!(r.is_ok(), "cmd {cmd} failed: {:?}", r.err());
        }
        let r = c.call(Request {
            cmd: "recall".to_string(),
            query: "wolf".to_string(),
            ..Default::default()
        });
        assert!(r.is_ok(), "recall failed: {:?}", r.err());
    }
}
