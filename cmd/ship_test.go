package cmd

import (
	"archive/tar"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/clankhost/clank-cli/internal/api"
	"github.com/clankhost/clank-cli/internal/output"
)

const (
	shipProjID   = "11111111-1111-4111-8111-111111111111"
	shipSvcID    = "22222222-2222-4222-8222-222222222222"
	shipServerID = "33333333-3333-4333-8333-333333333333"
)

// fakeClank is a small in-memory Clank API.
type fakeClank struct {
	t        *testing.T
	servers  []api.Server
	projects []api.Project
	service  *api.Service
	env      []api.EnvVar
	status   string // final deployment status
	errMsg   string
	calls    []string // state-changing calls
	uploaded []string
	url      string
	key      *api.KeyLimits
}

func newFakeClank(t *testing.T) *fakeClank {
	f := &fakeClank{t: t, status: "active", servers: []api.Server{{ID: shipServerID, Name: "home", Slug: "home", Status: "online"}}}
	setupTestServer(t, f)
	f.url = cfg.BaseURL + "/live"
	resetFlags(shipCmd.Flags())
	prevDelay, prevTries := urlCheckDelay, urlCheckTries
	urlCheckDelay, urlCheckTries = time.Millisecond, 2
	t.Cleanup(func() { urlCheckDelay, urlCheckTries = prevDelay, prevTries; resetFlags(shipCmd.Flags()) })
	output.Format = "json"
	return f
}

func (f *fakeClank) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	reply := func(v any) { _ = json.NewEncoder(w).Encode(v) }
	if r.Method != http.MethodGet {
		f.calls = append(f.calls, r.Method+" "+r.URL.Path)
	}
	svcPath := "/api/services/" + shipSvcID
	dep := map[string]any{"id": "dep1", "service_id": shipSvcID, "status": f.status}
	if f.errMsg != "" {
		dep["error_message"] = f.errMsg
	}
	switch r.Method + " " + r.URL.Path {
	case "GET /live":
		w.WriteHeader(404) // an API without a home page still counts as live
	case "GET /api/auth/me":
		reply(api.UserResponse{ID: "u1", AccessKey: f.key})
	case "GET /api/projects":
		reply(f.projects)
	case "POST /api/projects":
		reply(api.Project{ID: shipProjID, Name: "demo"})
	case "GET /api/servers/":
		reply(f.servers)
	case "GET /api/services/" + shipProjID + "/services":
		if f.service != nil {
			reply([]api.Service{*f.service})
		} else {
			reply([]api.Service{})
		}
	case "POST /api/services/" + shipProjID + "/services":
		var req api.CreateServiceRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		if !req.UploadSource || req.ServerID != shipServerID || req.Port != 0 {
			f.t.Errorf("create service request = %+v", req)
		}
		f.service = f.newService(req.Name)
		reply(f.service)
	case "GET " + svcPath:
		if f.service == nil {
			http.Error(w, `{"detail":"Service not found"}`, 404)
			return
		}
		reply(f.service)
	case "POST " + svcPath + "/source":
		f.readUpload(r)
		reply(map[string]any{"sha": "abc", "files": len(f.uploaded), "bytes": 1, "port": 8080})
	case "POST " + svcPath + "/deploy", "GET /api/deployments/dep1":
		reply(dep)
	case "GET /api/deployments/dep1/logs":
		reply(map[string]any{"lines": []string{"step 1", "npm ERR! boom"}})
	case "GET " + svcPath + "/endpoints":
		reply([]map[string]any{{"id": "e", "url": f.url, "is_primary": true, "status": "active"}})
	case "GET " + svcPath + "/env-vars", "GET " + svcPath + "/env":
		reply(f.env)
	case "POST " + svcPath + "/env-vars", "POST " + svcPath + "/env":
		var v api.EnvVarCreateRequest
		_ = json.NewDecoder(r.Body).Decode(&v)
		if !v.IsSecret {
			f.t.Errorf("%s was not set as a secret", v.Key)
		}
		reply(api.EnvVar{ID: "v", Key: v.Key})
	default:
		http.Error(w, `{"detail":"unexpected `+r.Method+" "+r.URL.Path+`"}`, 404)
	}
}

func (f *fakeClank) newService(name string) *api.Service {
	server := shipServerID
	return &api.Service{
		ID: shipSvcID, ProjectID: shipProjID, Name: name, Slug: name, ServerID: &server,
		RepoURL: "https://clank.test/api/source/" + shipSvcID + ".git",
	}
}

func (f *fakeClank) readUpload(r *http.Request) {
	file, _, err := r.FormFile("archive")
	if err != nil {
		f.t.Fatal(err)
	}
	gz, err := gzip.NewReader(file)
	if err != nil {
		f.t.Fatal(err)
	}
	f.uploaded = nil
	for tr := tar.NewReader(gz); ; {
		h, err := tr.Next()
		if err == io.EOF {
			return
		}
		if err != nil {
			f.t.Fatal(err)
		}
		f.uploaded = append(f.uploaded, h.Name)
	}
}

