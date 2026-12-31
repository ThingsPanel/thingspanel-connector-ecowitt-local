package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	mqtt "github.com/eclipse/paho.mqtt.golang"
	sdk "github.com/thingspanel/device-connector-sdk-go"
)

type remoteDevice struct {
	ID        string
	Name      string
	Type      string
	Value     map[string]any
	Unit      string
	UpdatedAt time.Time
}
type serviceClient struct {
	baseURL, station string
	http             *http.Client
}

func newServiceClient(cfg map[string]any) (*serviceClient, error) {
	base := strings.TrimRight(value(cfg, "base_url"), "/")
	u, err := url.Parse(base)
	if err != nil || u.Scheme != "http" || u.Host == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
		return nil, fmt.Errorf("base_url: approved local HTTP origin required")
	}
	ip, err := netip.ParseAddr(u.Hostname())
	if err != nil || ip.Zone() != "" || ip.IsMulticast() || ip.IsUnspecified() || ip.IsLinkLocalUnicast() || (!ip.IsPrivate() && !ip.IsLoopback()) {
		return nil, fmt.Errorf("private numeric IP required")
	}
	allowed := false
	for _, a := range strings.Split(getenv("ECOWITT_ALLOWED_IPS"), ",") {
		x, e := netip.ParseAddr(strings.TrimSpace(a))
		if e == nil && x == ip {
			allowed = true
		}
	}
	if !ip.IsLoopback() && u.Port() != "" && u.Port() != "80" {
		return nil, fmt.Errorf("only device HTTP port 80 is allowed")
	}
	if !allowed {
		return nil, fmt.Errorf("device IP not approved")
	}
	port := u.Port()
	if port != "" {
		n, e := strconv.Atoi(port)
		if e != nil || n < 1 || n > 65535 {
			return nil, fmt.Errorf("invalid HTTP port")
		}
		port = strconv.Itoa(n)
	}
	if port == "" || port == "80" {
		base = "http://" + ip.String()
		if ip.Is6() {
			base = "http://[" + ip.String() + "]"
		}
	} else {
		base = "http://" + net.JoinHostPort(ip.String(), port)
	}
	station := value(cfg, "station_id")
	if station == "" || len(station) > 80 {
		return nil, fmt.Errorf("station_id required, max 80 bytes")
	}
	d := net.Dialer{Timeout: 3 * time.Second}
	t := &http.Transport{Proxy: nil, DialContext: d.DialContext, DisableKeepAlives: true}
	return &serviceClient{base, station, &http.Client{Transport: t, Timeout: 8 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}, nil
}

type weatherReading struct {
	ID   string `json:"id"`
	Val  string `json:"val"`
	Unit string `json:"unit"`
}
type channelReading struct {
	Channel  string `json:"channel"`
	Temp     string `json:"temp"`
	Unit     string `json:"unit"`
	Humidity string `json:"humidity"`
}
type indoorReading struct {
	Temp        string `json:"intemp"`
	Unit        string `json:"unit"`
	Humidity    string `json:"inhum"`
	HumidityAlt string `json:"inhumi"`
	Abs         string `json:"abs"`
	Rel         string `json:"rel"`
}
type liveResponse struct {
	Common    []weatherReading `json:"common_list"`
	Rain      []weatherReading `json:"rain"`
	PiezoRain []weatherReading `json:"piezoRain"`
	Indoor    []indoorReading  `json:"wh25"`
	Channels  []channelReading `json:"ch_aisle"`
}

