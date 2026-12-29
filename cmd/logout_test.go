package cmd

import (
	"net/http"
	"path/filepath"
	"testing"

	"github.com/clankhost/clank-cli/internal/config"
)

func TestLogoutEndsTheSavedSessionOnly(t *testing.T) {
	t.Setenv("CLANK_TOKEN", "clank_from_env")
	config.SetConfigPath(filepath.Join(t.TempDir(), "config.yaml"))
	t.Cleanup(func() { config.SetConfigPath("") })

	for _, tt := range []struct {
		token  string
		status int
		want   string // cookie sent to /api/auth/logout; empty means no request
	}{
		{"session-token", http.StatusOK, "clank_session=session-token"},
		{"session-token", http.StatusInternalServerError, "clank_session=session-token"},
		{"clankp_saved", http.StatusOK, ""},
		{"", http.StatusOK, ""},
	} {
		cookie := ""
		setupTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodPost || r.URL.Path != "/api/auth/logout" {
				t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			}
			cookie = r.Header.Get("Cookie")
			w.WriteHeader(tt.status)
			_, _ = w.Write([]byte("{}"))
		}))
		if err := config.Save(&config.Config{BaseURL: cfg.BaseURL, Token: tt.token, TeamID: "t1"}); err != nil {
			t.Fatal(err)
		}
		if err := runLogout(logoutCmd, nil); err != nil {
			t.Fatalf("%q: %v", tt.token, err)
		}
		if cookie != tt.want {
			t.Errorf("%q: cookie = %q, want %q", tt.token, cookie, tt.want)
		}
		saved, err := config.ClearLogin()
		if err != nil || saved.Token != "" || saved.TeamID != "" || saved.BaseURL != cfg.BaseURL {
			t.Errorf("%q: still saved: %+v, %v", tt.token, saved, err)
		}
	}
}
