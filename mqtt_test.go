package main

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/eclipse/paho.mqtt.golang/packets"
)

func TestParseTrigger(t *testing.T) {
	for _, raw := range []string{"gong", `{"id":"gong","volume":0,"maxAgeMs":1000}`, ` {"id":"gong"} `} {
		tr, err := parseTrigger([]byte(raw))
		if err != nil || tr.ID != "gong" {
			t.Fatalf("valid trigger %s: %+v %v", raw, tr, err)
		}
		if tr.MaxAgeMS == 1000 && (tr.Volume == nil || *tr.Volume != 0) {
			t.Fatal("explicit zero volume was lost")
		}
	}
	for _, raw := range []string{"", "bad/id", `{}`, `{"id":"gong","volume":101}`, `{"id":"gong","volume":1.5}`, `{"id":"gong","maxAgeMs":-1}`, `{"id":"gong","maxAgeMs":86400001}`, `{"id":"gong","unknown":true}`, `{"id":"gong"} {}`} {
		if _, err := parseTrigger([]byte(raw)); err == nil {
			t.Fatalf("accepted invalid MQTT payload %q", raw)
		}
	}
	if _, err := parseTrigger(make([]byte, maxTriggerBytes+1)); err == nil {
		t.Fatal("oversized MQTT payload accepted")
	}
}

func TestMQTTLiveIDAndRetainedIgnored(t *testing.T) {
	a := apiApp(t)
	ctx, cancel := context.WithCancel(context.Background())
	a.ctx = ctx
	defer cancel()
	listener := listenTest(t)
	a.cfg.MQTT.Enabled = true
	a.cfg.MQTT.Broker = "tcp://" + listener.Addr().String()
	availability, events := a.cfg.mqttTopics()
	client := a.startMQTT()
	defer client.Disconnect(0)
	result := make(chan error, 1)
	ready := make(chan struct{})
	sendLive := make(chan struct{})
	sendJSON := make(chan struct{})
	eventResults := make(chan Event, 3)
	go func() {
		result <- func() error {
			conn, err := listener.Accept()
			if err != nil {
				return err
			}
			defer conn.Close()
			conn.SetDeadline(time.Now().Add(10 * time.Second))
			p, err := packets.ReadPacket(conn)
			if err != nil {
				return err
			}
			connect, ok := p.(*packets.ConnectPacket)
			if !ok || !connect.CleanSession || !connect.WillFlag || !connect.WillRetain ||
				connect.WillQos != 1 || connect.WillTopic != availability || string(connect.WillMessage) != "offline" {
				return fmt.Errorf("incorrect MQTT connect/LWT: %+v", connect)
			}
			ack := packets.NewControlPacket(packets.Connack).(*packets.ConnackPacket)
			if err = ack.Write(conn); err != nil {
				return err
			}
			p, err = packets.ReadPacket(conn)
			if err != nil {
				return err
			}
			sub, ok := p.(*packets.SubscribePacket)
			if !ok || len(sub.Topics) != 1 || sub.Topics[0] != a.cfg.MQTT.Topic || sub.Qoss[0] != 0 {
				return fmt.Errorf("expected QoS 0 subscription")
			}
			suback := packets.NewControlPacket(packets.Suback).(*packets.SubackPacket)
			suback.MessageID = sub.MessageID
			suback.ReturnCodes = []byte{0}
			if err := suback.Write(conn); err != nil {
				return err
			}
			readAvailability := func(value string) error {
				p, err := packets.ReadPacket(conn)
				if err != nil {
					return err
				}
				pub, ok := p.(*packets.PublishPacket)
				if !ok || pub.TopicName != availability || pub.Qos != 1 || !pub.Retain || string(pub.Payload) != value {
					return fmt.Errorf("expected retained availability %s, got %+v", value, p)
				}
				ack := packets.NewControlPacket(packets.Puback).(*packets.PubackPacket)
				ack.MessageID = pub.MessageID
				return ack.Write(conn)
			}
			if err := readAvailability("online"); err != nil {
				return err
			}
			publish := func(payload string, retain bool) error {
				p := packets.NewControlPacket(packets.Publish).(*packets.PublishPacket)
				p.Retain = retain
				p.TopicName = a.cfg.MQTT.Topic
				p.Payload = []byte(payload)
				return p.Write(conn)
			}
			readEvent := func(expected string) error {
				p, err := packets.ReadPacket(conn)
				if err != nil {
					return err
				}
				pub, ok := p.(*packets.PublishPacket)
				if !ok || pub.TopicName != events || pub.Qos != 0 || pub.Retain {
					return fmt.Errorf("incorrect event packet: %+v", p)
				}
				var e Event
				if err := json.Unmarshal(pub.Payload, &e); err != nil || e.State != expected || e.ID == "" || e.At.IsZero() {
					return fmt.Errorf("incorrect event: %+v %v", e, err)
				}
				eventResults <- e
				return nil
			}
			if err := publish(`{"id":"gong","volume":99}`, true); err != nil {
				return err
			}
			if err := publish(`{"id":"gong","volume":999}`, false); err != nil {
				return err
			}
			close(ready)
			select {
			case <-sendLive:
			case <-ctx.Done():
				return ctx.Err()
			}
			if err := publish("gong", false); err != nil {
				return err
			}
			if err := readEvent("queued"); err != nil {
				return err
			}
			select {
			case <-sendJSON:
			case <-ctx.Done():
				return ctx.Err()
			}
			if err := publish(`{"id":"gong","volume":0,"maxAgeMs":5000}`, false); err != nil {
				return err
			}
			if err := readEvent("queued"); err != nil {
				return err
			}
			if err := readEvent("completed"); err != nil {
				return err
			}
			return readAvailability("offline")
		}()
	}()
	select {
	case <-ready:
	case err := <-result:
		t.Fatal(err)
	case <-time.After(5 * time.Second):
		t.Fatal("MQTT subscribe timed out")
	}
	select {
	case <-a.jobs:
		t.Fatal("retained or invalid message triggered playback")
	case <-time.After(100 * time.Millisecond):
	}
	receiveJob := func() Job {
		t.Helper()
		select {
		case job := <-a.jobs:
			return job
		case err := <-result:
			t.Fatal(err)
		case <-time.After(3 * time.Second):
			t.Fatal("live message not queued")
		}
		return Job{}
	}
	receiveEvent := func(job Job) {
		t.Helper()
		select {
		case e := <-eventResults:
			if e.ID != job.ID || e.Label != job.Label {
				t.Fatalf("event not correlated with job: %+v / %+v", e, job)
			}
		case err := <-result:
			t.Fatal(err)
		case <-time.After(3 * time.Second):
			t.Fatal("event not published")
		}
	}
	close(sendLive)
	first := receiveJob()
	defer first.cleanup()
	if first.Label != "gong" || first.Volume != nil {
		t.Fatalf("incorrect plain trigger: %+v", first)
	}
	receiveEvent(first)
	close(sendJSON)
	second := receiveJob()
	defer second.cleanup()
	if second.Label != "gong" || second.Volume == nil || *second.Volume != 0 || second.MaxAgeMS != 5000 {
		t.Fatalf("incorrect JSON trigger: %+v", second)
	}
	receiveEvent(second)
	a.event(second, "completed", nil)
	receiveEvent(second)
	cancel()
	a.stopMQTT(client)
	select {
	case err := <-result:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("offline publication timed out")
	}
}
