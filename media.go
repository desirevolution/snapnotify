package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/gopxl/beep/v2"
	"github.com/gopxl/beep/v2/vorbis"
	"github.com/gopxl/beep/v2/wav"
)

const sampleRate = 48000
const bytesPerSecond = sampleRate * 4

type Job struct {
	NotificationOptions
	QueuedAt          time.Time `json:"queued_at"`
	ID                string    `json:"id"`
	Label             string    `json:"label"`
	DurationSeconds   float64   `json:"duration_seconds"`
	Path              string    `json:"-"`
	SavedSound        *Sound    `json:"saved_sound,omitempty"`
	originalPath      string
	originalExtension string
}

func (j Job) cleanup() {
	if j.Path != "" {
		os.Remove(j.Path)
	}
	j.discardOriginal()
}

func (j *Job) discardOriginal() {
	if j.originalPath != "" {
		os.Remove(j.originalPath)
		j.originalPath = ""
	}
}

func (a *App) local(ctx context.Context, id string) (Job, error) {
	name, ok := a.cfg.Sounds[id]
	if !ok && a.cfg.Audio.ScanDirectory {
		sounds, err := a.sounds()
		if err != nil {
			return Job{}, err
		}
		for _, sound := range sounds {
			if sound.ID == id {
				name, ok = sound.Filename, true
				break
			}
		}
	}
	if !ok {
		return Job{}, apiError{404, "unknown sound ID"}
	}
	// os.Root also prevents symlink traversal outside the sound directory.
	root, err := os.OpenRoot(a.cfg.Audio.Directory)
	if err != nil {
		return Job{}, err
	}
	defer root.Close()
	// A manually configured FIFO can otherwise block open indefinitely,
	// before the regular-file check and even during service shutdown.
	f, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return Job{}, fmt.Errorf("sound file unavailable: %w", err)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return Job{}, err
	}
	if !info.Mode().IsRegular() {
		return Job{}, apiError{422, "sound must be a regular file"}
	}
	if info.Size() > a.cfg.maxBytes() {
		return Job{}, apiError{413, "file size limit exceeded"}
	}
	if info.Size() == 0 {
		return Job{}, apiError{422, "empty audio file"}
	}
	// Bound reads to the opened file's size. Local files already support
	// seeking, so there is no need to copy the encoded input to /tmp.
	input := audioSection{io.NewSectionReader(f, 0, info.Size())}
	job, err := a.preparePCM(ctx, input, id)
	if err != nil {
		return Job{}, err
	}
	current, err := f.Stat()
	if err != nil || current.Size() != info.Size() || !current.ModTime().Equal(info.ModTime()) {
		job.cleanup()
		return Job{}, apiError{422, "sound file changed during preparation"}
	}
	return job, nil
}

// The caller owns the local file; decoders may close their input.
type audioSection struct{ *io.SectionReader }

func (audioSection) Close() error { return nil }

func (a *App) prepare(ctx context.Context, source io.Reader, label string) (job Job, err error) {
	return a.prepareInput(ctx, source, label, false)
}

func (a *App) prepareInput(ctx context.Context, source io.Reader, label string, keepOriginal bool) (job Job, err error) {
	input, err := os.CreateTemp(a.tempDir, "input-*")
	if err != nil {
		return job, err
	}
	defer func() {
		input.Close()
		if err != nil || !keepOriginal {
			os.Remove(input.Name())
		}
	}()
	n, err := io.Copy(input, io.LimitReader(&contextReader{ctx, source}, a.cfg.maxBytes()+1))
	if err != nil {
		return job, err
	}
	if n > a.cfg.maxBytes() {
		return job, apiError{413, "file size limit exceeded"}
	}
	if n == 0 {
		return job, apiError{422, "empty audio file"}
	}
	if _, err = input.Seek(0, 0); err != nil {
		return job, err
	}
	// Only saved originals need their detected extension. All formats
	// are independently validated by decodePCM.
	var ext string
	if keepOriginal {
		ext, err = audioExtension(input)
		if err != nil {
			return job, apiError{422, err.Error()}
		}
	}
	job, err = a.preparePCM(ctx, input, label)
	if err != nil {
		return job, err
	}
	if keepOriginal {
		job.originalPath = input.Name()
		job.originalExtension = ext
	}
	return job, nil
}

