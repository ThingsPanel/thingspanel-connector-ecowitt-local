package main

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	mqtt "github.com/eclipse/paho.mqtt.golang"
	sdk "github.com/thingspanel/device-connector-sdk-go"
)

func TestSharedGatewayRateLimitAcrossDiscoveryAndBindings(t *testing.T) {
	t.Setenv("ECOWITT_ALLOWED_IPS", "127.0.0.1")
	var hits atomic.Int32
	var unavailable atomic.Bool
	channels := make([]channelReading, 8)
	for i := range channels {
		channels[i] = channelReading{Channel: fmt.Sprint(i + 1), Temp: "22", Unit: "C", Humidity: "45%"}
	}
	body, _ := json.Marshal(liveResponse{Common: []weatherReading{{ID: "0x02", Val: "20", Unit: "C"}}, Channels: channels})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if unavailable.Load() {
			w.WriteHeader(503)
			return
		}
		w.Write(body)
	}))
	defer srv.Close()
	h := newHandler(sdk.ConnectorInfo{})
	clock := time.Now()
	h.snapshots.now = func() time.Time { return clock }
	cfg := map[string]any{"base_url": srv.URL, "station_id": "station"}
	voucher, _ := json.Marshal(cfg)
	r, e := h.ListDevices(context.Background(), sdk.DeviceListRequest{Voucher: string(voucher)})
	if e != nil || r.Total != 9 {
		t.Fatal(r, e)
	}
	d, e := newServiceClient(cfg)
	if e != nil {
		t.Fatal(e)
	}
	sample, e := h.snapshots.devices(context.Background(), d)
	if e != nil || len(sample) != 9 {
		t.Fatal(sample, e)
	}
	observed := sample[0].UpdatedAt
	// Nine concurrent requests from the same binding set and concurrent
	// discovery share one upstream GET and preserve the original observation.
	var wg sync.WaitGroup
	for _, sensor := range sample {
		wg.Add(1)
		go func(id string) {
			defer wg.Done()
			client, err := newServiceClient(cfg)
			if err != nil {
				t.Error(err)
				return
			}
			items, err := h.snapshots.devices(context.Background(), client)
			if err != nil {
				t.Error(err)
				return
			}
			for _, v := range items {
				if v.ID == id && !v.UpdatedAt.Equal(observed) {
					t.Error("observation changed")
				}
			}
		}(sensor.ID)
	}
	wg.Wait()
	sample[0].Value["outdoor_temperature_c"] = 999
	copy, e := h.snapshots.devices(context.Background(), d)
	if e != nil || copy[0].Value["outdoor_temperature_c"] != float64(20) {
		t.Fatal("cache mutated by caller")
	}
	other, e := newServiceClient(map[string]any{"base_url": srv.URL + "/", "station_id": "other"})
	if e != nil {
		t.Fatal(e)
	}
	alias, e := h.snapshots.devices(context.Background(), other)
	if e != nil || alias[0].ID != "other/outdoor" {
		t.Fatal("station identity mixed", e)
	}
	clock = clock.Add(59 * time.Second)
	r, e = h.ListDevices(context.Background(), sdk.DeviceListRequest{Voucher: string(voucher)})
	if e != nil || r.Total != 9 || hits.Load() != 1 {
		t.Fatal("unexpected early request", hits.Load(), e)
	}
	clock = clock.Add(time.Second)
	unavailable.Store(true)
	for i := 0; i < 9; i++ {
		if _, err := h.snapshots.devices(context.Background(), d); err == nil {
			t.Fatal("stale sample after failure")
		}
	}
	if hits.Load() != 2 {
		t.Fatal("error bypassed limiter", hits.Load())
	}
	clock = clock.Add(time.Minute)
	unavailable.Store(false)
	if _, e = h.snapshots.devices(context.Background(), d); e != nil || hits.Load() != 3 {
		t.Fatal("recovery", hits.Load(), e)
	}
}

