use crate::graph::{MemoryGraph, render_graph_canvas};
use crate::media::{
    PendingAttachment, capture_camera, capture_screen, load_attachment_from_path, record_mic_wav,
    speak_aloud,
};
use crate::wire::{
    AuditInfo, CognitionInfo, ConceptInfo, FragmentInfo, Health, LiveEvent, Request, SenseInfo,
    StatusInfo, WireClient, generate_keypair,
};
use gpui_kit::{
    assets::IconName,
    base::StyledExt,
    component::{
        ActiveTheme, Sizable, Theme, ThemeMode, TitleBar,
        button::{Button, ButtonVariants},
        input::{Input, InputEvent, InputState, Textarea, TextareaState},
        switch::Switch,
        tag::Tag,
    },
    prelude::FluentBuilder,
    *,
};
use std::sync::{
    Arc, Mutex,
    atomic::{AtomicBool, Ordering},
};
use std::time::{Duration, Instant};

#[derive(Clone, Copy, PartialEq, Eq)]
enum NavSection {
    Chat,
    Senses,
    Memory,
    Mind,
    Settings,
}

#[derive(Clone, Copy, PartialEq, Eq)]
enum MemoryTab {
    Search,
    Concepts,
    Graph,
}

#[derive(Clone, Copy, PartialEq, Eq)]
enum SettingsTab {
    Appearance,
    Connection,
    Peers,
    Brain,
    Advanced,
}

#[derive(Clone)]
struct ChatTurn {
    from_user: bool,
    text: String,
    unprompted: bool,
    is_question: bool,
    note: bool,
    is_error: bool,
    attachments: Vec<String>,
    image_paths: Vec<std::path::PathBuf>,
    features: Vec<String>,
    motion: Vec<String>,
}

pub struct GolemApp {
    client: WireClient,
    section: NavSection,
    memory_tab: MemoryTab,
    settings_tab: SettingsTab,

    // Theme preference: "system" | "light" | "dark"
    theme_pref: String,

    // Live connection & daemon status
    status: Option<StatusInfo>,
    stream_connected: Arc<AtomicBool>,
    live_queue: Arc<Mutex<Vec<LiveEvent>>>,
    stop_stream: Arc<AtomicBool>,
    activity: Vec<LiveEvent>,
    banner_error: Option<String>,
    banner_notice: Option<String>,
    busy: bool,

    // Chat state
    turns: Vec<ChatTurn>,
    chat_input: Entity<TextareaState>,
    chat_lang: String, // "" (en), "tr", "la", or any loaded memory pack code
    chat_source: String,
    pending_attachments: Vec<PendingAttachment>,
    replying_to_question: Option<String>,
    voice_aloud: bool,
    last_reply: String,
    last_reply_at: Option<Instant>,

    // Senses state
    senses: Vec<SenseInfo>,
    obs_channel: Entity<InputState>,
    obs_content: Entity<InputState>,
    auto_camera: bool,
    vision_say: String,
    vision_features: Vec<String>,
    vision_motion: Vec<String>,
    vision_name_input: Entity<InputState>,
    hearing_say: String,
    hearing_features: Vec<String>,
    hearing_name_input: Entity<InputState>,

    // Memory state
    search_input: Entity<InputState>,
    search_results: Vec<FragmentInfo>,
    searched: bool,
    editing_id: Option<u64>,
    edit_input: Entity<InputState>,
    confirm_delete_id: Option<u64>,
    concepts: Vec<ConceptInfo>,
    concept_filter: Entity<InputState>,
    graph: MemoryGraph,
    graph_filter: Entity<InputState>,

    // Mind & Activity state
    cognition: Option<CognitionInfo>,
    health: Option<Health>,
    audit: Vec<AuditInfo>,

    // Settings state
    conn_net: String,
    conn_addr: Entity<InputState>,
    conn_key: Entity<InputState>,
    generated_pub: String,
    generated_priv: String,

    peer_source_input: Entity<InputState>,
    trust_source: Entity<InputState>,
    trust_level: Entity<InputState>,
    trust_reply: String,
    enroll_source: Entity<InputState>,
    enroll_key: Entity<InputState>,
    enroll_reply: String,

    voice_name_input: Entity<InputState>,
    forget_input: Entity<InputState>,
    lang_list: String,
    lang_pack_input: Entity<TextareaState>,
    controls_reply: String,

    retune_file: Entity<InputState>,
    retune_const: Entity<InputState>,
    retune_val: Entity<InputState>,
    code_target_input: Entity<InputState>,
    code_patch_file: Entity<InputState>,
    code_patch_func: Entity<InputState>,
    code_patch_kind: String, // "synth" | "guard" | "return"
    code_patch_args: Entity<InputState>,
    code_reply: String,

    _subscriptions: Vec<Subscription>,
}

impl GolemApp {
    pub fn new(window: &mut Window, cx: &mut Context<Self>) -> Self {
        let client = WireClient::from_saved();
        let cfg = client.config();
        let theme_pref = cfg.theme.clone();
        Self::apply_theme(&theme_pref, window, cx);

        let chat_input = cx.new(|cx| {
            TextareaState::new(window, cx)
                .auto_grow(2, 6)
                .placeholder("Message GOLEM, or attach an image, video, or audio clip...")
        });
        let obs_channel = cx.new(|cx| InputState::new(window, cx).default_value("reading").placeholder("channel"));
        let obs_content = cx.new(|cx| InputState::new(window, cx).placeholder("Describe an observation, e.g. \"a red door\""));
        let search_input = cx.new(|cx| InputState::new(window, cx).placeholder("Search memory by cue..."));
        let edit_input = cx.new(|cx| InputState::new(window, cx).placeholder("Edit fragment text..."));
        let concept_filter = cx.new(|cx| InputState::new(window, cx).placeholder("Filter concepts by name or category..."));
        let graph_filter = cx.new(|cx| InputState::new(window, cx).placeholder("Filter graph nodes..."));

        let conn_addr = cx.new(|cx| InputState::new(window, cx).default_value(cfg.addr.clone()).placeholder("127.0.0.1:7788"));
        let conn_key = cx.new(|cx| InputState::new(window, cx).default_value(cfg.key_file.clone()).placeholder("Path to Ed25519 private key file"));
        let peer_source_input = cx.new(|cx| InputState::new(window, cx).placeholder("Leave empty to speak as yourself"));
        let trust_source = cx.new(|cx| InputState::new(window, cx).default_value("teacher").placeholder("Peer source name"));
        let trust_level = cx.new(|cx| InputState::new(window, cx).default_value("0.60").placeholder("0.0 to 1.0"));
        let enroll_source = cx.new(|cx| InputState::new(window, cx).default_value("teacher").placeholder("Peer source name"));
        let enroll_key = cx.new(|cx| InputState::new(window, cx).placeholder("Base64 Ed25519 public key"));
        let voice_name_input = cx.new(|cx| InputState::new(window, cx).placeholder("macOS voice name (optional, e.g. Samantha)"));
        let forget_input = cx.new(|cx| InputState::new(window, cx).placeholder("Phrase to forget, e.g. \"crimson\""));
        let lang_pack_input = cx.new(|cx| {
            TextareaState::new(window, cx)
                .auto_grow(3, 8)
                .placeholder("Paste TSV language pack lines here...")
        });
        let retune_file = cx.new(|cx| InputState::new(window, cx).default_value("internal/daemon/experiment.go"));
        let retune_const = cx.new(|cx| InputState::new(window, cx).default_value("experimentConf"));
        let retune_val = cx.new(|cx| InputState::new(window, cx).default_value("0.6"));
        let vision_name_input = cx.new(|cx| {
            InputState::new(window, cx).placeholder("e.g. \"an apple\" or \"the one on the left is a pear\"")
        });
        let hearing_name_input = cx.new(|cx| {
            InputState::new(window, cx).placeholder("e.g. \"a chime\" or \"a whistle\"")
        });
        let code_target_input = cx.new(|cx| {
            InputState::new(window, cx)
                .default_value("internal/attention")
                .placeholder("Package path or function name (e.g. internal/attention or Predictor.Surprise)")
        });
        let code_patch_file = cx.new(|cx| InputState::new(window, cx).placeholder("Relative .go path inside source_path"));
        let code_patch_func = cx.new(|cx| InputState::new(window, cx).placeholder("Function or Receiver.Method"));
        let code_patch_args = cx.new(|cx| {
            InputState::new(window, cx).placeholder("Examples (-3=3,-1=1,2=2,5=5) or cond|returnStmt")
        });

        let mut subs = Vec::new();
        // Submit chat on plain Enter (Shift+Enter inserts newline).
        subs.push(cx.subscribe_in(&chat_input, window, |this, _, ev: &InputEvent, window, cx| {
            if let InputEvent::PressEnter { shift: false, .. } = ev {
                this.send_chat(window, cx);
            }
        }));
        subs.push(cx.subscribe_in(&search_input, window, |this, _, ev: &InputEvent, _, cx| {
            if matches!(ev, InputEvent::PressEnter { .. }) {
                this.run_search(cx);
            }
        }));
        subs.push(cx.subscribe_in(&obs_content, window, |this, _, ev: &InputEvent, window, cx| {
            if matches!(ev, InputEvent::PressEnter { .. }) {
                this.submit_observation(window, cx);
            }
        }));
        subs.push(cx.subscribe_in(&graph_filter, window, |this, _, ev: &InputEvent, _, cx| {
            if matches!(ev, InputEvent::PressEnter { .. }) {
                this.load_graph(cx);
            }
        }));

        let stream_connected = Arc::new(AtomicBool::new(false));
        let live_queue = Arc::new(Mutex::new(Vec::new()));
        let stop_stream = Arc::new(AtomicBool::new(false));
        client.spawn_event_subscriber(
            stop_stream.clone(),
            live_queue.clone(),
            stream_connected.clone(),
        );

        let mut app = Self {
            client,
            section: NavSection::Chat,
            memory_tab: MemoryTab::Search,
            settings_tab: SettingsTab::Appearance,
            theme_pref,
            status: None,
            stream_connected,
            live_queue,
            stop_stream,
            activity: Vec::new(),
            banner_error: None,
            banner_notice: None,
            busy: false,
            turns: Vec::new(),
            chat_input,
            chat_lang: String::new(),
            chat_source: String::new(),
            pending_attachments: Vec::new(),
            replying_to_question: None,
            voice_aloud: false,
            last_reply: String::new(),
            last_reply_at: None,
            senses: Vec::new(),
            obs_channel,
            obs_content,
            auto_camera: false,
            vision_say: String::new(),
            vision_features: Vec::new(),
            vision_motion: Vec::new(),
            vision_name_input,
            hearing_say: String::new(),
            hearing_features: Vec::new(),
            hearing_name_input,
            search_input,
            search_results: Vec::new(),
            searched: false,
            editing_id: None,
            edit_input,
            confirm_delete_id: None,
            concepts: Vec::new(),
            concept_filter,
            graph: MemoryGraph::new(),
            graph_filter,
            cognition: None,
            health: None,
            audit: Vec::new(),
            conn_net: cfg.net,
            conn_addr,
            conn_key,
            generated_pub: String::new(),
            generated_priv: String::new(),
            peer_source_input,
            trust_source,
            trust_level,
            trust_reply: String::new(),
            enroll_source,
            enroll_key,
            enroll_reply: String::new(),
            voice_name_input,
            forget_input,
            lang_list: String::new(),
            lang_pack_input,
            controls_reply: String::new(),
            retune_file,
            retune_const,
            retune_val,
            code_target_input,
            code_patch_file,
            code_patch_func,
            code_patch_kind: "synth".to_string(),
            code_patch_args,
            code_reply: String::new(),
            _subscriptions: subs,
        };

        app.refresh_status(cx);
        app.load_langs(cx);
        app.start_polling(cx);
        app
    }

    fn apply_theme(pref: &str, window: &mut Window, cx: &mut App) {
        match pref {
            "light" => Theme::change(ThemeMode::Light, Some(window), cx),
            "dark" => Theme::change(ThemeMode::Dark, Some(window), cx),
            _ => Theme::sync_system_appearance(Some(window), cx),
        }
    }

    fn set_theme(&mut self, pref: &str, window: &mut Window, cx: &mut Context<Self>) {
        self.theme_pref = pref.to_string();
        self.client.update_theme(pref);
        Self::apply_theme(pref, window, cx);
        cx.notify();
    }

    fn toggle_quick_theme(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        let next = if cx.theme().mode.is_dark() { "light" } else { "dark" };
        self.set_theme(next, window, cx);
    }

    fn start_polling(&self, cx: &mut Context<Self>) {
        cx.spawn(async move |this, cx| {
            let mut ticks: u64 = 0;
            loop {
                cx.background_executor().timer(Duration::from_millis(500)).await;
                ticks += 1;
                let ok = this.update(cx, |app, cx| {
                    app.drain_live_events(cx);
                    if ticks % 8 == 0 {
                        app.refresh_status(cx);
                    }
                    if ticks % 10 == 0 && app.auto_camera && !app.busy {
                        app.sense_capture_visual("camera", cx);
                    }
                });
                if ok.is_err() {
                    break;
                }
            }
        })
        .detach();
    }

    fn drain_live_events(&mut self, cx: &mut Context<Self>) {
        let drained: Vec<LiveEvent> = {
            let mut q = self.live_queue.lock().unwrap();
            std::mem::take(&mut *q)
        };
        if drained.is_empty() {
            return;
        }
        for ev in drained {
            if ev.ev == "say" && !ev.tpl.trim().is_empty() {
                let fresh = ev.tpl.trim().to_string();
                let is_echo = fresh == self.last_reply
                    && self
                        .last_reply_at
                        .map(|t| t.elapsed() < Duration::from_secs(3))
                        .unwrap_or(false);
                if !is_echo {
                    let is_thought = ev.channel == "thought"
                        || ev.channel == "percept"
                        || fresh.to_lowercase().starts_with("i was thinking:");
                    let is_speech = (ev.channel.is_empty() || ev.channel == "speech") && !is_thought;
                    let is_q = fresh.ends_with('?')
                        || fresh.contains("Tell me, if you know")
                        || fresh.to_lowercase().starts_with("what is ");
                    self.push_turn(ChatTurn {
                        from_user: false,
                        text: fresh.clone(),
                        unprompted: is_thought,
                        is_question: is_q,
                        note: false,
                        is_error: false,
                        attachments: Vec::new(),
                        image_paths: Vec::new(),
                        features: Vec::new(),
                        motion: Vec::new(),
                    });
                    if self.voice_aloud && is_speech {
                        let vname = self
                            .status
                            .as_ref()
                            .map(|s| s.voice_name.clone())
                            .unwrap_or_default();
                        speak_aloud(&fresh, &vname);
                    }
                }
            }
            self.activity.insert(0, ev);
            if self.activity.len() > 250 {
                self.activity.truncate(250);
            }
        }
        cx.notify();
    }

    fn push_turn(&mut self, turn: ChatTurn) {
        self.turns.push(turn);
        if self.turns.len() > 200 {
            let drop_n = self.turns.len() - 200;
            self.turns.drain(0..drop_n);
        }
    }

