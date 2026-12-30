package main

import (
	"context"
	"os"
	"path/filepath"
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
