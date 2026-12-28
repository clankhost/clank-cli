package cmd

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/clankhost/clank-cli/internal/api"
	"github.com/clankhost/clank-cli/internal/config"
	"github.com/clankhost/clank-cli/internal/output"
)

func setupFleetTestServer(t *testing.T, handler http.Handler) {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)

	prevCfg := cfg
	prevFormat := output.Format
	prevInterval := fleetPollInterval

	cfg = &config.Config{BaseURL: srv.URL, Token: "clank_testtoken"}
	output.Format = ""
	fleetPollInterval = 10 * time.Millisecond

	t.Cleanup(func() {
		cfg = prevCfg
		output.Format = prevFormat
		fleetPollInterval = prevInterval
		_ = fleetDeployCmd.Flags().Set("image", "")
		_ = fleetDeployCmd.Flags().Set("services", "")
		_ = fleetDeployCmd.Flags().Set("canary", "true")
		_ = fleetDeployCmd.Flags().Set("batch-size", "3")
		_ = fleetDeployCmd.Flags().Set("halt-on-failure", "true")
		_ = fleetDeployCmd.Flags().Set("dry-run", "false")
		_ = fleetDeployCmd.Flags().Set("wait", "false")
		_ = fleetDeployCmd.Flags().Set("timeout", "600")
	})
}

func TestFleetDeployDryRunJSON(t *testing.T) {
	const projectID = "aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa"

	var received api.FleetDeployRequest
	setupFleetTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/projects/"+projectID+"/fleet-deploy" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if err := json.NewDecoder(r.Body).Decode(&received); err != nil {
			t.Errorf("decode body: %v", err)
		}
		_ = json.NewEncoder(w).Encode(api.FleetDeployResponse{
			ProjectID:     projectID,
			ImageTag:      received.ImageTag,
			Status:        "dry_run",
			CanaryFirst:   received.CanaryFirst,
			BatchSize:     received.BatchSize,
			HaltOnFailure: received.HaltOnFailure,
			TotalBatches:  2,
			TotalServices: 2,
			Items: []api.FleetDeployItem{
				{ServiceID: "svc-1", ServiceName: "alpha", BatchIndex: 0, IsCanary: true, Status: "pending"},
				{ServiceID: "svc-2", ServiceName: "bravo", BatchIndex: 1, IsCanary: false, Status: "pending"},
			},
		})
	}))

	output.Format = "json"
	_ = fleetDeployCmd.Flags().Set("image", "ghcr.io/org/app:v2")
	_ = fleetDeployCmd.Flags().Set("services", "svc-1, svc-2")
	_ = fleetDeployCmd.Flags().Set("dry-run", "true")

	stdout, _, err := captureStdIO(t, func() error {
		return runFleetDeploy(fleetDeployCmd, []string{projectID})
	})
	if err != nil {
		t.Fatalf("runFleetDeploy error: %v", err)
	}
	if received.ImageTag != "ghcr.io/org/app:v2" || !received.DryRun || len(received.ServiceIDs) != 2 {
		t.Fatalf("unexpected request payload: %+v", received)
	}
	if !strings.Contains(stdout, `"status": "dry_run"`) {
		t.Errorf("expected dry_run JSON output, got:\n%s", stdout)
	}
}

func TestFleetDeployWaitCompletes(t *testing.T) {
	const projectID = "aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa"
	fleetID := "ffffffff-ffff-ffff-ffff-ffffffffffff"
	depID := "dddddddd-dddd-dddd-dddd-dddddddddddd"

	var polls atomic.Int32
	setupFleetTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/projects/"+projectID+"/fleet-deploy":
			_ = json.NewEncoder(w).Encode(api.FleetDeployResponse{
				FleetDeployID: &fleetID,
				ProjectID:     projectID,
				ImageTag:      "ghcr.io/org/app:v2",
				Status:        "running",
				TotalBatches:  2,
				TotalServices: 2,
				Items: []api.FleetDeployItem{
					{ServiceID: "s1", ServiceName: "alpha", BatchIndex: 0, IsCanary: true, Status: "deploying", DeploymentID: &depID},
					{ServiceID: "s2", ServiceName: "bravo", BatchIndex: 1, IsCanary: false, Status: "pending"},
				},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/projects/"+projectID+"/fleet-deploy/"+fleetID:
			n := polls.Add(1)
			status := "running"
			completed := 1
			batchIdx := 1
			if n >= 2 {
				status = "completed"
				completed = 2
			}
			_ = json.NewEncoder(w).Encode(api.FleetDeployResponse{
				FleetDeployID:     &fleetID,
				ProjectID:         projectID,
				ImageTag:          "ghcr.io/org/app:v2",
				Status:            status,
				CurrentBatchIndex: batchIdx,
				TotalBatches:      2,
				TotalServices:     2,
				CompletedCount:    completed,
				Items: []api.FleetDeployItem{
					{ServiceID: "s1", ServiceName: "alpha", BatchIndex: 0, IsCanary: true, Status: "active", DeploymentID: &depID},
					{ServiceID: "s2", ServiceName: "bravo", BatchIndex: 1, IsCanary: false, Status: "active", DeploymentID: &depID},
				},
			})
		default:
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))

	_ = fleetDeployCmd.Flags().Set("image", "ghcr.io/org/app:v2")
	_ = fleetDeployCmd.Flags().Set("wait", "true")

	stdout, _, err := captureStdIO(t, func() error {
		return runFleetDeploy(fleetDeployCmd, []string{projectID})
	})
	if err != nil {
		t.Fatalf("expected nil error on completed fleet deploy, got: %v", err)
	}
	if !strings.Contains(stdout, "completed") {
		t.Errorf("expected completed status in output, got:\n%s", stdout)
	}
}