    fn refresh_status(&mut self, cx: &mut Context<Self>) {
        let client = self.client.clone();
        cx.spawn(async move |this, cx| {
            let res = cx
                .background_executor()
                .spawn(async move {
                    client.call(Request {
                        cmd: "status".to_string(),
                        ..Default::default()
                    })
                })
                .await;
            let _ = this.update(cx, |app, cx| match res {
                Ok(resp) => {
                    app.status = resp.status;
                    app.banner_error = None;
                    cx.notify();
                }
                Err(err) => {
                    app.banner_error = Some(err);
                    cx.notify();
                }
            });
        })
        .detach();
    }

    fn select_section(&mut self, sec: NavSection, cx: &mut Context<Self>) {
        self.section = sec;
        match sec {
            NavSection::Senses => self.load_senses(cx),
            NavSection::Memory => match self.memory_tab {
                MemoryTab::Concepts => self.load_concepts(cx),
                MemoryTab::Graph => self.load_graph(cx),
                MemoryTab::Search => {}
            },
            NavSection::Mind => self.load_mind_and_audit(cx),
            NavSection::Settings => {
                if self.settings_tab == SettingsTab::Brain {
                    self.load_langs(cx);
                }
            }
            NavSection::Chat => {}
        }
        cx.notify();
    }

    // --- Chat actions ---

    fn send_starter(&mut self, prompt: &str, window: &mut Window, cx: &mut Context<Self>) {
        self.chat_input
            .update(cx, |st, cx| st.set_value(prompt.to_string(), window, cx));
        self.send_chat(window, cx);
    }

    fn send_chat(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        let text = self.chat_input.read(cx).value().trim().to_string();
        let atts = std::mem::take(&mut self.pending_attachments);
        if text.is_empty() && atts.is_empty() {
            return;
        }
        self.replying_to_question = None;
        self.chat_input
            .update(cx, |st, cx| st.set_value("", window, cx));

        let att_names: Vec<String> = atts.iter().map(|a| a.name.clone()).collect();
        let img_paths: Vec<std::path::PathBuf> = atts
            .iter()
            .filter(|a| a.kind == "image")
            .filter_map(|a| a.path.clone())
            .collect();
        let mut frames = Vec::new();
        for a in atts {
            frames.extend(a.parts);
        }

        self.push_turn(ChatTurn {
            from_user: true,
            text: if text.is_empty() {
                format!("Sent {}", att_names.join(", "))
            } else {
                text.clone()
            },
            unprompted: false,
            is_question: false,
            note: false,
            is_error: false,
            attachments: att_names,
            image_paths: img_paths,
            features: Vec::new(),
            motion: Vec::new(),
        });

        let client = self.client.clone();
        let lang = self.chat_lang.clone();
        let source = self.peer_source_input.read(cx).value().trim().to_string();
        self.chat_source = source.clone();
        self.busy = true;
        cx.notify();

        cx.spawn(async move |this, cx| {
            let res = cx
                .background_executor()
                .spawn(async move {
                    client.call(Request {
                        cmd: "tell".to_string(),
                        content: text,
                        lang,
                        source,
                        frames,
                        ..Default::default()
                    })
                })
                .await;
            let _ = this.update(cx, |app, cx| {
                app.busy = false;
                match res {
                    Ok(resp) => {
                        app.banner_error = None;
                        let say = resp.say.trim().to_string();
                        let (features, motion) = resp
                            .percept
                            .as_ref()
                            .map(|p| (p.features.clone(), p.motion_events.clone()))
                            .unwrap_or_default();
                        if !say.is_empty() {
                            app.last_reply = say.clone();
                            app.last_reply_at = Some(Instant::now());
                            app.push_turn(ChatTurn {
                                from_user: false,
                                text: say.clone(),
                                unprompted: false,
                                is_question: false,
                                note: false,
                                is_error: false,
                                attachments: Vec::new(),
                                image_paths: Vec::new(),
                                features,
                                motion,
                            });
                            if app.voice_aloud {
                                let vname = app
                                    .status
                                    .as_ref()
                                    .map(|s| s.voice_name.clone())
                                    .unwrap_or_default();
                                speak_aloud(&say, &vname);
                            }
                        } else {
                            let n = resp.fragments.len();
                            let msg = if n > 0 {
                                format!("Remembered; recalled {n} related item(s).")
                            } else {
                                "Remembered in episodic memory.".to_string()
                            };
                            app.push_turn(ChatTurn {
                                from_user: false,
                                text: msg,
                                unprompted: false,
                                is_question: false,
                                note: true,
                                is_error: false,
                                attachments: Vec::new(),
                                image_paths: Vec::new(),
                                features,
                                motion,
                            });
                        }
                        app.refresh_status(cx);
                    }
                    Err(err) => {
                        app.banner_error = Some(err.clone());
                        app.push_turn(ChatTurn {
                            from_user: false,
                            text: format!("Could not process turn: {err}"),
                            unprompted: false,
                            is_question: false,
                            note: true,
                            is_error: true,
                            attachments: Vec::new(),
                            image_paths: Vec::new(),
                            features: Vec::new(),
                            motion: Vec::new(),
                        });
                    }
                }
                cx.notify();
            });
        })
        .detach();
    }

    fn pick_chat_media(&mut self, cx: &mut Context<Self>) {
        cx.spawn(async move |this, cx| {
            let loaded = cx
                .background_executor()
                .spawn(async move {
                    let files = rfd::FileDialog::new()
                        .set_title("Attach image, video, or audio")
                        .add_filter(
                            "Media",
                            &[
                                "png", "jpg", "jpeg", "gif", "webp", "mp4", "mov", "webm", "mkv",
                                "wav", "mp3", "m4a", "ogg", "flac",
                            ],
                        )
                        .pick_files();
                    let Some(paths) = files else {
                        return Ok(Vec::new());
                    };
                    let mut out = Vec::new();
                    for p in paths {
                        out.push(load_attachment_from_path(&p)?);
                    }
                    Ok::<Vec<PendingAttachment>, String>(out)
                })
                .await;
            let _ = this.update(cx, |app, cx| {
                match loaded {
                    Ok(items) => {
                        app.pending_attachments.extend(items);
                        app.banner_error = None;
                    }
                    Err(e) => app.banner_error = Some(e),
                }
                cx.notify();
            });
        })
        .detach();
    }

    fn capture_into_chat(&mut self, mode: &'static str, cx: &mut Context<Self>) {
        self.busy = true;
        self.banner_notice = Some(match mode {
            "camera" => "Capturing camera frame...".to_string(),
            "screen" => "Capturing screen frame...".to_string(),
            _ => "Recording 2.5s audio clip from microphone...".to_string(),
        });
        cx.notify();
        cx.spawn(async move |this, cx| {
            let res = cx
                .background_executor()
                .spawn(async move {
                    match mode {
                        "camera" => capture_camera(),
                        "screen" => capture_screen(),
                        _ => record_mic_wav(2.5),
                    }
                })
                .await;
            let _ = this.update(cx, |app, cx| {
                app.busy = false;
                app.banner_notice = None;
                match res {
                    Ok(att) => {
                        app.pending_attachments.push(att);
                        app.banner_error = None;
                    }
                    Err(e) => app.banner_error = Some(e),
                }
                cx.notify();
            });
        })
        .detach();
    }

    // --- Senses actions ---

    fn load_senses(&mut self, cx: &mut Context<Self>) {
        let client = self.client.clone();
        cx.spawn(async move |this, cx| {
            let res = cx
                .background_executor()
                .spawn(async move {
                    client.call(Request {
                        cmd: "senses".to_string(),
                        ..Default::default()
                    })
                })
                .await;
            let _ = this.update(cx, |app, cx| {
                if let Ok(resp) = res {
                    app.senses = resp.senses;
                }
                cx.notify();
            });
        })
        .detach();
    }

    fn sense_pick_visual(&mut self, cx: &mut Context<Self>) {
        let client = self.client.clone();
        let lang = self.chat_lang.clone();
        cx.spawn(async move |this, cx| {
            let res = cx
                .background_executor()
                .spawn(async move {
                    let Some(path) = rfd::FileDialog::new()
                        .set_title("Open image or video for GOLEM to see")
                        .add_filter(
                            "Image or Video",
                            &["png", "jpg", "jpeg", "gif", "webp", "mp4", "mov", "webm", "mkv"],
                        )
                        .pick_file()
                    else {
                        return Ok(None);
                    };
                    let att = load_attachment_from_path(&path)?;
                    let ch = if att.kind == "video" {
                        "vision:video".to_string()
                    } else {
                        "vision".to_string()
                    };
                    let resp = client.call(Request {
                        cmd: "see".to_string(),
                        channel: ch,
                        lang,
                        frames: att.parts,
                        ..Default::default()
                    })?;
                    Ok::<Option<crate::wire::Response>, String>(Some(resp))
                })
                .await;
            let _ = this.update(cx, |app, cx| {
                match res {
                    Ok(Some(resp)) => {
                        app.vision_say = resp.say;
                        if let Some(p) = resp.percept {
                            app.vision_features = p.features;
                            app.vision_motion = p.motion_events;
                        }
                        app.banner_error = None;
                        app.refresh_status(cx);
                    }
                    Ok(None) => {}
                    Err(e) => app.banner_error = Some(e),
                }
                cx.notify();
            });
        })
        .detach();
    }

    fn sense_capture_visual(&mut self, mode: &'static str, cx: &mut Context<Self>) {
        let client = self.client.clone();
        let lang = self.chat_lang.clone();
        self.busy = true;
        self.banner_notice = Some(format!("Capturing {mode} frame..."));
        cx.notify();
        cx.spawn(async move |this, cx| {
            let res = cx
                .background_executor()
                .spawn(async move {
                    let att = if mode == "camera" {
                        capture_camera()?
                    } else {
                        capture_screen()?
                    };
                    client.call(Request {
                        cmd: "see".to_string(),
                        channel: format!("vision:{mode}"),
                        lang,
                        frames: att.parts,
                        ..Default::default()
                    })
                })
                .await;
            let _ = this.update(cx, |app, cx| {
                app.busy = false;
                app.banner_notice = None;
                match res {
                    Ok(resp) => {
                        app.vision_say = resp.say;
                        if let Some(p) = resp.percept {
                            app.vision_features = p.features;
                            app.vision_motion = p.motion_events;
                        }
                        app.banner_error = None;
                        app.refresh_status(cx);
                    }
                    Err(e) => app.banner_error = Some(e),
                }
                cx.notify();
            });
        })
        .detach();
    }

    fn sense_pick_audio(&mut self, cx: &mut Context<Self>) {
        let client = self.client.clone();
        cx.spawn(async move |this, cx| {
            let res = cx
                .background_executor()
                .spawn(async move {
                    let Some(path) = rfd::FileDialog::new()
                        .set_title("Open audio clip for GOLEM to hear")
                        .add_filter("Audio", &["wav", "mp3", "m4a", "ogg", "flac", "mp4", "mov"])
                        .pick_file()
                    else {
                        return Ok(None);
                    };
                    let att = load_attachment_from_path(&path)?;
                    let Some(part) = att.parts.into_iter().find(|p| p.kind == "audio") else {
                        return Err("selected file contains no audio track".to_string());
                    };
                    let resp = client.call(Request {
                        cmd: "hear".to_string(),
                        channel: "hearing".to_string(),
                        media: part.data,
                        mime: part.mime,
                        ..Default::default()
                    })?;
                    Ok::<Option<crate::wire::Response>, String>(Some(resp))
                })
                .await;
            let _ = this.update(cx, |app, cx| {
                match res {
                    Ok(Some(resp)) => {
                        app.hearing_say = resp.say;
                        if let Some(p) = resp.percept {
                            app.hearing_features = p.features;
                        }
                        app.banner_error = None;
                        app.refresh_status(cx);
                    }
                    Ok(None) => {}
                    Err(e) => app.banner_error = Some(e),
                }
                cx.notify();
            });
        })
        .detach();
    }

    fn sense_record_mic(&mut self, cx: &mut Context<Self>) {
        let client = self.client.clone();
        self.busy = true;
        self.banner_notice = Some("Recording 2.5s audio clip from microphone...".to_string());
        cx.notify();
        cx.spawn(async move |this, cx| {
            let res = cx
                .background_executor()
                .spawn(async move {
                    let att = record_mic_wav(2.5)?;
                    let part = att
                        .parts
                        .into_iter()
                        .next()
                        .ok_or_else(|| "empty recording".to_string())?;
                    client.call(Request {
                        cmd: "hear".to_string(),
                        channel: "hearing:mic".to_string(),
                        media: part.data,
                        mime: part.mime,
                        ..Default::default()
                    })
                })
                .await;
            let _ = this.update(cx, |app, cx| {
                app.busy = false;
                app.banner_notice = None;
                match res {
                    Ok(resp) => {
                        app.hearing_say = resp.say;
                        if let Some(p) = resp.percept {
                            app.hearing_features = p.features;
                        }
                        app.banner_error = None;
                        app.refresh_status(cx);
                    }
                    Err(e) => app.banner_error = Some(e),
                }
                cx.notify();
            });
        })
        .detach();
    }

    fn submit_observation(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        let ch = self.obs_channel.read(cx).value().trim().to_string();
        let content = self.obs_content.read(cx).value().trim().to_string();
        if content.is_empty() {
            return;
        }
        self.obs_content
            .update(cx, |st, cx| st.set_value("", window, cx));
        let client = self.client.clone();
        cx.spawn(async move |this, cx| {
            let res = cx
                .background_executor()
                .spawn(async move {
                    client.call(Request {
                        cmd: "observe".to_string(),
                        channel: if ch.is_empty() {
                            "reading".to_string()
                        } else {
                            ch
                        },
                        content,
                        ..Default::default()
                    })
                })
                .await;
            let _ = this.update(cx, |app, cx| {
                match res {
                    Ok(resp) => {
                        app.banner_notice = Some(if !resp.say.is_empty() {
                            resp.say
                        } else {
                            "Observation filed.".to_string()
                        });
                        app.banner_error = None;
                        app.refresh_status(cx);
                    }
                    Err(e) => app.banner_error = Some(e),
                }
                cx.notify();
            });
        })
        .detach();
    }

    // --- Memory actions ---

    fn run_search(&mut self, cx: &mut Context<Self>) {
        let q = self.search_input.read(cx).value().trim().to_string();
        if q.is_empty() {
            return;
        }
        let client = self.client.clone();
        cx.spawn(async move |this, cx| {
            let res = cx
                .background_executor()
                .spawn(async move {
                    client.call(Request {
                        cmd: "recall".to_string(),
                        query: q,
                        ..Default::default()
                    })
                })
                .await;
            let _ = this.update(cx, |app, cx| {
                match res {
                    Ok(resp) => {
                        app.search_results = resp.fragments;
                        app.searched = true;
                        app.banner_error = None;
                    }
                    Err(e) => app.banner_error = Some(e),
                }
                cx.notify();
            });
        })
        .detach();
    }

