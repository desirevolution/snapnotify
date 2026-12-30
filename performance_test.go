package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// Fixtures are either generated test tones or the existing codec fixtures.
// Timings include opening, decoding and cleaning up temporary PCM.
func BenchmarkPrepareLocal(b *testing.B) {
	for _, tc := range []struct {
		name string
		data func() []byte
	}{
		{"WAV48k1s", func() []byte { return wave(48000, 2, 48000) }},
		{"WAV48k10s", func() []byte { return wave(48000, 2, 480000) }},
		{"WAV44k1s", func() []byte { return wave(44100, 1, 44100) }},
		{"MP3", func() []byte { return benchmarkFixture(b, "tone.mp3") }},
		{"OGG", func() []byte { return benchmarkFixture(b, "tone.ogg") }},
	} {
		b.Run(tc.name, func(b *testing.B) {
			data := tc.data()
			cfg := defaultConfig()
			cfg.Audio.Directory = b.TempDir()
			cfg.Sounds = map[string]string{"tone": "audio"}
			if err := os.WriteFile(filepath.Join(cfg.Audio.Directory, "audio"), data, 0600); err != nil {
				b.Fatal(err)
			}
			a := newApp(context.Background(), cfg, b.TempDir())
			b.ReportAllocs()
			b.SetBytes(int64(len(data)))
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				job, err := a.local(context.Background(), "tone")
				if err != nil {
					b.Fatal(err)
				}
				job.cleanup()
			}
		})
	}
}

func benchmarkFixture(b *testing.B, name string) []byte {
	b.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		b.Fatal(err)
	}
	return data
}

func BenchmarkSoundCatalog(b *testing.B) {
	for _, count := range []int{20, 500, 2000} {
		b.Run(fmt.Sprint(count), func(b *testing.B) {
			cfg := defaultConfig()
			cfg.Audio.Directory = b.TempDir()
			for i := 0; i < count; i++ {
				if err := os.WriteFile(filepath.Join(cfg.Audio.Directory, fmt.Sprintf("sound-%d.wav", i)), nil, 0600); err != nil {
					b.Fatal(err)
				}
			}
			a := newApp(context.Background(), cfg, b.TempDir())
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				sounds, err := a.sounds()
				if err != nil || len(sounds) != count {
					b.Fatalf("catalog: %d sounds, error %v", len(sounds), err)
				}
			}
		})
	}
}
