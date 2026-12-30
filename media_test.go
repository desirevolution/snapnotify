package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func wave(rate, channels, frames int) []byte {
	var b bytes.Buffer
	put := func(v any) {
		if err := binary.Write(&b, binary.LittleEndian, v); err != nil {
			panic(err)
		}
	}
	b.WriteString("RIFF")
	put(uint32(36 + frames*channels*2))
	b.WriteString("WAVEfmt ")
	put(uint32(16))
	put(uint16(1))
	put(uint16(channels))
	put(uint32(rate))
	put(uint32(rate * channels * 2))
	put(uint16(channels * 2))
	put(uint16(16))
	b.WriteString("data")
	put(uint32(frames * channels * 2))
	for i := 0; i < frames; i++ {
		for c := 0; c < channels; c++ {
			put(int16(math.Sin(float64(i)*2*math.Pi*880/float64(rate)) * 10000))
		}
	}
	return b.Bytes()
}

func TestMP3MPEG2And25(t *testing.T) {
	for _, rate := range []int{8000, 11025, 12000, 16000, 22050, 24000} {
		for _, channels := range []int{1, 2} {
			name := fmt.Sprintf("mpeg-%d-%dch.mp3", rate, channels)
			t.Run(name, func(t *testing.T) {
				data, err := os.ReadFile("testdata/" + name)
				if err != nil {
					t.Fatal(err)
				}
				pcm, n, err := decodeBytes(t, data, 1)
				if err != nil {
					t.Fatal(err)
				}
				if n < 6500 || n > 8000 || len(pcm) != int(n)*4 {
					t.Fatalf("unexpected resampled duration: frames=%d", n)
				}
				if bytes.Equal(pcm, make([]byte, len(pcm))) {
					t.Fatal("decoded MPEG audio is silent")
				}
			})
		}
	}
}
func decodeBytes(t *testing.T, data []byte, max int) ([]byte, int64, error) {
	t.Helper()
	p := filepath.Join(t.TempDir(), "audio")
	if err := os.WriteFile(p, data, 0600); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var out bytes.Buffer
	n, err := decodePCM(context.Background(), f, &out, max)
	return out.Bytes(), n, err
}
func TestDecodeFormatsAndResample(t *testing.T) {
	for _, name := range []string{"wav", "mp3", "ogg"} {
		t.Run(name, func(t *testing.T) {
			data := wave(44100, 1, 4410)
			if name != "wav" {
				var err error
				data, err = os.ReadFile("testdata/tone." + name)
				if err != nil {
					t.Fatal(err)
				}
			}
			pcm, n, err := decodeBytes(t, data, 1)
			if err != nil {
				t.Fatal(err)
			}
			if n < 4000 || n > 12000 || len(pcm) != int(n)*4 {
				t.Fatalf("invalid PCM frames=%d bytes=%d", n, len(pcm))
			}
			nonzero := false
			for i := 0; i < len(pcm); i += 4 {
				if !bytes.Equal(pcm[i:i+2], pcm[i+2:i+4]) {
					t.Fatal("mono was not duplicated into stereo")
				}
				if binary.LittleEndian.Uint16(pcm[i:i+2]) != 0 {
					nonzero = true
				}
			}
			if !nonzero {
				t.Fatal("decoded audio is silent")
			}
		})
	}
}
func TestDecodeLimitsAndMalformed(t *testing.T) {
	for _, tc := range []struct {
		name string
		data []byte
	}{{"duration", wave(48000, 2, 48001)}, {"empty", nil}, {"garbage", []byte("not audio")}, {"truncated-wav", wave(48000, 1, 0)[:20]}} {
		t.Run(tc.name, func(t *testing.T) {
			if _, _, err := decodeBytes(t, tc.data, 1); err == nil {
				t.Fatal("expected rejection")
			}
		})
	}
	data, err := os.ReadFile("testdata/unsupported-opus.ogg")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = decodeBytes(t, data, 1); err == nil {
		t.Fatal("Opus must not be accepted as Vorbis")
	}
}
func TestLocalPathAndCleanup(t *testing.T) {
	dir := t.TempDir()
	outside := filepath.Join(t.TempDir(), "secret.wav")
	os.WriteFile(outside, wave(48000, 1, 200), 0600)
	if err := os.Symlink(outside, filepath.Join(dir, "escape.wav")); err != nil {
		t.Fatal(err)
	}
	c := defaultConfig()
	c.Audio.Directory = dir
	c.Sounds = map[string]string{"escape": "escape.wav"}
	a := newApp(context.Background(), c, t.TempDir())
	if _, err := a.local(context.Background(), "escape"); err == nil {
		t.Fatal("symlink escaped audio directory")
	}
	if _, err := a.prepare(context.Background(), bytes.NewReader([]byte("invalid")), "bad"); err == nil {
		t.Fatal("expected decode error")
	}
	entries, _ := os.ReadDir(a.tempDir)
	if len(entries) != 0 {
		t.Fatal("temporary files leaked")
	}
}
func TestFileSizeLimit(t *testing.T) {
	c := defaultConfig()
	c.Limits.MaxFileSizeMB = 1
	a := newApp(context.Background(), c, t.TempDir())
	_, err := a.prepare(context.Background(), io.LimitReader(zeroReader{}, (1<<20)+1), "large")
	if e, ok := err.(apiError); !ok || e.Code != 413 {
		t.Fatalf("want 413, got %v", err)
	}
}

type zeroReader struct{}

func (zeroReader) Read(p []byte) (int, error) { clear(p); return len(p), nil }

