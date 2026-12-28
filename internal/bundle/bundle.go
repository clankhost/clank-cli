// Package bundle packs a project folder for upload, leaving out ignored files
// and anything that looks like a secret.
package bundle

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
)

// Bundle is the list of files that will be uploaded.
type Bundle struct {
	Dir     string
	Files   []string // slash-separated, relative to Dir
	Skipped []string // left out because they look like secrets
	Bytes   int64
}

// ErrNoGit means ignore rules exist but git is not installed to apply them.
var ErrNoGit = errors.New("this project has a .gitignore, and git is needed to apply it; install git and try again")

// Folders that are never wanted, for projects without a .gitignore.
var junkDirs = map[string]bool{
	".git": true, ".clank": true, "node_modules": true, ".venv": true, "venv": true,
	"__pycache__": true, ".next": true, ".nuxt": true, ".turbo": true, ".terraform": true,
	".pytest_cache": true, ".mypy_cache": true,
}

// Scan lists the files to upload from dir.
func Scan(dir string) (*Bundle, error) {
	names, err := listFiles(dir)
	if err != nil {
		return nil, err
	}
	b := &Bundle{Dir: dir}
	seen := map[string]bool{}
	for _, name := range names {
		if seen[name] || inJunkDir(name) {
			continue
		}
		seen[name] = true
		info, err := os.Lstat(filepath.Join(dir, filepath.FromSlash(name)))
		if errors.Is(err, fs.ErrNotExist) {
			continue // deleted, but still in git's index
		}
		if err != nil {
			return nil, err
		}
		if !info.Mode().IsRegular() && info.Mode()&fs.ModeSymlink == 0 {
			continue // submodules, sockets and the like
		}
		if looksSecret(name) {
			b.Skipped = append(b.Skipped, name)
			continue
		}
		b.Files = append(b.Files, name)
		b.Bytes += info.Size()
	}
	sort.Strings(b.Files)
	sort.Strings(b.Skipped)
	return b, nil
}

func inJunkDir(name string) bool {
	for _, part := range strings.Split(path.Dir(name), "/") {
		if junkDirs[part] {
			return true
		}
	}
	return false
}

// looksSecret matches files that hold credentials even when they are committed.
func looksSecret(name string) bool {
	base := strings.ToLower(path.Base(name))
	if base == ".env" || strings.HasPrefix(base, ".env.") {
		for _, suffix := range []string{".example", ".sample", ".template", ".dist"} {
			if strings.HasSuffix(base, suffix) {
				return false
			}
		}
		return true
	}
	switch base {
	case ".npmrc", ".netrc", ".pypirc", ".git-credentials":
		return true
	}
	ext := path.Ext(base)
	return ext == ".pem" || ext == ".key" || ext == ".p12" || ext == ".pfx" ||
		(strings.HasPrefix(base, "id_") && ext == "" &&
			(base == "id_rsa" || base == "id_ed25519" || base == "id_ecdsa" || base == "id_dsa"))
}

func listFiles(dir string) ([]string, error) {
	if _, err := exec.LookPath("git"); err != nil {
		if hasIgnoreFile(dir) {
			return nil, ErrNoGit
		}
		return walk(dir)
	}
	// -c also lists tracked files that match an ignore rule, as git itself does.
	if out, err := git(dir, "ls-files", "-z", "--cached", "--others", "--exclude-standard"); err == nil {
		return splitNul(out), nil
	}
	// Not a git repo: borrow git's ignore rules through an empty one.
	tmp, err := os.MkdirTemp("", "clank-ls-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	if _, err := git(tmp, "init", "--quiet", "--bare", tmp); err != nil {
		return nil, err
	}
	out, err := git(dir, "--git-dir", tmp, "--work-tree", dir, "ls-files", "-z", "--others", "--exclude-standard")
	if err != nil {
		return nil, err
	}
	return splitNul(out), nil
}

func git(dir string, args ...string) ([]byte, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("git %s: %s", args[0], strings.TrimSpace(stderr.String()))
	}
	return out, nil
}

func splitNul(out []byte) []string {
	var names []string
	for _, name := range strings.Split(string(out), "\x00") {
		if name != "" && !strings.HasSuffix(name, "/") { // a trailing slash is a nested repo
			names = append(names, name)
		}
	}
	return names
}

func hasIgnoreFile(dir string) bool {
	_, err := os.Stat(filepath.Join(dir, ".gitignore"))
	return err == nil
}

func walk(dir string) ([]string, error) {
	var names []string
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if p != dir && junkDirs[d.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		names = append(names, filepath.ToSlash(rel))
		return nil
	})
	return names, err
}

// Write writes the bundle to w as a tar.gz.
func (b *Bundle) Write(w io.Writer) error {
	gz := gzip.NewWriter(w)
	tw := tar.NewWriter(gz)
	for _, name := range b.Files {
		if err := addFile(tw, b.Dir, name); err != nil {
			return fmt.Errorf("packing %s: %w", name, err)
		}
	}
	if err := tw.Close(); err != nil {
		return err
	}
	return gz.Close()
}

func addFile(tw *tar.Writer, dir, name string) error {
	full := filepath.Join(dir, filepath.FromSlash(name))
	info, err := os.Lstat(full)
	if err != nil {
		return err
	}
	if info.Mode()&fs.ModeSymlink != 0 {
		target, err := os.Readlink(full)
		if err != nil {
			return err
		}
		return tw.WriteHeader(&tar.Header{
			Typeflag: tar.TypeSymlink, Name: name, Linkname: filepath.ToSlash(target), Mode: 0o777,
		})
	}

	f, err := os.Open(full)
	if err != nil {
		return err
	}
	defer f.Close()

	mode := int64(0o644)
	if info.Mode()&0o111 != 0 {
		mode = 0o755
	}
	size, body := info.Size(), io.Reader(f)
	if runtime.GOOS == "windows" {
		// Windows has no executable bit, and its CRLF line endings break "#!" lines.
		start := make([]byte, 2)
		n, _ := io.ReadFull(f, start)
		if n == 2 && string(start) == "#!" {
			rest, err := io.ReadAll(f)
			if err != nil {
				return err
			}
			script := bytes.ReplaceAll(append(start, rest...), []byte("\r\n"), []byte("\n"))
			mode, size, body = 0o755, int64(len(script)), bytes.NewReader(script)
		} else if _, err := f.Seek(0, io.SeekStart); err != nil {
			return err
		}
	}
	if err := tw.WriteHeader(&tar.Header{Typeflag: tar.TypeReg, Name: name, Size: size, Mode: mode}); err != nil {
		return err
	}
	_, err = io.CopyN(tw, body, size)
	return err
}