func TestFleetDeployWaitHaltedReturnsError(t *testing.T) {
	const projectID = "aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa"
	fleetID := "ffffffff-ffff-ffff-ffff-ffffffffffff"
	errMsg := "healthcheck failed"

	setupFleetTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/projects/"+projectID+"/fleet-deploy":
			_ = json.NewEncoder(w).Encode(api.FleetDeployResponse{
				FleetDeployID: &fleetID,
				ProjectID:     projectID,
				ImageTag:      "ghcr.io/org/app:bad",
				Status:        "running",
				TotalBatches:  2,
				TotalServices: 2,
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/projects/"+projectID+"/fleet-deploy/"+fleetID:
			_ = json.NewEncoder(w).Encode(api.FleetDeployResponse{
				FleetDeployID: &fleetID,
				ProjectID:     projectID,
				ImageTag:      "ghcr.io/org/app:bad",
				Status:        "halted",
				TotalBatches:  2,
				TotalServices: 2,
				FailedCount:   1,
				Items: []api.FleetDeployItem{
					{ServiceID: "s1", ServiceName: "alpha", BatchIndex: 0, IsCanary: true, Status: "failed", ErrorMessage: &errMsg},
					{ServiceID: "s2", ServiceName: "bravo", BatchIndex: 1, IsCanary: false, Status: "skipped"},
				},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))

	_ = fleetDeployCmd.Flags().Set("image", "ghcr.io/org/app:bad")
	_ = fleetDeployCmd.Flags().Set("wait", "true")

	_, _, err := captureStdIO(t, func() error {
		return runFleetDeploy(fleetDeployCmd, []string{projectID})
	})
	if err == nil {
		t.Fatalf("expected non-nil error when fleet deploy halts")
	}
	if !strings.Contains(err.Error(), "halted") {
		t.Errorf("expected error to mention halted, got: %v", err)
	}
}

func TestFleetDeployWaitTimeout(t *testing.T) {
	const projectID = "aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa"
	fleetID := "ffffffff-ffff-ffff-ffff-ffffffffffff"

	setupFleetTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(api.FleetDeployResponse{
			FleetDeployID: &fleetID,
			ProjectID:     projectID,
			ImageTag:      "ghcr.io/org/app:slow",
			Status:        "running",
			TotalBatches:  1,
			TotalServices: 1,
		})
	}))

	client := newClient()
	_, err := waitForFleetDeploy(client, projectID, fleetID, 50*time.Millisecond, true)
	if err == nil || !strings.Contains(err.Error(), "timed out") {
		t.Fatalf("expected timeout error, got: %v", err)
	}
}

func TestFleetDeployWaitPermanentErrorAbortsImmediately(t *testing.T) {
	const projectID = "aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa"
	fleetID := "ffffffff-ffff-ffff-ffff-ffffffffffff"

	var polls atomic.Int32
	setupFleetTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		polls.Add(1)
		w.WriteHeader(http.StatusNotFound)
		_ = json.NewEncoder(w).Encode(map[string]string{"detail": "fleet deploy not found"})
	}))

	client := newClient()
	_, err := waitForFleetDeploy(client, projectID, fleetID, 2*time.Second, true)
	if err == nil {
		t.Fatal("expected error on 404")
	}
	if polls.Load() != 1 {
		t.Errorf("expected immediate abort on 404 (1 poll), got %d polls", polls.Load())
	}
}

