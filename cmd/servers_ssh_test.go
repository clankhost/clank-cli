package cmd

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/clankhost/clank-cli/internal/api"
)

func sshExit(t *testing.T, code int) error {
	t.Helper()
	shell, flag := "sh", "-c"
	if runtime.GOOS == "windows" {
		shell, flag = "cmd", "/c"
	}
	return exec.Command(shell, flag, "exit "+strconv.Itoa(code)).Run()
}

func TestAddServerOverSSH(t *testing.T) {
	const install = "curl -fsSL https://clank.host/api/install.sh | CLANK_ENROLL_TOKEN=tok_secret sh"
	tests := []struct {
		name     string
		target   string
		check    error // result of the check on the server
		install  error // result of the install command
		statuses []string
		want     string // empty means success
		created  bool
		deleted  bool
	}{
		{name: "online after a moment", target: "root@h", statuses: []string{"pending", "online"}, created: true},
		{name: "option instead of a server", target: "-oProxyCommand=x", want: "--ssh needs a server"},
		{name: "unreachable", target: "root@h", check: sshExit(t, 255), want: "'ssh root@h' works"},
		{name: "no ssh", target: "root@h", check: exec.ErrNotFound, want: "ssh is not installed"},
		{name: "sudo needs a password", target: "me@h", check: sshExit(t, sshNoRoot), want: "cannot use sudo"},
		{name: "already connected", target: "root@h", check: sshExit(t, sshConnected), want: "already connected"},
		{name: "install fails", target: "root@h", install: sshExit(t, sshNotEnrolled), statuses: []string{"pending"}, want: "did not finish", created: true, deleted: true},
		{name: "connection drops but the agent connects", target: "root@h", install: sshExit(t, 255), statuses: []string{"pending", "online"}, created: true},
		{name: "enrolled but the service fails", target: "root@h", install: sshExit(t, 1), statuses: []string{"pending"}, want: "has not come online", created: true},
		{name: "never online", target: "root@h", statuses: []string{"pending"}, want: "has not come online", created: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			created, deleted, polls := false, false, 0
			setupTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.Method {
				case http.MethodPost:
					created = true
					_ = json.NewEncoder(w).Encode(api.EnrollmentToken{ServerID: "srv-1", InstallCommand: install})
				case http.MethodDelete:
					deleted = true
					w.WriteHeader(http.StatusNoContent)
				default:
					status := tt.statuses[min(polls, len(tt.statuses)-1)]
					polls++
					_ = json.NewEncoder(w).Encode(api.Server{ID: "srv-1", Name: "my-host", Status: status})
				}
			}))
			prevRun, prevTimeout := runSSH, serverOnlineTimeout
			t.Cleanup(func() { runSSH, serverOnlineTimeout = prevRun, prevTimeout })
			serverOnlineTimeout = 50 * time.Millisecond
			runSSH = func(_ context.Context, target, script string, _ io.Writer) error {
				if target != tt.target {
					t.Errorf("target = %q", target)
				}
				if script == installScript(install) {
					return tt.install
				}
				return tt.check
			}

			_ = serversAddCmd.Flags().Set("ssh", tt.target)
			t.Cleanup(func() { resetFlags(serversAddCmd.Flags()) })
			out, err := captureStdout(t, func() error { return serversAddCmd.RunE(serversAddCmd, []string{"my-host"}) })
			if tt.want == "" && (err != nil || !strings.Contains(out, "my-host is online")) {
				t.Errorf("err = %v, out = %q", err, out)
			}
			if tt.want != "" && (err == nil || !strings.Contains(err.Error(), tt.want)) {
				t.Errorf("err = %v, want %q", err, tt.want)
			}
			if created != tt.created || deleted != tt.deleted {
				t.Errorf("created = %v, deleted = %v", created, deleted)
			}
			if strings.Contains(out, "tok_secret") {
				t.Error("the token was printed")
			}
		})
	}
}

// The scripts run in a real shell, with the file they look for moved to a temp folder.
func TestInstallScriptNoticesAFailedDownload(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no sh")
	}
	config := filepath.ToSlash(filepath.Join(t.TempDir(), "config.yaml"))
	run := func(command string) int {
		script := strings.ReplaceAll(installScript(command), "/etc/clank-agent/config.yaml", config)
		c := exec.Command(sh)
		c.Stdin = strings.NewReader(strings.ReplaceAll(script, "sudo -n", "") + "\n")
		return exitCode(c.Run())
	}
	if got := run("false | sh"); got != sshNotEnrolled {
		t.Errorf("failed download: exit %d", got)
	}
	if got := run("echo 'touch " + config + "; exit 3' | sh"); got != 3 {
		t.Errorf("enrolled, then failed: exit %d", got)
	}
	if got := run("true | sh"); got != 0 {
		t.Errorf("enrolled: exit %d", got)
	}
}
