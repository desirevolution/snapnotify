package main

import (
	"context"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestMappedFIFOIsRejectedWithoutBlocking(t *testing.T) {
	a := apiApp(t)
	a.cfg.Sounds["pipe"] = "pipe.wav"
	if err := syscall.Mkfifo(filepath.Join(a.cfg.Audio.Directory, "pipe.wav"), 0600); err != nil {
		t.Fatal(err)
	}
	result := make(chan error, 1)
	go func() {
		job, err := a.local(context.Background(), "pipe")
		job.cleanup()
		result <- err
	}()
	select {
	case err := <-result:
		if err == nil {
			t.Fatal("named pipe accepted as local sound")
		}
	case <-time.After(time.Second):
		t.Fatal("named pipe blocked preparation")
	}
}
