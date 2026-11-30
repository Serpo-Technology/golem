# Golem Toolkit

The Golem Toolkit is the desktop workspace and terminal console for working a GOLEM brain: conversing across text, images, video, and audio, inspecting live senses and reasoning, exploring memory, and configuring trust and language packs over one signed connection.

It ships in two faces over the same wire protocol:

- **`GolemToolkit` (desktop app)** (`src/`): a native Rust + GPUI desktop application with Light, Dark, and System theme support, multimodal chat, native camera/screen/microphone capture, live GPU-rendered memory graph, and organized settings.
- **`gtk` (console CLI)** (`cmd/gtk`): a Go CLI for scripting and terminal inspection over the same signed connection.

## Generating the keypair

The brain authenticates the architect by an Ed25519 signature. You hold the private key; the brain holds only the matching public key. Mint one once with `gtk keygen` or in **Settings -> Connection & Keys**:

```bash
go -C gtk build -o gtk ./cmd/gtk
gtk/gtk keygen
```

Keep the private key secret and out of version control (`*.key` is git-ignored). Register the public key with the brain via `architect_pubkey` or `GOLEM_ARCHITECT_PUBKEY`.

## Running the brain in a container

Publish the brain's TCP port to host loopback only:

```bash
docker run -d --name golem-brain \
  -p 127.0.0.1:7788:7777 \
  -e GOLEM_ARCHITECT_PUBKEY="$(cat architect.pub)" \
  -v "$HOME/.golem/live:/root/.golem" \
  golem:grow golem run
```

## Building and launching the GPUI desktop app

```bash
cd gtk
cargo run --release
```

To build a macOS `.app` bundle at `gtk/build/bin/GolemToolkit.app`:

```bash
bash gtk/scripts/bundle-macos.sh
open gtk/build/bin/GolemToolkit.app
```

Connection and appearance preferences are saved to `~/.golem/gtk.json` so the app reconnects automatically on next launch.

## Workspace sections

- **Chat:** centered conversation view with starter prompts, multimodal attachments (images, video keyframes + audio, audio clips), camera/screen/microphone capture, language switcher (`EN`/`TR`/`LA`), spoken replies, and GOLEM's spontaneous curiosity questions.
- **Senses:** live status of registered built-in, API-poll, and webhook senses; visual perception (image, video, camera, screen) and auditory perception (audio clips and microphone) with measured glass-box descriptors; and manual channel observations.
- **Memory:** cue search with inline edit/mark/delete, searchable concepts catalog, and a native GPU-rendered memory graph with hub inspection and zoom.
- **Mind & Activity:** limbic chemistry meters, cognition and naming-graph health summary, operational decision trail, and real-time event stream.
- **Settings:** organized into Appearance (System / Light / Dark), Connection & Keys, Peers & Trust, Brain & Languages (runtime, voice, consolidation, forgetting, memory-resident language packs), and Advanced Tuning.