func shipProject(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "Demo App")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if files == nil {
		files = map[string]string{"package.json": `{"scripts":{"start":"node i.js"},"dependencies":{"express":"5"}}`}
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func runShipJSON(t *testing.T, dir string, out any) error {
	t.Helper()
	stdout, err := captureStdout(t, func() error { return runShip(shipCmd, []string{dir}) })
	if out != nil {
		if jsonErr := json.Unmarshal([]byte(stdout), out); jsonErr != nil {
			t.Fatalf("stdout is not one JSON object: %v\n%s\nerr: %v", jsonErr, stdout, err)
		}
	}
	return err
}

func TestShipFirstDeployThenAgain(t *testing.T) {
	f := newFakeClank(t)
	dir := shipProject(t, nil)
	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte("KEY=1"), 0o644); err != nil {
		t.Fatal(err)
	}

	var got shipResult
	if err := runShipJSON(t, dir, &got); err != nil {
		t.Fatal(err)
	}
	if got.URL != f.url || !got.Verified || got.Status != "active" {
		t.Errorf("result = %+v", got)
	}
	if fmt.Sprint(f.uploaded) != "[package.json]" || fmt.Sprint(got.Skipped) != "[.env]" {
		t.Errorf("uploaded %v, skipped %v", f.uploaded, got.Skipped)
	}

	// The second run finds the service through .clank/link.json, whatever it is called.
	f.calls, f.service.Name = nil, "renamed"
	if err := runShipJSON(t, dir, &got); err != nil {
		t.Fatal(err)
	}
	want := "[POST /api/services/" + shipSvcID + "/source POST /api/services/" + shipSvcID + "/deploy]"
	if fmt.Sprint(f.calls) != want {
		t.Errorf("calls = %v, want %v", f.calls, want)
	}
	if fmt.Sprint(f.uploaded) != "[package.json]" {
		t.Errorf("uploaded %v, want no .clank files", f.uploaded)
	}
}

func TestShipPlanChangesNothing(t *testing.T) {
	f := newFakeClank(t)
	dir := shipProject(t, map[string]string{"index.html": "x", ".env.example": "API_KEY=\nPORT=3000\n"})
	_ = shipCmd.Flags().Set("plan", "true")
	var plan shipPlan
	if err := runShipJSON(t, dir, &plan); err != nil {
		t.Fatal(err)
	}
	if !plan.Ready || plan.Service.Name != "demo-app" || plan.Service.Exists || plan.Server.Name != "home" {
		t.Errorf("plan = %+v", plan)
	}
	if len(plan.Needs) != 1 || plan.Needs[0].Code != "ENV_NOT_SET" || fmt.Sprint(plan.Needs[0].Names) != "[API_KEY]" {
		t.Errorf("needs = %+v", plan.Needs)
	}
	if len(f.calls) != 0 {
		t.Errorf("--plan made changes: %v", f.calls)
	}
	if _, err := os.Stat(filepath.Join(dir, ".clank")); !os.IsNotExist(err) {
		t.Error("--plan wrote .clank")
	}
}

func TestShipWithLimitedKeyUsesItsProject(t *testing.T) {
	f := newFakeClank(t)
	f.projects = []api.Project{{ID: shipProjID, Name: "shop", Slug: "shop"}}
	f.key = &api.KeyLimits{ProjectID: shipProjID, AccessLevel: "deploy"}
	dir := shipProject(t, nil)

	var result map[string]any
	if err := runShipJSON(t, dir, &result); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(strings.Join(f.calls, " "), "POST /api/projects") {
		t.Errorf("created a project: %v", f.calls)
	}

	resetFlags(shipCmd.Flags())
	_ = shipCmd.Flags().Set("project", "other")
	_ = shipCmd.Flags().Set("plan", "true")
	var plan shipPlan
	_ = runShipJSON(t, dir, &plan)
	if plan.Ready || len(plan.Needs) != 1 || plan.Needs[0].Code != "PROJECT_NOT_ALLOWED" {
		t.Errorf("plan = %+v", plan)
	}

	resetFlags(shipCmd.Flags())
	_ = shipCmd.Flags().Set("plan", "true")
	f.key.AccessLevel = "read"
	plan = shipPlan{}
	_ = runShipJSON(t, dir, &plan)
	if plan.Ready || len(plan.Needs) != 1 || plan.Needs[0].Code != "READ_ONLY_KEY" {
		t.Errorf("plan = %+v", plan)
	}
}

