package main

import (
	"context"
	"encoding/json"
	sdk "github.com/thingspanel/device-connector-sdk-go"
	"net/http"
	"net/http/httptest"
	"testing"
)

const fixture = `{"common_list":[{"id":"0x02","val":"68","unit":"F"},{"id":"0x07","val":"0%"},{"id":"0x0B","val":"3.6 km/h"}],"rain":[{"id":"0x10","val":"0 mm"}],"ch_aisle":[{"channel":"1","temp":"22","unit":"C","humidity":"45%"}]}`

func TestDiscoveryAndData(t *testing.T) {
	t.Setenv("ECOWITT_ALLOWED_IPS", "127.0.0.1")
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/get_livedata_info" || r.Method != "GET" {
			t.Error("incorrect query")
			w.WriteHeader(404)
			return
		}
		w.Write([]byte(fixture))
	}))
	defer s.Close()
	cfg := map[string]any{"base_url": s.URL, "station_id": "test"}
	c, e := newServiceClient(cfg)
	if e != nil {
		t.Fatal(e)
	}
	d, e := c.devices(context.Background())
	if e != nil || len(d) != 2 {
		t.Fatalf("%v %v", d, e)
	}
	for k, v := range map[string]float64{"outdoor_temperature_c": 20, "outdoor_humidity_pct": 0, "wind_speed_mps": 1, "daily_rain_mm": 0} {
		if d[0].Value[k] != v {
			t.Fatalf("metric %s = %v", k, d[0].Value[k])
		}
	}
	h := newHandler(sdk.ConnectorInfo{})
	voucher, _ := json.Marshal(cfg)
	r, e := h.ListDevices(context.Background(), sdk.DeviceListRequest{Voucher: string(voucher)})
	if e != nil || r.Total != 2 || len(r.List) != 2 {
		t.Fatal(r, e)
	}
	for _, x := range r.List {
		var p map[string]any
		json.Unmarshal([]byte(x.ProtocolConfig), &p)
		if p["device_number"] != x.DeviceNumber {
			t.Fatal("identity")
		}
	}
}
func TestDeniedAndMalformed(t *testing.T) {
	t.Setenv("ECOWITT_ALLOWED_IPS", "127.0.0.1")
	for _, u := range []string{"http://localhost", "http://169.254.169.254", "http://192.168.0.3", "http://127.0.0.1/a", "http://x@127.0.0.1"} {
		if _, e := newServiceClient(map[string]any{"base_url": u, "station_id": "test"}); e == nil {
			t.Fatalf("allowed %s", u)
		}
	}
	for _, v := range []string{"NaN C", "--", "34", "10 K"} {
		if _, ok := number(v, "", "temperature"); ok {
			t.Fatalf("accepted %s", v)
		}
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"common_list":[{"id":"2","val":"--"}]}`))
	}))
	defer server.Close()
	c, e := newServiceClient(map[string]any{"base_url": server.URL, "station_id": "test"})
	if e != nil {
		t.Fatal(e)
	}
	if _, e = c.devices(context.Background()); e == nil {
		t.Fatal("missing valid metrics accepted")
	}
}
