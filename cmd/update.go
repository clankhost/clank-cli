package cmd

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"crypto/ecdsa"
	"crypto/sha256"
	"crypto/x509"
	_ "embed"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/clankhost/clank-cli/internal/skill"
	"github.com/spf13/cobra"
)

// cliSigningPublicKey is the embedded ECDSA P-256 public key used to verify
// CLI release archive signatures during self-update.
//
//go:embed signing_pubkey.pem
var cliSigningPublicKey []byte

const (
	maxUpdateArchiveBytes  = 256 * 1024 * 1024 // 256 MiB
	maxUpdateBinaryBytes   = 256 * 1024 * 1024 // 256 MiB
	maxUpdateMetadataBytes = 1 * 1024 * 1024   // 1 MiB
)

func validateUpdateURL(rawURL string) error {
	u, err := url.Parse(rawURL)
	if err != nil {
		return fmt.Errorf("invalid update URL %q: %w", rawURL, err)
	}
	if u.Host == "" {
		return fmt.Errorf("invalid update URL %q: missing host", rawURL)
	}
	switch strings.ToLower(u.Scheme) {
	case "https":
		return nil
	case "http":
		host := strings.ToLower(u.Hostname())
		if host == "localhost" {
			return nil
		}
		if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
			return nil
		}
		return fmt.Errorf("update URL must use HTTPS (got %q)", rawURL)
	default:
		return fmt.Errorf("unsupported update URL scheme %q", u.Scheme)
	}
}

func newUpdateHTTPClient(timeout time.Duration) *http.Client {
	return &http.Client{
		Timeout: timeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 10 {
				return fmt.Errorf("stopped after 10 redirects")
			}
			return validateUpdateURL(req.URL.String())
		},
	}
}

var updateCmd = &cobra.Command{
	Use:   "update",
	Short: "Update the CLI to the latest version",
	RunE:  runUpdate,
}