func number(raw, unit, kind string) (float64, bool) {
	fields := strings.Fields(strings.TrimSpace(raw))
	if len(fields) == 0 || len(fields) > 2 {
		return 0, false
	}
	nstr := fields[0]
	if len(fields) == 2 {
		if unit != "" && !strings.EqualFold(unit, fields[1]) {
			return 0, false
		}
		unit = fields[1]
	}
	if strings.HasSuffix(nstr, "%") {
		if unit != "" && unit != "%" {
			return 0, false
		}
		unit = "%"
		nstr = strings.TrimSuffix(nstr, "%")
	}
	n, e := strconv.ParseFloat(nstr, 64)
	if e != nil || math.IsNaN(n) || math.IsInf(n, 0) {
		return 0, false
	}
	switch kind {
	case "temperature":
		switch strings.ToLower(unit) {
		case "c", "°c":
		case "f", "°f":
			n = (n - 32) * 5 / 9
		default:
			return 0, false
		}
		return n, n >= -100 && n <= 100
	case "humidity":
		return n, unit == "%" && n >= 0 && n <= 100
	case "wind":
		switch strings.ToLower(unit) {
		case "m/s":
		case "km/h":
			n /= 3.6
		case "mph":
			n *= 0.44704
		default:
			return 0, false
		}
		return n, n >= 0
	case "rain":
		switch strings.ToLower(unit) {
		case "mm":
		case "in":
			n *= 25.4
		default:
			return 0, false
		}
		return n, n >= 0 && !math.IsInf(n, 0)
	case "rainrate":
		switch strings.ToLower(unit) {
		case "mm/hr", "mm/h":
		case "in/hr", "in/h":
			n *= 25.4
		default:
			return 0, false
		}
		return n, n >= 0 && !math.IsInf(n, 0)
	case "pressure":
		switch strings.ToLower(unit) {
		case "hpa":
		case "inhg":
			n *= 33.8638866667
		default:
			return 0, false
		}
		return n, n > 0 && !math.IsInf(n, 0)
	}
	return 0, false
}
func (c *serviceClient) devices(ctx context.Context) ([]remoteDevice, error) {
	req, e := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/get_livedata_info?", nil)
	if e != nil {
		return nil, e
	}
	resp, e := c.http.Do(req)
	if e != nil {
		return nil, fmt.Errorf("gateway unavailable")
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("gateway HTTP %d", resp.StatusCode)
	}
	raw, e := io.ReadAll(io.LimitReader(resp.Body, 512*1024+1))
	if e != nil || len(raw) > 512*1024 {
		return nil, fmt.Errorf("invalid response size")
	}
	var r liveResponse
	if e = json.Unmarshal(raw, &r); e != nil {
		return nil, fmt.Errorf("invalid gateway JSON")
	}
	out := []remoteDevice{}
	now := time.Now().UTC()
	station := map[string]any{}
	seen := map[string]bool{}
	for _, group := range [][]weatherReading{r.Common, r.Rain} {
		for _, v := range group {
			var key, kind string
			switch strings.ToLower(v.ID) {
			case "0x02", "2":
				key, kind = "outdoor_temperature_c", "temperature"
			case "0x07", "7":
				key, kind = "outdoor_humidity_pct", "humidity"
			case "0x0b", "11":
				key, kind = "wind_speed_mps", "wind"
			case "0x0c", "12":
				key, kind = "gust_speed_mps", "wind"
			case "0x10", "16":
				key, kind = "daily_rain_mm", "rain"
			case "0x0e", "14":
				key, kind = "rain_rate_mm_h", "rainrate"
			}
			if key == "" {
				continue
			}
			if seen[key] {
				return nil, fmt.Errorf("duplicate metric")
			}
			seen[key] = true
			if n, ok := number(v.Val, v.Unit, kind); ok {
				station[key] = n
			}
		}
	}
	for _, v := range r.PiezoRain {
		var key, kind string
		switch strings.ToLower(v.ID) {
		case "0x10", "16":
			key, kind = "piezo_daily_rain_mm", "rain"
		case "0x0e", "14":
			key, kind = "piezo_rain_rate_mm_h", "rainrate"
		}
		if key == "" {
			continue
		}
		if seen[key] {
			return nil, fmt.Errorf("duplicate piezo metric")
		}
		seen[key] = true
		if n, ok := number(v.Val, v.Unit, kind); ok {
			station[key] = n
		}
	}
	if len(station) > 0 {
		out = append(out, remoteDevice{c.station + "/outdoor", "Ecowitt outdoor", "weather", station, "", now})
	}
	if len(r.Indoor) == 1 {
		v := r.Indoor[0]
		m := map[string]any{}
		if x, ok := number(v.Temp, v.Unit, "temperature"); ok {
			m["temperature_c"] = x
		}
		h := v.Humidity
		if h == "" {
			h = v.HumidityAlt
		}
		if v.Humidity == "" || v.HumidityAlt == "" || v.Humidity == v.HumidityAlt {
			if x, ok := number(h, "", "humidity"); ok {
				m["humidity_pct"] = x
			}
		}
		if x, ok := number(v.Abs, "", "pressure"); ok {
			m["absolute_pressure_hpa"] = x
		}
		if x, ok := number(v.Rel, "", "pressure"); ok {
			m["relative_pressure_hpa"] = x
		}
		if len(m) > 0 {
			out = append(out, remoteDevice{c.station + "/indoor", "Ecowitt indoor", "environment", m, "", now})
		}
	}
	channels := map[int]bool{}
	for _, v := range r.Channels {
		n, e := strconv.Atoi(v.Channel)
		if e != nil || n < 1 || n > 8 || channels[n] {
			return nil, fmt.Errorf("invalid/duplicate channel")
		}
		channels[n] = true
		m := map[string]any{}
		if x, ok := number(v.Temp, v.Unit, "temperature"); ok {
			m["temperature_c"] = x
		}
		if x, ok := number(v.Humidity, "", "humidity"); ok {
			m["humidity_pct"] = x
		}
		if len(m) > 0 {
			out = append(out, remoteDevice{c.station + "/ch-" + strconv.Itoa(n), fmt.Sprintf("Ecowitt channel %d", n), "environment", m, "", now})
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("no valid documented readings")
	}
	return out, nil
}

type handler struct {
	info          sdk.ConnectorInfo
	mu            sync.RWMutex
	bound         map[string]map[string]any // platform device ID -> merged service and device config
	tokens        map[string]string
	clients       map[string]mqtt.Client
	reconcile     chan struct{}
	snapshots     *gatewaySnapshots
	lastPublished map[string]time.Time
}

func newHandler(info sdk.ConnectorInfo) *handler {
	return &handler{info: info, bound: map[string]map[string]any{}, tokens: map[string]string{}, clients: map[string]mqtt.Client{}, reconcile: make(chan struct{}, 1), snapshots: newGatewaySnapshots(), lastPublished: map[string]time.Time{}}
}

func (h *handler) FormConfig(context.Context) (sdk.FormConfig, error) {
	return sdk.FormConfig{Schema: map[string]any{"type": "object", "title": "Ecowitt 局域网只读连接", "properties": map[string]any{
		"base_url":   map[string]any{"type": "string", "title": "服务地址", "description": "设备已授权的私有 IP，例如 http://192.168.1.10"},
		"station_id": map[string]any{"type": "string", "title": "稳定网关标识（自定义，换设备必须修改）"},
	}, "required": []string{"base_url", "station_id"}, "x-order": []string{"base_url", "station_id"}}}, nil
}

func (h *handler) FormConfigFor(ctx context.Context, req sdk.FormConfigRequest) (sdk.FormConfig, error) {
	if req.FormType == "CFG" {
		return sdk.FormConfig{Schema: map[string]any{
			"type": "object", "title": "模拟云服务设备配置", "properties": map[string]any{},
		}}, nil
	}
	return h.FormConfig(ctx)
}

func (h *handler) RawFormDataFor(_ context.Context, req sdk.FormConfigRequest) (any, bool, error) {
	if req.FormType == "VCRT" {
		return map[string]any{}, true, nil
	}
	return nil, false, nil
}

func (h *handler) ListDevices(ctx context.Context, req sdk.DeviceListRequest) (sdk.DeviceListResponse, error) {
	var cfg map[string]any
	if err := json.Unmarshal([]byte(req.Voucher), &cfg); err != nil {
		return sdk.DeviceListResponse{}, fmt.Errorf("invalid access-point voucher: %w", err)
	}
	c, err := newServiceClient(cfg)
	if err != nil {
		return sdk.DeviceListResponse{}, err
	}
	items, err := h.snapshots.devices(ctx, c)
	if err != nil {
		return sdk.DeviceListResponse{}, err
	}
	list := make([]sdk.DiscoveredDevice, 0, len(items))
	for _, d := range items {
		if strings.TrimSpace(d.ID) == "" {
			continue
		}
		externalNumber := deviceNumber(d.ID)
		list = append(list, sdk.DiscoveredDevice{DeviceName: d.Name, DeviceNumber: externalNumber, Description: "Ecowitt sensor (" + d.Type + ")", ProtocolConfig: marshal(map[string]any{"remote_id": d.ID, "metric": d.Type, "device_number": externalNumber}), AdditionalInfo: marshal(map[string]any{"unit": d.Unit, "value": d.Value, "observed_at": d.UpdatedAt.UTC().Format(time.RFC3339Nano)})})
	}
	sort.Slice(list, func(i, j int) bool { return list[i].DeviceNumber < list[j].DeviceNumber })
	page, size := req.Page, req.PageSize
	if page < 1 {
		page = 1
	}
	if size > 100 {
		size = 100
	}
	if page > 10000 {
		return sdk.DeviceListResponse{Total: len(list)}, nil
	}
	if size < 1 {
		size = 10
	}
	start := (page - 1) * size
	end := start + size
	if start > len(list) {
		start = len(list)
	}
	if end > len(list) {
		end = len(list)
	}
	return sdk.DeviceListResponse{Total: len(list), List: list[start:end]}, nil
}

func (h *handler) OnDeviceAdd(_ context.Context, req sdk.DeviceAddRequest) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.tokens[req.DeviceID] != req.AccessToken {
		if client := h.clients[req.DeviceID]; client != nil {
			client.Disconnect(250)
		}
		delete(h.clients, req.DeviceID)
	}
	if !reflect.DeepEqual(h.bound[req.DeviceID], req.DeviceConfig) || h.tokens[req.DeviceID] != req.AccessToken {
		delete(h.lastPublished, req.DeviceID)
	}
	h.bound[req.DeviceID] = clone(req.DeviceConfig)
	h.tokens[req.DeviceID] = req.AccessToken
	return nil
}
func (h *handler) OnConfigUpdate(_ context.Context, req sdk.ConfigUpdateRequest) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !reflect.DeepEqual(h.bound[req.DeviceID], req.DeviceConfig) {
		delete(h.lastPublished, req.DeviceID)
	}
	h.bound[req.DeviceID] = clone(req.DeviceConfig)
	return nil
}
func (h *handler) OnDeviceDelete(_ context.Context, req sdk.DeviceDeleteRequest) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.bound, req.DeviceID)
	delete(h.lastPublished, req.DeviceID)
	delete(h.tokens, req.DeviceID)
	if c := h.clients[req.DeviceID]; c != nil {
		c.Disconnect(250)
	}
	delete(h.clients, req.DeviceID)
	return nil
}
func (h *handler) OnEvent(context.Context, sdk.EventNotification) error {
	select {
	case h.reconcile <- struct{}{}:
	default:
	}
	return nil
}

