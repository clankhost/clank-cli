package skill

import (
	"os"
	"path/filepath"
	"testing"
)

// The skill is edited in .claude/skills/clank and copied here for embedding.
func TestEmbeddedSkillMatchesSource(t *testing.T) {
	source, err := os.ReadFile(filepath.Join("..", "..", "..", "..", ".claude", "skills", "clank", "SKILL.md"))
	if os.IsNotExist(err) {
		t.Skip("skill source is not in this checkout")
	}
	if err != nil {
		t.Fatal(err)
	}
	embedded, err := os.ReadFile("SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	if string(source) != string(embedded) {
		t.Fatal("apps/cli/internal/skill/SKILL.md differs from .claude/skills/clank/SKILL.md; copy it over")
	}
}
