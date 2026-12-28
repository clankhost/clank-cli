package cmd

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/clankhost/clank-cli/internal/api"
	"github.com/clankhost/clank-cli/internal/output"
)

func TestParseEnvFile(t *testing.T) {
	tests := []struct {
		name     string
		content  string
		expected []api.EnvVarCreateRequest
	}{
		{
			name:    "simple key=value",
			content: "FOO=bar\nBAZ=qux\n",
			expected: []api.EnvVarCreateRequest{
				{Key: "FOO", Value: "bar"},
				{Key: "BAZ", Value: "qux"},
			},
		},
		{
			name:    "skip comments and blanks",
			content: "# This is a comment\n\nFOO=bar\n# Another comment\nBAZ=qux\n",
			expected: []api.EnvVarCreateRequest{
				{Key: "FOO", Value: "bar"},
				{Key: "BAZ", Value: "qux"},
			},
		},
		{
			name:    "strip double quotes",
			content: `DATABASE_URL="postgres://localhost/db"` + "\n",
			expected: []api.EnvVarCreateRequest{
				{Key: "DATABASE_URL", Value: "postgres://localhost/db"},
			},
		},
		{
			name:    "strip single quotes",
			content: "API_KEY='sk-123abc'\n",
			expected: []api.EnvVarCreateRequest{
				{Key: "API_KEY", Value: "sk-123abc"},
			},
		},
		{
			name:    "preserve unquoted trailing or mismatched quotes",
			content: "PASS=abc\"\nSINGLE=xyz'\nMIX=\"abc'\n",
			expected: []api.EnvVarCreateRequest{
				{Key: "PASS", Value: `abc"`},
				{Key: "SINGLE", Value: "xyz'"},
				{Key: "MIX", Value: `"abc'`},
			},
		},
		{
			name:    "strip only one matching outer quote pair for nested quotes",
			content: "VAL='\"x\"'\n",
			expected: []api.EnvVarCreateRequest{
				{Key: "VAL", Value: `"x"`},
			},
		},
		{
			name:    "value with equals sign",
			content: "CONNECTION=host=localhost port=5432\n",
			expected: []api.EnvVarCreateRequest{
				{Key: "CONNECTION", Value: "host=localhost port=5432"},
			},
		},
		{
			name:     "empty file",
			content:  "",
			expected: nil,
		},
		{
			name:     "only comments",
			content:  "# comment 1\n# comment 2\n",
			expected: nil,
		},
		{
			name:    "whitespace around keys",
			content: "  FOO = bar  \n",
			expected: []api.EnvVarCreateRequest{
				{Key: "FOO", Value: " bar"},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Write temp .env file.
			dir := t.TempDir()
			path := filepath.Join(dir, ".env")
			if err := os.WriteFile(path, []byte(tt.content), 0o644); err != nil {
				t.Fatal(err)
			}

			vars, err := parseEnvFile(path)
			if err != nil {
				t.Fatalf("parseEnvFile() error = %v", err)
			}

			if len(vars) != len(tt.expected) {
				t.Fatalf("got %d vars, want %d", len(vars), len(tt.expected))
			}

			for i, v := range vars {
				if v.Key != tt.expected[i].Key {
					t.Errorf("var[%d].Key = %q, want %q", i, v.Key, tt.expected[i].Key)
				}
				if v.Value != tt.expected[i].Value {
					t.Errorf("var[%d].Value = %q, want %q", i, v.Value, tt.expected[i].Value)
				}
			}
		})
	}
}

func TestParseEnvFile_NotFound(t *testing.T) {
	_, err := parseEnvFile("/nonexistent/.env")
	if err == nil {
		t.Fatal("expected error for missing file")
	}
}