func value(m map[string]any, k string) string {
	if m == nil {
		return ""
	}
	s, _ := m[k].(string)
	return strings.TrimSpace(s)
}
func marshal(v any) string { b, _ := json.Marshal(v); return string(b) }
func clone(m map[string]any) map[string]any {
	out := map[string]any{}
	for k, v := range m {
		out[k] = v
	}
	return out
}
func deviceNumber(id string) string {
	hash := sha256.Sum256([]byte(id))
	return fmt.Sprintf("ecowitt-%x", hash[:12])
}
func (h *handler) snapshot() (map[string]map[string]any, map[string]string) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	cfg := map[string]map[string]any{}
	tok := map[string]string{}
	for id, c := range h.bound {
		cfg[id] = clone(c)
		tok[id] = h.tokens[id]
	}
	return cfg, tok
}

func (h *handler) runTelemetry(ctx context.Context) {
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			h.mu.Lock()
			for _, c := range h.clients {
				c.Disconnect(250)
			}
			h.mu.Unlock()
			return
		case <-ticker.C:
			h.publishTelemetry(ctx)
		}
	}
}

func (h *handler) offline(id string, cfg map[string]any, token string) {
	m := h.mqttClient(id, token)
	if m == nil {
		return
	}
	h.mu.RLock()
	defer h.mu.RUnlock()
	if reflect.DeepEqual(cfg, h.bound[id]) && h.tokens[id] == token {
		m.Publish("devices/status/"+id, 1, false, []byte("0")).WaitTimeout(5 * time.Second)
	}
}
func (h *handler) publishTelemetry(ctx context.Context) {
	if h.info.MQTTBroker == "" {
		return
	}
	configs, tokens := h.snapshot()
	for deviceID, cfg := range configs {
		client, err := newServiceClient(cfg)
		if err != nil {
			h.offline(deviceID, cfg, tokens[deviceID])
			continue
		}
		devices, err := h.snapshots.devices(ctx, client)
		if err != nil {
			h.offline(deviceID, cfg, tokens[deviceID])
			continue
		}
		remoteID := value(cfg, "remote_id")
		var found *remoteDevice
		for i := range devices {
			if devices[i].ID == remoteID {
				found = &devices[i]
				break
			}
		}
		if found == nil {
			h.offline(deviceID, cfg, tokens[deviceID])
			continue
		}
		m := h.mqttClient(deviceID, tokens[deviceID])
		if m == nil {
			continue
		}
		h.mu.Lock()
		if !reflect.DeepEqual(cfg, h.bound[deviceID]) || tokens[deviceID] != h.tokens[deviceID] || !found.UpdatedAt.After(h.lastPublished[deviceID]) {
			h.mu.Unlock()
			continue
		}
		payloadMap := clone(found.Value)
		payloadMap["observed_at"] = found.UpdatedAt.UTC().Format(time.RFC3339Nano)
		payload, err := json.Marshal(payloadMap)
		if err != nil {
			h.mu.Unlock()
			continue
		}
		t := m.Publish("devices/telemetry", 1, false, payload)
		if !t.WaitTimeout(5*time.Second) || t.Error() != nil {
			h.mu.Unlock()
			continue
		}
		h.lastPublished[deviceID] = found.UpdatedAt
		st := m.Publish("devices/status/"+deviceID, 1, false, []byte("1"))
		st.WaitTimeout(5 * time.Second)
		h.mu.Unlock()
	}
}

func (h *handler) mqttClient(deviceID, token string) mqtt.Client {
	h.mu.Lock()
	defer h.mu.Unlock()
	if token == "" || h.tokens[deviceID] != token {
		return nil
	}
	if client := h.clients[deviceID]; client != nil {
		if client.IsConnected() {
			return client
		}
		client.Disconnect(250)
		delete(h.clients, deviceID)
	}
	opts := mqtt.NewClientOptions().AddBroker(h.info.MQTTBroker).SetClientID("svc-" + deviceID).SetUsername(token).SetConnectTimeout(5 * time.Second).SetAutoReconnect(false)
	c := mqtt.NewClient(opts)
	t := c.Connect()
	if !t.WaitTimeout(6*time.Second) || t.Error() != nil {
		return nil
	}
	h.clients[deviceID] = c
	return c
}
