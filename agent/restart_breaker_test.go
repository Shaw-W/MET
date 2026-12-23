//go:build windows

package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestRestartCircuitBreakerAllowsUpToMaxAndTrips(t *testing.T) {
	dir := t.TempDir()
	historyPath := filepath.Join(dir, "met_restart_history.json")
	window := 15 * time.Minute
	maxCount := 3
	base := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)

	for i := 0; i < maxCount; i++ {
		now := base.Add(time.Duration(i*2) * time.Minute)
		allowed, count := checkRestartCircuitBreaker(historyPath, now, window, maxCount)
		if !allowed || count != i {
			t.Fatalf("attempt %d: got (allowed=%v, count=%d), want (true, %d)", i+1, allowed, count, i)
		}
		recorded, err := recordRestartAttempt(historyPath, now, window)
		if err != nil {
			t.Fatalf("attempt %d record error: %v", i+1, err)
		}
		if recorded != i+1 {
			t.Fatalf("attempt %d recorded=%d, want %d", i+1, recorded, i+1)
		}
	}

	// 4th attempt within window must trip.
	allowed, count := checkRestartCircuitBreaker(historyPath, base.Add(6*time.Minute), window, maxCount)
	if allowed || count != 3 {
		t.Fatalf("4th attempt: got (allowed=%v, count=%d), want (false, 3)", allowed, count)
	}

	// Once the oldest entry expires past the window, breaker recovers automatically.
	allowed, count = checkRestartCircuitBreaker(historyPath, base.Add(15*time.Minute+1*time.Second), window, maxCount)
	if !allowed || count != 2 {
		t.Fatalf("after window expiry: got (allowed=%v, count=%d), want (true, 2)", allowed, count)
	}
}

func TestRestartCircuitBreakerHandlesCorruptHistory(t *testing.T) {
	dir := t.TempDir()
	historyPath := filepath.Join(dir, "met_restart_history.json")
	if err := os.WriteFile(historyPath, []byte("{not-json"), 0o644); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	allowed, count := checkRestartCircuitBreaker(historyPath, now, 15*time.Minute, 3)
	if !allowed || count != 0 {
		t.Fatalf("corrupt history: got (allowed=%v, count=%d), want (true, 0)", allowed, count)
	}
}
