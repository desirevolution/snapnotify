package main

import (
	"crypto/tls"
	"encoding/json"
	"errors"
	"log/slog"
	"time"

	mqtt "github.com/eclipse/paho.mqtt.golang"
)

func (a *App) setMQTTState(state string) {
	a.mu.Lock()
	a.status.MQTT = state
	a.mu.Unlock()
}

func (a *App) startMQTT() mqtt.Client {
	if !a.cfg.MQTT.Enabled {
		return nil
	}
	availability, events := a.cfg.mqttTopics()
	inbox := make(chan Trigger, a.cfg.Limits.QueueSize)
	opts := mqtt.NewClientOptions().
		AddBroker(a.cfg.MQTT.Broker).
		SetClientID(a.cfg.MQTT.ClientID).
		SetUsername(a.cfg.MQTT.Username).
		SetPassword(a.cfg.MQTT.Password).
		SetCleanSession(true).
		SetResumeSubs(false).
		SetAutoReconnect(true).
		SetConnectRetry(true).
		SetConnectRetryInterval(5*time.Second).
		SetConnectTimeout(5*time.Second).
		SetWriteTimeout(2*time.Second).
		SetTLSConfig(&tls.Config{MinVersion: tls.VersionTLS12}).
		SetWill(availability, "offline", 1, true)
	opts.SetConnectionLostHandler(func(_ mqtt.Client, _ error) {
		a.setMQTTState("disconnected")
		slog.Warn("MQTT disconnected")
	})
	opts.SetOnConnectHandler(func(c mqtt.Client) {
		if a.ctx.Err() != nil {
			return
		}
		t := c.Subscribe(a.cfg.MQTT.Topic, 0, func(_ mqtt.Client, m mqtt.Message) {
			// Ignore our own publications even with a wildcard subscription.
			if m.Retained() || m.Topic() == availability || m.Topic() == events || a.ctx.Err() != nil {
				return
			}
			trigger, err := parseTrigger(m.Payload())
			if err != nil {
				slog.Warn("MQTT message rejected", "error", err)
				return
			}
			select {
			case inbox <- trigger:
			default:
				a.event(Job{ID: newID(), Label: trigger.ID}, "failed", errors.New("MQTT input queue full"))
			}
		})
		if !t.WaitTimeout(5*time.Second) || t.Error() != nil {
			a.setMQTTState("subscription failed")
			slog.Error("MQTT subscription failed")
			return
		}
		if sub, ok := t.(*mqtt.SubscribeToken); ok && sub.Result()[a.cfg.MQTT.Topic] == 0x80 {
			a.setMQTTState("subscription failed")
			return
		}
		// Serialize online/offline publishing so shutdown cannot be followed
		// by a late online announcement from an outstanding connect handler.
		a.mqttAvailabilityMu.Lock()
		defer a.mqttAvailabilityMu.Unlock()
		if a.ctx.Err() != nil {
			return
		}
		t = c.Publish(availability, 1, true, "online")
		if !t.WaitTimeout(2*time.Second) || t.Error() != nil {
			a.setMQTTState("availability failed")
			slog.Warn("MQTT availability publication failed")
			return
		}
		a.setMQTTState("connected")
	})
	c := mqtt.NewClient(opts)
	go func() { c.Connect() }()
	go func() {
		for {
			select {
			case <-a.ctx.Done():
				return
			case trigger := <-inbox:
				if a.ctx.Err() != nil {
					return
				}
				a.prepareMQTT(trigger)
			}
		}
	}()
	go func() {
		for {
			select {
			case <-a.ctx.Done():
				return
			case event := <-a.mqttEvents:
				if a.ctx.Err() != nil {
					return
				}
				if !c.IsConnectionOpen() {
					continue
				}
				payload, err := json.Marshal(event)
				if err != nil {
					continue
				}
				t := c.Publish(events, 0, false, payload)
				if !t.WaitTimeout(2*time.Second) || t.Error() != nil {
					slog.Warn("MQTT event publication failed", "job", event.ID, "state", event.State)
				}
			}
		}
	}()
	return c
}

func (a *App) prepareMQTT(trigger Trigger) {
	if err := a.acquire(); err != nil {
		a.event(Job{ID: newID(), Label: trigger.ID}, "failed", err)
		return
	}
	defer a.release()
	job, err := a.local(a.ctx, trigger.ID)
	if err == nil {
		job.NotificationOptions = trigger.NotificationOptions
		err = a.enqueue(job)
	}
	if err != nil {
		job.cleanup()
		if job.ID == "" {
			job = Job{ID: newID(), Label: trigger.ID}
		}
		a.event(job, "failed", err)
	}
}

func (a *App) stopMQTT(c mqtt.Client) {
	a.mqttAvailabilityMu.Lock()
	defer a.mqttAvailabilityMu.Unlock()
	if c.IsConnectionOpen() {
		availability, _ := a.cfg.mqttTopics()
		t := c.Publish(availability, 1, true, "offline")
		if !t.WaitTimeout(2*time.Second) || t.Error() != nil {
			slog.Warn("MQTT offline publication failed")
		}
	}
	c.Disconnect(0)
}
