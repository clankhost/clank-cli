package bundle

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"
)

func write(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

var project = map[string]string{
	".gitignore":          "dist/\n*.log\n",
	"package.json":        "{}",
	"src/a b.js":          "1",
	"dist/out.js":         "ignored",
	"debug.log":           "ignored",
	"node_modules/x/i.js": "junk",
	".env":                "SECRET=1",
	".env.local":          "SECRET=1",
	".env.example":        "SECRET=",
	"certs/server.key":    "secret",
	".clank/link.json":    "{}",
	"sub/.env.production": "SECRET=1",
	"src/environment.ts":  "fine",
}

var (
	wantFiles   = []string{".env.example", ".gitignore", "package.json", "src/a b.js", "src/environment.ts"}
	wantSkipped = []string{".env", ".env.local", "certs/server.key", "sub/.env.production"}
)

func check(t *testing.T, dir string) {
	t.Helper()
	b, err := Scan(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(b.Files, wantFiles) {
		t.Errorf("Files = %q, want %q", b.Files, wantFiles)
	}
	if !reflect.DeepEqual(b.Skipped, wantSkipped) {
		t.Errorf("Skipped = %q, want %q", b.Skipped, wantSkipped)
	}
}

func TestScanWithoutRepo(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, project)
	check(t, dir)
}

func TestScanInRepoSkipsCommittedSecrets(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, project)
	write(t, dir, map[string]string{"deleted.txt": "x"})
	for _, args := range [][]string{{"init", "-q"}, {"add", "-f", ".env", "package.json", "deleted.txt"}} {
		if _, err := git(dir, args...); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Remove(filepath.Join(dir, "deleted.txt")); err != nil {
		t.Fatal(err)
	}
	check(t, dir)
}

func TestScanWithoutGitInstalled(t *testing.T) {
	t.Setenv("PATH", "")
	if _, err := exec.LookPath("git"); err == nil {
		t.Skip("git found without PATH")
	}
	dir := t.TempDir()
	write(t, dir, map[string]string{"index.html": "x", "node_modules/a.js": "junk"})
	b, err := Scan(dir)
	if err != nil || !reflect.DeepEqual(b.Files, []string{"index.html"}) {
		t.Errorf("Scan = %+v, %v", b, err)
	}
	write(t, dir, map[string]string{".gitignore": "secret.txt"})
	if _, err := Scan(dir); !errors.Is(err, ErrNoGit) {
		t.Errorf("err = %v, want ErrNoGit", err)
	}
}

func TestWrite(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, map[string]string{"run.sh": "#!/bin/sh\necho hi\n", "d/data.txt": "a\r\nb"})
	if err := os.Chmod(filepath.Join(dir, "run.sh"), 0o755); err != nil {
		t.Fatal(err)
	}
	b, err := Scan(dir)
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if err := b.Write(&buf); err != nil {
		t.Fatal(err)
	}
	gz, err := gzip.NewReader(&buf)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for tr := tar.NewReader(gz); ; {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		data, _ := io.ReadAll(tr)
		got[h.Name] = string(data)
		if h.Name == "run.sh" && h.Mode != 0o755 {
			t.Errorf("run.sh mode = %o, want 755", h.Mode)
		}
	}
	want := map[string]string{"run.sh": "#!/bin/sh\necho hi\n", "d/data.txt": "a\r\nb"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}