func TestVendorIndoorAndRainUnits(t *testing.T) {
	t.Setenv("ECOWITT_ALLOWED_IPS", "127.0.0.1")
	body := `{"wh25":[{"intemp":"68","unit":"F","inhum":"67%","abs":"29.32 inHg","rel":"1000 hPa"}]}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(body)) }))
	defer srv.Close()
	c, e := newServiceClient(map[string]any{"base_url": srv.URL, "station_id": "station"})
	if e != nil {
		t.Fatal(e)
	}
	items, e := c.devices(context.Background())
	if e != nil || len(items) != 1 || items[0].ID != "station/indoor" {
		t.Fatal(items, e)
	}
	m := items[0].Value
	if m["temperature_c"] != float64(20) || m["humidity_pct"] != float64(67) || m["relative_pressure_hpa"] != float64(1000) || math.Abs(m["absolute_pressure_hpa"].(float64)-992.9) > 1 {
		t.Fatal(m)
	}
	body = `{"rain":[{"id":"0x10","val":"1.00 in"},{"id":"0x0E","val":"0.50 in/Hr"}],"piezoRain":[{"id":"0x10","val":"2.00 in"},{"id":"0x0E","val":"1.00 in/h"}]}`
	items, e = c.devices(context.Background())
	if e != nil || len(items) != 1 {
		t.Fatal(items, e)
	}
	m = items[0].Value
	if m["daily_rain_mm"] != 25.4 || m["rain_rate_mm_h"] != 12.7 || m["piezo_daily_rain_mm"] != 50.8 || m["piezo_rain_rate_mm_h"] != 25.4 {
		t.Fatal(m)
	}
	body = `{"piezoRain":[{"id":"0x10","val":"2.0 mm"}]}`
	items, e = c.devices(context.Background())
	if e != nil || len(items) != 1 || items[0].Value["piezo_daily_rain_mm"] != float64(2) || items[0].Value["daily_rain_mm"] != nil {
		t.Fatal(items, e)
	}
}

type recordedMQTT struct {
	mqtt.Client
	telemetry []map[string]any
}
type doneMQTT struct{ mqtt.Token }

func (doneMQTT) WaitTimeout(time.Duration) bool { return true }
func (doneMQTT) Error() error                   { return nil }
func (m *recordedMQTT) IsConnected() bool       { return true }
func (m *recordedMQTT) Disconnect(uint)         {}
func (m *recordedMQTT) Publish(topic string, _ byte, _ bool, payload interface{}) mqtt.Token {
	if topic == "devices/telemetry" {
		var mapp map[string]any
		if e := json.Unmarshal(payload.([]byte), &mapp); e != nil {
			panic(e)
		}
		m.telemetry = append(m.telemetry, mapp)
	}
	return doneMQTT{}
}
func TestActualTelemetryPathNineBindingsNoDuplicateSamples(t *testing.T) {
	t.Setenv("ECOWITT_ALLOWED_IPS", "127.0.0.1")
	var hits atomic.Int32
	channels := make([]channelReading, 8)
	for i := range channels {
		channels[i] = channelReading{Channel: fmt.Sprint(i + 1), Temp: "22", Unit: "C", Humidity: "45%"}
	}
	body, _ := json.Marshal(liveResponse{Common: []weatherReading{{ID: "0x02", Val: "20", Unit: "C"}}, Channels: channels})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits.Add(1); w.Write(body) }))
	defer srv.Close()
	h := newHandler(sdk.ConnectorInfo{MQTTBroker: "fixture"})
	now := time.Now()
	h.snapshots.now = func() time.Time { return now }
	cfg := map[string]any{"base_url": srv.URL, "station_id": "station"}
	voucher, _ := json.Marshal(cfg)
	r, e := h.ListDevices(context.Background(), sdk.DeviceListRequest{Voucher: string(voucher)})
	if e != nil || r.Total != 9 {
		t.Fatal(r, e)
	}
	clients := []*recordedMQTT{}
	for i, d := range r.List {
		var config map[string]any
		json.Unmarshal([]byte(d.ProtocolConfig), &config)
		config["base_url"] = srv.URL
		config["station_id"] = "station"
		id := fmt.Sprint(i + 1)
		if e := h.OnDeviceAdd(context.Background(), sdk.DeviceAddRequest{DeviceID: id, DeviceConfig: config, AccessToken: "token"}); e != nil {
			t.Fatal(e)
		}
		m := &recordedMQTT{}
		h.clients[id] = m
		clients = append(clients, m)
	}
	h.publishTelemetry(context.Background())
	h.publishTelemetry(context.Background())
	if hits.Load() != 1 {
		t.Fatal(hits.Load())
	}
	for _, m := range clients {
		if len(m.telemetry) != 1 || m.telemetry[0]["observed_at"] != clients[0].telemetry[0]["observed_at"] {
			t.Fatal(m.telemetry)
		}
	}
	now = now.Add(time.Minute)
	h.publishTelemetry(context.Background())
	if hits.Load() != 2 {
		t.Fatal(hits.Load())
	}
	for _, m := range clients {
		if len(m.telemetry) != 2 || m.telemetry[1]["observed_at"] == m.telemetry[0]["observed_at"] {
			t.Fatal(m.telemetry)
		}
	}
}
