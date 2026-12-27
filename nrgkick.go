package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type nrgConfig struct {
	BaseURL         string `json:"gateway_url"`
	StaticDeviceID  string `json:"bt_mac"`
	IntervalSeconds int    `json:"interval_seconds"`
	TimeoutSeconds  int    `json:"timeout_seconds"`
	MaxAgeSeconds   int    `json:"max_age_seconds"`
}
type sample struct {
	ID, Name string
	Values   map[string]any
	Observed time.Time
	Err      error
}

func normalizeMAC(raw string) (string, error) {
	// The 2019 HTTP API expects six hexadecimal octets joined by colons.
	if len(raw) != 17 || strings.Count(raw, ":") != 5 {
		return "", errors.New("invalid Bluetooth MAC address")
	}
	mac, e := net.ParseMAC(raw)
	if e != nil || len(mac) != 6 {
		return "", errors.New("invalid Bluetooth MAC address")
	}
	return strings.ToUpper(mac.String()), nil
}
func parseConfig(v map[string]any) (nrgConfig, error) {
	var c nrgConfig
	val, ok := v["nrgkick_config"]
	if !ok {
		return c, errors.New("nrgkick_config required")
	}
	// Legacy read endpoints do not carry password. Reject stored credentials
	// rather than accepting or accidentally transmitting write-protection secrets.
	for _, key := range []string{"password", "username", "auth_password", "auth_username", "auth_token"} {
		if v[key] != nil && v[key] != "" {
			return c, errors.New("legacy read-only API does not accept credentials")
		}
	}
	var raw []byte
	switch x := val.(type) {
	case string:
		raw = []byte(x)
	default:
		raw, _ = json.Marshal(x)
	}
	if len(raw) > 8192 {
		return c, errors.New("config exceeds limit")
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&c) != nil || d.Decode(new(any)) != io.EOF {
		return c, errors.New("invalid nrgkick_config")
	}
	if e := c.validate(); e != nil {
		return c, e
	}
	return c, nil
}
func (c *nrgConfig) validate() error {
	u, e := url.Parse(c.BaseURL)
	if e != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
		return errors.New("gateway_url must be absolute HTTP(S) origin, no path or credentials")
	}
	if ip := net.ParseIP(u.Hostname()); ip != nil && blockedAddress(ip) {
		return errors.New("forbidden address")
	}
	c.BaseURL = u.Scheme + "://" + strings.ToLower(u.Host)
	c.StaticDeviceID, e = normalizeMAC(c.StaticDeviceID)
	if e != nil {
		return e
	}
	if c.IntervalSeconds == 0 {
		c.IntervalSeconds = 15
	}
	if c.TimeoutSeconds == 0 {
		c.TimeoutSeconds = 10
	}
	if c.MaxAgeSeconds == 0 {
		c.MaxAgeSeconds = 180
	}
	if c.IntervalSeconds < 5 || c.IntervalSeconds > 86400 || c.TimeoutSeconds < 2 || c.TimeoutSeconds > 30 || c.MaxAgeSeconds < 30 || c.MaxAgeSeconds > 1800 {
		return errors.New("interval 5..86400, timeout 2..30, max age 30..1800 seconds")
	}
	return nil
}
func groupKey(c nrgConfig) string {
	b, _ := json.Marshal(c)
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}
func deviceNumber(c nrgConfig, id string) string {
	h := sha256.Sum256([]byte("nrgkick-connect\x00" + id))
	return "nrgkick-" + hex.EncodeToString(h[:12])
}
func node(doc any, path ...string) (any, bool) {
	v := doc
	for _, k := range path {
		m, ok := v.(map[string]any)
		if !ok {
			return nil, false
		}
		v, ok = m[k]
		if !ok {
			return nil, false
		}
	}
	return v, v != nil
}
func scalar(v any) (float64, error) {
	n, ok := v.(json.Number)
	if !ok {
		return 0, errors.New("invalid numeric field")
	}
	f, e := n.Float64()
	if e != nil || math.IsNaN(f) || math.IsInf(f, 0) {
		return 0, errors.New("non-finite numeric field")
	}
	return f, nil
}
func number(doc any, path ...string) (float64, error) {
	v, ok := node(doc, path...)
	if !ok {
		return 0, errors.New("missing required numeric field")
	}
	return scalar(v)
}
func boolField(doc any, path ...string) (bool, error) {
	v, ok := node(doc, path...)
	b, yes := v.(bool)
	if !ok || !yes {
		return false, errors.New("missing or invalid boolean field")
	}
	return b, nil
}
func validateFrame(doc any, c nrgConfig, now time.Time) (time.Time, error) {
	m, ok := doc.(map[string]any)
	if !ok {
		return time.Time{}, errors.New("invalid response object")
	}
	if msg, exists := m["Message"]; exists {
		if text, ok := msg.(string); !ok || text != "" {
			return time.Time{}, errors.New("gateway returned application error")
		}
	}
	mac, ok := m["MacAddress"].(string)
	if !ok {
		return time.Time{}, errors.New("missing response MAC")
	}
	canonical, e := normalizeMAC(mac)
	if e != nil || canonical != c.StaticDeviceID {
		return time.Time{}, errors.New("response MAC does not match bound device")
	}
	online, e := boolField(doc, "Online")
	if e != nil || !online {
		return time.Time{}, errors.New("charger not online")
	}
	n, e := number(doc, "Timestamp")
	if e != nil || n <= 0 || n > 253402300799 || math.Trunc(n) != n {
		return time.Time{}, errors.New("invalid device timestamp")
	}
	ts := time.Unix(int64(n), 0).UTC()
	if ts.After(now.Add(30*time.Second)) || ts.Before(now.Add(-time.Duration(c.MaxAgeSeconds)*time.Second)) {
		return time.Time{}, errors.New("stale or future device timestamp")
	}
	return ts, nil
}
func phase(doc any, key string, scale float64, required bool) ([]float64, error) {
	raw, exists := doc.(map[string]any)[key]
	if !exists && !required {
		return nil, nil
	}
	a, ok := raw.([]any)
	if !ok || len(a) != 3 {
		return nil, errors.New("invalid phase array")
	}
	out := make([]float64, 3)
	for i, x := range a {
		n, e := scalar(x)
		if e != nil || n < 0 || math.IsInf(n*scale, 0) {
			return nil, errors.New("invalid phase measurement")
		}
		out[i] = n * scale
	}
	return out, nil
}
func endpoint(c nrgConfig, name string) *url.URL {
	u, _ := url.Parse(c.BaseURL)
	u.Path = "/api/" + name + "/" + c.StaticDeviceID
	return u
}
func poll(ctx context.Context, c nrgConfig, cl *http.Client, now time.Time) ([]sample, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Duration(c.TimeoutSeconds)*time.Second)
	defer cancel()
	measurements, e := fetch(ctx, cl, c, endpoint(c, "measurements"), now)
	if e != nil {
		return nil, e
	}
	observed, e := validateFrame(measurements, c, now)
	if e != nil {
		return nil, e
	}
	// Old Connect gateway can drop tightly consecutive requests; space the two
	// authorized GETs while keeping one total time budget.
	t := time.NewTimer(300 * time.Millisecond)
	select {
	case <-ctx.Done():
		t.Stop()
		return nil, ctx.Err()
	case <-t.C:
	}
	settings, e := fetch(ctx, cl, c, endpoint(c, "settings"), now)
	if e != nil {
		return nil, e
	}
	st, e := validateFrame(settings, c, time.Now())
	if e != nil {
		return nil, e
	}
	if math.Abs(st.Sub(observed).Seconds()) > float64(c.MaxAgeSeconds) {
		return nil, errors.New("measurement/settings timestamps inconsistent")
	}
	conn, e := boolField(settings, "Info", "Connected")
	if e != nil || !conn {
		return nil, errors.New("gateway reports disconnected charger")
	}
	charging, e := boolField(settings, "Values", "ChargingStatus", "Charging")
	if e != nil {
		return nil, e
	}
	power, e := number(measurements, "ChargingPower")
	if e != nil || power < 0 || math.IsInf(power*1000, 0) {
		return nil, errors.New("invalid charging power")
	}
	energy, e := number(measurements, "ChargingEnergyOverAll")
	if e != nil || energy < 0 {
		return nil, errors.New("invalid total energy")
	}
	vals := map[string]any{"charging": charging, "power_w": power * 1000, "total_energy_kwh": energy}
	for _, f := range []struct {
		key, field, unit string
		scale            float64
		required         bool
	}{{"ChargingCurrentPhase", "current", "a", 1, true}, {"ChargingPowerPhase", "power", "w", 1000, false}, {"VoltagePhase", "voltage", "v", 1, false}} {
		a, e := phase(measurements, f.key, f.scale, f.required)
		if e != nil {
			return nil, e
		}
		for i, n := range a {
			vals[fmt.Sprintf("%s_l%d_%s", f.field, i+1, f.unit)] = n
		}
	}
	for _, f := range []struct {
		key, field  string
		nonnegative bool
	}{{"Frequency", "frequency_hz", true}, {"TemperatureMainUnit", "temperature_c", false}} {
		if _, exists := measurements.(map[string]any)[f.key]; !exists {
			continue
		}
		n, e := number(measurements, f.key)
		if e != nil || (f.nonnegative && n < 0) {
			return nil, errors.New("invalid optional measurement")
		}
		vals[f.field] = n
	}
	// ChargingEnergy is intentionally not exported as a live session counter;
	// historical implementations observed it may refer to a completed session.
	return []sample{{ID: c.StaticDeviceID, Name: "NRGkick Connect " + c.StaticDeviceID, Values: vals, Observed: observed}}, nil
}
