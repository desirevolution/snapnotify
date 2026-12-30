package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func apiApp(t *testing.T) *App {
	t.Helper()
	c := defaultConfig()
	c.Audio.Directory = t.TempDir()
	c.Sounds = map[string]string{"gong": "gong.wav"}
	c.Limits.QueueSize = 1
	c.Limits.MaxFileSizeMB = 1
	if err := os.WriteFile(filepath.Join(c.Audio.Directory, "gong.wav"), wave(48000, 1, 960), 0600); err != nil {
		t.Fatal(err)
	}
	a := newApp(context.Background(), c, t.TempDir())
	t.Cleanup(func() {
		for {
			select {
			case j := <-a.jobs:
				j.cleanup()
			default:
				return
			}
		}
	})
	return a
}

func TestClearHistoryPreservesPlaybackAndQueue(t *testing.T) {
	a := apiApp(t)
	if w := call(a, "POST", "/play/gong", "", ""); w.Code != 202 {
		t.Fatal(w.Body)
	}
	active := Job{ID: "playing", Label: "gong"}
	a.state("playing", &active)
	a.event(Job{ID: "old", Label: "old"}, "failed", errors.New("old failure"))
	w := call(a, "DELETE", "/api/history", "", "")
	if w.Code != 200 {
		t.Fatal(w.Body)
	}
	s := a.snapshot()
	if len(s.History) != 0 || s.LastError != "" || s.Queue != 1 || s.Current.ID != "playing" || s.State != "playing" {
		t.Fatalf("history clear affected playback: %+v", s)
	}
	a.event(Job{ID: "new", Label: "new"}, "completed", nil)
	if a.snapshot().History[0].ID != "new" {
		t.Fatal("new events lost after clear")
	}
	request := httptest.NewRequest("DELETE", "/api/history", nil)
	request.Header.Set("Origin", "https://evil.example")
	rec := httptest.NewRecorder()
	a.handler().ServeHTTP(rec, request)
	if rec.Code != 403 || len(a.snapshot().History) != 1 {
		t.Fatal("cross-site history deletion allowed")
	}
}
func call(a *App, method, path, body, contentType string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	if contentType != "" {
		r.Header.Set("Content-Type", contentType)
	}
	w := httptest.NewRecorder()
	a.handler().ServeHTTP(w, r)
	return w
}
func TestHTTPIDsQueueAndStatus(t *testing.T) {
	a := apiApp(t)
	if w := call(a, "POST", "/play/unknown", "", ""); w.Code != 404 {
		t.Fatalf("unknown ID: %d %s", w.Code, w.Body)
	}
	if w := call(a, "POST", "/play/gong", "", ""); w.Code != 202 {
		t.Fatalf("enqueue: %d %s", w.Code, w.Body)
	}
	if w := call(a, "POST", "/play/gong", "", ""); w.Code != 429 {
		t.Fatalf("queue limit: %d %s", w.Code, w.Body)
	}
	w := call(a, "GET", "/api/status", "", "")
	var status Status
	if err := json.Unmarshal(w.Body.Bytes(), &status); err != nil {
		t.Fatal(err)
	}
	if status.Queue != 1 {
		t.Fatal("missing queued job")
	}
	entries, _ := os.ReadDir(a.tempDir)
	if len(entries) != 1 {
		t.Fatalf("queue rejection leaked files: %d", len(entries))
	}
}
func TestURLDownloadAndRestrictions(t *testing.T) {
	a := apiApp(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write(wave(44100, 1, 441)) }))
	defer server.Close()
	body, _ := json.Marshal(map[string]string{"url": server.URL + "/tone?token=secret"})
	w := call(a, "POST", "/play-url", string(body), "application/json")
	if w.Code != 202 {
		t.Fatalf("URL: %d %s", w.Code, w.Body)
	}
	if strings.Contains(w.Body.String(), "secret") {
		t.Fatal("URL credentials leaked into label")
	}
	for _, body := range []string{`{"url":"file:///etc/passwd"}`, `{"url":"https://user:secret@example.org/a.mp3"}`, `{"url":"ftp://example.org/a"}`, `{"url":"http://a/","extra":true}`, `{} {}`} {
		if w = call(a, "POST", "/play-url", body, "application/json"); w.Code != 400 {
			t.Fatalf("bad URL request: %d %s", w.Code, w.Body)
		}
	}
}
func uploadBody(t *testing.T, files int) (string, string) {
	t.Helper()
	var body bytes.Buffer
	w := multipart.NewWriter(&body)
	for i := 0; i < files; i++ {
		part, err := w.CreateFormFile("file", "tone.wav")
		if err != nil {
			t.Fatal(err)
		}
		part.Write(wave(48000, 1, 100))
	}
	w.Close()
	return body.String(), w.FormDataContentType()
}
func TestUploadAndCleanup(t *testing.T) {
	for _, n := range []int{0, 1, 2} {
		t.Run(string(rune('0'+n)), func(t *testing.T) {
			a := apiApp(t)
			body, ct := uploadBody(t, n)
			w := call(a, "POST", "/play-file", body, ct)
			want := 400
			if n == 1 {
				want = 202
			}
			if w.Code != want {
				t.Fatalf("upload: %d %s", w.Code, w.Body)
			}
			entries, _ := os.ReadDir(a.tempDir)
			wantFiles := 0
			if n == 1 {
				wantFiles = 1
			}
			if len(entries) != wantFiles {
				t.Fatal("upload temporary files leaked")
			}
		})
	}
}
func TestCrossSiteBlockedAndUIEmbedded(t *testing.T) {
	a := apiApp(t)
	for _, header := range []string{"Origin", "Sec-Fetch-Site"} {
		r := httptest.NewRequest("POST", "/play/gong", nil)
		value := "https://evil.example"
		if header == "Sec-Fetch-Site" {
			value = "cross-site"
		}
		r.Header.Set(header, value)
		w := httptest.NewRecorder()
		a.handler().ServeHTTP(w, r)
		if w.Code != 403 {
			t.Fatal("cross-site request accepted")
		}
	}
	for _, path := range []string{"/", "/app.js", "/style.css", "/healthz"} {
		w := call(a, "GET", path, "", "")
		if w.Code != 200 {
			t.Fatalf("missing embedded asset %s", path)
		}
	}
}
func TestPreparationConcurrencyLimit(t *testing.T) {
	a := apiApp(t)
	if a.acquire() != nil || a.acquire() != nil {
		t.Fatal("first two preparation slots unavailable")
	}
	if a.acquire() == nil {
		t.Fatal("unbounded preparation")
	}
	a.release()
	a.release()
}