    fn save_edit(&mut self, id: u64, cx: &mut Context<Self>) {
        let text = self.edit_input.read(cx).value().to_string();
        let client = self.client.clone();
        cx.spawn(async move |this, cx| {
            let res = cx
                .background_executor()
                .spawn(async move {
                    client.call(Request {
                        cmd: "edit".to_string(),
                        id,
                        content: text.clone(),
                        ..Default::default()
                    })
                    .map(|_| text)
                })
                .await;
            let _ = this.update(cx, |app, cx| {
                match res {
                    Ok(new_text) => {
                        if let Some(f) = app.search_results.iter_mut().find(|x| x.id == id) {
                            f.content = new_text;
                            f.edited = true;
                        }
                        app.editing_id = None;
                        app.banner_error = None;
                    }
                    Err(e) => app.banner_error = Some(e),
                }
                cx.notify();
            });
        })
        .detach();
    }

    fn mark_fragment(&mut self, id: u64, cx: &mut Context<Self>) {
        let client = self.client.clone();
        cx.spawn(async move |this, cx| {
            let res = cx
                .background_executor()
                .spawn(async move {
                    client.call(Request {
                        cmd: "mark".to_string(),
                        id,
                        ..Default::default()
                    })
                })
                .await;
            let _ = this.update(cx, |app, cx| {
                if res.is_ok()
                    && let Some(f) = app.search_results.iter_mut().find(|x| x.id == id)
                {
                    f.edited = true;
                }
                cx.notify();
            });
        })
        .detach();
    }

    fn delete_fragment(&mut self, id: u64, cx: &mut Context<Self>) {
        let client = self.client.clone();
        cx.spawn(async move |this, cx| {
            let res = cx
                .background_executor()
                .spawn(async move {
                    client.call(Request {
                        cmd: "delete".to_string(),
                        id,
                        ..Default::default()
                    })
                })
                .await;
            let _ = this.update(cx, |app, cx| {
                match res {
                    Ok(_) => {
                        app.search_results.retain(|x| x.id != id);
                        app.confirm_delete_id = None;
                    }
                    Err(e) => app.banner_error = Some(e),
                }
                cx.notify();
            });
        })
        .detach();
    }

    fn load_concepts(&mut self, cx: &mut Context<Self>) {
        let client = self.client.clone();
        cx.spawn(async move |this, cx| {
            let res = cx
                .background_executor()
                .spawn(async move {
                    client.call(Request {
                        cmd: "concepts".to_string(),
                        ..Default::default()
                    })
                })
                .await;
            let _ = this.update(cx, |app, cx| {
                if let Ok(resp) = res {
                    app.concepts = resp.concepts;
                }
                cx.notify();
            });
        })
        .detach();
    }

    fn load_graph(&mut self, cx: &mut Context<Self>) {
        let client = self.client.clone();
        let filter = self.graph_filter.read(cx).value().to_string();
        cx.spawn(async move |this, cx| {
            let res = cx
                .background_executor()
                .spawn(async move {
                    client.call(Request {
                        cmd: "dump".to_string(),
                        ..Default::default()
                    })
                })
                .await;
            let _ = this.update(cx, |app, cx| {
                match res {
                    Ok(resp) => {
                        app.graph.load(&resp.fragments, &resp.links, &filter);
                        app.banner_error = None;
                    }
                    Err(e) => app.banner_error = Some(e),
                }
                cx.notify();
            });
        })
        .detach();
    }

    // --- Mind & Activity actions ---

    fn load_mind_and_audit(&mut self, cx: &mut Context<Self>) {
        let client = self.client.clone();
        cx.spawn(async move |this, cx| {
            let res = cx
                .background_executor()
                .spawn(async move {
                    let cog = client
                        .call(Request {
                            cmd: "cognition".to_string(),
                            ..Default::default()
                        })
                        .ok()
                        .and_then(|r| r.cognition);
                    let health = client
                        .call(Request {
                            cmd: "health".to_string(),
                            ..Default::default()
                        })
                        .ok()
                        .and_then(|r| r.health);
                    let audit = client
                        .call(Request {
                            cmd: "audit".to_string(),
                            ..Default::default()
                        })
                        .ok()
                        .map(|r| r.audit)
                        .unwrap_or_default();
                    (cog, health, audit)
                })
                .await;
            let _ = this.update(cx, |app, cx| {
                app.cognition = res.0;
                app.health = res.1;
                app.audit = res.2;
                cx.notify();
            });
        })
        .detach();
    }

    // --- Settings actions ---

    fn reconnect(&mut self, cx: &mut Context<Self>) {
        let net = self.conn_net.clone();
        let addr = self.conn_addr.read(cx).value().trim().to_string();
        let key_file = self.conn_key.read(cx).value().trim().to_string();
        match self.client.reconfigure(net, addr, key_file) {
            Ok(_) => {
                // Restart event subscriber on new config.
                self.stop_stream.store(true, Ordering::Relaxed);
                self.stop_stream = Arc::new(AtomicBool::new(false));
                self.client.spawn_event_subscriber(
                    self.stop_stream.clone(),
                    self.live_queue.clone(),
                    self.stream_connected.clone(),
                );
                self.banner_notice = Some("Connection updated.".to_string());
                self.banner_error = None;
                self.refresh_status(cx);
            }
            Err(e) => self.banner_error = Some(e),
        }
        cx.notify();
    }

    fn pick_key_file(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        let picked = rfd::FileDialog::new()
            .set_title("Select Ed25519 Private Key File")
            .pick_file();
        if let Some(p) = picked {
            let s = p.to_string_lossy().to_string();
            self.conn_key
                .update(cx, |st, cx| st.set_value(s, window, cx));
            cx.notify();
        }
    }

    fn run_trust(&mut self, set: bool, cx: &mut Context<Self>) {
        let src = self.trust_source.read(cx).value().trim().to_string();
        let lvl: f64 = self
            .trust_level
            .read(cx)
            .value()
            .trim()
            .parse()
            .unwrap_or(0.6);
        let client = self.client.clone();
        cx.spawn(async move |this, cx| {
            let res = cx
                .background_executor()
                .spawn(async move {
                    let mut req = Request {
                        cmd: "trust".to_string(),
                        query: src,
                        ..Default::default()
                    };
                    if set {
                        req.command = "set".to_string();
                        req.weight = lvl.clamp(0.0, 1.0);
                    }
                    client.call(req)
                })
                .await;
            let _ = this.update(cx, |app, cx| {
                match res {
                    Ok(r) => {
                        app.trust_reply = r.say;
                        app.banner_error = None;
                    }
                    Err(e) => app.banner_error = Some(e),
                }
                cx.notify();
            });
        })
        .detach();
    }

    fn run_enroll(&mut self, revoke: bool, cx: &mut Context<Self>) {
        let src = self.enroll_source.read(cx).value().trim().to_string();
        let key = if revoke {
            String::new()
        } else {
            self.enroll_key.read(cx).value().trim().to_string()
        };
        let client = self.client.clone();
        cx.spawn(async move |this, cx| {
            let res = cx
                .background_executor()
                .spawn(async move {
                    client.call(Request {
                        cmd: "enroll".to_string(),
                        query: src,
                        content: key,
                        ..Default::default()
                    })
                })
                .await;
            let _ = this.update(cx, |app, cx| {
                match res {
                    Ok(r) => {
                        app.enroll_reply = r.say;
                        app.banner_error = None;
                    }
                    Err(e) => app.banner_error = Some(e),
                }
                cx.notify();
            });
        })
        .detach();
    }

    fn toggle_runtime(&mut self, on: bool, cx: &mut Context<Self>) {
        let client = self.client.clone();
        let arg = if on { "on" } else { "off" }.to_string();
        cx.spawn(async move |this, cx| {
            let res = cx
                .background_executor()
                .spawn(async move {
                    client.call(Request {
                        cmd: "runtime".to_string(),
                        arg,
                        ..Default::default()
                    })
                })
                .await;
            let _ = this.update(cx, |app, cx| {
                match res {
                    Ok(r) => {
                        app.controls_reply = r.say;
                        app.refresh_status(cx);
                    }
                    Err(e) => app.banner_error = Some(e),
                }
                cx.notify();
            });
        })
        .detach();
    }

    fn toggle_voice(&mut self, arg: &'static str, cx: &mut Context<Self>) {
        let client = self.client.clone();
        let name = self.voice_name_input.read(cx).value().trim().to_string();
        cx.spawn(async move |this, cx| {
            let res = cx
                .background_executor()
                .spawn(async move {
                    client.call(Request {
                        cmd: "voice".to_string(),
                        arg: arg.to_string(),
                        content: name,
                        ..Default::default()
                    })
                })
                .await;
            let _ = this.update(cx, |app, cx| {
                match res {
                    Ok(r) => {
                        app.controls_reply = r.say;
                        app.refresh_status(cx);
                    }
                    Err(e) => app.banner_error = Some(e),
                }
                cx.notify();
            });
        })
        .detach();
    }

    fn run_sleep(&mut self, cx: &mut Context<Self>) {
        let client = self.client.clone();
        self.busy = true;
        cx.notify();
        cx.spawn(async move |this, cx| {
            let res = cx
                .background_executor()
                .spawn(async move {
                    client.call(Request {
                        cmd: "sleep".to_string(),
                        ..Default::default()
                    })
                })
                .await;
            let _ = this.update(cx, |app, cx| {
                app.busy = false;
                match res {
                    Ok(_) => {
                        app.controls_reply = "Consolidated one sleep cycle.".to_string();
                        app.refresh_status(cx);
                    }
                    Err(e) => app.banner_error = Some(e),
                }
                cx.notify();
            });
        })
        .detach();
    }

    fn run_forget(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        let q = self.forget_input.read(cx).value().trim().to_string();
        if q.is_empty() {
            return;
        }
        self.forget_input
            .update(cx, |st, cx| st.set_value("", window, cx));
        let client = self.client.clone();
        cx.spawn(async move |this, cx| {
            let res = cx
                .background_executor()
                .spawn(async move {
                    client.call(Request {
                        cmd: "forget".to_string(),
                        query: q,
                        ..Default::default()
                    })
                })
                .await;
            let _ = this.update(cx, |app, cx| {
                match res {
                    Ok(r) => {
                        app.controls_reply = r.say;
                        app.refresh_status(cx);
                    }
                    Err(e) => app.banner_error = Some(e),
                }
                cx.notify();
            });
        })
        .detach();
    }

    fn load_langs(&mut self, cx: &mut Context<Self>) {
        let client = self.client.clone();
        cx.spawn(async move |this, cx| {
            let res = cx
                .background_executor()
                .spawn(async move {
                    client.call(Request {
                        cmd: "lang".to_string(),
                        arg: "list".to_string(),
                        ..Default::default()
                    })
                })
                .await;
            let _ = this.update(cx, |app, cx| {
                if let Ok(r) = res {
                    app.lang_list = r.say;
                }
                cx.notify();
            });
        })
        .detach();
    }

    fn submit_lang_pack(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        let tsv = self.lang_pack_input.read(cx).value().trim().to_string();
        if tsv.is_empty() {
            return;
        }
        self.lang_pack_input
            .update(cx, |st, cx| st.set_value("", window, cx));
        let client = self.client.clone();
        cx.spawn(async move |this, cx| {
            let res = cx
                .background_executor()
                .spawn(async move {
                    client.call(Request {
                        cmd: "lang".to_string(),
                        arg: "load".to_string(),
                        content: tsv,
                        ..Default::default()
                    })
                })
                .await;
            let _ = this.update(cx, |app, cx| {
                match res {
                    Ok(r) => {
                        app.controls_reply = r.say;
                        app.load_langs(cx);
                    }
                    Err(e) => app.banner_error = Some(e),
                }
                cx.notify();
            });
        })
        .detach();
    }

    fn submit_retune(&mut self, cx: &mut Context<Self>) {
        let file = self.retune_file.read(cx).value().trim().to_string();
        let cname = self.retune_const.read(cx).value().trim().to_string();
        let val = self.retune_val.read(cx).value().trim().to_string();
        let client = self.client.clone();
        cx.spawn(async move |this, cx| {
            let res = cx
                .background_executor()
                .spawn(async move {
                    client.call(Request {
                        cmd: "retune".to_string(),
                        query: file,
                        arg: cname,
                        content: val,
                        ..Default::default()
                    })
                })
                .await;
            let _ = this.update(cx, |app, cx| {
                match res {
                    Ok(r) => app.controls_reply = r.say,
                    Err(e) => app.banner_error = Some(e),
                }
                cx.notify();
            });
        })
        .detach();
    }

    fn ask_concept_in_chat(&mut self, term: &str, window: &mut Window, cx: &mut Context<Self>) {
        let clean = term.trim().trim_start_matches("a ").trim_start_matches("an ");
        let prompt = if clean.is_empty() {
            return;
        } else {
            format!("What is {clean}?")
        };
        self.section = NavSection::Chat;
        self.send_starter(&prompt, window, cx);
    }

    fn teach_sensory_name(&mut self, visual: bool, window: &mut Window, cx: &mut Context<Self>) {
        let raw = if visual {
            let s = self.vision_name_input.read(cx).value().trim().to_string();
            self.vision_name_input
                .update(cx, |st, cx| st.set_value("", window, cx));
            s
        } else {
            let s = self.hearing_name_input.read(cx).value().trim().to_string();
            self.hearing_name_input
                .update(cx, |st, cx| st.set_value("", window, cx));
            s
        };
        if raw.is_empty() {
            return;
        }
        let low = raw.to_lowercase();
        let utterance = if low.starts_with("this ")
            || low.starts_with("that ")
            || low.starts_with("the ")
            || low.starts_with("bu ")
            || low.starts_with("şu ")
            || low.starts_with("soldaki")
            || low.starts_with("sağdaki")
        {
            raw
        } else if visual {
            if self.chat_lang == "tr" {
                format!("bu {raw}")
            } else {
                format!("this is {raw}")
            }
        } else if self.chat_lang == "tr" {
            format!("bu ses {raw}")
        } else {
            format!("that sound is {raw}")
        };
        let lang = self.chat_lang.clone();
        let client = self.client.clone();
        cx.spawn(async move |this, cx| {
            let res = cx
                .background_executor()
                .spawn(async move {
                    client.call(Request {
                        cmd: "tell".to_string(),
                        content: utterance,
                        lang,
                        ..Default::default()
                    })
                })
                .await;
            let _ = this.update(cx, |app, cx| {
                match res {
                    Ok(resp) => {
                        let say = resp.say.trim().to_string();
                        if visual {
                            if !say.is_empty() {
                                app.vision_say = say.clone();
                            }
                        } else if !say.is_empty() {
                            app.hearing_say = say.clone();
                        }
                        app.banner_notice = Some(if !say.is_empty() {
                            say
                        } else {
                            "Sensory prototype updated.".to_string()
                        });
                        app.banner_error = None;
                        app.refresh_status(cx);
                    }
                    Err(e) => app.banner_error = Some(e),
                }
                cx.notify();
            });
        })
        .detach();
    }

