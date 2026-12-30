# Validation of R5

Baseline: R4. Tested locally on Linux amd64 with Go 1.27.5.

- `go vet ./...`, `go test -race -count=1 -cover ./...`: passed (63 top-level tests, 82.2% statement coverage).
- CGO-free builds for Linux amd64 and arm64: passed. Native amd64 version command passed.
- No changes to Go source or module dependencies.
- JavaScript syntax check and expanded JSDOM UI smoke test passed, including a failed configuration request followed by recovery, offline/reconnect handling, stale status after cancellation, searching and filtering, pending trigger protection during re-rendering, and sound refresh failure/recovery.
- Playwright/Chromium browser smoke test with mocked API responses passed at 1200, 390 and 320 px viewport widths, including light/dark themes, no horizontal overflow, filters, options, tabs and queue/playback controls. Visually inspected responsive screenshots with long sound names and failed history entries.
- No frontend runtime dependencies or build step added. JSDOM and Playwright are development-only optional test tools.

Not exercised: actual Snapcast/MPD clients and audible playback, real MQTT broker, native arm64 execution, Docker runtime and GitHub Actions/publishing. Browser tests use an API fixture, not an actual playback server.

## Previous validation (R4)

# Validation of R4

Baseline: R3. Tested locally on Linux amd64 with Go 1.27.5.

- Formatting, `go vet ./...`, `go test -race -count=1 -cover ./...`: passed (63 top-level tests, 82.2% statement coverage).
- Regression tests cover per-job volume including zero, restoration and subsequent queue playback after cancellation, cancellation during stream switching, expiration before and during session startup, and HTTP option validation and queue clearing.
- MQTT protocol peer tests cover subscriptions, retained availability and Last Will configuration, graceful offline publication, live plain and JSON triggers, rejected invalid and retained triggers, and correlated lifecycle events.
- Selected cancellation, expiration, volume and event regression tests repeated five times with the race detector: passed.
- `go mod tidy`: no changes to go.mod or go.sum.
- CGO-free builds for Linux amd64 and arm64: passed. Native amd64 version command passed.
- `node --check web/app.js` and JSDOM UI smoke test: passed (including all trigger types, playback options, cancel and clear actions).

Not exercised: actual Snapcast/MPD clients and audible playback, real MQTT broker and ACLs, browser visual checks, native arm64 execution, Docker runtime and GitHub Actions/publishing.

## Previous validation (R3)

# Validation of R3

Baseline: R1/R2. Tested locally on Linux amd64 with Go 1.27.5.

- Formatting, `go vet ./...`, `go test -race -count=1 -cover ./...`: passed (51 top-level tests, 80.7% statement coverage).
- Added tests for byte-identical PCM from direct local and staged inputs, local file/duration limits and cleanup, quantization equivalence, and rejection of malformed oversized WAV chunks.
- Interleaved benchmarks and additional one-second runs for MP3 and resampling: see [PERFORMANCE.md](PERFORMANCE.md).
- `go mod tidy`: no changes to go.mod or go.sum.
- CGO-free builds for Linux amd64 and arm64: passed. Native amd64 version command passed.
- `node --check web/app.js`: passed.

Not exercised: actual Snapcast/MPD, audible playback, Raspberry Pi performance, native arm64 execution, Docker runtime and GHCR publication. Frontend and Compose settings are unchanged.

## Previous validation (R1/R2)

### Validation of R1/R2

Source baseline: `498972c326801bab545b1540a000232bdf13f6cc`.

Validated locally with Go 1.27.5 on Linux amd64:

- `gofmt` formatting and `go vet ./...`: passed.
- `go test -race -count=1 -cover ./...`: passed (80.3% statement coverage, 47 top-level tests).
- Regression tests cover rejected and unacknowledged volume changes, external volume and mute changes during startup, MPD resume after the full Snapcast restoration timeout, concurrent saved imports, independent status/volume access, and cleanup during shutdown.
- Admission and shutdown regression tests repeated 10 times with the race detector: passed.
- `go mod tidy`: no changes to go.mod or go.sum.
- CGO-free Linux builds for amd64 and arm64: passed. The amd64 version command ran successfully.
- Compose YAML parsed successfully; production and development definitions match except image/build.
- `node --check web/app.js`: passed.

Not exercised: actual Snapcast/MPD clients and audible playback, Docker image build/run (Docker is unavailable), native arm64 execution, JSDOM UI smoke test, GitHub Actions and publication. The frontend is unchanged.

## Previous validation (historical)

### Validation of v0.2.0-dev

Validated in the development environment:

- `go vet ./...`
- `go test -race -count=1 -cover ./...`: passed, 76.0% statement coverage.
- MPD optional: absent/empty address disables all MPD connections; configured but unavailable MPD reports a failure before stream switching.
- History clear: removes history/errors, preserves playback/queue and accepts new events; cross-site deletion rejected.
- MPEG-2/2.5 MP3 regression tests at all six low sample rates, mono and stereo.
- MP3, WAV and Ogg Vorbis decoding; mono-to-stereo and 44.1-to-48 kHz conversion; Opus rejection; size/duration limits and temporary-file cleanup.
- Local TCP test peers for MPD and Snapcast: FIFO audio delivery, pause/resume, muted clients, manual changes, runtime volume, partial failures and cancellation.
- MQTT protocol test peer: clean session, QoS 0 subscription, ignored retained trigger and accepted live trigger.
- JSDOM UI smoke test: configured sound, URL, file upload, tabs, volume update, history clearing and escaped filenames. The test is in `scripts/ui-smoke.cjs`; it requires `jsdom` as a test-only dependency, not at runtime.
- `node --check web/app.js`.
- GitHub workflow validation with actionlint v1.7.12.
- Static, CGO-free Linux amd64 and arm64 cross-builds.
- Native amd64 binary: MPEG-2.5 playback against a local Snapcast TCP test peer without any MPD configuration, restored streams/volume, history clearing and SIGTERM shutdown.

Not exercised here:

- Actual Snapserver/MPD installations, real snapclients or audible playback.
- Browser rendering/visual layout: the browser download was unavailable; UI logic was checked using JSDOM.
- Docker image build/run and GHCR publication: this environment has no Docker runtime and no target repository was specified.
- GitHub Actions execution and native execution of the arm64 binary.

See README.md for the first test against your Docker setup.
