package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"time"
)

const maxNotificationAgeMS = 24 * 60 * 60 * 1000
const maxTriggerBytes = 8192

// Nil volume inherits the runtime notification volume at playback time.
// An age of zero disables expiration.
type NotificationOptions struct {
	Volume   *int `json:"volume,omitempty"`
	MaxAgeMS int  `json:"maxAgeMs,omitempty"`
}

func (o NotificationOptions) validate() error {
	if o.Volume != nil && (*o.Volume < 0 || *o.Volume > 100) {
		return apiError{400, "volume must be an integer from 0 to 100"}
	}
	if o.MaxAgeMS < 0 || o.MaxAgeMS > maxNotificationAgeMS {
		return apiError{400, "maxAgeMs must be an integer from 0 to 86400000"}
	}
	return nil
}

func (o NotificationOptions) effectiveVolume(fallback int) int {
	if o.Volume != nil {
		return *o.Volume
	}
	return fallback
}

func (j Job) expired(now time.Time) bool {
	return j.MaxAgeMS > 0 && !j.QueuedAt.IsZero() &&
		!now.Before(j.QueuedAt.Add(time.Duration(j.MaxAgeMS)*time.Millisecond))
}

type Trigger struct {
	ID string `json:"id"`
	NotificationOptions
}

func parseTrigger(payload []byte) (Trigger, error) {
	var trigger Trigger
	if len(payload) > maxTriggerBytes {
		return trigger, errors.New("MQTT payload too large")
	}
	if validID.Match(payload) {
		trigger.ID = string(payload)
		return trigger, nil
	}
	data := bytes.TrimSpace(payload)
	if len(data) == 0 || data[0] != '{' {
		return trigger, errors.New("expected sound ID or JSON object")
	}
	if err := decodeRequestJSON(bytes.NewReader(data), &trigger, false); err != nil {
		return trigger, err
	}
	if !validID.MatchString(trigger.ID) {
		return trigger, errors.New("invalid sound ID")
	}
	return trigger, trigger.validate()
}

func decodeRequestJSON(r io.Reader, dst any, optional bool) error {
	// All callers bound the input before decoding. Reading it once also
	// preserves MaxBytesReader's explicit error instead of masking it as 400.
	data, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	data = bytes.TrimSpace(data)
	if optional && len(data) == 0 {
		return nil
	}
	if len(data) == 0 || data[0] != '{' {
		return apiError{400, "expected one JSON object"}
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if err := d.Decode(dst); err != nil {
		return apiError{400, "invalid JSON request"}
	}
	if err := d.Decode(new(any)); err != io.EOF {
		return apiError{400, "expected one JSON object"}
	}
	return nil
}
