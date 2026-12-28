// Package initdetect makes a quick local guess at a project's framework and port.
//
// The platform's own detector (apps/api/app/infrastructure/build/repo_detector.py)
// decides how the project is really built; keep the ports here in sync with it.
package initdetect

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// Result is a detected project. Framework is "" when nothing was recognised;
// Port is 0 when it is not known.
type Result struct {
	Framework string
	Port      int
}

type packageJSON struct {
	Scripts         map[string]string `json:"scripts"`
	Dependencies    map[string]string `json:"dependencies"`
	DevDependencies map[string]string `json:"devDependencies"`
}

func (p *packageJSON) hasDep(name string) bool {
	_, dep := p.Dependencies[name]
	_, dev := p.DevDependencies[name]
	return dep || dev
}

var (
	exposeRe     = regexp.MustCompile(`(?mi)^\s*EXPOSE\s+(\d+)`)
	portFlagRe   = regexp.MustCompile(`--port[= ](\d+)`)
	nextExportRe = regexp.MustCompile(`\boutput\s*[:=]\s*['"]export['"]`)
	// "://" is a URL, not a comment.
	commentRe = regexp.MustCompile(`(^|[^:])//|/\*|^\s*\*`)
)

// Detect inspects dir. A Dockerfile wins, because the platform uses it as is.
func Detect(dir string) Result {
	if data, err := os.ReadFile(filepath.Join(dir, "Dockerfile")); err == nil {
		// The last stage is the one that runs.
		port := 0
		if m := exposeRe.FindAllStringSubmatch(string(data), -1); m != nil {
			port, _ = strconv.Atoi(m[len(m)-1][1])
		}
		return Result{"dockerfile", port}
	}
	if pkg := readPackageJSON(filepath.Join(dir, "package.json")); pkg != nil {
		if r := detectNode(dir, pkg); r.Framework != "" {
			return r
		}
	}
	for _, name := range []string{"requirements.txt", "pyproject.toml"} {
		if data, err := os.ReadFile(filepath.Join(dir, name)); err == nil {
			return Result{pythonFramework(string(data)), 8080}
		}
	}
	for _, m := range []struct{ file, framework string }{
		{"go.mod", "go"}, {"Cargo.toml", "rust"}, {"Gemfile", "ruby"},
	} {
		if exists(filepath.Join(dir, m.file)) {
			// The port depends on the framework, so leave it to the platform.
			return Result{m.framework, 0}
		}
	}
	if exists(filepath.Join(dir, "index.html")) {
		return Result{"static", 80}
	}
	return Result{}
}

// nextStaticExport reports whether a Next.js config sets output: "export"
// outside a comment. Starters often ship the line commented out.
func nextStaticExport(config string) bool {
	for _, m := range nextExportRe.FindAllStringIndex(config, -1) {
		lineStart := strings.LastIndex(config[:m[0]], "\n") + 1
		if !commentRe.MatchString(config[lineStart:m[0]]) {
			return true
		}
	}
	return false
}

func detectNode(dir string, pkg *packageJSON) Result {
	_, hasBuild := pkg.Scripts["build"]
	start, hasStart := pkg.Scripts["start"]

	if hasBuild {
		switch {
		case pkg.hasDep("next"):
			for _, name := range []string{"next.config.js", "next.config.mjs", "next.config.ts"} {
				if data, err := os.ReadFile(filepath.Join(dir, name)); err == nil && nextStaticExport(string(data)) {
					return Result{"nextjs-static", 80}
				}
			}
			return Result{"nextjs", 3000}
		case pkg.hasDep("nuxt"):
			return Result{"nuxt", 3000}
		case pkg.hasDep("vite"), pkg.hasDep("@vitejs/plugin-react"):
			return Result{"vite", 80}
		case pkg.hasDep("react-scripts"):
			return Result{"cra", 80}
		case pkg.hasDep("@vue/cli-service"):
			return Result{"vue-cli", 80}
		}
	}
	if hasStart {
		for _, name := range []string{"express", "fastify", "koa"} {
			if pkg.hasDep(name) {
				return Result{name, nodePort(start)}
			}
		}
		return Result{"node", nodePort(start)}
	}
	return Result{}
}

func nodePort(startScript string) int {
	if m := portFlagRe.FindStringSubmatch(startScript); m != nil {
		port, _ := strconv.Atoi(m[1])
		return port
	}
	if strings.Contains(startScript, "3000") {
		return 3000
	}
	return 8080
}

func pythonFramework(deps string) string {
	deps = strings.ToLower(deps)
	for _, name := range []string{"fastapi", "flask", "django"} {
		if strings.Contains(deps, name) {
			return name
		}
	}
	return "python"
}

func readPackageJSON(path string) *packageJSON {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var pkg packageJSON
	if json.Unmarshal(data, &pkg) != nil {
		return nil
	}
	return &pkg
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}