func runUpdate(cmd *cobra.Command, args []string) error {
	baseURL := strings.TrimRight(cfg.BaseURL, "/") + "/api/install/cli"
	if err := validateUpdateURL(baseURL); err != nil {
		return err
	}

	metaClient := newUpdateHTTPClient(30 * time.Second)
	downloadClient := newUpdateHTTPClient(5 * time.Minute)

	// 1. Check latest version
	fmt.Print("Checking for updates... ")
	resp, err := metaClient.Get(baseURL + "/latest/version")
	if err != nil {
		return fmt.Errorf("checking version: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("version check failed (status %d)", resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxUpdateMetadataBytes))
	if err != nil {
		return fmt.Errorf("reading version: %w", err)
	}
	latest := strings.TrimSpace(string(body))

	currentVersion := strings.TrimPrefix(Version, "v")
	if currentVersion == latest {
		fmt.Printf("already up to date (v%s)\n", latest)
		return nil
	}

	fmt.Printf("v%s available (current: v%s)\n", latest, currentVersion)

	// 2. Determine archive name
	goos := runtime.GOOS
	goarch := runtime.GOARCH
	var archiveName string
	if goos == "windows" {
		archiveName = fmt.Sprintf("clank_%s_%s.zip", goos, goarch)
	} else {
		archiveName = fmt.Sprintf("clank_%s_%s.tar.gz", goos, goarch)
	}

	// 3. Download archive and checksums
	fmt.Printf("Downloading %s... ", archiveName)

	archiveURL := baseURL + "/latest/download/" + archiveName
	archiveResp, err := downloadClient.Get(archiveURL)
	if err != nil {
		return fmt.Errorf("downloading archive: %w", err)
	}
	defer archiveResp.Body.Close()

	if archiveResp.StatusCode != http.StatusOK {
		return fmt.Errorf("download failed (status %d)", archiveResp.StatusCode)
	}

	tmpDir, err := os.MkdirTemp("", "clank-update-*")
	if err != nil {
		return fmt.Errorf("creating temp dir: %w", err)
	}
	defer os.RemoveAll(tmpDir)

	archivePath := filepath.Join(tmpDir, archiveName)
	f, err := os.Create(archivePath)
	if err != nil {
		return fmt.Errorf("creating temp file: %w", err)
	}

	hasher := sha256.New()
	written, err := io.Copy(io.MultiWriter(f, hasher), io.LimitReader(archiveResp.Body, maxUpdateArchiveBytes+1))
	if err != nil {
		f.Close()
		return fmt.Errorf("saving archive: %w", err)
	}
	f.Close()
	if written > maxUpdateArchiveBytes {
		return fmt.Errorf("downloaded archive exceeds maximum allowed size (%d bytes)", maxUpdateArchiveBytes)
	}
	actualHash := hex.EncodeToString(hasher.Sum(nil))
	fmt.Println("done")

	// 4. Verify checksum
	fmt.Print("Verifying checksum... ")
	checksumResp, err := metaClient.Get(baseURL + "/latest/download/checksums.txt")
	if err != nil {
		return fmt.Errorf("downloading checksums: %w", err)
	}
	defer checksumResp.Body.Close()

	if checksumResp.StatusCode != http.StatusOK {
		return fmt.Errorf("downloading checksums failed (status %d)", checksumResp.StatusCode)
	}

	checksumBody, err := io.ReadAll(io.LimitReader(checksumResp.Body, maxUpdateMetadataBytes))
	if err != nil {
		return fmt.Errorf("reading checksums: %w", err)
	}

	expectedHash, err := parseChecksumForArchive(checksumBody, archiveName)
	if err != nil {
		return err
	}

	if !strings.EqualFold(actualHash, expectedHash) {
		return fmt.Errorf("checksum mismatch: expected %s, got %s", expectedHash, actualHash)
	}
	fmt.Println("OK")

	// 4b. Verify ECDSA P-256 signature
	fmt.Print("Verifying signature... ")
	if err := fetchAndVerifySignature(metaClient, baseURL, archiveName, actualHash, cliSigningPublicKey); err != nil {
		return fmt.Errorf("signature verification failed: %w", err)
	}
	fmt.Println("OK")

	// 5. Extract binary
	fmt.Print("Installing... ")
	var binaryData []byte
	if goos == "windows" {
		binaryData, err = extractFromZip(archivePath, "clank.exe")
	} else {
		binaryData, err = extractFromTarGz(archivePath, "clank")
	}
	if err != nil {
		return fmt.Errorf("extracting binary: %w", err)
	}

	// 6. Replace current binary
	exePath, err := os.Executable()
	if err != nil {
		return fmt.Errorf("finding current binary: %w", err)
	}
	exePath, err = filepath.EvalSymlinks(exePath)
	if err != nil {
		return fmt.Errorf("resolving binary path: %w", err)
	}

	// Write new binary to a safely created temp file next to current binary
	newPath, err := writeTempBinary(filepath.Dir(exePath), binaryData)
	if errors.Is(err, os.ErrPermission) {
		hint := "Run 'sudo clank update'"
		if goos == "windows" {
			hint = "Run 'clank update' in a terminal opened as administrator"
		}
		return fmt.Errorf("clank is installed in %s, which you cannot change. %s", filepath.Dir(exePath), hint)
	}
	if err != nil {
		return fmt.Errorf("writing new binary: %w", err)
	}

	// On Windows, can't replace a running binary — rename the old one first
	if goos == "windows" {
		oldPath := exePath + ".old"
		os.Remove(oldPath) // ignore error (may not exist)
		if err := os.Rename(exePath, oldPath); err != nil {
			os.Remove(newPath)
			return fmt.Errorf("backing up old binary: %w", err)
		}
		if err := os.Rename(newPath, exePath); err != nil {
			// Try to restore
			os.Rename(oldPath, exePath)
			os.Remove(newPath)
			return fmt.Errorf("replacing binary: %w", err)
		}
		os.Remove(oldPath) // best effort cleanup
	} else {
		if err := os.Rename(newPath, exePath); err != nil {
			os.Remove(newPath)
			return fmt.Errorf("replacing binary: %w", err)
		}
	}

	fmt.Println("done")
	fmt.Printf("Updated to v%s\n", latest)
	refreshSkill(exePath)
	return nil
}

// refreshSkill updates an installed /clank skill. This process still holds the
// old skill, so the new binary writes it. A skill that differs from the old one
// may have been edited, so it is left alone.
func refreshSkill(exePath string) {
	if os.Getenv("SUDO_USER") != "" {
		// Running as root, whose home is not where the user's skill is.
		fmt.Println("If you use the /clank skill for Claude Code, refresh it without sudo: clank skill install")
		return
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return
	}
	installed, err := os.ReadFile(filepath.Join(home, ".claude", "skills", "clank", "SKILL.md"))
	if err != nil {
		return // Not installed.
	}
	if string(installed) == skill.Content && exec.Command(exePath, "skill", "install").Run() == nil {
		fmt.Println("Updated the /clank skill for Claude Code")
		return
	}
	fmt.Println("Your /clank skill for Claude Code may be out of date. To replace it, run: clank skill install")
}

// parseChecksumForArchive finds the exact SHA-256 checksum entry for archiveName
// in a sha256sum-formatted checksums file ("<hex>  <filename>" or "<hex> *<filename>").
func parseChecksumForArchive(checksumBody []byte, archiveName string) (string, error) {
	for _, line := range strings.Split(string(checksumBody), "\n") {
		parts := strings.Fields(line)
		if len(parts) != 2 {
			continue
		}
		name := strings.TrimPrefix(parts[1], "*")
		if name != archiveName && filepath.Base(name) != archiveName {
			continue
		}
		hash := parts[0]
		if len(hash) != 64 {
			return "", fmt.Errorf("invalid checksum format for %s", archiveName)
		}
		if _, err := hex.DecodeString(hash); err != nil {
			return "", fmt.Errorf("invalid checksum hex for %s: %w", archiveName, err)
		}
		return strings.ToLower(hash), nil
	}
	return "", fmt.Errorf("archive %s not found in checksums.txt", archiveName)
}

// parseSignatureForArchive finds the hex-encoded ASN.1 ECDSA signature for
// archiveName in a signatures.txt file ("<sig_hex>  <filename>").
func parseSignatureForArchive(sigBody []byte, archiveName string) (string, error) {
	for _, line := range strings.Split(string(sigBody), "\n") {
		parts := strings.Fields(line)
		if len(parts) != 2 {
			continue
		}
		name := strings.TrimPrefix(parts[1], "*")
		if name != archiveName && filepath.Base(name) != archiveName {
			continue
		}
		sigHex := parts[0]
		sigBytes, err := hex.DecodeString(sigHex)
		if err != nil || len(sigBytes) == 0 {
			return "", fmt.Errorf("invalid signature hex for %s", archiveName)
		}
		return strings.ToLower(sigHex), nil
	}
	return "", fmt.Errorf("archive %s not found in signatures.txt", archiveName)
}

// verifyArchiveSignature verifies an ECDSA P-256 ASN.1 DER signature (hex)
// against an archive's SHA-256 digest (hex) using pubKeyPEM.
func verifyArchiveSignature(archiveHashHex, signatureHex string, pubKeyPEM []byte) error {
	if len(pubKeyPEM) == 0 {
		return fmt.Errorf("no signing public key embedded in binary")
	}

	block, _ := pem.Decode(pubKeyPEM)
	if block == nil {
		return fmt.Errorf("failed to decode PEM public key")
	}

	pub, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		return fmt.Errorf("failed to parse public key: %w", err)
	}

	ecdsaPub, ok := pub.(*ecdsa.PublicKey)
	if !ok {
		return fmt.Errorf("public key is not ECDSA (got %T)", pub)
	}

	fileHash, err := hex.DecodeString(archiveHashHex)
	if err != nil || len(fileHash) != sha256.Size {
		return fmt.Errorf("invalid archive SHA-256 hash")
	}

	sig, err := hex.DecodeString(signatureHex)
	if err != nil || len(sig) == 0 {
		return fmt.Errorf("invalid signature hex")
	}

	if !ecdsa.VerifyASN1(ecdsaPub, fileHash, sig) {
		return fmt.Errorf("invalid signature — archive may have been tampered with")
	}

	return nil
}

// fetchAndVerifySignature downloads signatures.txt, extracts the signature for
// archiveName, and verifies it against actualHash using pubKeyPEM.
func fetchAndVerifySignature(client *http.Client, baseURL, archiveName, actualHash string, pubKeyPEM []byte) error {
	sigResp, err := client.Get(baseURL + "/latest/download/signatures.txt")
	if err != nil {
		return fmt.Errorf("downloading signatures: %w", err)
	}
	defer sigResp.Body.Close()

	if sigResp.StatusCode != http.StatusOK {
		return fmt.Errorf("downloading signatures failed (status %d)", sigResp.StatusCode)
	}

	sigBody, err := io.ReadAll(io.LimitReader(sigResp.Body, maxUpdateMetadataBytes))
	if err != nil {
		return fmt.Errorf("reading signatures: %w", err)
	}

	sigHex, err := parseSignatureForArchive(sigBody, archiveName)
	if err != nil {
		return err
	}

	return verifyArchiveSignature(actualHash, sigHex, pubKeyPEM)
}

// writeTempBinary writes binaryData to a newly created unique temp file in dir
// with executable permissions, avoiding predictable paths and symlink following.
func writeTempBinary(dir string, binaryData []byte) (string, error) {
	tmpFile, err := os.CreateTemp(dir, ".clank-update-*")
	if err != nil {
		return "", err
	}
	tmpPath := tmpFile.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	if _, err := tmpFile.Write(binaryData); err != nil {
		_ = tmpFile.Close()
		return "", err
	}
	if err := tmpFile.Chmod(0755); err != nil {
		_ = tmpFile.Close()
		return "", err
	}
	if err := tmpFile.Sync(); err != nil {
		_ = tmpFile.Close()
		return "", err
	}
	if err := tmpFile.Close(); err != nil {
		return "", err
	}
	cleanup = false
	return tmpPath, nil
}

func extractFromTarGz(archivePath, targetName string) ([]byte, error) {
	f, err := os.Open(archivePath)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	gz, err := gzip.NewReader(f)
	if err != nil {
		return nil, err
	}
	defer gz.Close()

	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		if filepath.Base(hdr.Name) == targetName && hdr.Typeflag == tar.TypeReg {
			return readBoundedBinary(tr, maxUpdateBinaryBytes)
		}
	}
	return nil, fmt.Errorf("binary %q not found in archive", targetName)
}

func extractFromZip(archivePath, targetName string) ([]byte, error) {
	r, err := zip.OpenReader(archivePath)
	if err != nil {
		return nil, err
	}
	defer r.Close()

	for _, f := range r.File {
		if filepath.Base(f.Name) == targetName && !f.FileInfo().IsDir() {
			rc, err := f.Open()
			if err != nil {
				return nil, err
			}
			defer rc.Close()
			return readBoundedBinary(rc, maxUpdateBinaryBytes)
		}
	}
	return nil, fmt.Errorf("binary %q not found in archive", targetName)
}

func readBoundedBinary(r io.Reader, maxBytes int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maxBytes {
		return nil, fmt.Errorf("extracted binary exceeds maximum allowed size (%d bytes)", maxBytes)
	}
	return data, nil
}

func init() {
	rootCmd.AddCommand(updateCmd)
}
