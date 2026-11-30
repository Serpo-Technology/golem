#![allow(dead_code)]

use crate::wire::MediaPart;
use base64::{Engine as _, engine::general_purpose::STANDARD as B64};
use std::fs;
use std::path::{Path, PathBuf};
use std::process::Command;
use std::time::{SystemTime, UNIX_EPOCH};

#[derive(Debug, Clone)]
pub struct PendingAttachment {
    pub name: String,
    pub kind: String, // "image" | "video" | "audio"
    pub path: Option<PathBuf>,
    pub parts: Vec<MediaPart>,
}

fn temp_dir(prefix: &str) -> Result<PathBuf, String> {
    let ts = SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .unwrap_or_default()
        .as_nanos();
    let dir = std::env::temp_dir().join(format!("{prefix}-{ts}"));
    fs::create_dir_all(&dir).map_err(|e| format!("temp dir: {e}"))?;
    Ok(dir)
}

fn mime_for_ext(ext: &str) -> &'static str {
    match ext {
        "png" => "image/png",
        "jpg" | "jpeg" => "image/jpeg",
        "gif" => "image/gif",
        "webp" => "image/webp",
        "wav" => "audio/wav",
        "mp3" => "audio/mpeg",
        "m4a" | "aac" => "audio/mp4",
        "ogg" | "opus" => "audio/ogg",
        "flac" => "audio/flac",
        "mp4" | "m4v" => "video/mp4",
        "mov" => "video/quicktime",
        "webm" => "video/webm",
        "mkv" => "video/x-matroska",
        _ => "application/octet-stream",
    }
}

pub fn load_attachment_from_path(path: &Path) -> Result<PendingAttachment, String> {
    let name = path
        .file_name()
        .map(|s| s.to_string_lossy().to_string())
        .unwrap_or_else(|| "file".to_string());
    let ext = path
        .extension()
        .map(|s| s.to_string_lossy().to_lowercase())
        .unwrap_or_default();
    let mime = mime_for_ext(&ext);

    if mime.starts_with("video/") {
        let parts = unpack_video_file(path)?;
        return Ok(PendingAttachment {
            name,
            kind: "video".to_string(),
            path: Some(path.to_path_buf()),
            parts,
        });
    }
    if mime.starts_with("audio/") {
        let wav = if ext == "wav" {
            fs::read(path).map_err(|e| format!("read wav: {e}"))?
        } else {
            transcode_audio_to_wav(path)?
        };
        return Ok(PendingAttachment {
            name,
            kind: "audio".to_string(),
            path: Some(path.to_path_buf()),
            parts: vec![MediaPart {
                kind: "audio".to_string(),
                channel: "hearing".to_string(),
                mime: "audio/wav".to_string(),
                data: B64.encode(wav),
                caption: String::new(),
            }],
        });
    }
    let (bytes, final_mime, preview_path) = if matches!(ext.as_str(), "png" | "jpg" | "jpeg" | "gif") {
        let raw = fs::read(path).map_err(|e| format!("read image: {e}"))?;
        (raw, mime.to_string(), Some(path.to_path_buf()))
    } else {
        // Transcode WebP, HEIC, AVIF, TIFF, BMP, etc. to PNG so Go's image decoder
        // and GPUI's thumbnail renderer handle every desktop image format cleanly.
        let (png_bytes, png_path) = transcode_image_to_png(path)?;
        (png_bytes, "image/png".to_string(), Some(png_path))
    };
    Ok(PendingAttachment {
        name,
        kind: "image".to_string(),
        path: preview_path,
        parts: vec![MediaPart {
            kind: "image".to_string(),
            channel: "vision".to_string(),
            mime: final_mime,
            data: B64.encode(bytes),
            caption: String::new(),
        }],
    })
}

fn transcode_image_to_png(path: &Path) -> Result<(Vec<u8>, PathBuf), String> {
    let dir = temp_dir("golem-img")?;
    let out_path = dir.join("converted.png");
    let ok = if let Ok(ffmpeg) = find_ffmpeg() {
        Command::new(&ffmpeg)
            .args([
                "-y",
                "-i",
                &path.to_string_lossy(),
                "-frames:v",
                "1",
                &out_path.to_string_lossy(),
            ])
            .output()
            .map(|o| o.status.success() && out_path.exists())
            .unwrap_or(false)
    } else {
        false
    } || Command::new("/usr/bin/sips")
        .args([
            "-s",
            "format",
            "png",
            &path.to_string_lossy(),
            "--out",
            &out_path.to_string_lossy(),
        ])
        .output()
        .map(|o| o.status.success() && out_path.exists())
        .unwrap_or(false);
    if !ok {
        let _ = fs::remove_dir_all(&dir);
        return Err(format!(
            "could not decode image '{}' (install ffmpeg to support WebP/HEIC)",
            path.display()
        ));
    }
    let bytes = fs::read(&out_path).map_err(|e| format!("read converted png: {e}"))?;
    Ok((bytes, out_path))
}

