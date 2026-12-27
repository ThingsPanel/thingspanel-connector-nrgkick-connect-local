package main

import (
	"context"
	"encoding/json"
	sdk "github.com/thingspanel/device-connector-sdk-go"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const fixtureMAC = "02:00:00:00:00:31"

func voucher(base string) map[string]any {
	return map[string]any{"nrgkick_config": map[string]any{"gateway_url": base, "bt_mac": strings.ToLower(fixtureMAC)}, "remote_id": fixtureMAC}
}
func configured(t *testing.T, v map[string]any) nrgConfig {
	t.Helper()
	c, e := parseConfig(v)
	if e != nil {
		t.Fatal(e)
	}
	return c
}
func measurementData(now int64) map[string]any {
	return map[string]any{"MacAddress": strings.ToLower(fixtureMAC), "Online": true, "Timestamp": now, "ChargingPower": 1.75, "ChargingEnergyOverAll": 14.2, "ChargingCurrentPhase": []float64{7.2, 0, 0}, "ChargingPowerPhase": []float64{1.75, 0, 0}, "VoltagePhase": []float64{234, 0, 0}, "Frequency": 50.02, "TemperatureMainUnit": -2.5}
}
func settingData(now int64) map[string]any {
	return map[string]any{"MacAddress": fixtureMAC, "Online": true, "Timestamp": now, "Info": map[string]any{"Connected": true}, "Values": map[string]any{"ChargingStatus": map[string]any{"Charging": true}}}
}
func fixture(t *testing.T, fail *atomic.Bool, requests *atomic.Int32) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.Header.Get("Authorization") != "" || r.URL.RawQuery != "" {
			t.Error("unexpected method or credential")
			w.WriteHeader(405)
			return
		}
		requests.Add(1)
		switch r.URL.Path {
		case "/api/measurements/" + fixtureMAC:
			json.NewEncoder(w).Encode(measurementData(time.Now().Unix()))
		case "/api/settings/" + fixtureMAC:
			if fail.Load() {
				w.WriteHeader(503)
				return
			}
			json.NewEncoder(w).Encode(settingData(time.Now().Unix()))
		default:
			t.Error("unexpected endpoint")
			w.WriteHeader(404)
		}
	}))
}
func TestPairedReadExactUnitsAndNoPartial(t *testing.T) {
	var fail atomic.Bool
	var req atomic.Int32
	up := fixture(t, &fail, &req)
	defer up.Close()
	c := configured(t, voucher(up.URL))
	if c.IntervalSeconds != 15 || c.TimeoutSeconds != 10 || c.StaticDeviceID != fixtureMAC {
		t.Fatal("defaults or MAC canonicalization missing")
	}
	a, e := poll(context.Background(), c, makeHTTPClient(c), time.Now())
	if e != nil || len(a) != 1 {
		t.Fatal(e)
	}
	vals := a[0].Values
	for k, v := range map[string]any{"power_w": float64(1750), "total_energy_kwh": 14.2, "charging": true, "current_l1_a": 7.2, "current_l2_a": float64(0), "power_l1_w": float64(1750), "voltage_l1_v": float64(234), "voltage_l2_v": float64(0), "frequency_hz": 50.02, "temperature_c": -2.5} {
		if vals[k] != v {
			t.Fatalf("%s got=%v want=%v", k, vals[k], v)
		}
	}
	if req.Load() != 2 || a[0].Observed.Unix() < time.Now().Unix()-2 {
		t.Fatal("paired read/real timestamp missing")
	}
	fail.Store(true)
	if rows, e := poll(context.Background(), c, makeHTTPClient(c), time.Now()); e == nil || len(rows) != 0 {
		t.Fatal("second endpoint failure emitted partial telemetry")
	}
}
func TestIdentityTimestampAndMissingDataGates(t *testing.T) {
	for _, caseName := range []string{"wrong-mac", "offline", "stale", "future", "null-current", "wrong-count", "message-error", "no-power", "settings-disconnected", "settings-no-charging", "settings-old", "optional-missing", "zero-payload"} {
		t.Run(caseName, func(t *testing.T) {
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				now := time.Now().Unix()
				m := measurementData(now)
				settings := settingData(now)
				switch caseName {
				case "wrong-mac":
					m["MacAddress"] = "02:00:00:00:00:32"
				case "offline":
					m["Online"] = false
				case "stale":
					m["Timestamp"] = now - 3600
				case "future":
					m["Timestamp"] = now + 100
				case "null-current":
					m["ChargingCurrentPhase"] = nil
				case "wrong-count":
					m["ChargingCurrentPhase"] = []float64{0, 1}
				case "message-error":
					m["Message"] = "synthetic error"
				case "no-power":
					delete(m, "ChargingPower")
				case "settings-disconnected":
					settings["Info"] = map[string]any{"Connected": false}
				case "settings-no-charging":
					settings["Values"] = map[string]any{}
				case "settings-old":
					settings["Timestamp"] = now - 3600
				case "optional-missing":
					delete(m, "VoltagePhase")
					delete(m, "ChargingPowerPhase")
					delete(m, "Frequency")
					delete(m, "TemperatureMainUnit")
				case "zero-payload":
					m["ChargingPower"] = 0
					m["ChargingEnergyOverAll"] = 0
					settings["Values"] = map[string]any{"ChargingStatus": map[string]any{"Charging": false}}
				}
				if strings.Contains(r.URL.Path, "/settings/") {
					json.NewEncoder(w).Encode(settings)
				} else {
					json.NewEncoder(w).Encode(m)
				}
			}))
			defer s.Close()
			c := configured(t, voucher(s.URL))
			a, e := poll(context.Background(), c, makeHTTPClient(c), time.Now())
			good := caseName == "optional-missing" || caseName == "zero-payload"
			if good && (e != nil || len(a) != 1) || !good && (e == nil || len(a) != 0) {
				t.Fatalf("wrong acceptance e=%v", e)
			}
			if caseName == "zero-payload" && (a[0].Values["power_w"] != float64(0) || a[0].Values["charging"] != false) {
				t.Fatal("zero not retained")
			}
			if caseName == "optional-missing" {
				if _, ok := a[0].Values["voltage_l1_v"]; ok {
					t.Fatal("missing optional fabricated")
				}
			}
		})
	}
}
func TestSDKDiscoveryBindingRotationRecovery(t *testing.T) {
	var fail atomic.Bool
	var requests atomic.Int32
	up := fixture(t, &fail, &requests)
	defer up.Close()
	v := voucher(up.URL)
	c := configured(t, v)
	other := c
	other.BaseURL = "http://192.0.2.21"
	if deviceNumber(c, c.StaticDeviceID) != deviceNumber(other, other.StaticDeviceID) || groupKey(c) == groupKey(other) {
		t.Fatal("identity/cache mismatch")
	}
	present := true
	var mu sync.Mutex
	deviceToken := "token-1"
	platform := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != "/api/v1/plugin/service/access/list" || r.Header.Get("Authorization") != "Bearer runtime-test-only" {
			w.WriteHeader(403)
			return
		}
		mu.Lock()
		defer mu.Unlock()
		d := []any{}
		if present {
			d = append(d, map[string]any{"id": "platform-device", "device_number": "svc-namespaced", "protocol_config": map[string]any{"remote_id": fixtureMAC, "device_number": deviceNumber(c, c.StaticDeviceID), "nrgkick_config": "malicious-override"}, "voucher": map[string]any{"username": deviceToken}})
		}
		json.NewEncoder(w).Encode(map[string]any{"data": []any{map[string]any{"voucher": v, "devices": d}}})
	}))
	defer platform.Close()
	info := sdk.ConnectorInfo{ServiceIdentifier: "nrgkick-connect-local", InstanceID: "test", RuntimeToken: "runtime-test-only", BackendURL: platform.URL}
	h := newHandler(info)
	srv := httptest.NewServer(sdk.NewServer(info, h))
	defer srv.Close()
	get := func(p string) string {
		r, e := http.Get(srv.URL + p)
		if e != nil {
			t.Fatal(e)
		}
		defer r.Body.Close()
		var val any
		if e = json.NewDecoder(r.Body).Decode(&val); e != nil {
			t.Fatal(e)
		}
		return marshal(val)
	}
	if !strings.Contains(get("/health"), "nrgkick-connect-local") || !strings.Contains(get("/api/v1/form/config"), "nrgkick_config") {
		t.Fatal("SDK form/health missing")
	}
	body := get("/api/v1/plugin/device/list?voucher=" + url.QueryEscape(marshal(v)))
	var wire struct {
		Data sdk.DeviceListResponse `json:"data"`
	}
	if json.Unmarshal([]byte(body), &wire) != nil || len(wire.Data.List) != 1 {
		t.Fatal("invalid discovery")
	}
	d := wire.Data.List[0]
	pc := parseMap(d.ProtocolConfig)
	if pc["device_number"] != d.DeviceNumber || pc["remote_id"] != fixtureMAC || len(pc) != 2 || strings.Contains(body, "token-1") {
		t.Fatal("discovery external identity broken")
	}
	ctx := context.Background()
	client := sdk.NewPlatformClient(info, nil)
	var seen []bool
	var tokens []string
	h.publishOverride = func(id, tok string, p map[string]any, on bool) error {
		if id != "platform-device" {
			t.Error("wrong platform id")
		}
		seen = append(seen, on)
		tokens = append(tokens, tok)
		if !on && p != nil {
			t.Error("offline had data")
		}
		return nil
	}
	if e := reconcileOnce(ctx, client, h); e != nil || len(h.jobs()) != 1 {
		t.Fatal("reconcile", e)
	}
	old := h.jobs()[0]
	h.runJob(ctx, old)
	h.runJob(ctx, old)
	if len(seen) != 1 || !seen[0] {
		t.Fatal("cache duplicate")
	}
	reset := func(j pollJob) {
		s, e := h.stateFor(j.cfg)
		if e != nil {
			t.Fatal(e)
		}
		s.mu.Lock()
		s.next = time.Time{}
		s.mu.Unlock()
	}
	reset(old)
	fail.Store(true)
	h.runJob(ctx, old)
	reset(old)
	fail.Store(false)
	h.runJob(ctx, old)
	if len(seen) != 3 || seen[1] || !seen[2] {
		t.Fatal("failure recovery")
	}
	mu.Lock()
	deviceToken = "token-2"
	mu.Unlock()
	if e := reconcileOnce(ctx, client, h); e != nil {
		t.Fatal(e)
	}
	h.runJob(ctx, old)
	if len(seen) != 3 {
		t.Fatal("old generation sent")
	}
	fresh := h.jobs()[0]
	reset(fresh)
	h.runJob(ctx, fresh)
	if len(seen) != 4 || tokens[3] != "token-2" {
		t.Fatal("token rotation")
	}
	mu.Lock()
	present = false
	mu.Unlock()
	if e := reconcileOnce(ctx, client, h); e != nil || len(h.jobs()) != 0 {
		t.Fatal("unbind")
	}
	h.runJob(ctx, fresh)
	if len(seen) != 4 {
		t.Fatal("unbound telemetry")
	}
	r, e := http.Post(srv.URL+"/api/v1/device/command", "application/json", strings.NewReader(`{"device_id":"platform-device","command":{"set":1}}`))
	if e != nil {
		t.Fatal(e)
	}
	defer r.Body.Close()
	if r.StatusCode >= 200 && r.StatusCode < 300 {
		t.Fatal("command accepted")
	}
}
func TestReadOnlyTransportAndConfig(t *testing.T) {
	var hit atomic.Bool
	dest := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hit.Store(true) }))
	defer dest.Close()
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, dest.URL, 302) }))
	defer s.Close()
	c := configured(t, voucher(s.URL))
	if _, e := poll(context.Background(), c, makeHTTPClient(c), time.Now()); e == nil || hit.Load() {
		t.Fatal("redirect followed")
	}
	n, _ := parseAllowCIDRs("192.0.2.1/32")
	if _, e := poll(context.Background(), c, makeHTTPClient(c, n...), time.Now()); e == nil {
		t.Fatal("CIDR bypass")
	}
	if _, e := parseAllowCIDRs("0.0.0.0/0"); e == nil {
		t.Fatal("universal CIDR")
	}
	for _, origin := range []string{"http://user:secret@192.0.2.1", "http://192.0.2.1/write", "http://192.0.2.1?x=1", "http://169.254.169.254"} {
		if _, e := parseConfig(voucher(origin)); e == nil {
			t.Fatal("invalid origin accepted")
		}
	}
	v := voucher(s.URL)
	v["password"] = "not-needed"
	if _, e := parseConfig(v); e == nil {
		t.Fatal("write credential accepted")
	}
	v = voucher(s.URL)
	v["nrgkick_config"].(map[string]any)["bt_mac"] = "../settings"
	if _, e := parseConfig(v); e == nil {
		t.Fatal("path injection accepted")
	}
	// Auth-less read-only connector does not route secrets from platform identity.
	v = voucher(s.URL)
	delete(v, "remote_id")
	if _, e := parseConfig(v); e != nil {
		t.Fatal(e)
	}
}
