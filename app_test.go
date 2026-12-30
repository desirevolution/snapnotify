package main

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func TestAdmissionDoesNotBlockStatus(t *testing.T) {
	a := apiApp(t)
	a.admissionMu.Lock()
	defer a.admissionMu.Unlock()
	done := make(chan error, 1)
	go func() {
		a.snapshot()
		if err := a.changeVolume(35); err != nil {
			done <- err
			return
		}
		done <- a.acquire()
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
		a.release()
	case <-time.After(time.Second):
		t.Fatal("admission blocked status or volume")
	}
}

func TestShutdownDrainsInFlightAdmission(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a := newApp(ctx, defaultConfig(), t.TempDir())
	path := filepath.Join(a.tempDir, "pcm")
	if err := os.WriteFile(path, []byte{1, 2, 3, 4}, 0600); err != nil {
		t.Fatal(err)
	}
	// Model an already reserved queue slot while the import is saving.
	a.admissionMu.Lock()
	done := make(chan struct{})
	cancel()
	go a.run(done)
	select {
	case <-done:
		a.admissionMu.Unlock()
		t.Fatal("worker exited before admission completed")
	case <-time.After(30 * time.Millisecond):
	}
	a.jobs <- Job{Path: path}
	a.admissionMu.Unlock()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("worker did not finish")
	}
	if len(a.jobs) != 0 {
		t.Fatal("queued job leaked")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("temporary PCM leaked: %v", err)
	}
	if err := a.enqueue(Job{}); err == nil {
		t.Fatal("accepted after shutdown")
	}
}

func testPCMJob(t *testing.T, a *App, id string, duration time.Duration) Job {
	t.Helper()
	path := filepath.Join(a.tempDir, id+".pcm")
	data := make([]byte, int(int64(duration)*bytesPerSecond/int64(time.Second)))
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	return Job{ID: id, Label: id, Path: path}
}

