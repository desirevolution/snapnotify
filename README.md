# snapnotify

Play audio notifications through Snapcast using a web UI, HTTP or MQTT. Supports local files, URLs and uploads. MPD pause/resume is optional.

- MP3 (MPEG-1/2/2.5 Layer III), PCM WAV and Ogg Vorbis.
- One playback queue for all inputs.
- Temporary notification volume, with previous client volumes and streams restored afterwards.
- Single Go binary with an embedded UI. No FFmpeg or audio device required.

## Web UI

The responsive dashboard shows the current notification, its audio duration and optional volume override, queue occupancy and the default notification volume. Stop the active notification or clear waiting jobs from the playback card. The queue display reports the number of admitted waiting jobs and configured capacity; it does not list individual waiting jobs.

Search local sounds by ID or filename, filter configured mappings and discovered files, or refresh the library manually. URL and upload triggers remain available. Playback options apply to subsequent triggers from this page until reset. The history shows result states and dates and can be filtered by outcome. The dashboard automatically reconnects after a service interruption and disables playback-changing actions while the connection is unavailable.

The UI requires no frontend build step or runtime dependencies. Optional development checks: `node --check web/app.js`, `node scripts/ui-smoke.cjs` (requires jsdom), and `node scripts/ui-browser.cjs` (requires Playwright and Chromium). These test dependencies are not needed to run snapnotify.

## Quick start

1. Copy `config.example.yaml` to `config.yaml` and set the Snapserver addresses.
2. Add a notification source to Snapserver, as shown below.
3. Connect snapnotify and Snapserver to the same Docker network. The Compose files use an existing network named `audio`. Create it if needed and attach Snapserver to it, or set `AUDIO_NETWORK` to your existing network name.
4. Put audio files in `sounds/`; their IDs are discovered from filenames automatically. Add optional aliases in the configuration. URLs and uploads work without local files.
5. Start the published image:

```sh
cp config.example.yaml config.yaml
mkdir -p sounds
# Edit config.yaml before starting.
docker compose pull
docker compose up -d
```