func (a *App) preparePCM(ctx context.Context, input io.ReadSeekCloser, label string) (job Job, err error) {
	output, err := os.CreateTemp(a.tempDir, "pcm-*")
	if err != nil {
		return job, err
	}
	defer func() {
		if err != nil {
			os.Remove(output.Name())
		}
	}()
	frames, decodeErr := decodePCM(ctx, input, output, a.cfg.Limits.MaxAudioDurationSeconds)
	closeErr := output.Close()
	if decodeErr != nil {
		return job, apiError{422, decodeErr.Error()}
	}
	if closeErr != nil {
		return job, closeErr
	}
	return Job{ID: newID(), Label: label, DurationSeconds: float64(frames) / sampleRate, Path: output.Name()}, nil
}

// Detect the format from content, then rewind for the decoder.
func audioExtension(input io.ReadSeeker) (string, error) {
	var header [12]byte
	n, _ := io.ReadFull(input, header[:])
	if _, err := input.Seek(0, 0); err != nil {
		return "", err
	}
	switch {
	case n >= 12 && bytes.Equal(header[:4], []byte("RIFF")) && bytes.Equal(header[8:12], []byte("WAVE")):
		return ".wav", nil
	case n >= 4 && bytes.Equal(header[:4], []byte("OggS")):
		return ".ogg", nil
	case n >= 3 && (bytes.Equal(header[:3], []byte("ID3")) || header[0] == 0xff && header[1]&0xe0 == 0xe0):
		return ".mp3", nil
	default:
		return "", errors.New("unsupported audio: use MP3, PCM-WAV or Ogg Vorbis (not Opus)")
	}
}

// The WAV decoder allocates buffers using declared chunk sizes. Reject
// chunks outside the real input before passing untrusted data to it.
// The audio payload itself is never read by this check.
func validateWAVChunks(ctx context.Context, input io.ReadSeeker) error {
	size, err := input.Seek(0, io.SeekEnd)
	if err != nil {
		return err
	}
	if size < 12 {
		return errors.New("truncated WAV header")
	}
	var header [8]byte
	for offset := int64(12); offset <= size-int64(len(header)); {
		if err := ctx.Err(); err != nil {
			return err
		}
		if _, err := input.Seek(offset, io.SeekStart); err != nil {
			return err
		}
		if _, err := io.ReadFull(input, header[:]); err != nil {
			return err
		}
		length := int64(binary.LittleEndian.Uint32(header[4:]))
		payload := offset + int64(len(header))
		if length > size-payload {
			return errors.New("WAV chunk exceeds file size")
		}
		switch string(header[:4]) {
		case "fmt ":
			if length < 16 || length%2 != 0 {
				return errors.New("invalid WAV format chunk")
			}
			// The decoder reads exactly 40 bytes for WAVEFORMATEXTENSIBLE
			// and does not skip extra bytes. Match its parsing boundaries.
			var kind [2]byte
			if _, err := io.ReadFull(input, kind[:]); err != nil {
				return err
			}
			if binary.LittleEndian.Uint16(kind[:]) == 0xfffe && length != 40 {
				return errors.New("invalid extensible WAV format chunk")
			}
		case "data":
			_, err := input.Seek(0, io.SeekStart)
			return err
		}
		offset = payload + length + length%2
	}
	return errors.New("WAV data chunk missing")
}