    fn run_code_cmd(&mut self, arg: &'static str, cx: &mut Context<Self>) {
        let query = self.code_target_input.read(cx).value().trim().to_string();
        let client = self.client.clone();
        cx.spawn(async move |this, cx| {
            let res = cx
                .background_executor()
                .spawn(async move {
                    client.call(Request {
                        cmd: "code".to_string(),
                        arg: arg.to_string(),
                        query,
                        ..Default::default()
                    })
                })
                .await;
            let _ = this.update(cx, |app, cx| {
                match res {
                    Ok(r) => {
                        app.code_reply = r.say;
                        app.banner_error = None;
                    }
                    Err(e) => app.banner_error = Some(e),
                }
                cx.notify();
            });
        })
        .detach();
    }

    fn submit_code_patch(&mut self, cx: &mut Context<Self>) {
        let file = self.code_patch_file.read(cx).value().trim().to_string();
        let func = self.code_patch_func.read(cx).value().trim().to_string();
        let args = self.code_patch_args.read(cx).value().trim().to_string();
        let kind = self.code_patch_kind.clone();
        if file.is_empty() || func.is_empty() || args.is_empty() {
            self.banner_error = Some("Patch needs a file, function name, and arguments/examples.".to_string());
            cx.notify();
            return;
        }
        let content = format!("{func}||{args}");
        let client = self.client.clone();
        cx.spawn(async move |this, cx| {
            let res = cx
                .background_executor()
                .spawn(async move {
                    client.call(Request {
                        cmd: "code".to_string(),
                        arg: "patch".to_string(),
                        command: kind,
                        query: file,
                        content,
                        ..Default::default()
                    })
                })
                .await;
            let _ = this.update(cx, |app, cx| {
                match res {
                    Ok(r) => {
                        app.code_reply = r.say;
                        app.banner_error = None;
                    }
                    Err(e) => app.banner_error = Some(e),
                }
                cx.notify();
            });
        })
        .detach();
    }

    // --- UI Builders ---

    fn render_title_bar(&self, cx: &mut Context<Self>) -> impl IntoElement {
        let theme = cx.theme().clone();
        let connected = self.stream_connected.load(Ordering::Relaxed);
        let cfg = self.client.config();
        let is_dark = theme.mode.is_dark();

        let status_summary = self.status.as_ref().map(|s| {
            format!(
                "{} concepts · {} memories · {}",
                s.concepts,
                s.fragments,
                format_uptime(s.uptime_sec as i64)
            )
        });

        TitleBar::new().child(
            div()
                .flex()
                .items_center()
                .justify_between()
                .w_full()
                .px_3()
                .child(
                    div()
                        .flex()
                        .items_center()
                        .gap_3()
                        .child(
                            div()
                                .text_sm()
                                .font_semibold()
                                .text_color(theme.foreground)
                                .child("Golem Toolkit"),
                        )
                        .child(
                            div()
                                .flex()
                                .items_center()
                                .gap_1p5()
                                .px_2()
                                .py_0p5()
                                .rounded_full()
                                .bg(theme.secondary)
                                .text_xs()
                                .text_color(theme.muted_foreground)
                                .child(
                                    div()
                                        .size(px(7.0))
                                        .rounded_full()
                                        .bg(if connected {
                                            theme.success
                                        } else {
                                            theme.danger
                                        }),
                                )
                                .child(format!(
                                    "{} · {}",
                                    if connected { "Connected" } else { "Offline" },
                                    cfg.addr
                                )),
                        ),
                )
                .child(
                    div()
                        .flex()
                        .items_center()
                        .gap_2()
                        .when_some(status_summary, |el, txt| {
                            el.child(
                                div()
                                    .text_xs()
                                    .text_color(theme.muted_foreground)
                                    .mr_2()
                                    .child(txt),
                            )
                        })
                        .child(
                            Button::new("quick-theme")
                                .ghost()
                                .xsmall()
                                .icon(if is_dark {
                                    IconName::Sun
                                } else {
                                    IconName::Moon
                                })
                                .tooltip(if is_dark {
                                    "Switch to Light Mode"
                                } else {
                                    "Switch to Dark Mode"
                                })
                                .on_click(cx.listener(|this, _, window, cx| {
                                    this.toggle_quick_theme(window, cx);
                                })),
                        )
                        .child(
                            Button::new("quick-refresh")
                                .ghost()
                                .xsmall()
                                .icon(IconName::RefreshCw)
                                .tooltip("Refresh brain status")
                                .on_click(cx.listener(|this, _, _, cx| {
                                    this.refresh_status(cx);
                                })),
                        ),
                ),
        )
    }

    fn render_sidebar(&self, cx: &mut Context<Self>) -> impl IntoElement {
        let theme = cx.theme().clone();
        let nav_item = |id: &'static str,
                        label: &'static str,
                        icon: IconName,
                        target: NavSection,
                        active: bool,
                        cx: &mut Context<Self>| {
            div()
                .id(id)
                .flex()
                .items_center()
                .gap_2p5()
                .px_3()
                .py_2()
                .rounded_md()
                .cursor_pointer()
                .text_sm()
                .when(active, |el| {
                    el.bg(theme.sidebar_accent)
                        .text_color(theme.sidebar_accent_foreground)
                        .font_medium()
                })
                .when(!active, |el| {
                    el.text_color(theme.muted_foreground)
                        .hover(|s| s.bg(theme.sidebar_accent.opacity(0.6)).text_color(theme.foreground))
                })
                .child(icon)
                .child(label)
                .on_click(cx.listener(move |this, _, _, cx| {
                    this.select_section(target, cx);
                }))
        };

        let section_hdr = |title: &'static str| {
            div()
                .px_3()
                .pt_3()
                .pb_1()
                .text_xs()
                .font_semibold()
                .text_color(theme.muted_foreground.opacity(0.75))
                .child(title)
        };

