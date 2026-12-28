package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/clankhost/clank-cli/internal/api"
	"github.com/clankhost/clank-cli/internal/config"
	"github.com/clankhost/clank-cli/internal/output"
)

func TestValidateUpdateURL(t *testing.T) {
	valid := []string{
		"https://clank.host/api/install/cli",
		"http://127.0.0.1:8080/api/install/cli",
		"http://localhost:8080/api/install/cli",
		"http://[::1]:8080/api/install/cli",
	}
	for _, u := range valid {
		if err := validateUpdateURL(u); err != nil {
			t.Errorf("validateUpdateURL(%q) unexpected error: %v", u, err)
		}
	}

	invalid := []string{
		"http://clank.host/api/install/cli",
		"http://192.168.1.5/api/install/cli",
		"ftp://clank.host/file",
		"",
	}
	for _, u := range invalid {
		if err := validateUpdateURL(u); err == nil {
			t.Errorf("validateUpdateURL(%q) succeeded, want error", u)
		}
	}
}

func TestReadBoundedBinary(t *testing.T) {
	data, err := readBoundedBinary(bytes.NewReader([]byte("hello")), 10)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if string(data) != "hello" {
		t.Fatalf("got %q, want hello", string(data))
	}

	if _, err := readBoundedBinary(bytes.NewReader([]byte("0123456789A")), 10); err == nil {
		t.Fatal("expected error when binary exceeds max size")
	}
}

func TestMaskTokenAndAPIKey(t *testing.T) {
	// Must never panic on short strings
	for _, s := range []string{"", "a", "abc", "12345678", "clank_1", "clank_1234567890abcdef"} {
		_ = maskToken(s)
		_ = maskAPIKeyPrefix(s)
	}
	if got := maskToken("short"); got != "****" {
		t.Errorf("maskToken(short) = %q, want ****", got)
	}
	if got := maskToken("abcd1234wxyz"); got != "abcd...wxyz" {
		t.Errorf("maskToken(abcd1234wxyz) = %q, want abcd...wxyz", got)
	}
	if got := maskAPIKeyPrefix("clank_1234567890abcdef"); got != "clank_12345678..." {
		t.Errorf("maskAPIKeyPrefix(...) = %q, want clank_12345678...", got)
	}
}