fn find_ffmpeg() -> Result<String, String> {
    for cand in ["/opt/homebrew/bin/ffmpeg", "/usr/local/bin/ffmpeg", "ffmpeg"] {
        if Command::new(cand).arg("-version").output().is_ok() {
            return Ok(cand.to_string());
        }
    }
    Err("ffmpeg is required on PATH to comprehend video or non-WAV audio".to_string())
}

fn unpack_video_file(path: &Path) -> Result<Vec<MediaPart>, String> {
    let ffmpeg = find_ffmpeg()?;
    let dir = temp_dir("golem-vid")?;
    let pattern = dir.join("frame_%03d.png");
    let status = Command::new(&ffmpeg)
        .args([
            "-y",
            "-i",
            &path.to_string_lossy(),
            "-vf",
            "fps=0.5,scale=320:-1",
            "-frames:v",
            "8",
            &pattern.to_string_lossy(),
        ])
        .output()
        .map_err(|e| format!("ffmpeg failed: {e}"))?;
    if !status.status.success() {
        let _ = fs::remove_dir_all(&dir);
        return Err("could not extract keyframes from video".to_string());
    }
    let mut frame_paths: Vec<PathBuf> = fs::read_dir(&dir)
        .map_err(|e| e.to_string())?
        .filter_map(|e| e.ok().map(|x| x.path()))
        .filter(|p| p.extension().and_then(|e| e.to_str()) == Some("png"))
        .collect();
    frame_paths.sort();

    let mut parts = Vec::new();
    for fp in frame_paths {
        if let Ok(bytes) = fs::read(&fp)
            && !bytes.is_empty()
        {
            parts.push(MediaPart {
                kind: "image".to_string(),
                channel: "vision:video".to_string(),
                mime: "image/png".to_string(),
                data: B64.encode(bytes),
                caption: String::new(),
            });
        }
    }
    let wav_path = dir.join("audio.wav");
    if let Ok(aud) = Command::new(&ffmpeg)
        .args([
            "-y",
            "-i",
            &path.to_string_lossy(),
            "-vn",
            "-ac",
            "1",
            "-ar",
            "16000",
            "-t",
            "15",
            "-f",
            "wav",
            &wav_path.to_string_lossy(),
        ])
        .output()
        && aud.status.success()
        && let Ok(bytes) = fs::read(&wav_path)
        && bytes.len() > 44
    {
        parts.push(MediaPart {
            kind: "audio".to_string(),
            channel: "hearing:video".to_string(),
            mime: "audio/wav".to_string(),
            data: B64.encode(bytes),
            caption: String::new(),
        });
    }
    let _ = fs::remove_dir_all(&dir);
    if parts.is_empty() {
        return Err("no frames or audio found in video".to_string());
    }
    Ok(parts)
}

fn transcode_audio_to_wav(path: &Path) -> Result<Vec<u8>, String> {
    let ffmpeg = find_ffmpeg()?;
    let dir = temp_dir("golem-aud")?;
    let out_path = dir.join("out.wav");
    let out = Command::new(&ffmpeg)
        .args([
            "-y",
            "-i",
            &path.to_string_lossy(),
            "-vn",
            "-ac",
            "1",
            "-ar",
            "16000",
            "-t",
            "20",
            "-f",
            "wav",
            &out_path.to_string_lossy(),
        ])
        .output()
        .map_err(|e| format!("ffmpeg audio transcode failed: {e}"))?;
    if !out.status.success() {
        let _ = fs::remove_dir_all(&dir);
        return Err("audio transcode failed".to_string());
    }
    let bytes = fs::read(&out_path).map_err(|e| e.to_string())?;
    let _ = fs::remove_dir_all(&dir);
    Ok(bytes)
}

fn frontmost_window_context() -> String {
    let script = r#"tell application "System Events"
  set p to first application process whose frontmost is true
  set aname to name of p
  set wtitle to ""
  try
    set wtitle to name of front window of p
  end try
  return aname & " | " & wtitle
end tell"#;
    Command::new("/usr/bin/osascript")
        .args(["-e", script])
        .output()
        .ok()
        .map(|o| {
            String::from_utf8_lossy(&o.stdout)
                .trim_matches(|c| c == ' ' || c == '|' || c == '\n')
                .to_string()
        })
        .unwrap_or_default()
}