func waitStatus(t *testing.T, a *App, check func(Status) bool) Status {
	t.Helper()
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		s := a.snapshot()
		if check(s) {
			return s
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("status timed out: %+v", a.snapshot())
	return Status{}
}

func TestPerJobVolumeInBatch(t *testing.T) {
	r, a := rig(t)
	ctx, cancel := context.WithCancel(context.Background())
	a.ctx = ctx
	defer cancel()
	first := testPCMJob(t, a, "quiet", 20*time.Millisecond)
	zero := 0
	first.Volume = &zero
	second := testPCMJob(t, a, "normal", 20*time.Millisecond)
	if err := a.enqueue(first); err != nil {
		t.Fatal(err)
	}
	if err := a.enqueue(second); err != nil {
		t.Fatal(err)
	}
	a.changeVolume(73)
	done := make(chan struct{})
	go a.run(done)
	waitStatus(t, a, func(s Status) bool { return len(s.History) == 2 && s.State == "idle" })
	cancel()
	<-done
	r.mu.Lock()
	defer r.mu.Unlock()
	if !reflect.DeepEqual(r.volumeCalls, []int{0, 73, 25}) {
		t.Fatalf("volume changes: %v", r.volumeCalls)
	}
	if r.pauseCalls != 1 || r.resumeCalls != 1 || a.notificationVolume() != 73 {
		t.Fatal("job override altered global volume or batching")
	}
}

func TestCancelPlaybackRestoresAndContinues(t *testing.T) {
	r, a := rig(t)
	ctx, cancel := context.WithCancel(context.Background())
	a.ctx = ctx
	defer cancel()
	first := testPCMJob(t, a, "first", 2*time.Second)
	second := testPCMJob(t, a, "second", 20*time.Millisecond)
	for _, job := range []Job{first, second} {
		if err := a.enqueue(job); err != nil {
			t.Fatal(err)
		}
	}
	done := make(chan struct{})
	go a.run(done)
	waitStatus(t, a, func(s Status) bool { return s.CanCancel && s.State == "playing" && s.Current.ID == first.ID })
	if w := call(a, "POST", "/api/playback/cancel", `{"id":"stale"}`, "application/json"); w.Code != 409 {
		t.Fatalf("stale cancel: %d", w.Code)
	}
	if w := call(a, "POST", "/api/playback/cancel", `{"id":"first"}`, "application/json"); w.Code != 202 {
		t.Fatalf("cancel: %d %s", w.Code, w.Body)
	}
	s := waitStatus(t, a, func(s Status) bool { return len(s.History) == 2 && s.State == "idle" })
	cancel()
	<-done
	if s.History[0].ID != "second" || s.History[0].State != "completed" ||
		s.History[1].ID != "first" || s.History[1].State != "cancelled" || s.LastError != "" {
		t.Fatalf("wrong history: %+v", s)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.pauseCalls != 2 || r.resumeCalls != 2 || r.mpdState != "play" ||
		r.status.Server.Groups[0].StreamID != "Mixed" || r.status.Server.Groups[0].Clients[0].Config.Volume.Percent != 25 {
		t.Fatal("state was not restored after cancelling")
	}
	if entries, _ := os.ReadDir(a.tempDir); len(entries) != 0 {
		t.Fatal("PCM leaked after cancellation")
	}
}

func TestExpiredNotificationDoesNotStartSession(t *testing.T) {
	r, a := rig(t)
	ctx, cancel := context.WithCancel(context.Background())
	a.ctx = ctx
	defer cancel()
	job := testPCMJob(t, a, "expired", 20*time.Millisecond)
	job.MaxAgeMS = 1
	// Directly seed an already expired accepted job; no timing assumptions.
	job.QueuedAt = time.Now().Add(-time.Second)
	a.jobs <- job
	done := make(chan struct{})
	go a.run(done)
	s := waitStatus(t, a, func(s Status) bool { return len(s.History) == 1 })
	cancel()
	<-done
	if s.History[0].State != "expired" || s.LastError != "" {
		t.Fatalf("expired state: %+v", s)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.pauseCalls != 0 || r.streamCalls != 0 {
		t.Fatal("expired job started a session")
	}
	if _, err := os.Stat(job.Path); !os.IsNotExist(err) {
		t.Fatal("expired PCM leaked")
	}
}

func TestMQTTEventsFollowPlaybackLifecycle(t *testing.T) {
	_, a := rig(t)
	a.cfg.MQTT.Enabled = true // Capture the same bounded outbound events without a broker.
	ctx, cancel := context.WithCancel(context.Background())
	a.ctx = ctx
	defer cancel()
	job := testPCMJob(t, a, "event", 20*time.Millisecond)
	if err := a.enqueue(job); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go a.run(done)
	for _, want := range []string{"queued", "started", "completed"} {
		select {
		case e := <-a.mqttEvents:
			if e.ID != job.ID || e.State != want {
				t.Fatalf("want %s, got %+v", want, e)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("event missing")
		}
	}
	cancel()
	<-done
}

func TestQueuedExpirationDuringBatch(t *testing.T) {
	r, a := rig(t)
	ctx, cancel := context.WithCancel(context.Background())
	a.ctx = ctx
	defer cancel()
	first := testPCMJob(t, a, "first", 120*time.Millisecond)
	expired := testPCMJob(t, a, "expired", 20*time.Millisecond)
	expired.MaxAgeMS = 30
	last := testPCMJob(t, a, "last", 20*time.Millisecond)
	for _, job := range []Job{first, expired, last} {
		if err := a.enqueue(job); err != nil {
			t.Fatal(err)
		}
	}
	done := make(chan struct{})
	go a.run(done)
	s := waitStatus(t, a, func(s Status) bool { return len(s.History) == 3 && s.State == "idle" })
	cancel()
	<-done
	states := map[string]string{}
	for _, e := range s.History {
		states[e.ID] = e.State
	}
	if states["first"] != "completed" || states["expired"] != "expired" || states["last"] != "completed" {
		t.Fatalf("wrong states: %v", states)
	}
	select {
	case pcm := <-r.audioResult:
		if len(pcm) != int(int64(140*time.Millisecond)*bytesPerSecond/int64(time.Second)) {
			t.Fatalf("expired PCM was played: %d bytes", len(pcm))
		}
	case <-time.After(time.Second):
		t.Fatal("audio result missing")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.pauseCalls != 1 || r.resumeCalls != 1 {
		t.Fatal("expiration broke batching")
	}
}

func TestCancelWhileStartingRestoresPartialSession(t *testing.T) {
	r, a := rig(t)
	a.cfg.Snapcast.SettleMS = 500
	ctx, cancel := context.WithCancel(context.Background())
	a.ctx = ctx
	defer cancel()
	job := testPCMJob(t, a, "starting", 20*time.Millisecond)
	a.enqueue(job)
	done := make(chan struct{})
	go a.run(done)
	deadline := time.Now().Add(2 * time.Second)
	for {
		r.mu.Lock()
		switched := r.status.Server.Groups[0].StreamID == "c1"
		r.mu.Unlock()
		if switched {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("stream switch did not start")
		}
		time.Sleep(time.Millisecond)
	}
	if err := a.cancelPlayback(job.ID); err != nil {
		t.Fatal(err)
	}
	s := waitStatus(t, a, func(s Status) bool { return len(s.History) == 1 && s.State == "idle" })
	cancel()
	<-done
	if s.History[0].State != "cancelled" {
		t.Fatalf("cancel during startup: %+v", s)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.mpdState != "play" || r.status.Server.Groups[0].StreamID != "Mixed" {
		t.Fatal("partially applied session was not restored")
	}
}

func TestExpiresDuringSessionStartup(t *testing.T) {
	r, a := rig(t)
	a.cfg.Snapcast.SettleMS = 100
	a.cfg.MQTT.Enabled = true
	ctx, cancel := context.WithCancel(context.Background())
	a.ctx = ctx
	defer cancel()
	job := testPCMJob(t, a, "expiring", 20*time.Millisecond)
	job.MaxAgeMS = 50
	if err := a.enqueue(job); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go a.run(done)
	s := waitStatus(t, a, func(s Status) bool { return len(s.History) == 1 && s.State == "idle" })
	cancel()
	<-done
	if s.History[0].State != "expired" {
		t.Fatalf("wrong state: %+v", s)
	}
	// The initial drain and expiry may emit silence, but no "started" event.
	for len(a.mqttEvents) > 0 {
		if e := <-a.mqttEvents; e.State == "started" {
			t.Fatal("expired job started")
		}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.mpdState != "play" || r.status.Server.Groups[0].StreamID != "Mixed" {
		t.Fatal("state was not restored after expiry")
	}
}
