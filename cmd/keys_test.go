package cmd

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/clankhost/clank-cli/internal/api"
	"github.com/clankhost/clank-cli/internal/output"
)

func TestParseExpiry(t *testing.T) {
	for in, want := range map[string]int{"": 0, "12h": 12, "7d": 168, "366d": 8784} {
		if got, err := parseExpiry(in); err != nil || got != want {
			t.Errorf("parseExpiry(%q) = %d, %v", in, got, err)
		}
	}
	for _, in := range []string{"d", "7", "0d", "-1d", "367d", "1w", "7 d"} {
		if _, err := parseExpiry(in); err == nil {
			t.Errorf("parseExpiry(%q) should fail", in)
		}
	}
}

func TestKeysCreateRequests(t *testing.T) {
	var got *api.CreateAccessKeyRequest
	setupTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/projects" {
			_ = json.NewEncoder(w).Encode([]api.Project{{ID: shipProjID, Name: "Shop", Slug: "shop"}})
			return
		}
		got = &api.CreateAccessKeyRequest{}
		_ = json.NewDecoder(r.Body).Decode(got)
		_ = json.NewEncoder(w).Encode(api.AccessKey{Key: "clankp_x"})
	}))
	output.Format = "json"

	tests := []struct {
		flags map[string]string
		want  *api.CreateAccessKeyRequest // nil means refused before any request
	}{
		{map[string]string{"project": "shop"}, &api.CreateAccessKeyRequest{Name: "Agent for shop", ProjectID: shipProjID, AccessLevel: "deploy"}},
		{map[string]string{"project": "shop", "level": "read", "expires": "7d"}, &api.CreateAccessKeyRequest{Name: "Agent for shop", ProjectID: shipProjID, AccessLevel: "read", ExpiresInHours: 168}},
		{map[string]string{"full": "true"}, &api.CreateAccessKeyRequest{Name: "Full access"}},
		{map[string]string{}, nil},
		{map[string]string{"full": "true", "project": "shop"}, nil},
		{map[string]string{"full": "true", "level": "read"}, nil},
		{map[string]string{"project": "shop", "level": "admin"}, nil},
	}
	for _, tt := range tests {
		resetFlags(keysCreateCmd.Flags())
		got = nil
		for k, v := range tt.flags {
			_ = keysCreateCmd.Flags().Set(k, v)
		}
		err := keysCreateCmd.RunE(keysCreateCmd, nil)
		if tt.want == nil {
			if err == nil || got != nil {
				t.Errorf("%v: err = %v, request = %+v", tt.flags, err, got)
			}
		} else if err != nil || got == nil || *got != *tt.want {
			t.Errorf("%v: err = %v, request = %+v", tt.flags, err, got)
		}
	}
	resetFlags(keysCreateCmd.Flags())
}

func TestLimitedKeyIsSentAsAKey(t *testing.T) {
	var auth, cookie string
	setupTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth, cookie = r.Header.Get("Authorization"), r.Header.Get("Cookie")
		_, _ = w.Write([]byte("{}"))
	}))
	cfg.Token = "clankp_abc"
	if _, err := api.Me(newClient()); err != nil {
		t.Fatal(err)
	}
	if auth != "Bearer clankp_abc" || cookie != "" {
		t.Errorf("auth = %q, cookie = %q", auth, cookie)
	}
}