func TestShipEnvFile(t *testing.T) {
	newFakeClank(t)
	dir := shipProject(t, map[string]string{"index.html": "x", ".env": "API_KEY=1\n", ".env.example": "API_KEY=\n"})
	_ = shipCmd.Flags().Set("env-file", filepath.Join(dir, ".env"))
	if err := runShipJSON(t, dir, &shipResult{}); err != nil {
		t.Fatal(err)
	}
}

func TestShipStopsBeforeChangingAnything(t *testing.T) {
	online := func(names ...string) (out []api.Server) {
		for i, n := range names {
			out = append(out, api.Server{ID: fmt.Sprint(i), Name: n, Slug: n, Status: "online"})
		}
		return out
	}
	tests := []struct {
		name  string
		code  string
		files map[string]string
		setup func(*fakeClank)
	}{
		{"unknown project type", "NOT_DETECTED", map[string]string{"notes.txt": "x"}, nil},
		{"bad clank.toml", "INVALID_CLANK_TOML", map[string]string{"index.html": "x", "clank.toml": "[service]\nport = 'x'\n"}, nil},
		{"no server", "NO_SERVER", nil, func(f *fakeClank) { f.servers = nil }},
		{"several servers", "CHOOSE_SERVER", nil, func(f *fakeClank) { f.servers = online("a", "b") }},
		{"named server is offline", "SERVER_OFFLINE", nil, func(f *fakeClank) {
			f.servers[0].Status = "offline"
			_ = shipCmd.Flags().Set("server", "home")
		}},
		{"service builds from GitHub", "SERVICE_NOT_UPLOADED", nil, func(f *fakeClank) {
			f.projects = []api.Project{{ID: shipProjID, Name: "demo-app"}}
			f.service = f.newService("demo-app")
			f.service.RepoURL = "https://github.com/o/r"
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFakeClank(t)
			if tt.setup != nil {
				tt.setup(f)
			}
			err := runShipJSON(t, shipProject(t, tt.files), nil)
			var coded *codedError
			if !errors.As(err, &coded) || coded.errType != tt.code || coded.hint == "" {
				t.Errorf("err = %#v, want code %s with a hint", err, tt.code)
			}
			if len(f.calls) != 0 {
				t.Errorf("made changes: %v", f.calls)
			}
		})
	}
}

func TestShipReportsBuildFailure(t *testing.T) {
	f := newFakeClank(t)
	f.status, f.errMsg = "failed", "Build failed: exit status 1"
	var got shipResult
	err := runShipJSON(t, shipProject(t, nil), &got)
	var coded *codedError
	if !errors.As(err, &coded) || coded.errType != "BUILD_FAILED" || ExitCode(err) != 1 {
		t.Errorf("err = %v", err)
	}
	if got.ErrorMessage != f.errMsg || !strings.Contains(fmt.Sprint(got.LogTail), "npm ERR!") {
		t.Errorf("result = %+v", got)
	}
}

func TestShipUnverifiedURL(t *testing.T) {
	f := newFakeClank(t)
	f.url = "http://127.0.0.1:1"
	var got shipResult
	if err := runShipJSON(t, shipProject(t, nil), &got); err != nil {
		t.Fatal(err)
	}
	if got.Verified || got.Note == "" {
		t.Errorf("result = %+v, want unverified with a note", got)
	}
}

func TestClassifyShipFailure(t *testing.T) {
	for _, tt := range []struct {
		status, message string
		code            int
		want            string
	}{
		{"failed", "Clone failed: x", 1, "BUILD_FAILED"},
		{"failed", "Health check failed after 3 tries", 1, "HEALTH_CHECK_FAILED"},
		{"failed", "no space", 1, "DEPLOY_FAILED"},
		{"pending", "", 2, "SERVER_NOT_RESPONDING"},
		{"building", "", 2, "TIMED_OUT"},
		{"building", "", 130, "INTERRUPTED"},
	} {
		if got, _ := classifyShipFailure(tt.status, tt.message, tt.code); got != tt.want {
			t.Errorf("classify(%q, %q, %d) = %s, want %s", tt.status, tt.message, tt.code, got, tt.want)
		}
	}
}

func TestWaitReportsBuildingWhilePending(t *testing.T) {
	events := `[{"event_type":"deployment.created"}]`
	setupTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/events") {
			_, _ = io.WriteString(w, events)
			return
		}
		_, _ = io.WriteString(w, `{"id":"d","status":"pending"}`)
	}))
	if dep, code := waitForDeployment(newClient(), "d", 0, true); code != 2 || dep.Status != "pending" {
		t.Errorf("not picked up: %+v, %d", dep, code)
	}
	events = `[{"event_type":"build.cloning"}]`
	if dep, code := waitForDeployment(newClient(), "d", 0, true); code != 2 || dep.Status != "building" {
		t.Errorf("building: %+v, %d", dep, code)
	}
}