func TestVolumeAPI(t *testing.T) {
	a := apiApp(t)
	for _, body := range []string{`{}`, `{"volume":null}`, `{"volume":-1}`, `{"volume":101}`, `{"volume":1.5}`, `{"volume":"60"}`} {
		if w := call(a, "PUT", "/api/volume", body, "application/json"); w.Code != 400 {
			t.Fatalf("invalid volume accepted: %s => %d", body, w.Code)
		}
	}
	for _, v := range []string{"0", "83", "100"} {
		w := call(a, "PUT", "/api/volume", `{"volume":`+v+`}`, "application/json")
		if w.Code != 200 {
			t.Fatalf("volume update: %s", w.Body)
		}
		w = call(a, "GET", "/api/volume", "", "")
		var body struct {
			Volume  int `json:"volume"`
			Default int `json:"default_volume"`
		}
		json.Unmarshal(w.Body.Bytes(), &body)
		if body.Default != 60 || a.cfg.Audio.Volume != 60 {
			t.Fatal("runtime update changed config default")
		}
	}
	if a.notificationVolume() != 100 || a.snapshot().Volume != 100 {
		t.Fatal("status missing runtime volume")
	}
}
func TestDownloadErrorsAndRedirects(t *testing.T) {
	for _, handler := range []http.HandlerFunc{
		func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(404) },
		func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Location", "file:///etc/passwd")
			w.WriteHeader(302)
		},
		func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Length", "2000000")
			w.WriteHeader(200)
		},
		func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "not audio") },
	} {
		a := apiApp(t)
		s := httptest.NewServer(handler)
		_, err := a.fromURL(context.Background(), s.URL, false)
		s.Close()
		if err == nil {
			t.Fatal("invalid download accepted")
		}
		entries, _ := os.ReadDir(a.tempDir)
		if len(entries) > 0 {
			t.Fatal("failed download leaked files")
		}
	}
}