func TestFleetDeployWaitConsecutiveErrorsAbort(t *testing.T) {
	const projectID = "aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa"
	fleetID := "ffffffff-ffff-ffff-ffff-ffffffffffff"

	prevMax := fleetMaxConsecutiveErrors
	fleetMaxConsecutiveErrors = 3
	t.Cleanup(func() { fleetMaxConsecutiveErrors = prevMax })

	var polls atomic.Int32
	setupFleetTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		polls.Add(1)
		w.WriteHeader(http.StatusBadGateway)
		_, _ = w.Write([]byte("bad gateway"))
	}))

	client := newClient()
	_, err := waitForFleetDeploy(client, projectID, fleetID, 2*time.Second, true)
	if err == nil || !strings.Contains(err.Error(), "3 consecutive errors") {
		t.Fatalf("expected consecutive error failure, got: %v", err)
	}
	if polls.Load() != 3 {
		t.Errorf("expected 3 polls before aborting, got %d", polls.Load())
	}
}

func TestFleetDeployWaitCancelledReturnsError(t *testing.T) {
	const projectID = "aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa"
	fleetID := "ffffffff-ffff-ffff-ffff-ffffffffffff"

	setupFleetTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/projects/"+projectID+"/fleet-deploy":
			_ = json.NewEncoder(w).Encode(api.FleetDeployResponse{
				FleetDeployID: &fleetID,
				ProjectID:     projectID,
				ImageTag:      "ghcr.io/org/app:v2",
				Status:        "running",
				TotalBatches:  1,
				TotalServices: 1,
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/projects/"+projectID+"/fleet-deploy/"+fleetID:
			_ = json.NewEncoder(w).Encode(api.FleetDeployResponse{
				FleetDeployID: &fleetID,
				ProjectID:     projectID,
				ImageTag:      "ghcr.io/org/app:v2",
				Status:        "cancelled",
				TotalBatches:  1,
				TotalServices: 1,
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))

	_ = fleetDeployCmd.Flags().Set("image", "ghcr.io/org/app:v2")
	_ = fleetDeployCmd.Flags().Set("wait", "true")

	_, _, err := captureStdIO(t, func() error {
		return runFleetDeploy(fleetDeployCmd, []string{projectID})
	})
	if err == nil || !strings.Contains(err.Error(), "cancelled") {
		t.Fatalf("expected error on cancelled fleet deploy, got: %v", err)
	}
}

func TestRunPushAbortsImmediatelyOnFailureEvent(t *testing.T) {
	const depID = "dddddddd-dddd-dddd-dddd-dddddddddddd"
	prevInterval := pushPollInterval
	pushPollInterval = 5 * time.Millisecond
	t.Cleanup(func() { pushPollInterval = prevInterval })

	var polls atomic.Int32
	setupFleetTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/deployments/"+depID+"/push-to-registry":
			_, _ = w.Write([]byte(`{"target_image":"registry.clank.host/t/app:v1"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/deployments/"+depID:
			polls.Add(1)
			_ = json.NewEncoder(w).Encode(api.Deployment{ID: depID, Status: "active"})
		case r.Method == http.MethodGet && r.URL.Path == "/api/deployments/"+depID+"/events":
			_ = json.NewEncoder(w).Encode([]api.DeploymentEvent{
				{ID: "e1", EventType: "push_started", Message: "Pushing image"},
				{ID: "e2", EventType: "push_failed", Message: "registry auth denied"},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))

	_, _, err := captureStdIO(t, func() error {
		return runPush(depID, false)
	})
	if err == nil || !strings.Contains(err.Error(), "registry auth denied") {
		t.Fatalf("expected immediate push failure error, got: %v", err)
	}
	if polls.Load() != 1 {
		t.Fatalf("expected abort on first poll, got %d polls", polls.Load())
	}
}

func TestLogs404PreservesServerDetailAndTeamCurrentMissingErrors(t *testing.T) {
	setupFleetTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasPrefix(r.URL.Path, "/api/services/11111111-1111-4111-8111-111111111111/logs/stream"):
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"detail":"Service svc-missing not found in active team"}`))
		case r.URL.Path == "/api/teams":
			_ = json.NewEncoder(w).Encode([]api.Team{
				{ID: "team-other", Name: "Other", Slug: "other", Role: "owner"},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))

	// Logs 404 preserves server detail
	err := runLogs(logsCmd, []string{"11111111-1111-4111-8111-111111111111"})
	if err == nil || !strings.Contains(err.Error(), "Service svc-missing not found in active team") {
		t.Fatalf("expected server 404 detail to be preserved, got: %v", err)
	}

	// team current errors when configured team is missing
	cfg.TeamID = "team-deleted-id"
	err = teamCurrentCmd.RunE(teamCurrentCmd, nil)
	if err == nil || !strings.Contains(err.Error(), "not found in your teams") {
		t.Fatalf("expected error for missing configured team, got: %v", err)
	}
}
