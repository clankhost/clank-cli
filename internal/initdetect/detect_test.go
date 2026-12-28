package initdetect

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDetect(t *testing.T) {
	tests := []struct {
		name  string
		files map[string]string
		want  Result
	}{
		{"next server", map[string]string{"package.json": `{"scripts":{"build":"next build"},"dependencies":{"next":"16"}}`}, Result{"nextjs", 3000}},
		{"next static export", map[string]string{
			"package.json":    `{"scripts":{"build":"next build"},"dependencies":{"next":"16"}}`,
			"next.config.mjs": `export default { output: 'export' }`,
		}, Result{"nextjs-static", 80}},
		{"next commented-out export", map[string]string{
			"package.json":    `{"scripts":{"build":"next build"},"dependencies":{"next":"16"}}`,
			"next.config.mjs": "const c = {\n  // output: \"export\",\n}",
		}, Result{"nextjs", 3000}},
		{"vite", map[string]string{"package.json": `{"scripts":{"build":"vite build"},"devDependencies":{"vite":"7"}}`}, Result{"vite", 80}},
		{"express", map[string]string{"package.json": `{"scripts":{"start":"node i.js"},"dependencies":{"express":"5"}}`}, Result{"express", 8080}},
		{"port in start script", map[string]string{"package.json": `{"scripts":{"start":"serve --port 4000"}}`}, Result{"node", 4000}},
		{"fastapi requirements", map[string]string{"requirements.txt": "FastAPI==0.115\n"}, Result{"fastapi", 8080}},
		{"django pyproject", map[string]string{"pyproject.toml": "[project]\ndependencies=['django']\n"}, Result{"django", 8080}},
		{"static", map[string]string{"index.html": "<h1>hi</h1>"}, Result{"static", 80}},
		{"dockerfile wins, last stage", map[string]string{
			"Dockerfile":   "FROM a\nEXPOSE 1000\nFROM b\nexpose 5000/tcp\n",
			"package.json": `{"scripts":{"start":"x"}}`,
		}, Result{"dockerfile", 5000}},
		{"dockerfile without EXPOSE", map[string]string{"Dockerfile": "FROM a\n"}, Result{"dockerfile", 0}},
		{"package.json without scripts falls through", map[string]string{"package.json": `{}`, "index.html": "x"}, Result{"static", 80}},
		{"invalid package.json", map[string]string{"package.json": `{`}, Result{}},
		{"empty", nil, Result{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			for name, content := range tt.files {
				if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			if got := Detect(dir); got != tt.want {
				t.Errorf("Detect() = %+v, want %+v", got, tt.want)
			}
		})
	}
}
