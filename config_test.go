package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestExampleConfig(t *testing.T) {
	c, err := loadConfig("config.example.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if c.Limits.QueueSize != 20 || c.Audio.Volume != 60 || !filepath.IsAbs(c.Audio.Directory) || c.MPD.Address != "" || c.Snapcast.Stream != "notifications" {
		t.Fatal("unexpected config defaults")
	}
}
func TestStrictConfig(t *testing.T) {
	for _, text := range []string{"unexpected: true\n", "limits:\n  queue_size: 0\n", "sounds:\n  bad: ../outside.wav\n", "audio:\n  volume: 101\n", "---\n{}\n---\n{}\n", "mqtt:\n  enabled: true\n  broker: http://broker\n"} {
		p := filepath.Join(t.TempDir(), "config.yaml")
		os.WriteFile(p, []byte(text), 0600)
		if _, err := loadConfig(p); err == nil {
			t.Fatalf("invalid config accepted: %s", text)
		}
	}
}

func TestOptionalMPDConfig(t *testing.T) {
	for _, text := range []string{"{}\n", "mpd:\n  address: \"\"\n"} {
		p := filepath.Join(t.TempDir(), "config.yaml")
		os.WriteFile(p, []byte(text), 0600)
		c, err := loadConfig(p)
		if err != nil {
			t.Fatal(err)
		}
		if c.MPD.Address != "" {
			t.Fatal("MPD should be disabled without an address")
		}
	}
	c := defaultConfig()
	c.MPD.Address = "invalid"
	if c.validate() == nil {
		t.Fatal("malformed MPD address accepted")
	}
	c.MPD.Address = "mpd:6600"
	if err := c.validate(); err != nil {
		t.Fatal(err)
	}
}

func TestMQTTOutputTopics(t *testing.T) {
	c := defaultConfig()
	c.MQTT.Enabled = true
	c.MQTT.Broker = "tcp://localhost:1883"
	if a, e := c.mqttTopics(); a != "notifications/availability" || e != "notifications/events" {
		t.Fatalf("unexpected defaults: %s %s", a, e)
	}
	c.MQTT.Topic = "home/audio/play"
	if a, e := c.mqttTopics(); a != "home/audio/availability" || e != "home/audio/events" {
		t.Fatalf("unexpected derived topics: %s %s", a, e)
	}
	c.MQTT.Topic = "home/#"
	if a, e := c.mqttTopics(); a != "snapnotify/snapnotify/availability" || e != "snapnotify/snapnotify/events" {
		t.Fatalf("wildcard fallback: %s %s", a, e)
	}
	for _, topic := range []string{"bad/#", "bad/+", "home/#", "same"} {
		c.MQTT.AvailabilityTopic = topic
		c.MQTT.EventTopic = "same"
		if err := c.validate(); err == nil {
			t.Fatalf("invalid MQTT output topic accepted: %q", topic)
		}
	}
	c.MQTT.AvailabilityTopic = "custom/available"
	c.MQTT.EventTopic = "custom/event"
	if err := c.validate(); err != nil {
		t.Fatal(err)
	}
}

func TestMQTTInputTopicValidation(t *testing.T) {
	c := defaultConfig()
	c.MQTT.Enabled = true
	c.MQTT.Broker = "tcp://localhost:1883"
	for _, topic := range []string{"", "home/#/play", "home/play+", "home/#x", "home/\x00", string([]byte{0xff})} {
		c.MQTT.Topic = topic
		if err := c.validate(); err == nil {
			t.Fatalf("invalid MQTT topic accepted: %q", topic)
		}
	}
	for _, topic := range []string{"home/+/play", "home/#", "#", "notifications/play"} {
		c.MQTT.Topic = topic
		if err := c.validate(); err != nil {
			t.Fatalf("valid MQTT topic rejected: %q: %v", topic, err)
		}
	}
	c.MQTT.ClientID = "bad\x00id"
	if c.validate() == nil {
		t.Fatal("invalid MQTT client ID accepted")
	}
}