pub fn capture_screen() -> Result<PendingAttachment, String> {
    let dir = temp_dir("golem-scr")?;
    let path = dir.join("screen.png");
    let out = Command::new("/usr/sbin/screencapture")
        .args(["-x", "-t", "png", &path.to_string_lossy()])
        .output()
        .map_err(|e| format!("screencapture failed: {e}"))?;
    if !out.status.success() {
        let _ = fs::remove_dir_all(&dir);
        return Err("screen capture failed (check macOS Screen Recording permission)".to_string());
    }
    let _ = Command::new("/usr/bin/sips")
        .args(["-Z", "320", &path.to_string_lossy()])
        .output();
    let bytes = fs::read(&path).map_err(|e| e.to_string())?;
    let _ = fs::remove_dir_all(&dir);
    let caption = frontmost_window_context();
    Ok(PendingAttachment {
        name: "screen-capture.png".to_string(),
        kind: "image".to_string(),
        path: None,
        parts: vec![MediaPart {
            kind: "image".to_string(),
            channel: "vision:screen".to_string(),
            mime: "image/png".to_string(),
            data: B64.encode(bytes),
            caption,
        }],
    })
}

pub fn capture_camera() -> Result<PendingAttachment, String> {
    let dir = temp_dir("golem-cam")?;
    let path = dir.join("camera.png");
    let captured = if let Ok(out) = Command::new("imagesnap")
        .args(["-q", "-w", "0.3", &path.to_string_lossy()])
        .output()
        && out.status.success()
        && path.exists()
    {
        let _ = Command::new("/usr/bin/sips")
            .args(["-Z", "320", &path.to_string_lossy()])
            .output();
        true
    } else if let Ok(ffmpeg) = find_ffmpeg() {
        Command::new(&ffmpeg)
            .args([
                "-y",
                "-f",
                "avfoundation",
                "-framerate",
                "30",
                "-i",
                "0:none",
                "-frames:v",
                "1",
                "-vf",
                "scale=320:-1",
                &path.to_string_lossy(),
            ])
            .output()
            .map(|o| o.status.success() && path.exists())
            .unwrap_or(false)
    } else {
        false
    };
    if !captured {
        let _ = fs::remove_dir_all(&dir);
        return Err("camera capture failed (check macOS Camera permission and ffmpeg)".to_string());
    }
    let bytes = fs::read(&path).map_err(|e| e.to_string())?;
    let _ = fs::remove_dir_all(&dir);
    Ok(PendingAttachment {
        name: "camera-frame.png".to_string(),
        kind: "image".to_string(),
        path: None,
        parts: vec![MediaPart {
            kind: "image".to_string(),
            channel: "vision:camera".to_string(),
            mime: "image/png".to_string(),
            data: B64.encode(bytes),
            caption: String::new(),
        }],
    })
}

pub fn record_mic_wav(seconds: f32) -> Result<PendingAttachment, String> {
    let ffmpeg = find_ffmpeg()?;
    let dir = temp_dir("golem-mic")?;
    let path = dir.join("mic.wav");
    let out = Command::new(&ffmpeg)
        .args([
            "-y",
            "-f",
            "avfoundation",
            "-i",
            ":0",
            "-t",
            &format!("{seconds:.1}"),
            "-ac",
            "1",
            "-ar",
            "16000",
            "-f",
            "wav",
            &path.to_string_lossy(),
        ])
        .output()
        .map_err(|e| format!("mic record failed: {e}"))?;
    if !out.status.success() || !path.exists() {
        let _ = fs::remove_dir_all(&dir);
        return Err("microphone capture failed (check macOS Microphone permission)".to_string());
    }
    let bytes = fs::read(&path).map_err(|e| e.to_string())?;
    let _ = fs::remove_dir_all(&dir);
    Ok(PendingAttachment {
        name: "mic-clip.wav".to_string(),
        kind: "audio".to_string(),
        path: None,
        parts: vec![MediaPart {
            kind: "audio".to_string(),
            channel: "hearing:mic".to_string(),
            mime: "audio/wav".to_string(),
            data: B64.encode(bytes),
            caption: String::new(),
        }],
    })
}

pub fn speak_aloud(text: &str, voice_name: &str) {
    let text = text.trim().to_string();
    if text.is_empty() {
        return;
    }
    let voice = voice_name.trim().to_string();
    std::thread::spawn(move || {
        let mut cmd = Command::new("/usr/bin/say");
        if !voice.is_empty() {
            cmd.args(["-v", &voice]);
        }
        let _ = cmd.arg(&text).output();
    });
}