func TestNotificationOptionsAcrossHTTPInputs(t *testing.T) {
	a := apiApp(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write(wave(48000, 1, 960))
	}))
	defer server.Close()
	check := func(w *httptest.ResponseRecorder, volume, age int) {
		t.Helper()
		if w.Code != 202 {
			t.Fatalf("trigger failed: %d %s", w.Code, w.Body)
		}
		var reply struct {
			Job Job `json:"job"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &reply); err != nil {
			t.Fatal(err)
		}
		job := <-a.jobs
		defer job.cleanup()
		for _, j := range []Job{reply.Job, job} {
			if j.Volume == nil || *j.Volume != volume || j.MaxAgeMS != age || j.QueuedAt.IsZero() {
				t.Fatalf("options lost: %+v", j)
			}
		}
	}
	check(call(a, "POST", "/play/gong", `{"volume":0,"maxAgeMs":1000}`, "application/json"), 0, 1000)
	check(call(a, "POST", "/play-url", `{"url":"`+server.URL+`","volume":75,"maxAgeMs":2500}`, "application/json"), 75, 2500)
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	writer.WriteField("maxAgeMs", "3000")
	part, _ := writer.CreateFormFile("file", "gong.wav")
	part.Write(wave(48000, 1, 960))
	writer.WriteField("volume", "21")
	writer.Close()
	check(call(a, "POST", "/play-file", body.String(), writer.FormDataContentType()), 21, 3000)
	if a.notificationVolume() != 60 {
		t.Fatal("job options altered runtime volume")
	}
}

func TestInvalidNotificationOptionsDoNotQueue(t *testing.T) {
	a := apiApp(t)
	for _, raw := range []string{
		`null`, `[]`, `{"volume":-1}`, `{"volume":101}`, `{"volume":1.5}`, `{"maxAgeMs":-1}`,
		`{"maxAgeMs":86400001}`, `{"maxAgeMs":"5"}`, `{"other":1}`, `{} {}`,
	} {
		if w := call(a, "POST", "/play/gong", raw, "application/json"); w.Code != 400 {
			t.Fatalf("invalid options accepted: %s (%d)", raw, w.Code)
		}
	}
	for _, values := range [][]string{{"101"}, {"0", "1"}, {"x"}} {
		var body bytes.Buffer
		writer := multipart.NewWriter(&body)
		part, _ := writer.CreateFormFile("file", "gong.wav")
		part.Write(wave(48000, 1, 960))
		for _, v := range values {
			writer.WriteField("volume", v)
		}
		writer.Close()
		if w := call(a, "POST", "/play-file", body.String(), writer.FormDataContentType()); w.Code != 400 {
			t.Fatalf("invalid form accepted: %v (%d)", values, w.Code)
		}
	}
	if entries, _ := os.ReadDir(a.tempDir); len(entries) != 0 || len(a.jobs) != 0 {
		t.Fatal("invalid options leaked files or jobs")
	}
}

func TestClearQueuePreservesActiveJob(t *testing.T) {
	a := apiApp(t)
	ctx, cancel := context.WithCancelCause(context.Background())
	defer cancel(nil)
	active := Job{ID: "playing", Label: "gong"}
	a.activate(active, cancel)
	if w := call(a, "POST", "/play/gong", "", ""); w.Code != 202 {
		t.Fatal(w.Body)
	}
	w := call(a, "DELETE", "/api/queue", "", "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"removed":1`) {
		t.Fatalf("clear: %d %s", w.Code, w.Body)
	}
	s := a.snapshot()
	if s.Queue != 0 || s.Current.ID != active.ID || !s.CanCancel || ctx.Err() != nil ||
		len(s.History) != 1 || s.History[0].State != "cancelled" {
		t.Fatalf("clear affected active playback: %+v", s)
	}
	if entries, _ := os.ReadDir(a.tempDir); len(entries) != 0 {
		t.Fatal("cleared PCM leaked")
	}
	if w := call(a, "DELETE", "/api/queue", "", ""); w.Code != 200 || !strings.Contains(w.Body.String(), `"removed":0`) {
		t.Fatal("empty clear not idempotent")
	}
}

func TestOversizedJSONAndTruncatedMultipartFields(t *testing.T) {
	a := apiApp(t)
	for _, raw := range []string{
		`{"volume":0}` + strings.Repeat(" ", maxTriggerBytes),
		strings.Repeat(" ", maxTriggerBytes+1),
		`{"volume":` + strings.Repeat("0", maxTriggerBytes) + `}`,
	} {
		if w := call(a, "POST", "/play/gong", raw, "application/json"); w.Code != 413 {
			t.Fatalf("oversized JSON: %d %s", w.Code, w.Body)
		}
	}
	for _, field := range []string{"volume", "maxAgeMs"} {
		var body bytes.Buffer
		writer := multipart.NewWriter(&body)
		part, _ := writer.CreateFormFile("file", "gong.wav")
		part.Write(wave(48000, 1, 960))
		writer.WriteField(field, strings.Repeat("0", 17)+"invalid")
		writer.Close()
		if w := call(a, "POST", "/play-file", body.String(), writer.FormDataContentType()); w.Code != 400 {
			t.Fatalf("truncated field accepted: %s (%d %s)", field, w.Code, w.Body)
		}
		// Remove the final multipart boundary so the input ends unexpectedly.
		if w := call(a, "POST", "/play-file", body.String()[:body.Len()-len(writer.Boundary())-8], writer.FormDataContentType()); w.Code != 400 {
			t.Fatalf("truncated multipart: %d %s", w.Code, w.Body)
		}
	}
	if entries, _ := os.ReadDir(a.tempDir); len(entries) != 0 || len(a.jobs) != 0 {
		t.Fatal("invalid options left temporary files or jobs")
	}
}

func TestInterruptedDownloadReturnsGatewayError(t *testing.T) {
	a := apiApp(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "2000")
		w.Write(wave(48000, 1, 100))
	}))
	defer server.Close()
	w := call(a, "POST", "/play-url", fmt.Sprintf(`{"url":%q}`, server.URL), "application/json")
	if w.Code != 502 {
		t.Fatalf("truncated upstream download: %d %s", w.Code, w.Body)
	}
	if entries, _ := os.ReadDir(a.tempDir); len(entries) != 0 || len(a.jobs) != 0 {
		t.Fatal("interrupted download leaked temporary files or jobs")
	}
}
