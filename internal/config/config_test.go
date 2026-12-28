package config

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestLoadDefaults(t *testing.T) {
	// Loading from a nonexistent path should return defaults.
	cfg, err := Load(filepath.Join(t.TempDir(), "nonexistent.yaml"))
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}

	if cfg.BaseURL != DefaultBaseURL {
		t.Errorf("expected default BaseURL %q, got %q", DefaultBaseURL, cfg.BaseURL)
	}
	if cfg.Token != "" {
		t.Errorf("expected empty token, got %q", cfg.Token)
	}
}

func TestEnvVarOverride(t *testing.T) {
	t.Setenv("CLANK_URL", "https://custom.example.com")
	cfg, err := Load(filepath.Join(t.TempDir(), "nonexistent.yaml"))
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}

	if cfg.BaseURL != "https://custom.example.com" {
		t.Errorf("expected CLANK_URL override, got %q", cfg.BaseURL)
	}
}

func TestSaveAndLoad(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.yaml")

	original := &Config{
		BaseURL: "https://test.example.com",
		Token:   "test-jwt-token-value",
		TeamID:  "team-123",
	}
	if err := SaveTo(cfgPath, original); err != nil {
		t.Fatalf("SaveTo failed: %v", err)
	}

	// Ensure no temp files were left behind.
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("ReadDir failed: %v", err)
	}
	if len(entries) != 1 || entries[0].Name() != "config.yaml" {
		t.Fatalf("unexpected files in config dir: %v", entries)
	}

	// Load it back.
	loaded, err := Load(cfgPath)
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}

	if loaded.BaseURL != original.BaseURL {
		t.Errorf("BaseURL: expected %q, got %q", original.BaseURL, loaded.BaseURL)
	}
	if loaded.Token != original.Token {
		t.Errorf("Token: expected %q, got %q", original.Token, loaded.Token)
	}
	if loaded.TeamID != original.TeamID {
		t.Errorf("TeamID: expected %q, got %q", original.TeamID, loaded.TeamID)
	}
}

func TestSaveHonorsOverridePath(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "custom.yaml")

	SetConfigPath(cfgPath)
	t.Cleanup(func() { SetConfigPath("") })

	if err := SaveBaseURL("https://override.example.com"); err != nil {
		t.Fatalf("SaveBaseURL failed: %v", err)
	}
	if err := SaveToken("clank_override_token_value"); err != nil {
		t.Fatalf("SaveToken failed: %v", err)
	}
	if err := SaveTeamID("team-override"); err != nil {
		t.Fatalf("SaveTeamID failed: %v", err)
	}

	loaded, err := Load(cfgPath)
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if loaded.BaseURL != "https://override.example.com" || loaded.Token != "clank_override_token_value" || loaded.TeamID != "team-override" {
		t.Fatalf("unexpected loaded config: %+v", loaded)
	}
}

func TestFilePermissions(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("file permission test not applicable on Windows")
	}

	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.yaml")

	if err := SaveTo(cfgPath, &Config{
		BaseURL: "https://test.example.com",
		Token:   "secret",
	}); err != nil {
		t.Fatalf("SaveTo failed: %v", err)
	}

	info, err := os.Stat(cfgPath)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}

	perm := info.Mode().Perm()
	if perm != 0600 {
		t.Errorf("expected permissions 0600, got %04o", perm)
	}
}

func TestSaveTokenAndTeamIDDoNotPersistEnvURL(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.yaml")

	if err := SaveTo(cfgPath, &Config{
		BaseURL: "https://prod.clank.host",
		Token:   "initial-token",
		TeamID:  "team-1",
	}); err != nil {
		t.Fatalf("SaveTo failed: %v", err)
	}

	SetConfigPath(cfgPath)
	t.Cleanup(func() { SetConfigPath("") })

	// Set a temporary CLANK_URL override in the environment.
	t.Setenv("CLANK_URL", "http://localhost:8000")

	if err := SaveToken("new-token"); err != nil {
		t.Fatalf("SaveToken failed: %v", err)
	}
	if err := SaveTeamID("team-2"); err != nil {
		t.Fatalf("SaveTeamID failed: %v", err)
	}

	// Unset CLANK_URL and verify config.yaml kept the original persisted BaseURL.
	t.Setenv("CLANK_URL", "")
	loaded, err := Load(cfgPath)
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if loaded.BaseURL != "https://prod.clank.host" {
		t.Errorf("BaseURL was corrupted by CLANK_URL env override: got %q, want %q", loaded.BaseURL, "https://prod.clank.host")
	}
	if loaded.Token != "new-token" || loaded.TeamID != "team-2" {
		t.Errorf("unexpected token/team: %+v", loaded)
	}
}

func TestConcurrentConfigUpdatesPreserveAllFieldsAndBreakStaleLock(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.yaml")
	SetConfigPath(cfgPath)
	t.Cleanup(func() { SetConfigPath("") })

	// Create a stale lock file and verify it gets cleaned up automatically.
	lockPath := filepath.Join(dir, ".config.lock")
	if err := os.WriteFile(lockPath, []byte("99999\n"), 0600); err != nil {
		t.Fatal(err)
	}
	staleTime := time.Now().Add(-time.Minute)
	if err := os.Chtimes(lockPath, staleTime, staleTime); err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	errs := make(chan error, 3)
	wg.Add(3)
	go func() {
		defer wg.Done()
		errs <- SaveToken("clank_concurrent_tok")
	}()
	go func() {
		defer wg.Done()
		errs <- SaveBaseURL("https://concurrent.example.com")
	}()
	go func() {
		defer wg.Done()
		errs <- SaveTeamID("team-concurrent")
	}()
	wg.Wait()
	close(errs)

	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent save error: %v", err)
		}
	}

	loaded, err := Load(cfgPath)
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if loaded.Token != "clank_concurrent_tok" || loaded.BaseURL != "https://concurrent.example.com" || loaded.TeamID != "team-concurrent" {
		t.Fatalf("lost update during concurrent saves: %+v", loaded)
	}
	if _, err := os.Stat(lockPath); !os.IsNotExist(err) {
		t.Fatalf("lock file %s was not removed after unlock", lockPath)
	}
}

func TestLoadReadsCredentialsFromEnv(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	t.Setenv("CLANK_API_KEY", "clank_key")
	t.Setenv("CLANK_TEAM_ID", "team-1")
	cfg, err := Load(path)
	if err != nil || cfg.Token != "clank_key" || cfg.TeamID != "team-1" {
		t.Fatalf("cfg = %+v, err = %v", cfg, err)
	}
	t.Setenv("CLANK_TOKEN", "clank_token")
	if cfg, _ = Load(path); cfg.Token != "clank_token" {
		t.Errorf("CLANK_TOKEN should win, got %q", cfg.Token)
	}

	// Saving other settings must not write the environment's key to disk.
	SetConfigPath(path)
	t.Cleanup(func() { SetConfigPath("") })
	if err := SaveBaseURL("https://x.example"); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(path); strings.Contains(string(data), "clank_") {
		t.Errorf("environment credential persisted: %s", data)
	}
}
