package cmd

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/clankhost/clank-cli/internal/skill"
)

func generateTestSigningKey(t *testing.T) (*ecdsa.PrivateKey, []byte) {
	t.Helper()
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generating test ECDSA key: %v", err)
	}
	der, err := x509.MarshalPKIXPublicKey(&priv.PublicKey)
	if err != nil {
		t.Fatalf("marshaling test public key: %v", err)
	}
	pubPEM := pem.EncodeToMemory(&pem.Block{
		Type:  "PUBLIC KEY",
		Bytes: der,
	})
	return priv, pubPEM
}

func signTestPayload(t *testing.T, priv *ecdsa.PrivateKey, payload []byte) (hashHex, sigHex string) {
	t.Helper()
	digest := sha256.Sum256(payload)
	sig, err := ecdsa.SignASN1(rand.Reader, priv, digest[:])
	if err != nil {
		t.Fatalf("signing test payload: %v", err)
	}
	return hex.EncodeToString(digest[:]), hex.EncodeToString(sig)
}

func TestEmbeddedSigningPublicKeyIsValidP256(t *testing.T) {
	if len(cliSigningPublicKey) == 0 {
		t.Fatal("cliSigningPublicKey is empty")
	}
	block, _ := pem.Decode(cliSigningPublicKey)
	if block == nil {
		t.Fatal("failed to decode embedded PEM public key")
	}
	pub, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		t.Fatalf("failed to parse embedded public key: %v", err)
	}
	ecdsaPub, ok := pub.(*ecdsa.PublicKey)
	if !ok {
		t.Fatalf("embedded public key is %T, want *ecdsa.PublicKey", pub)
	}
	if ecdsaPub.Curve != elliptic.P256() {
		t.Fatalf("embedded public key curve = %s, want P-256", ecdsaPub.Curve.Params().Name)
	}
}

func TestFetchAndVerifySignature(t *testing.T) {
	priv, pubPEM := generateTestSigningKey(t)
	otherPriv, _ := generateTestSigningKey(t)

	archiveName := "clank_linux_amd64.tar.gz"
	archiveBytes := []byte("legitimate-cli-archive-bytes")
	validHash, validSig := signTestPayload(t, priv, archiveBytes)

	tamperedDigest := sha256.Sum256([]byte("tampered-cli-archive-bytes"))
	tamperedHash := hex.EncodeToString(tamperedDigest[:])

	_, wrongKeySig := signTestPayload(t, otherPriv, archiveBytes)

	tests := []struct {
		name        string
		statusCode  int
		sigBody     string
		archiveHash string
		pubKey      []byte
		wantErr     bool
	}{
		{
			name:        "valid signature",
			statusCode:  http.StatusOK,
			sigBody:     fmt.Sprintf("%s  clank_darwin_arm64.tar.gz\n%s  %s\n", wrongKeySig, validSig, archiveName),
			archiveHash: validHash,
			pubKey:      pubPEM,
			wantErr:     false,
		},
		{
			name:        "tampered archive fails verification",
			statusCode:  http.StatusOK,
			sigBody:     fmt.Sprintf("%s  %s\n", validSig, archiveName),
			archiveHash: tamperedHash,
			pubKey:      pubPEM,
			wantErr:     true,
		},
		{
			name:        "missing signature entry fails closed",
			statusCode:  http.StatusOK,
			sigBody:     fmt.Sprintf("%s  clank_darwin_arm64.tar.gz\n", validSig),
			archiveHash: validHash,
			pubKey:      pubPEM,
			wantErr:     true,
		},
		{
			name:        "wrong signing key fails verification",
			statusCode:  http.StatusOK,
			sigBody:     fmt.Sprintf("%s  %s\n", wrongKeySig, archiveName),
			archiveHash: validHash,
			pubKey:      pubPEM,
			wantErr:     true,
		},
		{
			name:        "malformed hex signature fails verification",
			statusCode:  http.StatusOK,
			sigBody:     fmt.Sprintf("not-valid-hex  %s\n", archiveName),
			archiveHash: validHash,
			pubKey:      pubPEM,
			wantErr:     true,
		},
		{
			name:        "corrupted DER signature fails verification",
			statusCode:  http.StatusOK,
			sigBody:     fmt.Sprintf("deadbeef  %s\n", archiveName),
			archiveHash: validHash,
			pubKey:      pubPEM,
			wantErr:     true,
		},
		{
			name:        "missing signatures.txt HTTP 404 fails closed",
			statusCode:  http.StatusNotFound,
			sigBody:     "not found",
			archiveHash: validHash,
			pubKey:      pubPEM,
			wantErr:     true,
		},
		{
			name:        "empty public key fails closed",
			statusCode:  http.StatusOK,
			sigBody:     fmt.Sprintf("%s  %s\n", validSig, archiveName),
			archiveHash: validHash,
			pubKey:      nil,
			wantErr:     true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/latest/download/signatures.txt" {
					http.NotFound(w, r)
					return
				}
				w.WriteHeader(tc.statusCode)
				_, _ = w.Write([]byte(tc.sigBody))
			}))
			defer srv.Close()

			err := fetchAndVerifySignature(srv.Client(), srv.URL, archiveName, tc.archiveHash, tc.pubKey)
			if tc.wantErr && err == nil {
				t.Fatalf("expected error, got nil")
			}
			if !tc.wantErr && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}

func TestRefreshSkill(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("SUDO_USER", "")
	path := filepath.Join(home, ".claude", "skills", "clank", "SKILL.md")

	refreshSkill("no-such-binary")
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("a skill that was never installed must not be added")
	}

	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(s string) {
		if err := os.WriteFile(path, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// A stand-in for the new binary, which records that it was asked to install.
	exe := filepath.Join(home, "clank.cmd")
	script := "@echo %* > \"" + filepath.Join(home, "ran") + "\"\r\n"
	if runtime.GOOS != "windows" {
		script = "#!/bin/sh\necho \"$@\" > '" + filepath.Join(home, "ran") + "'\n"
	}
	if err := os.WriteFile(exe, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	write("my own version")
	refreshSkill(exe)
	if _, err := os.Stat(filepath.Join(home, "ran")); err == nil {
		t.Fatal("an edited skill must be left alone")
	}

	write(skill.Content)
	refreshSkill(exe)
	ran, err := os.ReadFile(filepath.Join(home, "ran"))
	if err != nil || strings.TrimSpace(string(ran)) != "skill install" {
		t.Fatalf("ran = %q, %v", ran, err)
	}
}
