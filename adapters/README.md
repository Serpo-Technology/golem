# Adapters

GOLEM's brain runs in the container and only ever moves text. It does not run a
microphone, a camera, or a speaker. Transduction lives out here, in adapters, so
the brain is identical on every machine and the platform-specific pieces are the
only things you swap.

```
  host (these adapters)                      container (the brain)
   mic  -> speech recognizer -\
   cam  -> raw image (see) ----\-- tell / observe / see --> golem run
   files / metrics ------------/                             text & pixels in,
   speaker <- text to speech -\                              reason, text out
   screen / notify <-----------\-- reply / event stream <--
            `------------------ TCP: docker -p 127.0.0.1:7777:7777 ------------'
```

## The wire

The daemon serves newline-delimited JSON over the unix socket and, when
`listen_tcp` is set, over TCP. One request per line, one reply per line. Every
request over TCP must carry the architect's Ed25519 signature (see Signing
below); the local unix socket trusts the operator by locality and needs none.

- Tell it something: `{"cmd":"tell","content":"did the dog chase the cat"}` or
  with a language tag `{"cmd":"tell","content":"kopek ne kovaladi","lang":"tr"}`.
  The reply is `{"ok":true,"say":"..."}`.
- Feed a percept: `{"cmd":"observe","channel":"vision","content":"a brown dog"}`.
- Hear it speak: `{"cmd":"subscribe"}` holds the connection open and streams every
  event as a JSON line. The `"ev":"say"` events carry sentences GOLEM speaks,
  including the ones it says on its own, not only replies to a request.

## Signing

The TCP transport accepts only signed requests, so an open port is a channel for
the architect's own transducers rather than an open door. Make a keypair once,
put the public key in the brain's config, and keep the private key on the host.

```
gtk keygen
# prints the public key (config / GOLEM_ARCHITECT_PUBKEY) and the private key
# put the public key in runtime/config.json as "architect_pubkey", or pass it
# to the container as GOLEM_ARCHITECT_PUBKEY; keep the private key secret
export GOLEM_PRIVATE_KEY='<the printed private key>'   # or GOLEM_PRIVATE_KEY_FILE
```

The adapters sign each request by piping it through `golem sign`, which reads
`GOLEM_PRIVATE_KEY`, so the one signing implementation lives in the binary and an
adapter needs no crypto of its own. Point them at the binary with `GOLEM_BIN` if
it is not on `PATH`.

## Running

Publish the brain's TCP port to host loopback only, then point the adapters at it.

```
# seed the runtime folder once: a config and, if you have one, a brain
cp teaching/always-online.json runtime/config.json
# cp <a snapshot>.db runtime/memory.db

docker run -d --name golem-brain -p 127.0.0.1:7777:7777 \
  -e GOLEM_ARCHITECT_PUBKEY="$(cat architect.pub)" \
  -v "$PWD/runtime:/root/.golem" golem:latest golem run

# the adapters need the private key to sign; keep it out of the container
export GOLEM_PRIVATE_KEY='<the private key from gtk keygen>'

# ears + console: type, or pipe a recognizer in
python3 adapters/golem-listen.py --lang tr

# a voice: speak every say event with the host's text-to-speech
python3 adapters/golem-speak.py

# the host's senses: feed this machine's load, logs, and active window in
python3 adapters/golem-senses.py

# vision (snapshots: image/video/--once, or continuous buffer-only streams)
python3 adapters/golem-vision.py --mode video clip.mp4 --ask "what happened?"
python3 adapters/golem-vision.py --mode screen --fps 0.5 --buffer-mb 8
python3 adapters/golem-vision.py --mode camera --fps 1.0 --buffer-mb 8

# hearing (file snapshot, or continuous PCM stream in bounded RAM ring buffer)
python3 adapters/golem-hear.py --file bell.wav
python3 adapters/golem-hear.py --mic --chunk-sec 2.0 --buffer-mb 4

# automated external peer / teacher (reactive + active multi-backend)
python3 adapters/golem-peer.py --addr 127.0.0.1:7788 --source ai-peer --backend ollama --model llama3.2 --active

# private mobile PWA + multimodal chat server (local loopback for tunnel)
python3 adapters/golem-webchat.py --addr 127.0.0.1:7788 --listen 127.0.0.1:8788