func TestUpsertServiceEnvVars_DuplicateKeysCreateThenUpdate(t *testing.T) {
	const serviceID = "svc-dup-1"
	var creates, updates int
	var lastPatchedID, lastPatchedVal string

	setupTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/services/"+serviceID+"/env-vars":
			_ = json.NewEncoder(w).Encode([]api.EnvVar{})
		case r.Method == http.MethodPost && r.URL.Path == "/api/services/"+serviceID+"/env-vars":
			creates++
			var req api.EnvVarCreateRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(api.EnvVar{
				ID:    "created-id-1",
				Key:   req.Key,
				Value: req.Value,
			})
		case r.Method == http.MethodPatch && strings.HasPrefix(r.URL.Path, "/api/services/env-vars/"):
			updates++
			lastPatchedID = strings.TrimPrefix(r.URL.Path, "/api/services/env-vars/")
			var req api.EnvVarUpdateRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			if req.Value != nil {
				lastPatchedVal = *req.Value
			}
			_ = json.NewEncoder(w).Encode(api.EnvVar{
				ID:    lastPatchedID,
				Key:   "FOO",
				Value: lastPatchedVal,
			})
		default:
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))

	created, updated, last, err := upsertServiceEnvVars(newClient(), serviceID, []api.EnvVarCreateRequest{
		{Key: "FOO", Value: "from-file"},
		{Key: "FOO", Value: "from-cli"},
	}, false)
	if err != nil {
		t.Fatalf("upsertServiceEnvVars() unexpected error: %v", err)
	}
	if created != 1 || updated != 1 {
		t.Errorf("got created=%d updated=%d, want created=1 updated=1", created, updated)
	}
	if creates != 1 || updates != 1 {
		t.Errorf("HTTP calls: creates=%d updates=%d, want 1 and 1", creates, updates)
	}
	if lastPatchedID != "created-id-1" || lastPatchedVal != "from-cli" {
		t.Errorf("patched id=%q val=%q, want created-id-1 / from-cli", lastPatchedID, lastPatchedVal)
	}
	if last == nil || last.Value != "from-cli" {
		t.Errorf("lastResult = %+v, want Value=from-cli", last)
	}
}

func TestUpsertServiceEnvVars_PropagatesWriteErrors(t *testing.T) {
	const projectID = "proj-err-1"
	const svcOK = "svc-ok-1"
	const svcFail = "svc-fail-1"

	setupTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/projects":
			_ = json.NewEncoder(w).Encode([]api.Project{{ID: projectID, Name: "ErrProj", Slug: "err-proj"}})
		case r.Method == http.MethodGet && r.URL.Path == "/api/services/"+projectID+"/services":
			_ = json.NewEncoder(w).Encode([]api.Service{
				{ID: svcOK, ProjectID: projectID, Name: "ok-svc"},
				{ID: svcFail, ProjectID: projectID, Name: "fail-svc"},
			})
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/env-vars"):
			_ = json.NewEncoder(w).Encode([]api.EnvVar{})
		case r.Method == http.MethodPost && r.URL.Path == "/api/services/"+svcOK+"/env-vars":
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(api.EnvVar{ID: "v-ok", Key: "A", Value: "1"})
		case r.Method == http.MethodPost && r.URL.Path == "/api/services/"+svcFail+"/env-vars":
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"detail":"db write failed"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))

	// Direct call must return non-nil error.
	_, _, _, err := upsertServiceEnvVars(newClient(), svcFail, []api.EnvVarCreateRequest{
		{Key: "A", Value: "1"},
	}, false)
	if err == nil {
		t.Fatal("expected upsertServiceEnvVars to return error on failed write")
	}

	// --project batch must not count the failed service as updated and must exit with error.
	resetFlags(envSetCmd.Flags())
	output.Format = "json"
	if err := envSetCmd.Flags().Set("project", "err-proj"); err != nil {
		t.Fatal(err)
	}

	out, runErr := captureStdout(t, func() error {
		return envSetCmd.RunE(envSetCmd, []string{"A=1"})
	})
	if runErr == nil {
		t.Fatal("expected env set --project to return error when a service fails")
	}

	var summary struct {
		ServicesUpdated int                   `json:"services_updated"`
		ServicesTotal   int                   `json:"services_total"`
		Results         []serviceEnvSetResult `json:"results"`
	}
	if err := json.Unmarshal([]byte(out), &summary); err != nil {
		t.Fatalf("invalid JSON output: %v\nstdout=%q", err, out)
	}
	if summary.ServicesUpdated != 1 || summary.ServicesTotal != 2 {
		t.Errorf("got services_updated=%d total=%d, want 1/2", summary.ServicesUpdated, summary.ServicesTotal)
	}
	if len(summary.Results) != 2 || summary.Results[1].Error == "" {
		t.Errorf("expected error recorded on second service result, got %+v", summary.Results)
	}
}
