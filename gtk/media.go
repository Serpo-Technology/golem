package main

import (
	"encoding/base64"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	"golem/wire"
)

// MediaAttachment is one base64-encoded image, video, or audio file sent from
// the GTK frontend in multimodal chat or the Senses panel.
type MediaAttachment struct {
	Data    string `json:"data"`
	Mime    string `json:"mime"`
	Name    string `json:"name,omitempty"`
	Channel string `json:"channel,omitempty"`
	Caption string `json:"caption,omitempty"`
}

// expandMediaAttachments converts frontend attachments into wire.MediaPart
// slices: images pass straight through, WAV audio passes straight through,
// non-WAV audio transcodes to 16kHz mono PCM WAV via ffmpeg, and video files
// unpack into up to 8 resized PNG keyframes plus their 16kHz mono WAV audio
// track so GOLEM perceives both visual motion and sound.
func expandMediaAttachments(atts []MediaAttachment) ([]wire.MediaPart, error) {
	var parts []wire.MediaPart
	for _, att := range atts {
		if strings.TrimSpace(att.Data) == "" {
			continue
		}
		raw, err := base64.StdEncoding.DecodeString(att.Data)
		if err != nil {
			return nil, fmt.Errorf("invalid base64 attachment %q: %w", att.Name, err)
		}
		mimeType := strings.ToLower(strings.TrimSpace(att.Mime))
		switch {
		case strings.HasPrefix(mimeType, "video/"):
			vParts, err := unpackVideoBytes(raw, att.Name)
			if err != nil {
				return nil, err
			}
			parts = append(parts, vParts...)
		case strings.HasPrefix(mimeType, "audio/"):
			wavBytes := raw
			if mimeType != "audio/wav" && mimeType != "audio/x-wav" && mimeType != "audio/wave" {
				wavBytes, err = transcodeToWAV(raw, att.Name)
				if err != nil {
					return nil, err
				}
			}
			ch := att.Channel
			if ch == "" {
				ch = "hearing"
			}
			parts = append(parts, wire.MediaPart{
				Kind:    "audio",
				Channel: ch,
				Mime:    "audio/wav",
				Data:    wavBytes,
			})
		default:
			ch := att.Channel
			if ch == "" {
				ch = "vision"
			}
			if mimeType == "" {
				mimeType = "image/png"
			}
			parts = append(parts, wire.MediaPart{
				Kind:    "image",
				Channel: ch,
				Mime:    mimeType,
				Data:    raw,
				Caption: att.Caption,
			})
		}
	}
	return parts, nil
}

func unpackVideoBytes(raw []byte, name string) ([]wire.MediaPart, error) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		return nil, fmt.Errorf("ffmpeg is required on PATH to comprehend video attachments")
	}
	dir, err := os.MkdirTemp("", "gtk-video-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)

	ext := filepath.Ext(name)
	if ext == "" {
		ext = ".mp4"
	}
	inPath := filepath.Join(dir, "input"+ext)
	if err := os.WriteFile(inPath, raw, 0o600); err != nil {
		return nil, err
	}
	framePattern := filepath.Join(dir, "frame_%03d.png")
	cmd := exec.Command(ffmpeg, "-y", "-i", inPath, "-vf", "fps=0.5,scale=320:-1", "-frames:v", "8", framePattern)
	if out, err := cmd.CombinedOutput(); err != nil {
		return nil, fmt.Errorf("video frame extraction failed: %v (%s)", err, strings.TrimSpace(string(out)))
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".png") {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	var parts []wire.MediaPart
	for _, fn := range names {
		data, err := os.ReadFile(filepath.Join(dir, fn))
		if err != nil || len(data) == 0 {
			continue
		}
		parts = append(parts, wire.MediaPart{
			Kind:    "image",
			Channel: "vision:video",
			Mime:    "image/png",
			Data:    data,
		})
	}
	wavPath := filepath.Join(dir, "audio.wav")
	audCmd := exec.Command(ffmpeg, "-y", "-i", inPath, "-vn", "-ac", "1", "-ar", "16000", "-t", "15", "-f", "wav", wavPath)
	if audCmd.Run() == nil {
		if wavData, err := os.ReadFile(wavPath); err == nil && len(wavData) > 44 {
			parts = append(parts, wire.MediaPart{
				Kind:    "audio",
				Channel: "hearing:video",
				Mime:    "audio/wav",
				Data:    wavData,
			})
		}
	}
	if len(parts) == 0 {
		return nil, fmt.Errorf("no frames or audio found in video")
	}
	return parts, nil
}

func transcodeToWAV(raw []byte, name string) ([]byte, error) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		return nil, fmt.Errorf("ffmpeg is required on PATH to decode non-WAV audio")
	}
	dir, err := os.MkdirTemp("", "gtk-audio-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)

	ext := filepath.Ext(name)
	if ext == "" {
		ext = ".webm"
	}
	inPath := filepath.Join(dir, "input"+ext)
	outPath := filepath.Join(dir, "out.wav")
	if err := os.WriteFile(inPath, raw, 0o600); err != nil {
		return nil, err
	}
	cmd := exec.Command(ffmpeg, "-y", "-i", inPath, "-vn", "-ac", "1", "-ar", "16000", "-t", "20", "-f", "wav", outPath)
	if out, err := cmd.CombinedOutput(); err != nil {
		return nil, fmt.Errorf("audio transcode failed: %v (%s)", err, strings.TrimSpace(string(out)))
	}
	return os.ReadFile(outPath)
}