# all-in-one launcher: webchat + active AI peer + host senses + phone HTTPS tunnel
bash adapters/golem-live.sh --caffeinate --tunnel --host-all --backend ollama
```

`golem-listen.py` turns stdin (a keyboard, a speech recognizer, a captioner with
`--observe`) into tells and observations. `golem-speak.py` turns the say stream
into speech with whatever the host speaks through (`say`, `espeak`, `spd-say`,
or `--cmd`). `golem-senses.py` samples this machine's vital signs, system log,
and frontmost window and feeds them as observations, the host senses a
containerized brain cannot reach itself; the readings and bands match the
in-binary senses, so the brain sees the same shapes either way. Write your own
in any language: open the TCP socket, send a line, read a line.

## Multi-party AI + phone workflow (`golem-webchat.py` and `golem-live.sh`)

When running GOLEM continuously with both a conversational AI peer and remote
phone access:

- **`golem-peer.py`** supports `ollama`, `gemini` (`GEMINI_API_KEY` or `gemini`
  CLI), `claude` (`ANTHROPIC_API_KEY` or `claude` CLI), `openai` (`OPENAI_API_KEY`),
  and `cmd` backends. With `--active`, it periodically fetches known concepts
  from the brain and initiates short grounded turns in GOLEM's register, while
  automatically yielding whenever you or another source speak (`--human-yield`).
- **`golem-webchat.py`** serves a token-protected mobile web app (PWA) on
  `127.0.0.1:8788`. On your phone it streams the live three-way conversation
  (You, AI Peer, GOLEM, plus inline Vision/Hearing percept cards), lets you
  capture camera photos (`/api/see`, transcoding HEIC/WebP via `sips`/`ffmpeg`),
  record raw audio clips (`/api/hear`, transcoded to 16kHz mono PCM WAV via
  `ffmpeg`), dictate via browser speech recognition, listen to spoken GOLEM
  replies via TTS, and pause/nudge or reconfigure the AI peer through the
  shared `--control-file`.
- **`golem-live.sh`** builds or finds the host `golem` CLI, verifies `golem-brain`
  reachability, launches `golem-webchat.py`, `golem-peer.py`, continuous host
  camera/mic/speaker/vitals adapters (`--host-all`, plus `--no-speak` if needed),
  bounded rotating logs (`--max-log-mb`, default `4` MB), optional idle-sleep
  prevention (`--caffeinate`), and an optional Cloudflare Tunnel (`--tunnel` or
  `--tunnel-token`). Continuous camera/screen/mic streams run **buffer-only by
  default** (`--buffer-only`, pruned RAM ring buffer + `ephemeral: true` on the
  wire so raw stream frames never pile up on disk while GOLEM's symbolic
  memories persist; pass `--save-media` to retain raw stream blobs up to the
  brain's bounded media cap). Keep `golem-webchat.py` bound to `127.0.0.1` and
  share only the random token stored in `~/.golem/webchat.token` (`0600`). Use
  the **Voice: ON/OFF** or **Stop** buttons in the web UI (or `golem voice off`)
  to silence GOLEM on both your phone and Mac.

## Eyes: showing GOLEM a real image

Perception lives inside the Go engine (`internal/daemon/vision.go` and `internal/daemon/vision_cv.go`), with no external vision captioner. `golem see <imagefile>` sends the raw image bytes to the brain, and the brain measures interpretable visual attributes directly from the pixels: dominant colour, lightness, gross shape, texture, 12-bin HSV histogram, Sobel edge density, circularity/contour class, 4-connected region segmentation, spatial layout, and frame-diff motion. Those classical CV descriptors attach to the perceived moment as `KindFeature` nodes tagged `observed`, and GOLEM renders the percept in its own words and recognizes it by resemblance:

```
golem see redball.png
# I see a round red form. It looks like a round red ball.
```

No outside model describes the picture: the description and descriptors are computed in-process by GOLEM, so what it sees is a percept it can reason over and recognize by resemblance like anything it was shown by hand. The head noun stays generic (a "form") because naming the kind is recognition's job. The raw image is kept content-addressed beside the percept and shown by `golem recall` as a `saw:` line, so every visual memory stays auditable back to the actual picture. Colour words and category boundaries are learned from experience when told right after seeing (`"its colour is crimson"`).

## Talking to GOLEM as a peer source

Any external speaker (a person, an LLM, or any AI of any architecture) converses with GOLEM on the same normal conversation channel via `--source <name>`. GOLEM treats all named peer sources uniformly, weighing each speaker's claims by its stored trust (`RelTrust`) and voicing curiosity or clarification questions onto the `say` stream when pursuing a learning goal.

- Watch the conversation: `golem watch` streams both sides, labelled by who spoke, including GOLEM's own curiosity questions.
- Speak as a named source: `golem tell --source <name> "a zebra is an animal"`. Declaring a source means GOLEM hears it at that source's trust rather than full architect authority.
- Set trust (needs the architect's signature, so `GOLEM_PRIVATE_KEY` is set): `golem trust <name> 0.6`, or by talking (`"trust <name>"`, `"I doubt <name>"`). A newly met source starts low (`0.3`), so its claims enter defeasibly and never overwrite what GOLEM grounded; nightly trust learning raises a source's trust faster when grounded or operator observations corroborate its claims, drops it sharply on contradictions, and caps earned trust below full architect authority (`0.9`).

Register brief for an external teacher (human or AI): GOLEM parses clean declarative statements (`"a X is a Y"`, `"a X is bigger than a Y"`, `"a zebra eats grass"`) and structured multi-clause procedures (`"when X, first A then B, otherwise C"`). Introduce at most one new noun per turn and tie it to words GOLEM already knows (`golem concepts`). Answer its curiosity questions in that register; when it asks `"what is X"`, state what X is with one known category or property.

## Safety

A reachable brain can be told things and, where a habit is graduated, asked to
act, and this config has execution on behind an allowlist and a denylist. Keep
the published port on `127.0.0.1` so only the host reaches it; do not expose it
to a network.