// Decode without importing beep/speaker: no Oto, ALSA, CGO or audio device.
func decodePCM(ctx context.Context, input io.ReadSeekCloser, out io.Writer, maxSeconds int) (frames int64, err error) {
	defer func() {
		if v := recover(); v != nil {
			err = errors.New("audio decoder rejected malformed file")
		}
	}()
	ext, err := audioExtension(input)
	if err != nil {
		return 0, err
	}
	var decoder interface {
		beep.Streamer
		Close() error
	}
	var format beep.Format
	switch ext {
	case ".wav":
		if err = validateWAVChunks(ctx, input); err != nil {
			return 0, err
		}
		decoder, format, err = wav.Decode(input)
	case ".ogg":
		decoder, format, err = vorbis.Decode(input)
	case ".mp3":
		decoder, format, err = decodeMP3(ctx, input)
	}
	if err != nil {
		return 0, fmt.Errorf("cannot decode audio: %w", err)
	}
	defer decoder.Close()
	if format.SampleRate < 8000 || format.SampleRate > 192000 {
		return 0, errors.New("sample rate must be 8000..192000 Hz")
	}
	var stream beep.Streamer = decoder
	if format.SampleRate != sampleRate {
		stream = beep.Resample(4, format.SampleRate, sampleRate, decoder)
	}
	samples := make([][2]float64, 2048)
	pcm := make([]byte, len(samples)*4)
	for {
		if err = ctx.Err(); err != nil {
			return frames, err
		}
		n, ok := stream.Stream(samples)
		if frames+int64(n) > int64(maxSeconds)*sampleRate {
			return frames, errors.New("audio duration limit exceeded")
		}
		for i := 0; i < n; i++ {
			for ch := 0; ch < 2; ch++ {
				v := samples[i][ch]
				if math.IsNaN(v) || math.IsInf(v, 0) {
					return frames, errors.New("invalid audio samples")
				}
				value := quantizePCM(v)
				binary.LittleEndian.PutUint16(pcm[i*4+ch*2:], uint16(value))
			}
		}
		if _, err = out.Write(pcm[:n*4]); err != nil {
			return frames, err
		}
		frames += int64(n)
		if !ok {
			break
		}
		if n == 0 {
			return frames, errors.New("decoder produced no audio")
		}
	}
	if err = stream.Err(); err != nil {
		return frames, err
	}
	if frames == 0 {
		return 0, errors.New("audio contains no samples")
	}
	return frames, nil
}

// Finite samples only. Keep the same asymmetric PCM endpoints and
// rounding as the original conversion without two floating-point clamps.
func quantizePCM(v float64) int16 {
	if v <= -1 {
		return -32768
	}
	if v >= 1 {
		return 32767
	}
	return int16(math.Round(v * 32767))
}

type contextReader struct {
	ctx context.Context
	r   io.Reader
}

func (r *contextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.r.Read(p)
}

func audioURL(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil {
		return nil, apiError{400, "expected HTTP/HTTPS URL without embedded credentials"}
	}
	return u, nil
}

func (a *App) fromURL(ctx context.Context, raw string, save bool) (Job, error) {
	u, err := audioURL(raw)
	if err != nil {
		return Job{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, time.Duration(a.cfg.Limits.DownloadTimeoutSeconds)*time.Second)
	defer cancel()
	client := &http.Client{Timeout: time.Duration(a.cfg.Limits.DownloadTimeoutSeconds) * time.Second, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 5 {
			return errors.New("too many redirects")
		}
		_, err := audioURL(req.URL.String())
		return err
	}}
	req, err := http.NewRequestWithContext(ctx, "GET", u.String(), nil)
	if err != nil {
		return Job{}, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return Job{}, apiError{502, "audio download failed or timed out"}
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return Job{}, apiError{502, fmt.Sprintf("audio download returned HTTP %d", resp.StatusCode)}
	}
	if resp.ContentLength > a.cfg.maxBytes() {
		return Job{}, apiError{413, "file size limit exceeded"}
	}
	label := u.Hostname() + "/" + filepath.Base(strings.TrimSuffix(u.Path, "/"))
	job, err := a.prepareInput(ctx, downloadReader{resp.Body}, label, save)
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		job.cleanup()
		return Job{}, apiError{502, "audio download or preparation timed out"}
	}
	return job, err
}

// Preserve upstream read failures as gateway errors; disk errors are still
// handled by the normal preparation/error path.
type downloadReader struct{ io.Reader }

func (r downloadReader) Read(p []byte) (int, error) {
	n, err := r.Reader.Read(p)
	if err != nil && err != io.EOF {
		return n, apiError{502, "audio download interrupted"}
	}
	return n, err
}
