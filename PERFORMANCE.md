# R3 performance measurements

## Method

Linux amd64, Go 1.27.5, AMD EPYC 9V74, one Go CPU per benchmark. Compare the same benchmark source on the R1/R2 baseline and R3 using synthetic WAV test tones and the existing small MP3/Ogg codec fixtures. Preparation includes opening the sound, decoding, writing PCM and deleting its temporary files. Catalog benchmarks enumerate empty files with audio extensions, without decoding.

Three interleaved runs per variant, 300 ms minimum per workload. The table shows medians. These are local preparation and discovery timings on a shared host, excluding HTTP, MQTT, actual Snapcast network traffic, client audio buffering and real playback. Timings vary with scheduling and filesystem performance. Allocated bytes/op measures cumulative Go heap allocations, not peak memory or RSS.

```sh
go test -run '^$' -bench 'Benchmark(PrepareLocal|SoundCatalog)' -benchmem -count=3 -benchtime=300ms -cpu=1
```

## Initial comparison

| Workload | R1/R2 ms/op | R3 ms/op | Time change | Allocated bytes/op | Heap allocs/op |
|---|---:|---:|---:|---:|---:|
| WAV 48 kHz stereo, 1 s | 1.478 | 0.706 | -52.2% | 267,851 → 234,816 | 66 → 58 |
| WAV 48 kHz stereo, 10 s | 16.995 | 9.315 | -45.2% | 1,995,365 → 1,962,330 | 277 → 269 |
| WAV 44.1 kHz mono, 1 s | 11.616 | 12.197 | +5.0% | 180,152 → 147,152 | 133 → 125 |
| MP3 fixture | 2.568 | 3.472 | +35.2% | 215,512 → 182,552 | 49 → 40 |
| Ogg Vorbis fixture | 2.727 | 2.546 | -6.6% | 219,856 → 186,816 | 257 → 246 |
| Catalog, 20 files | 0.082 | 0.038 | -53.7% | 18,049 → 10,433 | 253 → 130 |
| Catalog, 500 files | 1.543 | 0.710 | -54.0% | 463,856 → 271,068 | 5565 → 2558 |
| Catalog, 2,000 files | 11.438 | 3.104 | -72.9% | 1,977,465 → 1,175,838 | 22105 → 10093 |

## Longer follow-up for variable results

MP3 and resampled WAV varied noticeably in the initial comparison. Three further one-second runs, alternating the execution order, gave these medians:

```sh
go test -run '^$' -bench 'BenchmarkPrepareLocal/(MP3|WAV44k1s)$' -benchmem -count=3 -benchtime=1s -cpu=1
```

| Workload | R1/R2 ms/op | R3 ms/op | Time change | Allocated bytes/op | Heap allocs/op |
|---|---:|---:|---:|---:|---:|
| WAV 44.1 kHz mono, 1 s | 13.052 | 10.505 | -19.5% | 180,187 → 147,152 | 133 → 125 |
| MP3 fixture | 1.956 | 2.067 | +5.7% | 215,512 → 182,552 | 49 → 40 |

The longer MP3 runs overlap (baseline 1.918–2.147 ms, R3 1.863–2.129 ms). There is no clear MP3 latency improvement or regression in these measurements. R3 still reduces allocated bytes and eliminates the encoded temporary copy for local MP3 files. Resampling quality and decoder libraries are unchanged.

## Decisions

- Keep the measured directory scan and PCM conversion improvements. PCM clipping and rounding are tested against the previous formula for every signed 16-bit value and around rounding ties.
- Use bounded direct local decoding to avoid writing a second encoded file. Still decode to standalone PCM before admission, so playback does not depend on the source file remaining present. Reject detected size or modification-time changes during preparation. Remote inputs remain staged.
- Check WAV chunk sizes against the real input before decoder allocation. This is a targeted check, not a general-purpose sandbox for audio decoders.
- Keep existing default queue, duration, input size and tmpfs settings. Default conservative temporary-file capacity is about 545 MiB against 768 MiB configured tmpfs. For low-memory systems see README.md for an optional 163 MiB workload profile.
- Do not add a PCM cache. The tested notification preparation times are small compared with the configured 500 ms initial switching/buffer interval; cache invalidation and resident memory would add complexity. Revisit only with measurements from the target hardware.
- Real Snapcast/MPD and Raspberry Pi measurements remain open. No audio transport or playback timing was changed.
