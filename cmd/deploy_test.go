package cmd

import (
	"context"
	"encoding/json"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/clankhost/clank-cli/internal/api"
)

func setFastPollFinalParams(t *testing.T, timeout time.Duration) {
	t.Helper()
	prevInit := pollFinalInitialInterval
	prevMax := pollFinalMaxInterval
	prevTimeout := pollFinalTimeout

	pollFinalInitialInterval = 5 * time.Millisecond
	pollFinalMaxInterval = 10 * time.Millisecond
	pollFinalTimeout = timeout

	t.Cleanup(func() {
		pollFinalInitialInterval = prevInit
		pollFinalMaxInterval = prevMax
		pollFinalTimeout = prevTimeout
	})
}

func TestPollFinalStatus_PollsUntilTerminal(t *testing.T) {
	errMsg := "health check failed"
	tests := []struct {
		name     string
		statuses []string
		errMsg   *string
		wantCode int
	}{
		{
			name:     "transitions to active",
			statuses: []string{"pending", "building", "deploying", "health_checking", "active"},
			wantCode: 0,
		},
		{
			name:     "transitions to failed",
			statuses: []string{"building", "failed"},
			errMsg:   &errMsg,
			wantCode: 1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setFastPollFinalParams(t, 2*time.Second)

			var calls atomic.Int32
			setupTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				idx := int(calls.Add(1)) - 1
				if idx >= len(tt.statuses) {
					idx = len(tt.statuses) - 1
				}
				dep := api.Deployment{
					ID:     "dep-poll-1",
					Status: tt.statuses[idx],
				}
				if idx == len(tt.statuses)-1 {
					dep.ErrorMessage = tt.errMsg
				}
				_ = json.NewEncoder(w).Encode(dep)
			}))

			code := pollFinalStatus(context.Background(), newClient(), "dep-poll-1")
			if code != tt.wantCode {
				t.Errorf("pollFinalStatus() = %d, want %d", code, tt.wantCode)
			}
			if int(calls.Load()) != len(tt.statuses) {
				t.Errorf("expected %d polls, got %d", len(tt.statuses), calls.Load())
			}
		})
	}
}

func TestPollFinalStatus_RespectsContextCancel(t *testing.T) {
	setFastPollFinalParams(t, 5*time.Second)

	ctx, cancel := context.WithCancel(context.Background())
	var calls atomic.Int32
	setupTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 2 {
			cancel()
		}
		_ = json.NewEncoder(w).Encode(api.Deployment{
			ID:     "dep-cancel-1",
			Status: "building",
		})
	}))

	code := pollFinalStatus(ctx, newClient(), "dep-cancel-1")
	if code != 0 {
		t.Errorf("pollFinalStatus() on cancel = %d, want 0", code)
	}
	if calls.Load() < 2 {
		t.Errorf("expected at least 2 polls before cancel, got %d", calls.Load())
	}
}

func TestPollFinalStatus_TimesOut(t *testing.T) {
	setFastPollFinalParams(t, 35*time.Millisecond)

	setupTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(api.Deployment{
			ID:     "dep-timeout-1",
			Status: "deploying",
		})
	}))

	code := pollFinalStatus(context.Background(), newClient(), "dep-timeout-1")
	if code != 1 {
		t.Errorf("pollFinalStatus() on timeout = %d, want 1", code)
	}
}

func TestWaitForDeploymentReturns130OnCancel(t *testing.T) {
	prevInterval := waitPollInterval
	waitPollInterval = 50 * time.Millisecond
	t.Cleanup(func() { waitPollInterval = prevInterval })

	reqStarted := make(chan struct{})
	setupTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-reqStarted:
		default:
			close(reqStarted)
		}
		// Stall until client cancels request context.
		<-r.Context().Done()
	}))

	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		<-reqStarted
		cancel()
	}()

	start := time.Now()
	_, code := waitForDeploymentContext(ctx, newClient(), "dep-interrupt", 30, true)
	if code != 130 {
		t.Fatalf("waitForDeploymentContext() code = %d, want 130", code)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("waitForDeploymentContext() did not cancel promptly (%s)", elapsed)
	}
}

func TestRunLogsCancelsStalledSSERequestOnContextCancel(t *testing.T) {
	reqStarted := make(chan struct{})
	setupTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(reqStarted)
		// Hang before sending headers to simulate stalled SSE endpoint.
		<-r.Context().Done()
	}))

	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		<-reqStarted
		cancel()
	}()

	start := time.Now()
	err := runLogsWithContext(ctx, logsCmd, []string{"11111111-1111-4111-8111-111111111111"})
	if err != nil {
		t.Fatalf("runLogsWithContext() err = %v, want nil on interrupt", err)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("runLogsWithContext() did not cancel promptly (%s)", elapsed)
	}
}
