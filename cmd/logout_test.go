package cmd

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"testing"

	"github.com/clankhost/clank-cli/internal/api"
	"github.com/clankhost/clank-cli/internal/config"
)

func TestLogoutEndsOnlyTheSavedLogin(t *testing.T) {
	t.Setenv("CLANK_TOKEN", "clank_from_env")
	config.SetConfigPath(filepath.Join(t.TempDir(), "config.yaml"))
	t.Cleanup(func() { config.SetConfigPath("") })

	const browser, own = "clank_aaaaaaaabbbb", "clank_ccccccccdddd"
	keys := []api.AccessKey{
		{ID: "browser", Name: "CLI login", KeyPrefix: "clank_aaaaaaaa"},
		{ID: "own", Name: "ci", KeyPrefix: "clank_cccccccc"},
		{ID: "other", Name: "CLI login", KeyPrefix: "clank_eeeeeeee"},
	}
	for _, tt := range []struct {
		name, token string
		status      int
		want        string // the request that ends the login; empty means none
	}{
		{"password session", "session-token", http.StatusOK, "POST /api/auth/logout"},
		{"browser login", browser, http.StatusOK, "DELETE /api/auth/api-keys/browser"},
		{"key the user saved", own, http.StatusOK, ""},
		{"limited key", "clankp_saved", http.StatusOK, ""},
		{"server error", browser, http.StatusInternalServerError, ""},
		{"already revoked", browser, http.StatusUnauthorized, ""},
		{"not logged in", "", http.StatusOK, ""},
	} {
		got := ""
		setupTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			sent := r.Header.Get("Authorization") + r.Header.Get("Cookie")
			if sent != "Bearer "+tt.token && sent != "clank_session="+tt.token {
				t.Errorf("%s: sent %q", tt.name, sent)
			}
			w.WriteHeader(tt.status)
			if r.Method == http.MethodGet {
				_ = json.NewEncoder(w).Encode(keys)
				return
			}
			got = r.Method + " " + r.URL.Path
			_, _ = w.Write([]byte("{}"))
		}))
		if err := config.Save(&config.Config{BaseURL: cfg.BaseURL, Token: tt.token, TeamID: "t1"}); err != nil {
			t.Fatal(err)
		}
		if err := runLogout(logoutCmd, nil); err != nil {
			t.Fatalf("%s: %v", tt.name, err)
		}
		if got != tt.want {
			t.Errorf("%s: request = %q, want %q", tt.name, got, tt.want)
		}
		saved, err := config.ClearLogin()
		if err != nil || saved.Token != "" || saved.TeamID != "" || saved.BaseURL != cfg.BaseURL {
			t.Errorf("%s: still saved: %+v, %v", tt.name, saved, err)
		}
	}
}
