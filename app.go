package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"log/slog"
	"sync"
	"time"
)

type Event struct {
	ID    string    `json:"id"`
	Label string    `json:"label"`
	State string    `json:"state"`
	Error string    `json:"error,omitempty"`
	At    time.Time `json:"at"`
}
type Status struct {
	State     string  `json:"state"`
	Current   *Job    `json:"current"`
	Queue     int     `json:"queue"`
	LastError string  `json:"last_error,omitempty"`
	History   []Event `json:"history"`
	MQTT      string  `json:"mqtt"`
	Volume    int     `json:"volume"`
	CanCancel bool    `json:"can_cancel"`
}

var errNotificationCancelled = errors.New("notification cancelled")

type App struct {
	cfg                Config
	ctx                context.Context
	tempDir            string
	jobs               chan Job
	preparing          chan struct{}
	prepareWG          sync.WaitGroup
	admissionMu        sync.Mutex // Serializes producers without blocking status or playback.
	mu                 sync.Mutex
	status             Status
	closing            bool
	activeCancel       context.CancelCauseFunc
	mqttEvents         chan Event
	mqttAvailabilityMu sync.Mutex
}

func newID() string {
	var b [12]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b[:])
}
func newApp(ctx context.Context, c Config, tempDir string) *App {
	mqttState := "disabled"
	if c.MQTT.Enabled {
		mqttState = "connecting"
	}
	a := &App{cfg: c, ctx: ctx, tempDir: tempDir, jobs: make(chan Job, c.Limits.QueueSize), preparing: make(chan struct{}, 2), mqttEvents: make(chan Event, max(64, c.Limits.QueueSize*3)), status: Status{State: "idle", MQTT: mqttState, Volume: c.Audio.Volume, History: []Event{}}}
	return a
}
func (a *App) notificationVolume() int { a.mu.Lock(); defer a.mu.Unlock(); return a.status.Volume }
func (a *App) changeVolume(volume int) error {
	if volume < 0 || volume > 100 {
		return apiError{400, "volume must be an integer from 0 to 100"}
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closing {
		return apiError{503, "service is stopping"}
	}
	a.status.Volume = volume
	return nil
}
func (a *App) snapshot() Status {
	a.mu.Lock()
	defer a.mu.Unlock()
	s := a.status
	s.Queue = len(a.jobs)
	s.CanCancel = a.activeCancel != nil
	s.History = append([]Event{}, s.History...)
	return s
}
func (a *App) clearHistory() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.status.History = []Event{}
	a.status.LastError = ""
}
func (a *App) state(state string, job *Job) {
	a.mu.Lock()
	a.status.State = state
	a.status.Current = nil
	if job != nil {
		copy := *job
		a.status.Current = &copy
	}
	a.mu.Unlock()
}
func (a *App) event(job Job, state string, err error) {
	e := Event{ID: job.ID, Label: job.Label, State: state, At: time.Now()}
	a.mu.Lock()
	if err != nil {
		e.Error = err.Error()
		a.status.LastError = e.Error
	}
	a.status.History = append([]Event{e}, a.status.History...)
	if len(a.status.History) > 20 {
		a.status.History = a.status.History[:20]
	}
	a.mu.Unlock()
	a.publishEvent(e)
	if err != nil {
		slog.Error("notification failed", "job", job.ID, "label", job.Label, "error", err)
	} else {
		slog.Info("notification finished", "job", job.ID, "label", job.Label, "state", state)
	}
}
func (a *App) enqueue(job Job) error {
	return a.enqueuePrepared(&job)
}

func (a *App) enqueuePrepared(job *Job) error {
	if err := job.validate(); err != nil {
		return err
	}
	a.admissionMu.Lock()
	defer a.admissionMu.Unlock()
	a.mu.Lock()
	stopping := a.closing || a.ctx.Err() != nil
	a.mu.Unlock()
	if stopping {
		return apiError{503, "service is stopping"}
	}
	if len(a.jobs) >= cap(a.jobs) {
		return apiError{429, "notification queue is full"}
	}
	// The slot is reserved: only this producer can send, and the worker
	// can only remove jobs. Shutdown waits for this admission to finish.
	if err := a.saveOriginal(job); err != nil {
		return err
	}
	job.QueuedAt = time.Now()
	a.publishEvent(Event{ID: job.ID, Label: job.Label, State: "queued", At: job.QueuedAt})
	a.jobs <- *job
	return nil
}
func (a *App) acquire() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closing || a.ctx.Err() != nil {
		return apiError{503, "service is stopping"}
	}
	select {
	case a.preparing <- struct{}{}:
		a.prepareWG.Add(1)
		return nil
	default:
		return apiError{503, "two files are already being prepared; retry shortly"}
	}
}
func (a *App) release() { <-a.preparing; a.prepareWG.Done() }

