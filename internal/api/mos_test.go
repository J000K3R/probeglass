package api

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/j000k3r/probeglass/internal/model"
	"github.com/j000k3r/probeglass/internal/notify"
)

// TestTestingASavedSensorUsesItsStoredCredential: the edit form holds a marker
// where the token is, so the Test button has to say which sensor it is editing.
func TestTestingASavedSensorUsesItsStoredCredential(t *testing.T) {
	h := newHarness(t)
	h.setup()
	origin := map[string]string{"Origin": h.http.URL}

	nas := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer right" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte("[]"))
	}))
	defer nas.Close()

	c := model.Sensor{Name: "nas", Type: model.SensorMOS, Target: nas.URL, Interval: 300, Timeout: 5, Retries: 1,
		Options: model.Options{"token": "right"}}
	if err := h.store.CreateSensor(context.Background(), &c); err != nil {
		t.Fatal(err)
	}

	form := map[string]any{"name": "nas", "type": "mos", "target": nas.URL, "interval": 300, "timeout": 5,
		"retries": 1, "probe": true, "options": map[string]any{"token": notify.StoredMarker}}
	var got struct {
		Valid  bool `json:"valid"`
		Result struct {
			Success bool   `json:"success"`
			Message string `json:"message"`
		} `json:"result"`
	}
	resp := h.do(http.MethodPost, fmt.Sprintf("/api/sensors/validate?id=%d", c.ID), form, origin)
	decode(t, resp, &got)
	if !got.Valid || !got.Result.Success {
		t.Errorf("testing the saved sensor: %+v", got)
	}
	if resp := h.do(http.MethodPost, "/api/sensors/validate?id=9999", form, origin); resp.StatusCode != http.StatusNotFound {
		t.Errorf("a sensor that is not there: status = %d, want 404", resp.StatusCode)
	}
}

func TestMOSReportEndpoint(t *testing.T) {
	h := newHarness(t)
	h.setup()
	ctx := context.Background()
	c := model.Sensor{Name: "nas", Type: model.SensorMOS, Target: "nas.local", Interval: 300, Timeout: 5, Retries: 1,
		Options: model.Options{"token": "x"}}
	if err := h.store.CreateSensor(ctx, &c); err != nil {
		t.Fatal(err)
	}
	path := fmt.Sprintf("/api/sensors/%d/mos", c.ID)

	var before, after model.MOSReport
	decode(t, h.do(http.MethodGet, path, nil, nil), &before)
	if before.Disks != nil || before.Pools != nil {
		t.Errorf("a sensor that has not probed yet reports %+v", before)
	}

	for _, name := range []string{"old", "sda"} { // the second replaces the first
		if err := h.store.SaveMOSReport(ctx, c.ID, model.MOSReport{
			Disks: []model.MOSDisk{{Name: name, State: model.MOSDiskSleeping}}}); err != nil {
			t.Fatal(err)
		}
	}
	decode(t, h.do(http.MethodGet, path, nil, nil), &after)
	if len(after.Disks) != 1 || after.Disks[0].Name != "sda" || after.Disks[0].State != model.MOSDiskSleeping || after.Pools != nil {
		t.Errorf("report = %+v", after)
	}
}
