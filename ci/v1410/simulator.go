// Independent synthetic legacy NRGkick Connect fixture, private CI only.
package main

import (
	"encoding/json"
	"net/http"
	"os"
	"time"
)

const mac = "02:00:00:00:00:31"

func main() {
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.Header.Get("Authorization") != "" || r.URL.RawQuery != "" {
			w.WriteHeader(405)
			return
		}
		var state struct{ Phase string }
		b, e := os.ReadFile("/fixture/state.json")
		if e != nil || json.Unmarshal(b, &state) != nil || (state.Phase != "baseline" && state.Phase != "recovery") {
			w.WriteHeader(503)
			return
		}
		base := map[string]any{"MacAddress": mac, "Online": true, "Timestamp": time.Now().Unix()}
		switch r.URL.Path {
		case "/api/measurements/" + mac:
			base["ChargingPower"] = 2.15
			base["ChargingEnergyOverAll"] = 20.5
			base["ChargingCurrentPhase"] = []float64{9.3, 0, 0}
			base["ChargingPowerPhase"] = []float64{2.15, 0, 0}
			base["VoltagePhase"] = []float64{231, 0, 0}
			base["Frequency"] = 50
			base["TemperatureMainUnit"] = 22
			if state.Phase == "recovery" {
				base["ChargingPower"] = 0
				base["ChargingEnergyOverAll"] = 20.7
				base["ChargingCurrentPhase"] = []float64{0, 0, 0}
				base["ChargingPowerPhase"] = []float64{0, 0, 0}
				base["VoltagePhase"] = []float64{230, 0, 0}
				base["TemperatureMainUnit"] = 23
			}
		case "/api/settings/" + mac:
			base["Info"] = map[string]any{"Connected": true}
			base["Values"] = map[string]any{"ChargingStatus": map[string]any{"Charging": state.Phase == "baseline"}}
		default:
			w.WriteHeader(404)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(base)
	})
	srv := http.Server{Addr: ":18081", Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	if srv.ListenAndServe() != nil {
		os.Exit(1)
	}
}