        div()
            .w(px(208.0))
            .flex_shrink_0()
            .h_full()
            .bg(theme.sidebar)
            .border_r_1()
            .border_color(theme.sidebar_border)
            .flex()
            .flex_col()
            .justify_between()
            .p_2p5()
            .child(
                div()
                    .flex()
                    .flex_col()
                    .gap_0p5()
                    .child(section_hdr("WORKSPACE"))
                    .child(nav_item(
                        "nav-chat",
                        "Chat",
                        IconName::MessageSquare,
                        NavSection::Chat,
                        self.section == NavSection::Chat,
                        cx,
                    ))
                    .child(nav_item(
                        "nav-senses",
                        "Senses",
                        IconName::Eye,
                        NavSection::Senses,
                        self.section == NavSection::Senses,
                        cx,
                    ))
                    .child(nav_item(
                        "nav-memory",
                        "Memory",
                        IconName::Database,
                        NavSection::Memory,
                        self.section == NavSection::Memory,
                        cx,
                    ))
                    .child(section_hdr("SYSTEM"))
                    .child(nav_item(
                        "nav-mind",
                        "Mind & Activity",
                        IconName::Activity,
                        NavSection::Mind,
                        self.section == NavSection::Mind,
                        cx,
                    ))
                    .child(nav_item(
                        "nav-settings",
                        "Settings",
                        IconName::Settings,
                        NavSection::Settings,
                        self.section == NavSection::Settings,
                        cx,
                    )),
            )
            .child(
                div()
                    .pt_2()
                    .border_t_1()
                    .border_color(theme.sidebar_border)
                    .px_2()
                    .flex()
                    .flex_col()
                    .gap_1()
                    .when_some(
                        self.status.as_ref().filter(|s| !s.goal.is_empty()),
                        |el, s| {
                            el.child(
                                div()
                                    .p_2()
                                    .rounded_md()
                                    .bg(theme.secondary)
                                    .text_xs()
                                    .text_color(theme.foreground)
                                    .child(format!("Goal: {}", s.goal)),
                            )
                        },
                    )
                    .child(
                        div()
                            .flex()
                            .items_center()
                            .justify_between()
                            .text_xs()
                            .text_color(theme.muted_foreground)
                            .child(if self.client.is_signed() {
                                "Ed25519 signed"
                            } else {
                                "Unsigned"
                            })
                            .child(format!("{} events", self.activity.len())),
                    ),
            )
    }

    fn render_chat(&self, cx: &mut Context<Self>) -> impl IntoElement {
        let theme = cx.theme().clone();
        let starters = [
            "What is a wolf?",
            "Which animals live in the forest?",
            "Are whales mammals?",
            "Kurt nedir?",
        ];

        div()
            .flex()
            .flex_col()
            .size_full()
            .items_center()
            .child(
                // Scrollable reading column
                div()
                    .id("chat-scroll")
                    .flex_1()
                    .w_full()
                    .overflow_y_scroll()
                    .flex()
                    .flex_col()
                    .items_center()
                    .px_6()
                    .py_6()
                    .child(
                        div()
                            .w_full()
                            .max_w(px(780.0))
                            .flex()
                            .flex_col()
                            .gap_4()
                            .when(self.turns.is_empty(), |el| {
                                let concept_count = self
                                    .status
                                    .as_ref()
                                    .map(|s| s.concepts)
                                    .unwrap_or(0);
                                el.py_12()
                                    .items_center()
                                    .child(
                                        div()
                                            .size(px(48.0))
                                            .rounded_xl()
                                            .bg(theme.primary.opacity(0.14))
                                            .text_color(theme.primary)
                                            .flex()
                                            .items_center()
                                            .justify_center()
                                            .child(IconName::Brain),
                                    )
                                    .child(
                                        div()
                                            .text_xl()
                                            .font_semibold()
                                            .text_color(theme.foreground)
                                            .mt_2()
                                            .child("What would you like to explore with GOLEM?"),
                                    )
                                    .child(
                                        div()
                                            .text_sm()
                                            .text_color(theme.muted_foreground)
                                            .child(format!(
                                                "{concept_count} grounded concepts ready. Ask questions, teach facts, or attach images, video, and audio."
                                            )),
                                    )
                                    .child(
                                        div()
                                            .flex()
                                            .flex_wrap()
                                            .justify_center()
                                            .gap_2()
                                            .mt_4()
                                            .children(starters.iter().enumerate().map(|(i, prompt)| {
                                                let p = (*prompt).to_string();
                                                Button::new(("starter", i))
                                                    .outline()
                                                    .small()
                                                    .label(*prompt)
                                                    .on_click(cx.listener(move |this, _, window, cx| {
                                                        this.send_starter(&p, window, cx);
                                                    }))
                                            })),
                                    )
                            })
                            .children(self.turns.iter().enumerate().map(|(idx, turn)| {
                                if turn.note {
                                    return div()
                                        .w_full()
                                        .flex()
                                        .justify_center()
                                        .child(
                                            div()
                                                .text_xs()
                                                .text_color(if turn.is_error {
                                                    theme.danger
                                                } else {
                                                    theme.muted_foreground
                                                })
                                                .child(turn.text.clone()),
                                        )
                                        .into_any_element();
                                }
                                if turn.from_user {
                                    div()
                                        .w_full()
                                        .flex()
                                        .justify_end()
                                        .child(
                                            div()
                                                .max_w(px(580.0))
                                                .px_4()
                                                .py_2p5()
                                                .rounded_2xl()
                                                .bg(theme.primary)
                                                .text_color(theme.primary_foreground)
                                                .flex()
                                                .flex_col()
                                                .gap_1p5()
                                                .when(!turn.image_paths.is_empty(), |el| {
                                                    el.child(
                                                        div()
                                                            .flex()
                                                            .flex_wrap()
                                                            .gap_2()
                                                            .children(turn.image_paths.iter().map(|p| {
                                                                img(p.clone())
                                                                    .max_w(px(220.0))
                                                                    .max_h(px(160.0))
                                                                    .rounded_lg()
                                                            })),
                                                    )
                                                })
                                                .when(!turn.attachments.is_empty(), |el| {
                                                    el.child(
                                                        div()
                                                            .flex()
                                                            .flex_wrap()
                                                            .gap_1()
                                                            .children(turn.attachments.iter().map(|a| {
                                                                div()
                                                                    .px_2()
                                                                    .py_0p5()
                                                                    .rounded_md()
                                                                    .bg(theme.primary_foreground.opacity(0.18))
                                                                    .text_xs()
                                                                    .child(a.clone())
                                                            })),
                                                    )
                                                })
                                                .child(div().text_sm().child(turn.text.clone())),
                                        )
                                        .into_any_element()
                                } else {
                                    div()
                                        .w_full()
                                        .flex()
                                        .gap_3()
                                        .items_start()
                                        .child(
                                            div()
                                                .size(px(28.0))
                                                .rounded_lg()
                                                .flex_shrink_0()
                                                .bg(theme.secondary)
                                                .text_color(theme.foreground)
                                                .flex()
                                                .items_center()
                                                .justify_center()
                                                .child(IconName::Brain),
                                        )
                                        .child(
                                            div()
                                                .flex_1()
                                                .flex()
                                                .flex_col()
                                                .items_start()
                                                .gap_1p5()
                                                .child(
                                                    div()
                                                        .flex()
                                                        .items_center()
                                                        .gap_2()
                                                        .child(
                                                            div()
                                                                .text_xs()
                                                                .font_semibold()
                                                                .text_color(theme.muted_foreground)
                                                                .child("GOLEM"),
                                                        )
                                                        .when(turn.unprompted && turn.is_question, |el| {
                                                            el.child(Tag::info().small().child("curiosity"))
                                                        })
                                                        .when(turn.unprompted && !turn.is_question, |el| {
                                                            el.child(Tag::secondary().small().child("thought"))
                                                        }),
                                                )
                                                .child(
                                                    div()
                                                        .text_sm()
                                                        .text_color(if turn.unprompted && !turn.is_question {
                                                            theme.muted_foreground
                                                        } else {
                                                            theme.foreground
                                                        })
                                                        .child(turn.text.clone()),
                                                )
                                                .when(!turn.motion.is_empty() || !turn.features.is_empty(), |el| {
                                                    el.child(
                                                        div()
                                                            .flex()
                                                            .flex_wrap()
                                                            .gap_1()
                                                            .mt_1()
                                                            .children(turn.motion.iter().map(|m| {
                                                                Tag::warning().small().child(m.replace('_', " "))
                                                            }))
                                                            .children(turn.features.iter().take(8).map(|f| {
                                                                Tag::secondary().small().child(f.clone())
                                                            })),
                                                    )
                                                })
                                                .when(turn.unprompted && turn.is_question, |el| {
                                                    let q_text = turn.text.clone();
                                                    el.child(
                                                        div().mt_1().child(
                                                            Button::new(("reply-curious", idx))
                                                                .outline()
                                                                .xsmall()
                                                                .label("Answer question")
                                                                .on_click(cx.listener(move |this, _, window, cx| {
                                                                    this.replying_to_question = Some(q_text.clone());
                                                                    this.chat_input.update(cx, |st, cx| {
                                                                        st.focus(window, cx);
                                                                    });
                                                                    cx.notify();
                                                                })),
                                                        ),
                                                    )
                                                }),
                                        )
                                        .into_any_element()
                                }
                            }))
                            .when(self.busy, |el| {
                                el.child(
                                    div()
                                        .text_xs()
                                        .text_color(theme.muted_foreground)
                                        .child("Thinking..."),
                                )
                            }),
                    ),
            )
            .child(
                // Elevated Claude/ChatGPT-style multimodal composer card
                div()
                    .w_full()
                    .max_w(px(810.0))
                    .px_6()
                    .pb_5()
                    .pt_2()
                    .child(
                        div()
                            .w_full()
                            .rounded_2xl()
                            .bg(theme.secondary.opacity(0.65))
                            .border_1()
                            .border_color(theme.border)
                            .p_3()
                            .flex()
                            .flex_col()
                            .gap_2()
                            .when_some(self.replying_to_question.clone(), |el, q| {
                                el.child(
                                    div()
                                        .flex()
                                        .items_center()
                                        .justify_between()
                                        .px_2p5()
                                        .py_1()
                                        .rounded_lg()
                                        .bg(theme.primary.opacity(0.10))
                                        .border_1()
                                        .border_color(theme.primary.opacity(0.25))
                                        .text_xs()
                                        .child(format!("Answering curiosity: {q}"))
                                        .child(
                                            Button::new("clear-curious-reply")
                                                .ghost()
                                                .xsmall()
                                                .icon(IconName::X)
                                                .on_click(cx.listener(|this, _, _, cx| {
                                                    this.replying_to_question = None;
                                                    cx.notify();
                                                })),
                                        ),
                                )
                            })
                            .when(!self.pending_attachments.is_empty(), |el| {
                                el.child(
                                    div()
                                        .flex()
                                        .flex_wrap()
                                        .gap_1p5()
                                        .children(self.pending_attachments.iter().enumerate().map(|(i, att)| {
                                            div()
                                                .flex()
                                                .items_center()
                                                .gap_1p5()
                                                .px_2p5()
                                                .py_1()
                                                .rounded_lg()
                                                .bg(theme.background)
                                                .border_1()
                                                .border_color(theme.border)
                                                .text_xs()
                                                .child(format!("{}: {}", att.kind, att.name))
                                                .child(
                                                    Button::new(("rm-att", i))
                                                        .ghost()
                                                        .xsmall()
                                                        .icon(IconName::X)
                                                        .on_click(cx.listener(move |this, _, _, cx| {
                                                            if i < this.pending_attachments.len() {
                                                                this.pending_attachments.remove(i);
                                                                cx.notify();
                                                            }
                                                        })),
                                                )
                                        })),
                                )
                            })
                            .child(
                                Textarea::new(&self.chat_input)
                                    .appearance(false)
                                    .bordered(false),
                            )
                            .child(
                                div()
                                    .flex()
                                    .items_center()
                                    .justify_between()
                                    .pt_1()
                                    .border_t_1()
                                    .border_color(theme.border.opacity(0.5))
                                    .child(
                                        div()
                                            .flex()
                                            .items_center()
                                            .gap_1()
                                            .child(
                                                Button::new("chat-attach")
                                                    .ghost()
                                                    .small()
                                                    .icon(IconName::Paperclip)
                                                    .label("Attach")
                                                    .tooltip("Attach image, video, or audio file")
                                                    .on_click(cx.listener(|this, _, _, cx| {
                                                        this.pick_chat_media(cx);
                                                    })),
                                            )
                                            .child(
                                                Button::new("chat-cam")
                                                    .ghost()
                                                    .small()
                                                    .icon(IconName::Camera)
                                                    .tooltip("Capture camera frame")
                                                    .on_click(cx.listener(|this, _, _, cx| {
                                                        this.capture_into_chat("camera", cx);
                                                    })),
                                            )
                                            .child(
                                                Button::new("chat-scr")
                                                    .ghost()
                                                    .small()
                                                    .icon(IconName::Monitor)
                                                    .tooltip("Capture screen frame")
                                                    .on_click(cx.listener(|this, _, _, cx| {
                                                        this.capture_into_chat("screen", cx);
                                                    })),
                                            )
                                            .child(
                                                Button::new("chat-mic")
                                                    .ghost()
                                                    .small()
                                                    .icon(IconName::Mic)
                                                    .tooltip("Record 2.5s sound clip for hearing sense")
                                                    .on_click(cx.listener(|this, _, _, cx| {
                                                        this.capture_into_chat("mic", cx);
                                                    })),
                                            )
                                            .child(div().w(px(1.0)).h(px(16.0)).bg(theme.border).mx_1())
                                            .children({
                                                let mut langs: Vec<(String, String)> = vec![
                                                    (String::new(), "EN".to_string()),
                                                    ("tr".to_string(), "TR".to_string()),
                                                    ("la".to_string(), "LA".to_string()),
                                                ];
                                                for tok in self.lang_list.split(',') {
                                                    let code = tok.trim().to_lowercase();
                                                    if !code.is_empty()
                                                        && code != "en"
                                                        && code != "tr"
                                                        && code != "la"
                                                        && !langs.iter().any(|(c, _)| c == &code)
                                                    {
                                                        let lbl = code.to_uppercase();
                                                        langs.push((code, lbl));
                                                    }
                                                }
                                                langs.into_iter().enumerate().map(|(i, (code_s, lbl))| {
                                                    let active = self.chat_lang == code_s;
                                                    let btn = Button::new(("lang", i))
                                                        .xsmall()
                                                        .label(lbl)
                                                        .on_click(cx.listener(move |this, _, _, cx| {
                                                            this.chat_lang = code_s.clone();
                                                            cx.notify();
                                                        }));
                                                    if active { btn.primary() } else { btn.ghost() }
                                                })
                                            })
                                            .child(
                                                {
                                                    let b = Button::new("chat-speak")
                                                        .xsmall()
                                                        .icon(IconName::Volume2)
                                                        .tooltip("Speak GOLEM replies aloud")
                                                        .on_click(cx.listener(|this, _, _, cx| {
                                                            this.voice_aloud = !this.voice_aloud;
                                                            cx.notify();
                                                        }));
                                                    if self.voice_aloud { b.primary() } else { b.ghost() }
                                                },
                                            ),
                                    )
                                    .child(
                                        Button::new("chat-send")
                                            .primary()
                                            .small()
                                            .icon(IconName::ArrowUp)
                                            .label("Send")
                                            .on_click(cx.listener(|this, _, window, cx| {
                                                this.send_chat(window, cx);
                                            })),
                                    ),
                            ),
                    ),
            )
    }

    fn render_card(&self, title: &str, desc: &str, cx: &App) -> Div {
        let theme = cx.theme().clone();
        div()
            .w_full()
            .rounded_xl()
            .bg(theme.secondary.opacity(0.45))
            .border_1()
            .border_color(theme.border)
            .p_4()
            .flex()
            .flex_col()
            .gap_3()
            .child(
                div()
                    .flex()
                    .flex_col()
                    .gap_0p5()
                    .child(
                        div()
                            .text_sm()
                            .font_semibold()
                            .text_color(theme.foreground)
                            .child(title.to_string()),
                    )
                    .child(
                        div()
                            .text_xs()
                            .text_color(theme.muted_foreground)
                            .child(desc.to_string()),
                    ),
            )
    }

    fn render_senses(&self, cx: &mut Context<Self>) -> impl IntoElement {
        let theme = cx.theme().clone();
        div()
            .id("senses-scroll")
            .size_full()
            .overflow_y_scroll()
            .p_6()
            .flex()
            .flex_col()
            .items_center()
            .child(
                div()
                    .w_full()
                    .max_w(px(860.0))
                    .flex()
                    .flex_col()
                    .gap_4()
                    .child(
                        self.render_card(
                            "Registered Senses",
                            "Live built-in sensors, HTTP API pollers, and webhook listeners registered in the daemon.",
                            cx,
                        )
                        .child(
                            div().flex().justify_end().child(
                                Button::new("senses-refresh")
                                    .outline()
                                    .xsmall()
                                    .icon(IconName::RefreshCw)
                                    .label("Refresh")
                                    .on_click(cx.listener(|this, _, _, cx| this.load_senses(cx))),
                            ),
                        )
                        .when(self.senses.is_empty(), |el| {
                            el.child(
                                div()
                                    .text_xs()
                                    .text_color(theme.muted_foreground)
                                    .child("No active sensors reported yet. Feed channels manually below or configure API/webhook senses in config.json."),
                            )
                        })
                        .children(self.senses.iter().map(|s| {
                            div()
                                .flex()
                                .items_center()
                                .justify_between()
                                .py_2()
                                .px_3()
                                .rounded_lg()
                                .bg(theme.background)
                                .border_1()
                                .border_color(theme.border)
                                .child(
                                    div()
                                        .flex()
                                        .items_center()
                                        .gap_2()
                                        .child(
                                            div()
                                                .size(px(7.0))
                                                .rounded_full()
                                                .bg(if s.running {
                                                    theme.success
                                                } else {
                                                    theme.muted_foreground
                                                }),
                                        )
                                        .child(div().text_sm().font_medium().child(s.name.clone()))
                                        .child(
                                            div()
                                                .text_xs()
                                                .text_color(theme.muted_foreground)
                                                .child(format!("channel: {}", s.channel)),
                                        ),
                                )
                                .child(
                                    div()
                                        .flex()
                                        .items_center()
                                        .gap_2()
                                        .child(Tag::secondary().small().child(s.kind.clone()))
                                        .child(if s.trusted {
                                            Tag::success().small().child("trusted")
                                        } else {
                                            Tag::warning().small().child("quarantined")
                                        })
                                        .child(
                                            div()
                                                .text_xs()
                                                .text_color(theme.muted_foreground)
                                                .child(format!("{} emitted · {} dropped", s.emitted, s.dropped)),
                                        ),
                                )
                        })),
                    )
                    .child(
                        self.render_card(
                            "Visual Perception (Image, Video, Camera & Screen)",
                            "Pixels are measured directly inside the Go engine (HSV colour, edges, contours, multi-region layout, and cross-frame motion). Video files also extract synchronized audio.",
                            cx,
                        )
                        .child(
                            div()
                                .flex()
                                .flex_wrap()
                                .gap_2()
                                .child(
                                    Button::new("sense-open-vis")
                                        .primary()
                                        .small()
                                        .icon(IconName::Image)
                                        .label("Open Image or Video...")
                                        .on_click(cx.listener(|this, _, _, cx| this.sense_pick_visual(cx))),
                                )
                                .child(
                                    Button::new("sense-cam")
                                        .outline()
                                        .small()
                                        .icon(IconName::Camera)
                                        .label("Capture Camera")
                                        .on_click(cx.listener(|this, _, _, cx| {
                                            this.sense_capture_visual("camera", cx);
                                        })),
                                )
                                .child(
                                    Button::new("sense-scr")
                                        .outline()
                                        .small()
                                        .icon(IconName::Monitor)
                                        .label("Capture Screen")
                                        .on_click(cx.listener(|this, _, _, cx| {
                                            this.sense_capture_visual("screen", cx);
                                        })),
                                )
                                .child({
                                    let btn = Button::new("sense-auto-cam")
                                        .small()
                                        .icon(IconName::Video)
                                        .label(if self.auto_camera {
                                            "Auto Camera: ON (5s)"
                                        } else {
                                            "Auto Camera (5s)"
                                        })
                                        .on_click(cx.listener(|this, _, _, cx| {
                                            this.auto_camera = !this.auto_camera;
                                            cx.notify();
                                        }));
                                    if self.auto_camera { btn.primary() } else { btn.outline() }
                                }),
                        )
                        .when(!self.vision_say.is_empty(), |el| {
                            el.child(
                                div()
                                    .p_3()
                                    .rounded_lg()
                                    .bg(theme.background)
                                    .border_1()
                                    .border_color(theme.border)
                                    .flex()
                                    .flex_col()
                                    .gap_2()
                                    .child(div().text_sm().child(self.vision_say.clone()))
                                    .when(!self.vision_motion.is_empty() || !self.vision_features.is_empty(), |box_el| {
                                        box_el.child(
                                            div()
                                                .flex()
                                                .flex_wrap()
                                                .gap_1()
                                                .children(self.vision_motion.iter().map(|m| {
                                                    Tag::warning().small().child(m.replace('_', " "))
                                                }))
                                                .children(self.vision_features.iter().map(|f| {
                                                    Tag::secondary().small().child(f.clone())
                                                })),
                                        )
                                    })
                                    .child(
                                        div()
                                            .flex()
                                            .items_center()
                                            .gap_2()
                                            .pt_1()
                                            .border_t_1()
                                            .border_color(theme.border.opacity(0.5))
                                            .child(div().flex_1().child(Input::new(&self.vision_name_input)))
                                            .child(
                                                Button::new("sense-teach-vis")
                                                    .outline()
                                                    .small()
                                                    .label("Teach Name")
                                                    .on_click(cx.listener(|this, _, window, cx| {
                                                        this.teach_sensory_name(true, window, cx);
                                                    })),
                                            ),
                                    ),
                            )
                        }),
                    )
                    .child(
                        self.render_card(
                            "Auditory Perception (Audio & Microphone)",
                            "Pure-Go classical DSP extracts loudness, pitch, harmonicity, timbre, 8-band spectrum, and envelope directly into memory.",
                            cx,
                        )
                        .child(
                            div()
                                .flex()
                                .flex_wrap()
                                .gap_2()
                                .child(
                                    Button::new("sense-open-aud")
                                        .primary()
                                        .small()
                                        .icon(IconName::AudioLines)
                                        .label("Open Audio Clip...")
                                        .on_click(cx.listener(|this, _, _, cx| this.sense_pick_audio(cx))),
                                )
                                .child(
                                    Button::new("sense-mic")
                                        .outline()
                                        .small()
                                        .icon(IconName::Mic)
                                        .label("Record 2.5s Microphone")
                                        .on_click(cx.listener(|this, _, _, cx| this.sense_record_mic(cx))),
                                ),
                        )
                        .when(!self.hearing_say.is_empty(), |el| {
                            el.child(
                                div()
                                    .p_3()
                                    .rounded_lg()
                                    .bg(theme.background)
                                    .border_1()
                                    .border_color(theme.border)
                                    .flex()
                                    .flex_col()
                                    .gap_2()
                                    .child(div().text_sm().child(self.hearing_say.clone()))
                                    .when(!self.hearing_features.is_empty(), |box_el| {
                                        box_el.child(
                                            div()
                                                .flex()
                                                .flex_wrap()
                                                .gap_1()
                                                .children(self.hearing_features.iter().map(|f| {
                                                    Tag::secondary().small().child(f.clone())
                                                })),
                                        )
                                    })
                                    .child(
                                        div()
                                            .flex()
                                            .items_center()
                                            .gap_2()
                                            .pt_1()
                                            .border_t_1()
                                            .border_color(theme.border.opacity(0.5))
                                            .child(div().flex_1().child(Input::new(&self.hearing_name_input)))
                                            .child(
                                                Button::new("sense-teach-aud")
                                                    .outline()
                                                    .small()
                                                    .label("Teach Sound")
                                                    .on_click(cx.listener(|this, _, window, cx| {
                                                        this.teach_sensory_name(false, window, cx);
                                                    })),
                                            ),
                                    ),
                            )
                        }),
                    )
                    .child(
                        self.render_card(
                            "Manual Observation",
                            "File a grounded text observation onto any labeled sensory channel.",
                            cx,
                        )
                        .child(
                            div()
                                .flex()
                                .items_center()
                                .gap_2()
                                .child(div().w(px(140.0)).child(Input::new(&self.obs_channel)))
                                .child(div().flex_1().child(Input::new(&self.obs_content)))
                                .child(
                                    Button::new("sense-observe")
                                        .primary()
                                        .small()
                                        .label("Observe")
                                        .on_click(cx.listener(|this, _, window, cx| {
                                            this.submit_observation(window, cx);
                                        })),
                                ),
                        ),
                    ),
            )
    }

    fn render_memory(&self, cx: &mut Context<Self>) -> impl IntoElement {
        let theme = cx.theme().clone();
        let tab_btn = |id: &'static str, lbl: &'static str, tab: MemoryTab, cx: &mut Context<Self>| {
            let active = self.memory_tab == tab;
            let btn = Button::new(id)
                .small()
                .label(lbl)
                .on_click(cx.listener(move |this, _, _, cx| {
                    this.memory_tab = tab;
                    if tab == MemoryTab::Concepts && this.concepts.is_empty() {
                        this.load_concepts(cx);
                    } else if tab == MemoryTab::Graph && this.graph.nodes.is_empty() {
                        this.load_graph(cx);
                    }
                    cx.notify();
                }));
            if active { btn.primary() } else { btn.ghost() }
        };

        div()
            .flex()
            .flex_col()
            .size_full()
            .p_5()
            .gap_4()
            .child(
                div()
                    .flex()
                    .items_center()
                    .justify_between()
                    .child(
                        div()
                            .flex()
                            .items_center()
                            .gap_1()
                            .p_1()
                            .rounded_lg()
                            .bg(theme.secondary)
                            .child(tab_btn("mem-tab-search", "Search", MemoryTab::Search, cx))
                            .child(tab_btn("mem-tab-concepts", "Concepts", MemoryTab::Concepts, cx))
                            .child(tab_btn("mem-tab-graph", "Graph", MemoryTab::Graph, cx)),
                    ),
            )
            .child(match self.memory_tab {
                MemoryTab::Search => div()
                    .flex_1()
                    .flex()
                    .flex_col()
                    .gap_3()
                    .min_h_0()
                    .child(
                        div()
                            .flex()
                            .gap_2()
                            .child(div().flex_1().child(Input::new(&self.search_input)))
                            .child(
                                Button::new("mem-search-btn")
                                    .primary()
                                    .small()
                                    .icon(IconName::Search)
                                    .label("Recall")
                                    .on_click(cx.listener(|this, _, _, cx| this.run_search(cx))),
                            ),
                    )
                    .child(
                        div()
                            .id("mem-search-list")
                            .flex_1()
                            .overflow_y_scroll()
                            .flex()
                            .flex_col()
                            .gap_2()
                            .when(self.searched && self.search_results.is_empty(), |el| {
                                el.child(
                                    div()
                                        .text_sm()
                                        .text_color(theme.muted_foreground)
                                        .child("Nothing comes to mind for that cue."),
                                )
                            })
                            .children(self.search_results.iter().map(|f| {
                                let fid = f.id;
                                let editing = self.editing_id == Some(fid);
                                let confirming = self.confirm_delete_id == Some(fid);
                                let content_copy = f.content.clone();
                                div()
                                    .p_3()
                                    .rounded_lg()
                                    .bg(theme.secondary.opacity(0.45))
                                    .border_1()
                                    .border_color(theme.border)
                                    .flex()
                                    .items_center()
                                    .justify_between()
                                    .gap_3()
                                    .child(if editing {
                                        div()
                                            .flex_1()
                                            .flex()
                                            .gap_2()
                                            .child(div().flex_1().child(Input::new(&self.edit_input)))
                                            .child(
                                                Button::new(("save-edit", fid))
                                                    .primary()
                                                    .xsmall()
                                                    .label("Save")
                                                    .on_click(cx.listener(move |this, _, _, cx| {
                                                        this.save_edit(fid, cx);
                                                    })),
                                            )
                                            .child(
                                                Button::new(("cancel-edit", fid))
                                                    .ghost()
                                                    .xsmall()
                                                    .label("Cancel")
                                                    .on_click(cx.listener(|this, _, _, cx| {
                                                        this.editing_id = None;
                                                        cx.notify();
                                                    })),
                                            )
                                            .into_any_element()
                                    } else {
                                        div()
                                            .flex_1()
                                            .flex()
                                            .flex_col()
                                            .gap_1()
                                            .child(div().text_sm().child(f.content.clone()))
                                            .child(
                                                div()
                                                    .flex()
                                                    .items_center()
                                                    .gap_1p5()
                                                    .child(Tag::secondary().small().child(f.channel.clone()))
                                                    .when(!f.kind.is_empty(), |el| {
                                                        el.child(Tag::info().small().child(f.kind.clone()))
                                                    })
                                                    .when(f.edited, |el| {
                                                        el.child(Tag::warning().small().child("edited"))
                                                    })
                                                    .child(
                                                        div()
                                                            .text_xs()
                                                            .text_color(theme.muted_foreground)
                                                            .child(format!("#{fid} · w={:.2}", f.weight)),
                                                    ),
                                            )
                                            .into_any_element()
                                    })
                                    .when(!editing, |el| {
                                        el.child(
                                            div()
                                                .flex()
                                                .gap_1()
                                                .child(
                                                    Button::new(("edit-f", fid))
                                                        .ghost()
                                                        .xsmall()
                                                        .label("Edit")
                                                        .on_click(cx.listener(move |this, _, window, cx| {
                                                            this.editing_id = Some(fid);
                                                            this.edit_input.update(cx, |st, cx| {
                                                                st.set_value(content_copy.clone(), window, cx);
                                                            });
                                                            cx.notify();
                                                        })),
                                                )
                                                .child(
                                                    Button::new(("mark-f", fid))
                                                        .ghost()
                                                        .xsmall()
                                                        .label("Mark")
                                                        .on_click(cx.listener(move |this, _, _, cx| {
                                                            this.mark_fragment(fid, cx);
                                                        })),
                                                )
                                                .child(if confirming {
                                                    div()
                                                        .flex()
                                                        .gap_1()
                                                        .child(
                                                            Button::new(("del-yes", fid))
                                                                .danger()
                                                                .xsmall()
                                                                .label("Confirm")
                                                                .on_click(cx.listener(move |this, _, _, cx| {
                                                                    this.delete_fragment(fid, cx);
                                                                })),
                                                        )
                                                        .child(
                                                            Button::new(("del-no", fid))
                                                                .ghost()
                                                                .xsmall()
                                                                .label("No")
                                                                .on_click(cx.listener(|this, _, _, cx| {
                                                                    this.confirm_delete_id = None;
                                                                    cx.notify();
                                                                })),
                                                        )
                                                        .into_any_element()
                                                } else {
                                                    Button::new(("del-f", fid))
                                                        .ghost()
                                                        .xsmall()
                                                        .label("Delete")
                                                        .on_click(cx.listener(move |this, _, _, cx| {
                                                            this.confirm_delete_id = Some(fid);
                                                            cx.notify();
                                                        }))
                                                        .into_any_element()
                                                }),
                                        )
                                    })
                            })),
                    )
                    .into_any_element(),

                MemoryTab::Concepts => {
                    let filter = self.concept_filter.read(cx).value().trim().to_lowercase();
                    let filtered: Vec<&ConceptInfo> = self
                        .concepts
                        .iter()
                        .filter(|c| {
                            filter.is_empty()
                                || c.gloss.to_lowercase().contains(&filter)
                                || c.category.to_lowercase().contains(&filter)
                                || c.names.iter().any(|n| n.to_lowercase().contains(&filter))
                        })
                        .take(200)
                        .collect();
                    div()
                        .flex_1()
                        .flex()
                        .flex_col()
                        .gap_3()
                        .min_h_0()
                        .child(
                            div()
                                .flex()
                                .gap_2()
                                .items_center()
                                .child(div().flex_1().child(Input::new(&self.concept_filter)))
                                .child(
                                    div()
                                        .text_xs()
                                        .text_color(theme.muted_foreground)
                                        .child(format!("{} total", self.concepts.len())),
                                )
                                .child(
                                    Button::new("concepts-reload")
                                        .outline()
                                        .small()
                                        .icon(IconName::RefreshCw)
                                        .on_click(cx.listener(|this, _, _, cx| this.load_concepts(cx))),
                                ),
                        )
                        .child(
                            div()
                                .id("concepts-list")
                                .flex_1()
                                .overflow_y_scroll()
                                .flex()
                                .flex_col()
                                .gap_1p5()
                                .children(filtered.into_iter().enumerate().map(|(ci, c)| {
                                    let ask_term = c
                                        .names
                                        .first()
                                        .map(|n| n.split('(').next().unwrap_or(n).trim().to_string())
                                        .unwrap_or_else(|| c.gloss.clone());
                                    div()
                                        .px_3()
                                        .py_2()
                                        .rounded_lg()
                                        .bg(theme.secondary.opacity(0.4))
                                        .border_1()
                                        .border_color(theme.border)
                                        .flex()
                                        .flex_col()
                                        .gap_1p5()
                                        .child(
                                            div()
                                                .flex()
                                                .items_center()
                                                .justify_between()
                                                .gap_2()
                                                .child(
                                                    div()
                                                        .flex()
                                                        .flex_wrap()
                                                        .items_center()
                                                        .gap_2()
                                                        .child(div().text_sm().font_medium().child(c.gloss.clone()))
                                                        .child(Tag::info().small().child(c.category.clone()))
                                                        .children(c.names.iter().take(6).map(|n| {
                                                            Tag::success().small().child(n.clone())
                                                        })),
                                                )
                                                .child(
                                                    div()
                                                        .flex()
                                                        .items_center()
                                                        .gap_2()
                                                        .child(
                                                            div()
                                                                .text_xs()
                                                                .text_color(theme.muted_foreground)
                                                                .child(format!("{}x grounded", c.grounded)),
                                                        )
                                                        .child(
                                                            Button::new(("concept-ask", ci))
                                                                .ghost()
                                                                .xsmall()
                                                                .label("Ask")
                                                                .on_click(cx.listener(move |this, _, window, cx| {
                                                                    this.ask_concept_in_chat(&ask_term, window, cx);
                                                                })),
                                                        ),
                                                ),
                                        )
                                        .when(!c.features.is_empty(), |el| {
                                            el.child(
                                                div()
                                                    .flex()
                                                    .flex_wrap()
                                                    .gap_1()
                                                    .children(c.features.iter().take(8).map(|f| {
                                                        Tag::secondary().small().child(f.clone())
                                                    })),
                                            )
                                        })
                                })),
                        )
                        .into_any_element()
                }

                MemoryTab::Graph => {
                    let selected_node = self
                        .graph
                        .selected
                        .and_then(|i| self.graph.nodes.get(i))
                        .cloned();
                    div()
                        .flex_1()
                        .flex()
                        .flex_col()
                        .gap_3()
                        .min_h_0()
                        .child(
                            div()
                                .flex()
                                .items_center()
                                .gap_2()
                                .child(div().w(px(260.0)).child(Input::new(&self.graph_filter)))
                                .child(
                                    Button::new("graph-load")
                                        .primary()
                                        .small()
                                        .icon(IconName::RefreshCw)
                                        .label("Reload")
                                        .on_click(cx.listener(|this, _, _, cx| this.load_graph(cx))),
                                )
                                .child(
                                    Button::new("graph-zin")
                                        .outline()
                                        .small()
                                        .label("+")
                                        .on_click(cx.listener(|this, _, _, cx| {
                                            this.graph.zoom = (this.graph.zoom * 1.25).min(4.0);
                                            cx.notify();
                                        })),
                                )
                                .child(
                                    Button::new("graph-zout")
                                        .outline()
                                        .small()
                                        .label("-")
                                        .on_click(cx.listener(|this, _, _, cx| {
                                            this.graph.zoom = (this.graph.zoom / 1.25).max(0.4);
                                            cx.notify();
                                        })),
                                )
                                .child(
                                    Button::new("graph-reset")
                                        .ghost()
                                        .small()
                                        .label("Reset")
                                        .on_click(cx.listener(|this, _, _, cx| {
                                            this.graph.zoom = 1.0;
                                            this.graph.pan_x = 0.0;
                                            this.graph.pan_y = 0.0;
                                            this.graph.selected = None;
                                            cx.notify();
                                        })),
                                )
                                .child(
                                    div()
                                        .ml_auto()
                                        .text_xs()
                                        .text_color(theme.muted_foreground)
                                        .child(format!(
                                            "Showing {} / {} nodes · {} edges",
                                            self.graph.nodes.len(),
                                            self.graph.total_fragments,
                                            self.graph.edges.len()
                                        )),
                                ),
                        )
                        .child(
                            div()
                                .flex_1()
                                .flex()
                                .gap_3()
                                .min_h_0()
                                .child(
                                    div()
                                        .flex_1()
                                        .rounded_xl()
                                        .bg(theme.secondary.opacity(0.35))
                                        .border_1()
                                        .border_color(theme.border)
                                        .overflow_hidden()
                                        .child(render_graph_canvas(
                                            self.graph.nodes.clone(),
                                            self.graph.edges.clone(),
                                            self.graph.selected,
                                            self.graph.zoom,
                                            self.graph.pan_x,
                                            self.graph.pan_y,
                                            cx,
                                        )),
                                )
                                .child(
                                    div()
                                        .w(px(270.0))
                                        .rounded_xl()
                                        .bg(theme.secondary.opacity(0.4))
                                        .border_1()
                                        .border_color(theme.border)
                                        .p_3()
                                        .flex()
                                        .flex_col()
                                        .gap_2()
                                        .child(
                                            div()
                                                .text_xs()
                                                .font_semibold()
                                                .text_color(theme.muted_foreground)
                                                .child("TOP HUBS"),
                                        )
                                        .child(
                                            div()
                                                .id("graph-hub-list")
                                                .flex_1()
                                                .overflow_y_scroll()
                                                .flex()
                                                .flex_col()
                                                .gap_1()
                                                .children(self.graph.nodes.iter().take(40).enumerate().map(
                                                    |(i, n)| {
                                                        let sel = self.graph.selected == Some(i);
                                                        div()
                                                            .id(("hub", i))
                                                            .px_2()
                                                            .py_1()
                                                            .rounded_md()
                                                            .cursor_pointer()
                                                            .text_xs()
                                                            .when(sel, |el| {
                                                                el.bg(theme.primary)
                                                                    .text_color(theme.primary_foreground)
                                                            })
                                                            .when(!sel, |el| {
                                                                el.hover(|s| s.bg(theme.secondary))
                                                            })
                                                            .child(format!("{} ({})", n.label, n.degree))
                                                            .on_click(cx.listener(move |this, _, _, cx| {
                                                                this.graph.selected = Some(i);
                                                                cx.notify();
                                                            }))
                                                    },
                                                )),
                                        )
                                        .when_some(selected_node, |el, n| {
                                            let neighbors = self
                                                .graph
                                                .neighbors_by_id
                                                .get(&n.id)
                                                .cloned()
                                                .unwrap_or_default();
                                            let ask_lbl = n.full_label.clone();
                                            el.child(
                                                div()
                                                    .pt_2()
                                                    .border_t_1()
                                                    .border_color(theme.border)
                                                    .text_xs()
                                                    .flex()
                                                    .flex_col()
                                                    .gap_1()
                                                    .child(
                                                        div()
                                                            .flex()
                                                            .items_center()
                                                            .justify_between()
                                                            .gap_1()
                                                            .child(div().font_semibold().truncate().child(n.full_label.clone()))
                                                            .child(
                                                                Button::new("graph-ask-node")
                                                                    .outline()
                                                                    .xsmall()
                                                                    .label("Ask")
                                                                    .on_click(cx.listener(move |this, _, window, cx| {
                                                                        this.ask_concept_in_chat(&ask_lbl, window, cx);
                                                                    })),
                                                            ),
                                                    )
                                                    .child(format!("Kind: {} / {}", n.kind, n.category))
                                                    .child(format!("Links: {} · w={:.2}", n.degree, n.weight))
                                                    .when(!neighbors.is_empty(), |nel| {
                                                        nel.child(
                                                            div()
                                                                .id("graph-node-neighbors")
                                                                .max_h(px(160.0))
                                                                .overflow_y_scroll()
                                                                .pt_1()
                                                                .flex()
                                                                .flex_col()
                                                                .gap_0p5()
                                                                .children(neighbors.into_iter().take(16).map(|edge| {
                                                                    let arrow = if edge.outgoing { "->" } else { "<-" };
                                                                    let rel = if edge.rel.is_empty() {
                                                                        "link".to_string()
                                                                    } else {
                                                                        edge.rel
                                                                    };
                                                                    div()
                                                                        .text_xs()
                                                                        .text_color(theme.muted_foreground)
                                                                        .truncate()
                                                                        .child(format!(
                                                                            "{arrow} [{rel}] {} ({:.2})",
                                                                            edge.target, edge.weight
                                                                        ))
                                                                })),
                                                        )
                                                    }),
                                            )
                                        }),
                                ),
                        )
                        .into_any_element()
                }
            })
    }

    fn render_mind(&self, cx: &mut Context<Self>) -> impl IntoElement {
        let theme = cx.theme().clone();
        let chem = self.status.as_ref().map(|s| s.chem.clone()).unwrap_or_default();
        let chem_rows = [
            ("Dopamine", "Reward & novelty drive", chem.dopamine, hsla(0.12, 0.78, 0.52, 1.0)),
            ("Noradrenaline", "Alertness & surprise arousal", chem.noradrenaline, hsla(0.02, 0.75, 0.55, 1.0)),
            ("Serotonin", "Calm & sleep readiness", chem.serotonin, hsla(0.57, 0.72, 0.54, 1.0)),
            ("Oxytocin", "Social trust & bonding", chem.oxytocin, hsla(0.41, 0.62, 0.48, 1.0)),
            ("Adenosine", "Sleep pressure accumulation", chem.adenosine, hsla(0.76, 0.58, 0.60, 1.0)),
        ];

        div()
            .id("mind-scroll")
            .size_full()
            .overflow_y_scroll()
            .p_6()
            .flex()
            .flex_col()
            .items_center()
            .child(
                div()
                    .w_full()
                    .max_w(px(900.0))
                    .flex()
                    .flex_col()
                    .gap_4()
                    .child(
                        self.render_card(
                            "Limbic Chemistry",
                            "Homeostatic neuromodulator levels governing attention, trust, and sleep pressure.",
                            cx,
                        )
                        .children(chem_rows.iter().map(|(name, desc, val, col)| {
                            let pct = val.clamp(0.0, 1.0) as f32;
                            div()
                                .flex()
                                .items_center()
                                .gap_3()
                                .child(
                                    div()
                                        .w(px(180.0))
                                        .flex()
                                        .flex_col()
                                        .child(div().text_xs().font_medium().child(*name))
                                        .child(
                                            div()
                                                .text_xs()
                                                .text_color(theme.muted_foreground)
                                                .child(*desc),
                                        ),
                                )
                                .child(
                                    div()
                                        .flex_1()
                                        .h(px(8.0))
                                        .rounded_full()
                                        .bg(theme.background)
                                        .overflow_hidden()
                                        .child(div().h_full().w(relative(pct)).bg(*col)),
                                )
                                .child(
                                    div()
                                        .w(px(44.0))
                                        .text_xs()
                                        .text_right()
                                        .text_color(theme.muted_foreground)
                                        .child(format!("{:.2}", val)),
                                )
                        })),
                    )
                    .child(
                        div()
                            .flex()
                            .gap_4()
                            .child(
                                div().flex_1().child(
                                    self.render_card(
                                        "Reasoning & Health",
                                        "Resemblance graph density and naming-graph audit.",
                                        cx,
                                    )
                                    .when_some(self.cognition.as_ref(), |el, cog| {
                                        el.child(
                                            div()
                                                .flex()
                                                .flex_wrap()
                                                .gap_4()
                                                .text_sm()
                                                .child(format!("{} concepts", cog.concepts))
                                                .child(format!("{} features", cog.features))
                                                .child(format!("{} pairs above {:.2}", cog.above_floor, cog.floor)),
                                        )
                                    })
                                    .when_some(self.health.as_ref(), |el, h| {
                                        let clean = h.duplicates.is_empty() && h.promiscuous.is_empty();
                                        el.child(if clean {
                                            Tag::success().small().child("Naming graph clean: 0 splits, 0 promiscuous words")
                                        } else {
                                            Tag::warning().small().child(format!(
                                                "{} duplicate(s), {} promiscuous word(s)",
                                                h.duplicates.len(),
                                                h.promiscuous.len()
                                            ))
                                        })
                                    }),
                                ),
                            ),
                    )
                    .child(
                        div()
                            .flex()
                            .gap_4()
                            .child(
                                div().flex_1().child(
                                    self.render_card(
                                        "Decision Trail",
                                        "Recent operational proposals, approvals, and outcomes.",
                                        cx,
                                    )
                                    .when(self.audit.is_empty(), |el| {
                                        el.child(
                                            div()
                                                .text_xs()
                                                .text_color(theme.muted_foreground)
                                                .child("No operational decisions recorded yet."),
                                        )
                                    })
                                    .children(self.audit.iter().take(20).map(|a| {
                                        div()
                                            .text_xs()
                                            .py_1()
                                            .border_b_1()
                                            .border_color(theme.border.opacity(0.4))
                                            .child(format!("{} -> {} ({})", a.cue, a.action, a.outcome))
                                    })),
                                ),
                            )
                            .child(
                                div().flex_1().child(
                                    self.render_card(
                                        "Live Event Stream",
                                        "Real-time internal events streamed from the daemon.",
                                        cx,
                                    )
                                    .when(self.activity.is_empty(), |el| {
                                        el.child(
                                            div()
                                                .text_xs()
                                                .text_color(theme.muted_foreground)
                                                .child("Listening for live events..."),
                                        )
                                    })
                                    .children(self.activity.iter().take(25).map(|e| {
                                        let detail = if !e.tpl.is_empty() {
                                            &e.tpl
                                        } else if !e.cue.is_empty() {
                                            &e.cue
                                        } else {
                                            &e.outcome
                                        };
                                        div()
                                            .text_xs()
                                            .py_1()
                                            .border_b_1()
                                            .border_color(theme.border.opacity(0.4))
                                            .flex()
                                            .gap_2()
                                            .child(Tag::secondary().small().child(e.ev.clone()))
                                            .child(div().truncate().child(detail.clone()))
                                    })),
                                ),
                            ),
                    ),
            )
    }

    fn render_settings(&self, cx: &mut Context<Self>) -> impl IntoElement {
        let theme = cx.theme().clone();
        let stab = |id: &'static str, lbl: &'static str, tab: SettingsTab, cx: &mut Context<Self>| {
            let active = self.settings_tab == tab;
            div()
                .id(id)
                .px_3()
                .py_2()
                .rounded_md()
                .cursor_pointer()
                .text_sm()
                .when(active, |el| {
                    el.bg(theme.secondary)
                        .text_color(theme.foreground)
                        .font_medium()
                })
                .when(!active, |el| {
                    el.text_color(theme.muted_foreground)
                        .hover(|s| s.bg(theme.secondary.opacity(0.5)))
                })
                .child(lbl)
                .on_click(cx.listener(move |this, _, _, cx| {
                    this.settings_tab = tab;
                    if tab == SettingsTab::Brain {
                        this.load_langs(cx);
                    }
                    cx.notify();
                }))
        };

        div()
            .flex()
            .size_full()
            .child(
                div()
                    .w(px(190.0))
                    .flex_shrink_0()
                    .p_4()
                    .border_r_1()
                    .border_color(theme.border)
                    .flex()
                    .flex_col()
                    .gap_1()
                    .child(
                        div()
                            .px_3()
                            .pb_2()
                            .text_xs()
                            .font_semibold()
                            .text_color(theme.muted_foreground)
                            .child("SETTINGS"),
                    )
                    .child(stab("set-app", "Appearance", SettingsTab::Appearance, cx))
                    .child(stab("set-conn", "Connection & Keys", SettingsTab::Connection, cx))
                    .child(stab("set-peers", "Peers & Trust", SettingsTab::Peers, cx))
                    .child(stab("set-brain", "Brain & Languages", SettingsTab::Brain, cx))
                    .child(stab("set-adv", "Advanced Tuning", SettingsTab::Advanced, cx)),
            )
            .child(
                div()
                    .id("settings-content")
                    .flex_1()
                    .overflow_y_scroll()
                    .p_6()
                    .flex()
                    .flex_col()
                    .gap_4()
                    .max_w(px(760.0))
                    .child(match self.settings_tab {
                        SettingsTab::Appearance => self
                            .render_card(
                                "Theme",
                                "Choose between Light, Dark, or automatically matching your macOS appearance.",
                                cx,
                            )
                            .child(
                                div()
                                    .flex()
                                    .gap_2()
                                    .children(
                                        [
                                            ("system", "System", IconName::Monitor),
                                            ("light", "Light", IconName::Sun),
                                            ("dark", "Dark", IconName::Moon),
                                        ]
                                        .iter()
                                        .enumerate()
                                        .map(|(i, (val, lbl, icon))| {
                                            let active = self.theme_pref == *val;
                                            let v = *val;
                                            let b = Button::new(("theme-opt", i))
                                                .small()
                                                .icon(*icon)
                                                .label(*lbl)
                                                .on_click(cx.listener(move |this, _, window, cx| {
                                                    this.set_theme(v, window, cx);
                                                }));
                                            if active { b.primary() } else { b.outline() }
                                        }),
                                    ),
                            )
                            .into_any_element(),

                        SettingsTab::Connection => div()
                            .flex()
                            .flex_col()
                            .gap_4()
                            .child(
                                self.render_card(
                                    "Brain Connection",
                                    "Connect to a containerized GOLEM brain over signed TCP (recommended) or a local Unix domain socket.",
                                    cx,
                                )
                                .child(
                                    div()
                                        .flex()
                                        .gap_2()
                                        .items_center()
                                        .children([("tcp", "TCP (signed)"), ("unix", "Unix Socket")].iter().enumerate().map(
                                            |(i, (net, lbl))| {
                                                let active = self.conn_net == *net;
                                                let n = (*net).to_string();
                                                let b = Button::new(("net", i))
                                                    .small()
                                                    .label(*lbl)
                                                    .on_click(cx.listener(move |this, _, _, cx| {
                                                        this.conn_net = n.clone();
                                                        cx.notify();
                                                    }));
                                                if active { b.primary() } else { b.outline() }
                                            },
                                        )),
                                )
                                .child(
                                    div()
                                        .flex()
                                        .flex_col()
                                        .gap_1()
                                        .child(div().text_xs().font_medium().child("Address"))
                                        .child(Input::new(&self.conn_addr)),
                                )
                                .child(
                                    div()
                                        .flex()
                                        .flex_col()
                                        .gap_1()
                                        .child(div().text_xs().font_medium().child("Architect Ed25519 Private Key File"))
                                        .child(
                                            div()
                                                .flex()
                                                .gap_2()
                                                .child(div().flex_1().child(Input::new(&self.conn_key)))
                                                .child(
                                                    Button::new("browse-key")
                                                        .outline()
                                                        .small()
                                                        .label("Browse...")
                                                        .on_click(cx.listener(|this, _, window, cx| {
                                                            this.pick_key_file(window, cx);
                                                        })),
                                                ),
                                        ),
                                )
                                .child(
                                    div().flex().justify_end().child(
                                        Button::new("conn-save")
                                            .primary()
                                            .small()
                                            .label("Save & Connect")
                                            .on_click(cx.listener(|this, _, _, cx| this.reconnect(cx))),
                                    ),
                                ),
                            )
                            .child(
                                self.render_card(
                                    "Generate Architect Keypair",
                                    "Create a fresh Ed25519 keypair locally. Give the public key to the brain (GOLEM_ARCHITECT_PUBKEY) and keep the private key on your machine.",
                                    cx,
                                )
                                .child(
                                    Button::new("gen-keys")
                                        .outline()
                                        .small()
                                        .icon(IconName::Key)
                                        .label("Generate Keypair")
                                        .on_click(cx.listener(|this, _, _, cx| {
                                            let (pub_k, priv_k) = generate_keypair();
                                            this.generated_pub = pub_k;
                                            this.generated_priv = priv_k;
                                            cx.notify();
                                        })),
                                )
                                .when(!self.generated_pub.is_empty(), |el| {
                                    el.child(
                                        div()
                                            .p_3()
                                            .rounded_lg()
                                            .bg(theme.background)
                                            .border_1()
                                            .border_color(theme.border)
                                            .flex()
                                            .flex_col()
                                            .gap_2()
                                            .text_xs()
                                            .child(format!("Public key:  {}", self.generated_pub))
                                            .child(format!("Private key: {}", self.generated_priv)),
                                    )
                                }),
                            )
                            .into_any_element(),

                        SettingsTab::Peers => div()
                            .flex()
                            .flex_col()
                            .gap_4()
                            .child(
                                self.render_card(
                                    "Chat Speaker Identity",
                                    "Leave empty to speak as yourself with full architect authority. Set a peer source name to test how GOLEM weighs claims from that peer.",
                                    cx,
                                )
                                .child(Input::new(&self.peer_source_input)),
                            )
                            .child(
                                self.render_card(
                                    "Source Trust",
                                    "Set or inspect how strongly GOLEM weighs claims from a named peer (0.0 distrusted to 1.0 full trust). Corroborated claims also raise trust automatically.",
                                    cx,
                                )
                                .child(
                                    div()
                                        .flex()
                                        .gap_2()
                                        .child(div().flex_1().child(Input::new(&self.trust_source)))
                                        .child(div().w(px(100.0)).child(Input::new(&self.trust_level)))
                                        .child(
                                            Button::new("trust-set")
                                                .primary()
                                                .small()
                                                .label("Set Trust")
                                                .on_click(cx.listener(|this, _, _, cx| {
                                                    this.run_trust(true, cx);
                                                })),
                                        )
                                        .child(
                                            Button::new("trust-read")
                                                .outline()
                                                .small()
                                                .label("Read")
                                                .on_click(cx.listener(|this, _, _, cx| {
                                                    this.run_trust(false, cx);
                                                })),
                                        ),
                                )
                                .when(!self.trust_reply.is_empty(), |el| {
                                    el.child(div().text_xs().text_color(theme.success).child(self.trust_reply.clone()))
                                }),
                            )
                            .child(
                                self.render_card(
                                    "Enroll Peer Public Key",
                                    "Register an external peer's Ed25519 public key (for example an automated LLM teacher adapter or another human) so it can sign its own messages.",
                                    cx,
                                )
                                .child(
                                    div()
                                        .flex()
                                        .gap_2()
                                        .child(div().w(px(150.0)).child(Input::new(&self.enroll_source)))
                                        .child(div().flex_1().child(Input::new(&self.enroll_key)))
                                        .child(
                                            Button::new("enroll-btn")
                                                .primary()
                                                .small()
                                                .label("Enroll")
                                                .on_click(cx.listener(|this, _, _, cx| {
                                                    this.run_enroll(false, cx);
                                                })),
                                        )
                                        .child(
                                            Button::new("revoke-btn")
                                                .danger()
                                                .small()
                                                .label("Revoke")
                                                .on_click(cx.listener(|this, _, _, cx| {
                                                    this.run_enroll(true, cx);
                                                })),
                                        ),
                                )
                                .when(!self.enroll_reply.is_empty(), |el| {
                                    el.child(div().text_xs().text_color(theme.success).child(self.enroll_reply.clone()))
                                }),
                            )
                            .into_any_element(),

                        SettingsTab::Brain => {
                            let runtime_on = self
                                .status
                                .as_ref()
                                .map(|s| s.runtime_enabled)
                                .unwrap_or(false);
                            let voice_on = self
                                .status
                                .as_ref()
                                .map(|s| s.voice_enabled)
                                .unwrap_or(false);
                            div()
                                .flex()
                                .flex_col()
                                .gap_4()
                                .child(
                                    self.render_card(
                                        "Runtime & Voice",
                                        "Control GOLEM's sandboxed Go code execution runtime and its spontaneous speech stream.",
                                        cx,
                                    )
                                    .child(
                                        div()
                                            .flex()
                                            .items_center()
                                            .justify_between()
                                            .child(
                                                div()
                                                    .flex()
                                                    .flex_col()
                                                    .child(div().text_sm().child("Code Runtime"))
                                                    .child(
                                                        div()
                                                            .text_xs()
                                                            .text_color(theme.muted_foreground)
                                                            .child("Allows GOLEM to ground and run functions it learns."),
                                                    ),
                                            )
                                            .child(
                                                Switch::new("sw-runtime")
                                                    .checked(runtime_on)
                                                    .on_click(cx.listener(|this, checked, _, cx| {
                                                        this.toggle_runtime(*checked, cx);
                                                    })),
                                            ),
                                    )
                                    .child(
                                        div()
                                            .flex()
                                            .items_center()
                                            .justify_between()
                                            .child(
                                                div()
                                                    .flex()
                                                    .flex_col()
                                                    .child(div().text_sm().child("Spontaneous Voice Stream"))
                                                    .child(
                                                        div()
                                                            .text_xs()
                                                            .text_color(theme.muted_foreground)
                                                            .child("Emits spoken replies and curiosity questions onto the event stream."),
                                                    ),
                                            )
                                            .child(
                                                Switch::new("sw-voice")
                                                    .checked(voice_on)
                                                    .on_click(cx.listener(|this, checked, _, cx| {
                                                        this.toggle_voice(if *checked { "on" } else { "off" }, cx);
                                                    })),
                                            ),
                                    )
                                    .child(
                                        div()
                                            .flex()
                                            .gap_2()
                                            .child(div().flex_1().child(Input::new(&self.voice_name_input)))
                                            .child(
                                                Button::new("set-voice")
                                                    .outline()
                                                    .small()
                                                    .label("Set Voice")
                                                    .on_click(cx.listener(|this, _, _, cx| {
                                                        this.toggle_voice("use", cx);
                                                    })),
                                            ),
                                    ),
                                )
                                .child(
                                    self.render_card(
                                        "Sleep & Memory Hygiene",
                                        "Trigger an immediate consolidation cycle (replaying semantic structure and decaying transient traces) or forget a naming association.",
                                        cx,
                                    )
                                    .child(
                                        div()
                                            .flex()
                                            .gap_2()
                                            .child(
                                                Button::new("sleep-once")
                                                    .outline()
                                                    .small()
                                                    .icon(IconName::Moon)
                                                    .label("Consolidate Now")
                                                    .on_click(cx.listener(|this, _, _, cx| this.run_sleep(cx))),
                                            )
                                            .child(div().flex_1().child(Input::new(&self.forget_input)))
                                            .child(
                                                Button::new("forget-btn")
                                                    .danger()
                                                    .small()
                                                    .label("Forget")
                                                    .on_click(cx.listener(|this, _, window, cx| {
                                                        this.run_forget(window, cx);
                                                    })),
                                            ),
                                    ),
                                )
                                .child(
                                    self.render_card(
                                        "Memory-Resident Language Packs",
                                        "Inspect active tongues or load a new TSV language pack directly into memory with zero Go code changes.",
                                        cx,
                                    )
                                    .child(
                                        div()
                                            .flex()
                                            .items_center()
                                            .justify_between()
                                            .child(div().text_xs().child(if self.lang_list.is_empty() {
                                                "Active languages: click Refresh".to_string()
                                            } else {
                                                format!("Active languages: {}", self.lang_list)
                                            }))
                                            .child(
                                                Button::new("lang-refresh")
                                                    .ghost()
                                                    .xsmall()
                                                    .label("Refresh")
                                                    .on_click(cx.listener(|this, _, _, cx| this.load_langs(cx))),
                                            ),
                                    )
                                    .child(Textarea::new(&self.lang_pack_input))
                                    .child(
                                        div().flex().justify_end().child(
                                            Button::new("lang-load")
                                                .primary()
                                                .small()
                                                .label("Load Language Pack")
                                                .on_click(cx.listener(|this, _, window, cx| {
                                                    this.submit_lang_pack(window, cx);
                                                })),
                                        ),
                                    ),
                                )
                                .when(!self.controls_reply.is_empty(), |el| {
                                    el.child(
                                        div()
                                            .p_3()
                                            .rounded_lg()
                                            .bg(theme.secondary)
                                            .text_xs()
                                            .child(self.controls_reply.clone()),
                                    )
                                })
                                .into_any_element()
                        }

                        SettingsTab::Advanced => div()
                            .flex()
                            .flex_col()
                            .gap_4()
                            .child(
                                self.render_card(
                                    "AST Code Graph & Verified Patching",
                                    "Index Go packages into durable code nodes, inspect function signatures, callees, callers, and control flow, or stage an AST or example-synthesized patch in an isolated copy.",
                                    cx,
                                )
                                .child(
                                    div()
                                        .flex()
                                        .flex_col()
                                        .gap_2()
                                        .child(div().text_xs().font_medium().child("Package Path or Function Query"))
                                        .child(Input::new(&self.code_target_input))
                                        .child(
                                            div()
                                                .flex()
                                                .flex_wrap()
                                                .gap_2()
                                                .child(
                                                    Button::new("code-index")
                                                        .primary()
                                                        .small()
                                                        .label("Index Path")
                                                        .on_click(cx.listener(|this, _, _, cx| this.run_code_cmd("index", cx))),
                                                )
                                                .child(
                                                    Button::new("code-list")
                                                        .outline()
                                                        .small()
                                                        .label("List Functions")
                                                        .on_click(cx.listener(|this, _, _, cx| this.run_code_cmd("list", cx))),
                                                )
                                                .child(
                                                    Button::new("code-inspect")
                                                        .outline()
                                                        .small()
                                                        .label("Inspect")
                                                        .on_click(cx.listener(|this, _, _, cx| this.run_code_cmd("inspect", cx))),
                                                )
                                                .child(
                                                    Button::new("code-callers")
                                                        .outline()
                                                        .small()
                                                        .label("Callers")
                                                        .on_click(cx.listener(|this, _, _, cx| this.run_code_cmd("callers", cx))),
                                                ),
                                        )
                                        .child(div().h(px(1.0)).w_full().bg(theme.border).my_1())
                                        .child(
                                            div()
                                                .flex()
                                                .items_center()
                                                .gap_2()
                                                .child(div().text_xs().font_medium().child("Patch Mode:"))
                                                .children([("synth", "Synthesize"), ("guard", "Guard"), ("return", "Return")].iter().enumerate().map(
                                                    |(i, (val, lbl))| {
                                                        let active = self.code_patch_kind == *val;
                                                        let v = (*val).to_string();
                                                        let b = Button::new(("pkind", i))
                                                            .xsmall()
                                                            .label(*lbl)
                                                            .on_click(cx.listener(move |this, _, _, cx| {
                                                                this.code_patch_kind = v.clone();
                                                                cx.notify();
                                                            }));
                                                        if active { b.primary() } else { b.outline() }
                                                    },
                                                )),
                                        )
                                        .child(
                                            div()
                                                .flex()
                                                .gap_2()
                                                .child(div().flex_1().child(Input::new(&self.code_patch_file)))
                                                .child(div().w(px(200.0)).child(Input::new(&self.code_patch_func))),
                                        )
                                        .child(Input::new(&self.code_patch_args))
                                        .child(
                                            div().flex().justify_end().child(
                                                Button::new("code-patch-run")
                                                    .danger()
                                                    .small()
                                                    .label("Build & Test Patch")
                                                    .on_click(cx.listener(|this, _, _, cx| this.submit_code_patch(cx))),
                                            ),
                                        )
                                        .when(!self.code_reply.is_empty(), |el| {
                                            el.child(
                                                div()
                                                    .p_3()
                                                    .rounded_lg()
                                                    .bg(theme.background)
                                                    .border_1()
                                                    .border_color(theme.border)
                                                    .max_h(px(220.0))
                                                    .id("code-reply-scroll")
                                                    .overflow_y_scroll()
                                                    .text_xs()
                                                    .child(self.code_reply.clone()),
                                            )
                                        }),
                                ),
                            )
                            .child(
                                self.render_card(
                                    "Self-Build Constant Retuning",
                                    "Builds and tests an isolated candidate binary with one engine tuning constant modified. The live brain is never overwritten automatically.",
                                    cx,
                                )
                                .child(
                                    div()
                                        .flex()
                                        .flex_col()
                                        .gap_2()
                                        .child(div().text_xs().font_medium().child("Source File"))
                                        .child(Input::new(&self.retune_file))
                                        .child(
                                            div()
                                                .flex()
                                                .gap_2()
                                                .child(
                                                    div()
                                                        .flex_1()
                                                        .flex()
                                                        .flex_col()
                                                        .gap_1()
                                                        .child(div().text_xs().font_medium().child("Constant"))
                                                        .child(Input::new(&self.retune_const)),
                                                )
                                                .child(
                                                    div()
                                                        .w(px(140.0))
                                                        .flex()
                                                        .flex_col()
                                                        .gap_1()
                                                        .child(div().text_xs().font_medium().child("New Value"))
                                                        .child(Input::new(&self.retune_val)),
                                                ),
                                        )
                                        .child(
                                            div().flex().justify_end().pt_2().child(
                                                Button::new("retune-run")
                                                    .danger()
                                                    .small()
                                                    .label("Build & Test Candidate")
                                                    .on_click(cx.listener(|this, _, _, cx| this.submit_retune(cx))),
                                            ),
                                        ),
                                )
                                .when(!self.controls_reply.is_empty(), |el| {
                                    el.child(div().text_xs().child(self.controls_reply.clone()))
                                }),
                            )
                            .into_any_element(),
                    }),
            )
    }
}

