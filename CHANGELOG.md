# Changelog

## R6 (release candidate)

- Repair native release packaging after the Compose rename and include the project license. Stage archives, validate version strings, checksum only the current release, and verify archive contents plus native service startup and SIGTERM cleanup in CI.
- Preserve HTTP 413 for oversized JSON, reject truncated multipart options and incomplete uploads, and report interrupted upstream downloads as gateway errors.
- Reject mapped non-regular audio files without a blocking FIFO open. Bound deduplication reads to same-size candidates and cancel save copies on shutdown.
- Validate MQTT topic filters before connecting, register shutdown signals before starting workers, and give MQTT disconnect a short graceful timeout.
- No new runtime dependencies, configuration migration or feature expansion. Real Snapcast, MQTT and Docker acceptance tests remain necessary.

## R5 (unreleased)

- Reorganize the responsive dashboard around playback, queue capacity, default volume, sound triggers, and recent notifications.
- Add local sound search and source filtering, manual refresh, playback option summary/reset, and history filters.
- Make polling recover from unavailable settings and network failures, prevent duplicate in-flight triggers after list updates, and avoid applying stale status after mutations.
- Add browser layout and UI regression tests. No backend API or runtime dependency changes.

## R4 (unreleased)

- Add optional per-notification volume and queue expiration to HTTP and MQTT triggers, preserving plain sound IDs and the runtime global volume.
- Publish retained MQTT availability with a Last Will, plus best-effort JSON lifecycle events.
- Add HTTP and Web UI controls to cancel active playback and clear waiting notifications. Restore playback state and continue the queue after cancellation.
- Add targeted cancellation using a job ID, cancelled/expired history states, and regression tests for options, batching, cancellation, expiration and MQTT.

## R3 (unreleased)

- Decode local audio directly from the bounded source file, without staging encoded copies.
- Reduce directory discovery filesystem calls and normalize each filename once per scan.
- Reduce PCM conversion work while preserving identical rounding and clipping.
- Reject WAV chunk sizes outside the input before invoking the decoder.
- Add reproducible preparation and catalog benchmarks and memory sizing guidance. Keep the existing default limits and avoid a PCM cache.

## R1/R2 (unreleased)

- Restore notification volumes after failed or unacknowledged volume changes, preserving detectable manual adjustments.
- Refresh participant status before increasing notification volume and reserve a separate timeout for MPD recovery.
- Keep status and playback responsive during saved imports, with queue admission serialized and drained on shutdown.
- Centralize batch restoration and temporary-file cleanup, extract multipart parsing, and hash saved audio while copying.
- Use `compose.yaml` for the published image and keep `compose.dev.yml` for local builds. Remove the obsolete Compose file.

## v0.3.2-dev

- Inherit Docker's target architecture when cross-building images.
- Smoke-test the built image on both amd64 and arm64 before publishing.

## v0.3.1-dev

- Choose import persistence per request with `save`, defaulting to false.
- Add unchecked save checkboxes to the URL and upload forms.
- Remove global import save options.

## v0.3.0-dev

- Discover local sound files automatically and derive IDs from filenames.
- Add `GET /api/ids`; include discovered files in the UI, HTTP and MQTT lookups.
- Optionally save validated uploads and URL downloads as reusable local sounds.
- Keep manual mappings unchanged; handle ID conflicts and duplicate imports without overwriting files.
- Refresh the UI sound library automatically and show saved IDs after importing.

## v0.2.1-dev

- Use English throughout the UI and documentation.
- Simplify setup instructions and remove environment-specific notes.
- Use the published GHCR image in `compose.yml`; move local builds to `compose.dev.yml`.

## v0.2.0-dev

- Remove the PCM cache and preload options.
- Remove promotional UI text.
- Add history clearing through the UI and HTTP API.
- Make MPD optional when no address is configured.
- Rename the example notification stream to `notifications`.

## v0.1.1-dev

- Add a local PCM cache, later removed in v0.2.0-dev.
- Support MPEG-2.5 MP3 through a new pure-Go decoder.
- Reject missing configuration bind mounts instead of creating directories.