func TestDirectLocalDecodeMatchesUpload(t *testing.T) {
	for _, name := range []string{"tone.wav", "tone.mp3", "tone.ogg", "mpeg-8000-1ch.mp3"} {
		t.Run(name, func(t *testing.T) {
			data := wave(48000, 2, 4800)
			if name != "tone.wav" {
				var err error
				data, err = os.ReadFile(filepath.Join("testdata", name))
				if err != nil {
					t.Fatal(err)
				}
			}
			cfg := defaultConfig()
			cfg.Audio.Directory = t.TempDir()
			cfg.Sounds = map[string]string{"tone": name}
			a := newApp(context.Background(), cfg, t.TempDir())
			path := filepath.Join(cfg.Audio.Directory, name)
			if err := os.WriteFile(path, data, 0600); err != nil {
				t.Fatal(err)
			}
			local, err := a.local(context.Background(), "tone")
			if err != nil {
				t.Fatal(err)
			}
			defer local.cleanup()
			// A prepared job owns only its PCM file and must survive source deletion.
			entries, err := os.ReadDir(a.tempDir)
			if err != nil || len(entries) != 1 || !strings.HasPrefix(entries[0].Name(), "pcm-") {
				t.Fatalf("unexpected temporary files: %v, %v", entries, err)
			}
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			upload, err := a.prepare(context.Background(), bytes.NewReader(data), "tone")
			if err != nil {
				t.Fatal(err)
			}
			defer upload.cleanup()
			got, err := os.ReadFile(local.Path)
			if err != nil {
				t.Fatal(err)
			}
			want, err := os.ReadFile(upload.Path)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(got, want) || local.DurationSeconds != upload.DurationSeconds {
				t.Fatal("local and uploaded audio produced different PCM")
			}
		})
	}
}

func TestDirectLocalLimitsAndUpdates(t *testing.T) {
	cfg := defaultConfig()
	cfg.Audio.Directory = t.TempDir()
	cfg.Limits.MaxFileSizeMB = 1
	cfg.Limits.MaxAudioDurationSeconds = 1
	cfg.Sounds = map[string]string{"tone": "tone.wav"}
	a := newApp(context.Background(), cfg, t.TempDir())
	path := filepath.Join(cfg.Audio.Directory, "tone.wav")
	for _, tc := range []struct {
		name string
		data []byte
		code int
	}{
		{"empty", nil, 422},
		{"oversize", make([]byte, (1<<20)+1), 413},
		{"too-long", wave(48000, 2, 48001), 422},
		{"invalid", []byte("not audio"), 422},
		{"valid", wave(48000, 2, 4800), 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := os.WriteFile(path, tc.data, 0600); err != nil {
				t.Fatal(err)
			}
			job, err := a.local(context.Background(), "tone")
			if tc.code == 0 {
				if err != nil || job.DurationSeconds != 0.1 {
					t.Fatalf("updated local sound: %+v, %v", job, err)
				}
				job.cleanup()
			} else if api, ok := err.(apiError); !ok || api.Code != tc.code {
				t.Fatalf("want HTTP %d, got %v", tc.code, err)
			}
			entries, err := os.ReadDir(a.tempDir)
			if err != nil || len(entries) != 0 {
				t.Fatalf("temporary files leaked: %v, %v", entries, err)
			}
		})
	}
}

func TestQuantizePCMMatchesOriginal(t *testing.T) {
	check := func(v float64) {
		t.Helper()
		clamped := math.Max(-1, math.Min(1, v))
		want := int16(math.Round(clamped * 32767))
		if clamped <= -1 {
			want = -32768
		}
		if got := quantizePCM(v); got != want {
			t.Fatalf("sample %g: got %d, want %d", v, got, want)
		}
	}
	for i := -32768; i <= 32767; i++ {
		check(float64(i) / 32768)
		tie := (float64(i) + 0.5) / 32767
		check(tie)
		check(math.Nextafter(tie, math.Inf(1)))
		check(math.Nextafter(tie, math.Inf(-1)))
	}
	for _, v := range []float64{-100, -1.5, -1, 0, 1, 1.5, 100} {
		check(v)
	}
}

func TestWAVChunkBounds(t *testing.T) {
	// A tiny file must not cause a decoder allocation based on this length.
	for _, name := range []string{"fmt ", "JUNK", "data"} {
		t.Run(name, func(t *testing.T) {
			data := wave(48000, 2, 100)
			if name == "data" {
				binary.LittleEndian.PutUint32(data[40:44], 0x7ffffff0)
			} else {
				copy(data[12:16], name)
				binary.LittleEndian.PutUint32(data[16:20], 0x7ffffff0)
			}
			_, _, err := decodeBytes(t, data, 1)
			if err == nil || !strings.Contains(err.Error(), "WAV chunk exceeds file size") {
				t.Fatalf("expected preflight rejection, got %v", err)
			}
		})
	}
	// A normal ancillary chunk (including odd-length padding) is still accepted.
	data := wave(48000, 1, 100)
	chunk := []byte{'J', 'U', 'N', 'K', 3, 0, 0, 0, 1, 2, 3, 0}
	padded := append(append(append([]byte{}, data[:12]...), chunk...), data[12:]...)
	binary.LittleEndian.PutUint32(padded[4:8], uint32(len(padded)-8))
	if _, n, err := decodeBytes(t, padded, 1); err != nil || n != 100 {
		t.Fatalf("valid padded chunk: %d frames, %v", n, err)
	}
}
