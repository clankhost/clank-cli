package cmd

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/clankhost/clank-cli/internal/api"
	"github.com/clankhost/clank-cli/internal/output"
)

func TestRegistries(t *testing.T) {
	var sent map[string]string
	var deleted string
	setupTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPut && r.URL.Path == "/api/teams/team-1/registries":
			sent = map[string]string{}
			_ = json.NewDecoder(r.Body).Decode(&sent)
			_ = json.NewEncoder(w).Encode(api.Registry{ID: "r1", Registry: "ghcr.io"})
		case r.Method == http.MethodGet:
			_ = json.NewEncoder(w).Encode([]api.Registry{{ID: "r0", Registry: "docker.io"}, {ID: "r1", Registry: "ghcr.io"}})
		case r.Method == http.MethodDelete:
			deleted = r.URL.Path
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	cfg.TeamID = "team-1"
	output.Format = "json"
	t.Cleanup(func() {
		registriesAddCmd.SetIn(nil)
		resetFlags(registriesAddCmd.Flags())
	})

	registriesAddCmd.SetIn(strings.NewReader("tok\n"))
	if err := registriesAddCmd.RunE(registriesAddCmd, []string{"ghcr.io"}); err == nil || sent != nil {
		t.Errorf("without --username: err = %v, sent = %v", err, sent)
	}
	_ = registriesAddCmd.Flags().Set("username", "octo")
	registriesAddCmd.SetIn(strings.NewReader("{\n  \"key\": 1\n}\n"))
	if err := registriesAddCmd.RunE(registriesAddCmd, []string{"ghcr.io"}); err != nil {
		t.Fatal(err)
	}
	if sent["registry"] != "ghcr.io" || sent["username"] != "octo" || sent["password"] != "{\n  \"key\": 1\n}" {
		t.Errorf("sent = %v", sent)
	}
	sent = nil
	registriesAddCmd.SetIn(strings.NewReader(" \n"))
	if err := registriesAddCmd.RunE(registriesAddCmd, []string{"ghcr.io"}); err == nil || sent != nil {
		t.Errorf("empty password: err = %v, sent = %v", err, sent)
	}

	if err := registriesRemoveCmd.RunE(registriesRemoveCmd, []string{"quay.io"}); err == nil || deleted != "" {
		t.Errorf("unknown registry: err = %v, deleted = %q", err, deleted)
	}
	if err := registriesRemoveCmd.RunE(registriesRemoveCmd, []string{"GHCR.io"}); err != nil || deleted != "/api/teams/team-1/registries/r1" {
		t.Errorf("remove: err = %v, deleted = %q", err, deleted)
	}
}