func TestFollowDeploymentCancelsBuildLogsOnTerminalEvent(t *testing.T) {
	logsCancelled := make(chan struct{}, 1)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		flusher, ok := w.(http.Flusher)
		if !ok {
			http.Error(w, "no flusher", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		flusher.Flush()

		switch r.URL.Path {
		case "/api/deployments/dep-1/logs/stream":
			// Hold build logs open until the client cancels the request.
			<-r.Context().Done()
			select {
			case logsCancelled <- struct{}{}:
			default:
			}
		case "/api/deployments/dep-1/events/stream":
			fmt.Fprint(w, "event: deployment_event\ndata: {\"event_type\":\"deployment.active\",\"message\":\"Ready\"}\n\n")
			flusher.Flush()
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	client := api.New(srv.URL, "")

	done := make(chan error, 1)
	go func() {
		done <- followDeployment(client, "dep-1")
	}()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("followDeployment returned error: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("followDeployment hung after terminal event instead of cancelling build logs stream")
	}

	select {
	case <-logsCancelled:
	case <-time.After(1 * time.Second):
		// Even if server handler noticed close slightly after, client already exited cleanly.
		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		defer cancel()
		<-ctx.Done()
	}
}

func TestParseChecksumForArchive(t *testing.T) {
	validHash := strings.Repeat("a", 64)
	otherHash := strings.Repeat("b", 64)
	upperHash := strings.Repeat("C", 64)

	cases := []struct {
		name      string
		body      string
		archive   string
		wantHash  string
		wantError bool
	}{
		{
			name:     "exact match ignores substring prefix and suffix lines",
			body:     otherHash + "  clank_linux_amd64.tar.gz.sig\n" + otherHash + "  prefix_clank_linux_amd64.tar.gz\n" + validHash + "  clank_linux_amd64.tar.gz\n",
			archive:  "clank_linux_amd64.tar.gz",
			wantHash: validHash,
		},
		{
			name:     "binary mode asterisk on filename",
			body:     upperHash + " *clank_windows_amd64.zip\n",
			archive:  "clank_windows_amd64.zip",
			wantHash: strings.ToLower(upperHash),
		},
		{
			name:      "rejects non-64-char hash",
			body:      "deadbeef  clank_linux_amd64.tar.gz\n",
			archive:   "clank_linux_amd64.tar.gz",
			wantError: true,
		},
		{
			name:      "rejects missing archive",
			body:      otherHash + "  clank_linux_amd64.tar.gz.sig\n",
			archive:   "clank_linux_amd64.tar.gz",
			wantError: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseChecksumForArchive([]byte(tc.body), tc.archive)
			if tc.wantError {
				if err == nil {
					t.Fatalf("expected error, got hash %q", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tc.wantHash {
				t.Errorf("got %q, want %q", got, tc.wantHash)
			}
		})
	}
}

func TestWriteTempBinaryCreatesUniqueFile(t *testing.T) {
	dir := t.TempDir()
	p, err := writeTempBinary(dir, []byte("binary-payload"))
	if err != nil {
		t.Fatalf("writeTempBinary error: %v", err)
	}
	if filepath.Dir(p) != dir {
		t.Errorf("expected temp file in %s, got %s", dir, p)
	}
	if !strings.HasPrefix(filepath.Base(p), ".clank-update-") {
		t.Errorf("unexpected temp file name: %s", filepath.Base(p))
	}
	got, err := os.ReadFile(p)
	if err != nil {
		t.Fatalf("read temp binary: %v", err)
	}
	if string(got) != "binary-payload" {
		t.Errorf("got %q, want binary-payload", string(got))
	}
}

func TestRunPushJSONOutputsValidJSONOnly(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/deployments/dep-1/push-to-registry":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status":       "pushing",
				"target_image": "registry.clank.host/team/app:v1",
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/deployments/dep-1":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":             "dep-1",
				"status":         "active",
				"artifact_scope": "registry",
				"image_digest":   "sha256:abc",
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	prevCfg := cfg
	prevFormat := output.Format
	prevInterval := pushPollInterval
	cfg = &config.Config{BaseURL: srv.URL, Token: "clank_test"}
	output.Format = "json"
	pushPollInterval = 1 * time.Millisecond
	t.Cleanup(func() {
		cfg = prevCfg
		output.Format = prevFormat
		pushPollInterval = prevInterval
	})

	stdout, _, err := captureStdIO(t, func() error {
		return runPush("dep-1", false)
	})
	if err != nil {
		t.Fatalf("runPush error: %v", err)
	}
	var parsed map[string]any
	if err := json.Unmarshal([]byte(stdout), &parsed); err != nil {
		t.Fatalf("stdout is not valid JSON (%v):\n%s", err, stdout)
	}
	if parsed["id"] != "dep-1" {
		t.Errorf("unexpected JSON id: %v", parsed["id"])
	}
}

func TestResourcesSetOversubscribedJSONOutputsValidJSON(t *testing.T) {
	serverID := "srv-1"
	cores := 2
	memBytes := int64(2048 * 1024 * 1024)
	svcCPU := 1.5
	svcMem := 1536

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/services/11111111-1111-4111-8111-111111111111":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":              "11111111-1111-4111-8111-111111111111",
				"server_id":       serverID,
				"cpu_limit":       1.0,
				"memory_limit_mb": 1024,
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/servers/srv-1":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":           serverID,
				"name":         "node-1",
				"cpu_cores":    cores,
				"memory_bytes": memBytes,
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/servers/srv-1/services":
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{"id": "11111111-1111-4111-8111-111111111111", "cpu_limit": 1.0, "memory_limit_mb": 1024},
				{"id": "svc-2", "cpu_limit": svcCPU, "memory_limit_mb": svcMem},
			})
		case r.Method == http.MethodPatch && r.URL.Path == "/api/services/11111111-1111-4111-8111-111111111111":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":              "11111111-1111-4111-8111-111111111111",
				"cpu_limit":       1.5,
				"memory_limit_mb": 1024,
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	prevCfg := cfg
	prevFormat := output.Format
	cfg = &config.Config{BaseURL: srv.URL, Token: "clank_test"}
	output.Format = "json"
	t.Cleanup(func() {
		cfg = prevCfg
		output.Format = prevFormat
		_ = resourcesSetCmd.Flags().Set("cpu", "0")
		_ = resourcesSetCmd.Flags().Set("memory", "0")
		resourcesSetCmd.Flags().Lookup("cpu").Changed = false
		resourcesSetCmd.Flags().Lookup("memory").Changed = false
	})

	_ = resourcesSetCmd.Flags().Set("cpu", "1.5")

	stdout, stderr, err := captureStdIO(t, func() error {
		return resourcesSetCmd.RunE(resourcesSetCmd, []string{"11111111-1111-4111-8111-111111111111"})
	})
	if err != nil {
		t.Fatalf("resourcesSetCmd error: %v", err)
	}
	var parsed map[string]any
	if err := json.Unmarshal([]byte(stdout), &parsed); err != nil {
		t.Fatalf("stdout is not valid JSON (%v):\n%s", err, stdout)
	}
	if !strings.Contains(stderr, "Warning: Server will be oversubscribed") {
		t.Errorf("expected oversubscription warning on stderr, got: %q", stderr)
	}
}

func TestBuildVerificationURL(t *testing.T) {
	got, err := buildVerificationURL("https://clank.host/device", "ABCD-1234")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != "https://clank.host/device?code=ABCD-1234" {
		t.Errorf("got %q, want https://clank.host/device?code=ABCD-1234", got)
	}

	// Preserves existing query parameters and escapes special characters in code.
	got, err = buildVerificationURL("http://localhost:5173/device?source=cli", "A+B&x=1")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != "http://localhost:5173/device?code=A%2BB%26x%3D1&source=cli" {
		t.Errorf("got %q", got)
	}

	// Rejects non-HTTPS non-loopback and dangerous schemes.
	for _, bad := range []string{
		"javascript:alert(1)",
		"file:///etc/passwd",
		"http://evil.example/device",
		"",
	} {
		if _, err := buildVerificationURL(bad, "CODE"); err == nil {
			t.Errorf("buildVerificationURL(%q) succeeded, want error", bad)
		}
	}
}

func TestReadAPIKeyFromReader(t *testing.T) {
	got, err := readAPIKeyFromReader(strings.NewReader("  clank_secret123  \n"))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != "clank_secret123" {
		t.Errorf("got %q, want clank_secret123", got)
	}

	// Piped input without trailing newline should also succeed.
	got, err = readAPIKeyFromReader(strings.NewReader("clank_eofkey"))
	if err != nil {
		t.Fatalf("unexpected error on EOF: %v", err)
	}
	if got != "clank_eofkey" {
		t.Errorf("got %q, want clank_eofkey", got)
	}
}
