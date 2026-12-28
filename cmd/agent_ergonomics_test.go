package cmd

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/clankhost/clank-cli/internal/api"
	"github.com/clankhost/clank-cli/internal/output"
)

const testSvcID = "11111111-1111-4111-8111-111111111111"

// jsonServer serves fixed JSON bodies by "METHOD path" and records request bodies.
func jsonServer(t *testing.T, routes map[string]any) map[string][]map[string]any {
	t.Helper()
	seen := map[string][]map[string]any{}
	setupTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := r.Method + " " + r.URL.Path
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		seen[key] = append(seen[key], body)
		resp, ok := routes[key]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"detail":"not found"}`))
			return
		}
		_ = json.NewEncoder(w).Encode(resp)
	}))
	return seen
}

func services(names ...string) []api.Service {
	var out []api.Service
	for i, n := range names {
		id := testSvcID
		if i > 0 {
			id = strings.Replace(testSvcID, "1", "2", i)
		}
		out = append(out, api.Service{ID: id, Name: n, Slug: n})
	}
	return out
}

func TestEnvSetKeepsExistingSecret(t *testing.T) {
	for _, tt := range []struct {
		name  string
		flags []string
		want  any // is_secret sent; nil means omitted
	}{
		{"unspecified", nil, nil},
		{"explicit true", []string{"--secret"}, true},
		{"explicit false", []string{"--secret=false"}, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			seen := jsonServer(t, map[string]any{
				"GET /api/services":                            services("web"),
				"GET /api/services/" + testSvcID + "/env-vars": []api.EnvVar{{ID: "v1", Key: "API_KEY", IsSecret: true}},
				"PATCH /api/services/env-vars/v1":              api.EnvVar{ID: "v1", Key: "API_KEY"},
			})
			resetFlags(envSetCmd.Flags())
			if err := envSetCmd.ParseFlags(tt.flags); err != nil {
				t.Fatal(err)
			}
			if _, err := captureStdout(t, func() error { return envSetCmd.RunE(envSetCmd, []string{"web", "API_KEY=x"}) }); err != nil {
				t.Fatal(err)
			}
			patches := seen["PATCH /api/services/env-vars/v1"]
			if len(patches) != 1 || patches[0]["is_secret"] != tt.want {
				t.Errorf("patches = %v, want is_secret=%v", patches, tt.want)
			}
		})
	}
}

func TestParseEnvValue(t *testing.T) {
	for in, want := range map[string]string{
		`plain`:                 "plain",
		`value # comment`:       "value",
		`https://x/#anchor`:     "https://x/#anchor",
		`"quoted # kept" # not`: "quoted # kept",
		`"line1\nline2"`:        "line1\nline2",
		`'raw\n'`:               `raw\n`,
		`"unterminated`:         `"unterminated`,
		``:                      "",
	} {
		if got := parseEnvValue(in); got != want {
			t.Errorf("parseEnvValue(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestNormalizeRepoURL(t *testing.T) {
	for in, want := range map[string]string{
		"acme/app":                           "https://github.com/acme/app",
		"git@github.com:acme/app.git":        "https://github.com/acme/app",
		"ssh://git@gitlab.com/a/b/c.git":     "https://gitlab.com/a/b/c",
		"https://github.com/acme/app":        "https://github.com/acme/app",
		"https://bitbucket.org/acme/app.git": "https://bitbucket.org/acme/app.git",
	} {
		if got := normalizeRepoURL(in); got != want {
			t.Errorf("normalizeRepoURL(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestServicesCreateSendsOnlyWhatWasAsked(t *testing.T) {
	const projectID = "33333333-3333-4333-8333-333333333333"
	post := "POST /api/services/" + projectID + "/services"
	seen := jsonServer(t, map[string]any{
		"POST /api/github-app/default-branch": map[string]any{"branch": "master", "detected": true},
		post:                                  services("web")[0],
	})
	run := func(flags ...string) map[string]any {
		t.Helper()
		resetFlags(servicesCreateCmd.Flags())
		if err := servicesCreateCmd.ParseFlags(append([]string{"--project", projectID, "--name", "web", "--repo", "acme/app"}, flags...)); err != nil {
			t.Fatal(err)
		}
		if _, err := captureStdout(t, func() error { return servicesCreateCmd.RunE(servicesCreateCmd, nil) }); err != nil {
			t.Fatal(err)
		}
		return seen[post][len(seen[post])-1]
	}

	body := run()
	for _, key := range []string{"port", "health_check_path", "is_public"} {
		if v, ok := body[key]; ok {
			t.Errorf("%s = %v sent, want omitted so the platform detects it", key, v)
		}
	}
	if body["branch"] != "master" || body["repo_url"] != "https://github.com/acme/app" {
		t.Errorf("body = %v", body)
	}

	body = run("--port", "3000", "--health-check-path", "", "--private", "--branch", "dev")
	if body["port"] != 3000.0 || body["health_check_path"] != "" || body["is_public"] != false || body["branch"] != "dev" {
		t.Errorf("body = %v", body)
	}
}

func TestDeleteRefusesIDPrefix(t *testing.T) {
	jsonServer(t, map[string]any{"GET /api/services": services("web")})
	if _, err := resolveServiceID(newClient(), "1111"); err != nil {
		t.Errorf("prefix should resolve for ordinary commands: %v", err)
	}
	if _, err := resolveServiceIDExact(newClient(), "1111"); err == nil {
		t.Error("prefix must not resolve for destructive commands")
	}
}

func TestResolveProjectAmbiguousName(t *testing.T) {
	jsonServer(t, map[string]any{"GET /api/projects": []api.Project{
		{ID: "a", Name: "Shop", Slug: "shop-1"}, {ID: "b", Name: "Shop", Slug: "shop-2"},
	}})
	if _, err := resolveProjectID(newClient(), "shop"); err == nil || !strings.Contains(err.Error(), "ambiguous") {
		t.Errorf("err = %v, want ambiguous", err)
	}
	if id, err := resolveProjectID(newClient(), "shop-2"); err != nil || id != "b" {
		t.Errorf("slug lookup = %q, %v", id, err)
	}
}

func TestOpenPrefersPrimaryEndpoint(t *testing.T) {
	a, b := "https://a.example", "https://b.example"
	jsonServer(t, map[string]any{
		"GET /api/services/" + testSvcID + "/endpoints": []api.Endpoint{{URL: &a}, {URL: &b, IsPrimary: true}},
	})
	output.Format = "json"
	out, err := captureStdout(t, func() error { return runOpen(openCmd, []string{testSvcID}) })
	if err != nil || !strings.Contains(out, b) {
		t.Errorf("out = %q, err = %v", out, err)
	}
}

func TestEndpointsCreateByName(t *testing.T) {
	url := "https://web.example"
	path := "POST /api/services/" + testSvcID + "/endpoints"
	seen := jsonServer(t, map[string]any{
		"GET /api/services": services("web"),
		path:                api.Endpoint{ID: "e1", URL: &url},
	})
	resetFlags(endpointsCreateCmd.Flags())
	if _, err := captureStdout(t, func() error { return endpointsCreateCmd.RunE(endpointsCreateCmd, []string{"web"}) }); err != nil {
		t.Fatal(err)
	}
	if got := seen[path][0]["provider"]; got != "public_direct" {
		t.Errorf("provider = %v", got)
	}
}

func TestLogsJSONIsFinite(t *testing.T) {
	var query string
	setupTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query = r.URL.RawQuery
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "event: runtime_log\ndata: {\"line\":\"hello\"}\n\n")
	}))
	resetFlags(logsCmd.Flags())
	output.Format = "json"
	out, err := captureStdout(t, func() error { return runLogs(logsCmd, []string{testSvcID}) })
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(query, "until=") {
		t.Errorf("query = %q, want an end time so the stream ends", query)
	}
	var got struct{ Lines []string }
	if err := json.Unmarshal([]byte(out), &got); err != nil || len(got.Lines) != 1 || got.Lines[0] != "hello" {
		t.Errorf("out = %q, err = %v", out, err)
	}
}

func TestWaitStopsOnUnauthorized(t *testing.T) {
	setupTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	if _, code := waitForDeployment(newClient(), "dep", 30, true); code != 1 {
		t.Errorf("code = %d, want 1", code)
	}
}

func TestWaitErrorExitCodes(t *testing.T) {
	dep := &api.Deployment{ID: "d", Status: "building"}
	if err := waitError(dep, 2, 5); ExitCode(err) != 2 {
		t.Errorf("timeout exit code = %d, want 2", ExitCode(err))
	}
	if err := waitError(&api.Deployment{ID: "d", Status: "pending"}, 2, 5); ExitCode(err) != 2 || !strings.Contains(err.Error(), "servers list") {
		t.Errorf("pending timeout = %v, want exit code 2 and a pointer to the server", err)
	}
	if ExitCode(errors.New("x")) != 1 || ExitCode(nil) != 0 || waitError(dep, 0, 5) != nil {
		t.Error("unexpected exit code mapping")
	}
}

func TestPrintErrorJSON(t *testing.T) {
	prev, prevErr := output.Format, os.Stderr
	r, w, _ := os.Pipe()
	os.Stderr, output.Format = w, "json"
	t.Cleanup(func() { os.Stderr, output.Format = prevErr, prev })
	printError(&api.APIError{StatusCode: 402, Detail: "limit", ErrorType: "plan_limit_exceeded", Hint: "upgrade"})
	_ = w.Close()
	data, _ := io.ReadAll(r)
	var got struct {
		Error struct {
			Message    string
			Type       string
			Hint       string
			StatusCode int `json:"status_code"`
		}
	}
	if err := json.Unmarshal(bytes.TrimSpace(data), &got); err != nil {
		t.Fatalf("%s: %v", data, err)
	}
	if e := got.Error; e.StatusCode != 402 || e.Type != "plan_limit_exceeded" || e.Hint != "upgrade" || strings.Contains(e.Message, "Hint") {
		t.Errorf("got %+v", e)
	}
}

func TestInit(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	resetFlags(initCmd.Flags())
	if _, err := captureStdout(t, func() error { return runInit(initCmd, nil) }); err == nil {
		t.Error("init must fail when nothing is detected")
	}

	if err := os.WriteFile("package.json", []byte(`{"scripts":{"build":"next build"},"dependencies":{"next":"16"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	for range 2 { // the second run must leave the file alone
		if _, err := captureStdout(t, func() error { return runInit(initCmd, nil) }); err != nil {
			t.Fatal(err)
		}
	}
	data, err := os.ReadFile("clank.toml")
	if err != nil {
		t.Fatal(err)
	}
	parsed, errs := parseAndValidateClankToml(data)
	if len(errs) > 0 || parsed.Service.Port == nil || *parsed.Service.Port != 3000 {
		t.Errorf("clank.toml = %s, errs = %v", data, errs)
	}
	if _, err := os.Stat(filepath.Join(dir, "Dockerfile")); err == nil {
		t.Error("init must not write a Dockerfile")
	}
}