Open [http://localhost:8080](http://localhost:8080). The service has no authentication and is intended for a trusted internal network. The default port binding is localhost only; change it to the host's LAN address or use an internal reverse proxy for remote access.

`compose.yaml` uses `ghcr.io/desirevolution/snapnotify:latest`. To update, repeat the `pull` and `up` commands. Keep your configuration and sound files.

For a local build instead:

```sh
docker compose -f compose.dev.yml up -d --build
```

Both Compose files are standalone alternatives. Do not combine them. Files must be readable by the selected container user (default `65532:65532`). Create `config.yaml` as a file before starting; configuration changes require a restart.

If upgrading an existing checkout, remove the old `compose.yml` file to avoid ambiguity.

### Snapserver

Enable TCP control and add a dedicated audio input in `snapserver.conf`, keeping any existing sources:

```ini
[tcp]
enabled = true
bind_to_address = 0.0.0.0
port = 1705

[stream]
source = tcp://0.0.0.0:4953?name=notifications&codec=flac&sampleformat=48000:16:2
```

Restart Snapserver after editing. Match these settings in snapnotify:

```yaml
snapcast:
  control_address: snapserver:1705
  audio_address: snapserver:4953
  stream: notifications
  buffer_ms: 350
  settle_ms: 150
```

Port `1705` is for control and `4953` receives raw 48 kHz, 16-bit stereo PCM. FLAC is used for Snapserver-to-client transport. These ports only need to be reachable inside the Docker network. Reserve the notification source for one snapnotify instance.

Set `buffer_ms` to Snapserver's configured buffer. `settle_ms` adds time for switching and draining audio. Smaller values reduce delay but can cause clipped audio on some setups.

See `snapserver.stream.conf` for an example combining notifications and an MPD FIFO through a priority stream. Keep normal playback groups on their music/combined stream; snapnotify temporarily switches them to the notification source.

## Configuration

All options and defaults are listed in `config.example.yaml`. Unknown options are rejected.

```yaml
audio:
  directory: ./sounds
  volume: 60
  scan_directory: true

sounds:
  doorbell: doorbell.mp3
  mail: mail.ogg
```

The audio directory is relative to the configuration file. Sound paths are relative to that directory. Each sound ID can be triggered through the UI, HTTP or MQTT.

### Sound discovery

Directory scanning is enabled by default. It discovers `.mp3`, `.wav` and `.ogg` files directly inside `audio.directory`, without a restart. Subdirectories, hidden files and symbolic links are not scanned. Explicit mappings can still reference relative paths in subdirectories.

IDs use the filename without its extension, converted to lowercase. Other characters become underscores, leading/trailing separators are removed, and IDs are limited to 64 characters. For example, `Door Bell.mp3` becomes `door_bell`. Files listed in the manual mapping keep their configured IDs and are not listed a second time.

Manual IDs take priority. Files whose generated IDs collide receive stable filename-based hash suffixes, so no file is silently chosen instead of another. Use an explicit mapping if you need a particular ID. Set `audio.scan_directory: false` to use manual mappings only.

`GET /api/ids` returns all available IDs as a sorted JSON array:

```json
["doorbell", "mail"]
```

`GET /api/sounds` includes filenames and a `source` field (`mapping` or `directory`). The UI refreshes the sound list automatically. File extensions are used for discovery; actual audio is validated when played.

### Saving uploads and URL downloads

Saving is selected independently for each API call or with the **Save to local sounds** checkbox in the UI. It defaults to `false`; there is no global save setting. Saving requires `audio.scan_directory: true`.

For a URL, add a JSON boolean:

```sh
curl -X POST http://localhost:8080/play-url \
  -H 'Content-Type: application/json' \
  -d '{"url":"https://example.org/notification.mp3","save":true}'
```

For an upload, add a multipart field:

```sh
curl -X POST http://localhost:8080/play-file \
  -F 'file=@notification.wav' -F 'save=true'
```

The upload `save` field accepts exactly `true` or `false` and may appear before or after `file`. Omit it or send `false` for temporary playback. The UI checkbox starts unchecked and resets after a successful request.

Validated original audio files are stored in `audio.directory` and become local sounds automatically. The manual mapping is never edited.

Saved filenames contain a readable name and a content-hash suffix, for example `doorbell-a1b2c3d4e5f6.mp3`. The extension comes from the detected audio format. Repeating the same name and content reuses the file; existing files are never overwritten. The `202` response includes `job.saved_sound` with the reusable `id` and `filename`.

Invalid files and requests rejected before queue admission are not saved. After a successful import, the file remains even if playback later fails. Saved files survive restarts and stay until removed manually; a read-only mounted configuration is sufficient because no generated mappings are written there.

The sounds directory must be writable when saving is enabled. Both Compose files mount it read/write. To run as your host user, for example:

```sh
SNAPNOTIFY_UID=$(id -u) SNAPNOTIFY_GID=$(id -g) docker compose up -d
```

Calls without `save: true` remain temporary, independently of any previous request.

Default limits are 20 queued notifications, 20 MiB per file, 120 seconds of audio and a 30-second URL preparation timeout. Files are decoded before entering the queue. Unsupported formats, including Ogg Opus, are rejected.

### Temporary storage

Prepared audio uses 48 kHz, stereo, 16-bit PCM (192,000 bytes per second). Local files are decoded directly from the opened source. URL downloads and uploads are staged in a temporary encoded file; saved originals are still validated before publication. PCM is retained only for accepted or in-progress notifications and removed after playback or failure. No decoded cache is maintained.

For capacity planning, allow for the full queue, one active job and two simultaneous preparations. A conservative temporary-file estimate is:

`(queue_size + 3) × max_audio_duration_seconds × 192000 + 2 × max_file_size_mb × 1048576` bytes.

At the default limits this is about 545 MiB, before decoder heap, filesystem overhead and transient runtime allocations. Both Compose variants cap the temporary filesystem at 768 MiB. This is a capacity limit, and memory is consumed as pages are used. It is not a reservation or a process memory limit.

On memory-constrained hosts a queue of 10, a maximum duration of 60 seconds and a maximum file size of 10 MiB imply about 163 MiB of temporary files at worst. For that profile, a 256 MiB temporary filesystem can be considered. Increase it when raising limits and leave memory for other services. Actual usage usually depends on the shorter, real notification durations.


MPD is disabled unless an address is set:

```yaml
mpd:
  address: mpd:6600
  password: ""
```

With MPD configured, playing music is paused for notifications and resumed afterwards if the expected paused state is unchanged. An unreachable configured MPD produces a playback error. Without MPD configuration, other audio sources continue in the background.

MQTT is also optional:

```yaml
mqtt:
  enabled: true
  broker: tcp://mosquitto:1883
  topic: notifications/play
  client_id: snapnotify
```

Use `ssl://host:8883` for TLS with system CA verification. Set credentials in the configuration or override passwords through `SNAPNOTIFY_MQTT_PASSWORD` and `SNAPNOTIFY_MPD_PASSWORD`.

## Usage

The UI supports configured sounds, direct URLs and single-file uploads. Global volume changes apply to subsequent notifications and reset on restart. The Playback options section can override volume and set a maximum queue wait for each submitted sound. Stop playback restores the current session and continues the queue. Clear queue removes waiting jobs while keeping the current playback running. Successful saved imports appear immediately in the sound list. **Clear** removes recent notifications and the last error without interrupting playback or changing the queue.

### HTTP

```sh
# Play a configured sound.
curl -X POST http://localhost:8080/play/doorbell

# Play with a per-notification volume and maximum age in milliseconds.
curl -X POST http://localhost:8080/play/doorbell \
  -H 'Content-Type: application/json' \
  -d '{"volume":25,"maxAgeMs":10000}'

# Download and play an audio file.
curl -X POST http://localhost:8080/play-url \
  -H 'Content-Type: application/json' \
  -d '{"url":"https://example.org/notification.mp3","volume":40}'

# Upload and play a file.
curl -X POST http://localhost:8080/play-file -F 'file=@notification.wav' -F 'volume=30' -F 'maxAgeMs=10000'

# Stop the current job; optionally send {"id":"job-id"} to avoid stopping a newer job.
curl -X POST http://localhost:8080/api/playback/cancel

# Clear accepted waiting jobs without stopping the current job.
curl -X DELETE http://localhost:8080/api/queue

# Set notification volume for subsequent playback.
curl -X PUT http://localhost:8080/api/volume \
  -H 'Content-Type: application/json' -d '{"volume":65}'
```

Playback requests return `202` once the audio is prepared and queued. Later playback errors appear in the UI, status endpoint and logs. Error responses use `{"error":"message"}`.

The optional `volume` field accepts an integer from 0 to 100. Omit it (or use JSON null) to inherit the current runtime volume when the job starts. It does not change the global volume. The optional `maxAgeMs` field accepts 0 (unlimited, the default) or a positive integer up to 86,400,000 (24 hours). Age starts at queue admission, after preparation and saving, and is checked before starting audio. An expired job produces an `expired` result without emitting notification audio. The response includes the job ID, options and `queued_at` timestamp. Multipart requests use the same field names as text values.

The cancellation endpoint returns `202` when an active job has been asked to stop. If there is no cancellable job or the optional job ID no longer matches, the response is `409`. Cancellation may leave a brief already-buffered audible tail. It restores Snapcast/MPD before the next job starts. A restoration error is recorded as `failed`. Queue clearing returns `200` with `{"status":"cleared","removed":N}`. It removes admitted waiting jobs only. A job already taken by the worker, a preparation still in progress or a trigger arriving later is unaffected. Cleared jobs have a `cancelled` result. Saved originals remain in the sound directory.


| Endpoint | Purpose |
|---|---|
| `GET /api/ids` | All manual and discovered sound IDs |
| `GET /api/sounds` | Sound IDs, filenames and source |
| `GET /api/status` | Playback, queue, current job, can_cancel, MQTT status and recent results |
| `POST /api/playback/cancel` | Stop active playback (optional JSON job ID) |
| `DELETE /api/queue` | Remove waiting notifications |
| `GET /api/volume` | Current and configured default volume |
| `GET /api/config` | Public settings and version |
| `DELETE /api/history` | Clear recent results and the last error |
| `GET /healthz` | Process health; does not check external services |

URLs must point to finite HTTP/HTTPS audio files, without embedded credentials. Internal URLs are allowed. Uploads and downloads are temporary unless that request sets `save` to `true`.

### MQTT

Publish a plain sound ID to the configured topic:

```sh
mosquitto_pub -h localhost -t notifications/play -m doorbell -q 0
```

JSON triggers can specify per-job options:

```sh
mosquitto_pub -h localhost -t notifications/play -m '{"id":"doorbell","volume":75,"maxAgeMs":10000}' -q 0
```

The client uses QoS 0 and a clean session. Retained triggers are ignored and offline triggers are not replayed. JSON triggers accept local sound IDs only; URL and upload playback use HTTP.

When MQTT is enabled it also publishes:

| Default topic | Payload | QoS / retain |
|---|---|---|
| `notifications/availability` | `online` after subscribing, `offline` on graceful shutdown or broker Last Will | 1 / yes |
| `notifications/events` | JSON event with `id`, `label`, `state`, `at` and optional `error` | 0 / no |

Example event:

```json
{"id":"a1b2c3","label":"doorbell","state":"completed","at":"2026-01-01T12:00:00Z"}
```

Event states are `queued`, `started`, `completed`, `failed`, `cancelled` and `expired`. The ID correlates events for one job. Queued and started events are MQTT only; terminal results also appear in HTTP status and the UI history. Event publication is best effort, uses a bounded in-memory queue, and never waits on MQTT from the audio worker. Events can be lost when disconnected or overloaded. Playback cancellation and queue clearing are available through HTTP and the Web UI.

By default, output topics use the play topic's namespace (remove a trailing `/play`), or `snapnotify/<client-id>` for a wildcard play subscription. Set `mqtt.availability_topic` and `mqtt.event_topic` to override them; the topics must be distinct and concrete. Configure broker ACLs to allow subscriptions to the play topic and publication to both output topics (including the Last Will). For multiple instances, use distinct input and output topics and client IDs.

## Playback behavior

Connected, unmuted clients in unmuted groups receive notifications. Previous streams and client volumes are restored at the end of a playback batch; detectable manual changes are preserved. Clients connecting mid-batch are not added.

The queue is kept in memory and follows the order in which preparation completes. There are no retries or priorities. Recent results and temporary volume settings also reset on restart. Graceful shutdown attempts to restore playback settings; a crash or an unavailable server can prevent restoration.

The Compose files provide a 768 MiB temporary filesystem. Increase it if raising file, duration or queue limits: decoded PCM uses about 192 kB per second. Start with a low volume and check playback on your clients, including short sounds and MPD radio streams.

## Native binary

Download the Linux archive for your architecture, extract it and create `config.yaml` from the example:

```sh
./snapnotify -config config.yaml
```

The UI is served by the binary. No separate web server is needed.

## Development and releases

Requires Go 1.27 or newer. No frontend build is needed.

```sh
go vet ./...
go test -race ./...
CGO_ENABLED=0 go build -trimpath -o dist/snapnotify .
./dist/snapnotify -config config.yaml
```

Tests cover decoding, limits, HTTP, MQTT and playback control with local TCP test peers. An optional UI smoke test is in `scripts/ui-smoke.cjs` and requires JSDOM. Dependency licenses are in `THIRD_PARTY_NOTICES.txt`.

To build and test the release archives locally (Linux, Go and Python 3; no Docker required):

```sh
export VERSION=v0.4.0-rc.1
sh scripts/package.sh
sh scripts/check-package.sh
```

The check verifies archive contents and SHA-256 checksums, runs the native binary's version and healthcheck commands, and tests embedded assets, a notification failure against a local test peer, and SIGTERM cleanup. Only the native architecture is executed locally; both Linux amd64 and arm64 archives are built. CI also checks both Docker image platforms.

Before publishing a stable version, test actual Snapcast playback and restoration (including short clips, cancellation and shutdown), optional MPD resume, MQTT live/retained messages and availability with your broker's ACLs, and Docker Compose on the target architecture. Verify the default tmpfs is appropriate for the device and configured limits. A prerelease tag is recommended first so the stable `latest` image remains unchanged.

To publish, create a version such as `v0.4.0-rc.1` under **GitHub → Releases** and select **Publish release**. The workflow builds a Linux amd64/arm64 container image and binary archives with SHA-256 checksums. It pushes the image to GHCR and attaches binaries to the published release. Stable releases update `latest`; prereleases do not. Tag pushes alone do not publish.

The workflow uses `GITHUB_TOKEN`. Enable package publishing and make the GHCR package public for unauthenticated image pulls. Normal CI runs on branch pushes and pull requests without publishing.

## About this project

This project was built with AI assistance. I'm a lazy dev.

## License

[MIT](LICENSE).