fn format_uptime(sec: i64) -> String {
    if sec <= 0 {
        return "0s".to_string();
    }
    let h = sec / 3600;
    let m = (sec % 3600) / 60;
    let s = sec % 60;
    if h > 0 {
        format!("{h}h {m}m")
    } else if m > 0 {
        format!("{m}m {s}s")
    } else {
        format!("{s}s")
    }
}

impl Render for GolemApp {
    fn render(&mut self, _window: &mut Window, cx: &mut Context<Self>) -> impl IntoElement {
        let theme = cx.theme().clone();
        div()
            .flex()
            .flex_col()
            .size_full()
            .bg(theme.background)
            .text_color(theme.foreground)
            .child(self.render_title_bar(cx))
            .when_some(self.banner_error.clone(), |el, err| {
                el.child(
                    div()
                        .px_4()
                        .py_2()
                        .bg(theme.danger.opacity(0.15))
                        .border_b_1()
                        .border_color(theme.danger.opacity(0.35))
                        .flex()
                        .items_center()
                        .justify_between()
                        .text_xs()
                        .text_color(theme.danger)
                        .child(err)
                        .child(
                            Button::new("dismiss-err")
                                .ghost()
                                .xsmall()
                                .label("Dismiss")
                                .on_click(cx.listener(|this, _, _, cx| {
                                    this.banner_error = None;
                                    cx.notify();
                                })),
                        ),
                )
            })
            .when_some(self.banner_notice.clone(), |el, note| {
                el.child(
                    div()
                        .px_4()
                        .py_1p5()
                        .bg(theme.primary.opacity(0.12))
                        .border_b_1()
                        .border_color(theme.primary.opacity(0.25))
                        .flex()
                        .items_center()
                        .justify_between()
                        .text_xs()
                        .text_color(theme.foreground)
                        .child(note)
                        .child(
                            Button::new("dismiss-note")
                                .ghost()
                                .xsmall()
                                .icon(IconName::X)
                                .on_click(cx.listener(|this, _, _, cx| {
                                    this.banner_notice = None;
                                    cx.notify();
                                })),
                        ),
                )
            })
            .child(
                div()
                    .flex_1()
                    .flex()
                    .min_h_0()
                    .child(self.render_sidebar(cx))
                    .child(
                        div().flex_1().min_w_0().min_h_0().child(match self.section {
                            NavSection::Chat => self.render_chat(cx).into_any_element(),
                            NavSection::Senses => self.render_senses(cx).into_any_element(),
                            NavSection::Memory => self.render_memory(cx).into_any_element(),
                            NavSection::Mind => self.render_mind(cx).into_any_element(),
                            NavSection::Settings => self.render_settings(cx).into_any_element(),
                        }),
                    ),
            )
    }
}
