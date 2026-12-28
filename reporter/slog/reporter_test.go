package slog

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/schigh/health/v2"
)

func TestCheckSnapshots(t *testing.T) {
	var buf bytes.Buffer
	r := New(WithLogger(slog.New(slog.NewJSONHandler(&buf, nil))))
	ctx := context.Background()
	since := time.Date(2024, 3, 1, 1, 2, 3, 0, time.UTC)

	r.UpdateHealthChecks(ctx, map[string]*health.CheckResult{"missing": nil})
	if buf.Len() != 0 {
		t.Fatal("unexpected report for a nil result")
	}

	// The manager dispatches one result at a time. A later report must
	// still include previous checks, even if a checker reuses its result.
	passing := &health.CheckResult{Status: health.StatusHealthy, AffectsLiveness: true}
	r.UpdateHealthChecks(ctx, map[string]*health.CheckResult{"api": passing})
	passing.Status = health.StatusUnhealthy
	buf.Reset()
	r.UpdateHealthChecks(ctx, map[string]*health.CheckResult{
		"db": {
			Status:           health.StatusUnhealthy,
			AffectsReadiness: true,
			AffectsStartup:   true,
			Error:            errors.New("offline"),
			ErrorSince:       since,
		},
	})

	readChecks := func() map[string]map[string]any {
		t.Helper()
		var record struct {
			Checks map[string]map[string]any
		}
		if err := json.Unmarshal(buf.Bytes(), &record); err != nil {
			t.Fatal(err)
		}
		buf.Reset()
		return record.Checks
	}
	want := map[string]map[string]any{
		"api": {
			"healthy": true, "status": "healthy",
			"affects_liveness": true, "affects_readiness": false, "affects_startup": false,
		},
		"db": {
			"healthy": false, "status": "unhealthy",
			"affects_liveness": false, "affects_readiness": true, "affects_startup": true,
			"error": "offline", "error_since": "2024-03-01T01:02:03Z",
		},
	}
	if got := readChecks(); !reflect.DeepEqual(got, want) {
		t.Fatalf("got checks %v, want %v", got, want)
	}

	r.UpdateHealthChecks(ctx, map[string]*health.CheckResult{
		"db": {Status: health.StatusHealthy, AffectsReadiness: true, AffectsStartup: true},
	})
	recovered := readChecks()["db"]
	if recovered["healthy"] != true || recovered["error"] != nil || recovered["error_since"] != nil {
		t.Fatalf("unexpected report after recovery: %v", recovered)
	}
}

func TestProbeUpdates(t *testing.T) {
	var buf bytes.Buffer
	r := New(WithLogger(slog.New(slog.NewJSONHandler(&buf, nil))))
	ctx := context.Background()
	if err := r.Run(ctx); err != nil {
		t.Fatal(err)
	}
	r.SetLiveness(ctx, true)
	r.SetReadiness(ctx, false)
	r.SetStartup(ctx, true)
	dec := json.NewDecoder(&buf)
	for _, key := range []string{"liveness", "readiness", "startup"} {
		var record map[string]any
		if err := dec.Decode(&record); err != nil {
			t.Fatal(err)
		}
		if record[key] != (key != "readiness") {
			t.Errorf("unexpected %s record: %v", key, record)
		}
	}
	if err := r.Stop(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestConcurrentUpdates(t *testing.T) {
	var buf bytes.Buffer
	r := New(WithLogger(slog.New(slog.NewJSONHandler(&buf, nil))))
	ctx := context.Background()
	var wg sync.WaitGroup
	for _, name := range []string{"api", "cache", "db"} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r.UpdateHealthChecks(ctx, map[string]*health.CheckResult{name: {Status: health.StatusHealthy}})
		}()
	}
	wg.Wait()
	buf.Reset()
	r.UpdateHealthChecks(ctx, map[string]*health.CheckResult{"cache": {Status: health.StatusDegraded}})
	var record struct {
		Checks map[string]map[string]any
	}
	if err := json.Unmarshal(buf.Bytes(), &record); err != nil {
		t.Fatal(err)
	}
	if len(record.Checks) != 3 || record.Checks["cache"]["status"] != "degraded" || record.Checks["cache"]["healthy"] != true {
		t.Fatalf("unexpected checks: %v", record.Checks)
	}
}

func TestEmptyCheckName(t *testing.T) {
	var buf bytes.Buffer
	r := New(WithLogger(slog.New(slog.NewJSONHandler(&buf, nil))))
	r.UpdateHealthChecks(context.Background(), map[string]*health.CheckResult{
		"":       {Status: health.StatusUnhealthy, Error: errors.New("offline")},
		"status": {Status: health.StatusHealthy},
	})
	var record struct {
		Checks map[string]map[string]any
	}
	if err := json.Unmarshal(buf.Bytes(), &record); err != nil {
		t.Fatal(err)
	}
	if len(record.Checks) != 2 || record.Checks[""]["error"] != "offline" || record.Checks["status"]["healthy"] != true {
		t.Fatalf("unexpected checks: %v", record.Checks)
	}
}