// Publish events without blocking preparation or audio on a slow broker.
func (a *App) publishEvent(e Event) {
	if !a.cfg.MQTT.Enabled {
		return
	}
	select {
	case a.mqttEvents <- e:
	default:
		slog.Warn("MQTT event queue full; event discarded", "job", e.ID, "state", e.State)
	}
}

func (a *App) run(done chan<- struct{}) {
	defer close(done)
	defer a.discardQueue()
	for {
		select {
		case <-a.ctx.Done():
			return
		case job := <-a.jobs:
			if a.ctx.Err() != nil {
				job.cleanup()
				return
			}
			if job.expired(time.Now()) {
				job.cleanup()
				a.event(job, "expired", nil)
				continue
			}
			a.playBatch(job)
		}
	}
}

// Serialize with admissions, including an import currently being saved.
// A job already taken by the worker is handled as current playback.
func (a *App) drainQueue(record bool) int {
	a.admissionMu.Lock()
	defer a.admissionMu.Unlock()
	count := 0
	for {
		select {
		case job := <-a.jobs:
			job.cleanup()
			count++
			if record {
				a.event(job, "cancelled", nil)
			}
		default:
			return count
		}
	}
}

func (a *App) discardQueue() { a.drainQueue(false) }

func (a *App) activate(job Job, cancel context.CancelCauseFunc) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.status.State = "starting"
	a.status.Current = &job
	a.activeCancel = cancel
}

func (a *App) markPlaying(ctx context.Context) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	a.status.State = "playing"
	return nil
}

func (a *App) deactivate() {
	a.mu.Lock()
	a.activeCancel = nil
	a.mu.Unlock()
}

func (a *App) cancelPlayback(id string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.activeCancel == nil || a.status.Current == nil ||
		(id != "" && a.status.Current.ID != id) {
		return apiError{409, "no matching active notification"}
	}
	a.activeCancel(errNotificationCancelled)
	a.activeCancel = nil
	a.status.State = "cancelling"
	return nil
}

func (a *App) playBatch(job Job) {
	ctx, cancel := context.WithCancelCause(a.ctx)
	defer cancel(nil)
	a.activate(job, cancel)
	s, err := a.begin(ctx, job.effectiveVolume(a.notificationVolume()))
	terminal := ""
	defer func() {
		a.deactivate()
		a.state("restoring", &job)
		job.cleanup()
		restoreErr := s.restore()
		if errors.Is(context.Cause(ctx), errNotificationCancelled) {
			terminal, err = "cancelled", nil
		}
		err = errors.Join(err, restoreErr)
		a.finishJob(job, terminal, err)
		a.state("idle", nil)
	}()
	if err != nil {
		return
	}

	for {
		if job.expired(time.Now()) {
			terminal = "expired"
			// A previous job's last samples may still be buffered.
			a.deactivate()
			a.state("restoring", &job)
			err = s.silence(ctx, a.cfg.drainTime())
			return
		}
		err = s.updateVolume(ctx, job.effectiveVolume(a.notificationVolume()))
		if err != nil {
			return
		}
		if job.expired(time.Now()) {
			terminal = "expired"
			// A previous job's last samples may still be buffered.
			a.deactivate()
			a.state("restoring", &job)
			err = s.silence(ctx, a.cfg.drainTime())
			return
		}
		if err = a.markPlaying(ctx); err != nil {
			return
		}
		a.publishEvent(Event{ID: job.ID, Label: job.Label, State: "started", At: time.Now()})
		err = s.play(ctx, job)
		// Once deactivated, cancellation cannot affect a completed job.
		a.deactivate()
		if err == nil {
			err = ctx.Err()
		}
		if err != nil {
			return
		}
		// Skip expired queue entries before moving to the next active job.
	nextJob:
		for {
			select {
			case next := <-a.jobs:
				if next.expired(time.Now()) {
					next.cleanup()
					a.event(next, "expired", nil)
					continue
				}
				job.cleanup()
				a.finishJob(job, "", nil)
				job = next
				a.activate(job, cancel)
				if err = ctx.Err(); err != nil {
					return
				}
				break nextJob
			default:
				a.state("restoring", &job)
				err = s.silence(ctx, a.cfg.drainTime())
				return
			}
		}
	}
}

func (a *App) finishJob(job Job, state string, err error) {
	if err != nil {
		state = "failed"
	} else if state == "" {
		state = "completed"
	}
	a.event(job, state, err)
}
