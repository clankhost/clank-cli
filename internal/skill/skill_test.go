package skill

import (
	"os"
	"path/filepath"
	"testing"
)

// The skill is edited in .claude/skills/clank and copied here for embedding.
func TestEmbeddedSkillMatchesSource(t *testing.T) {
	// In the public CLI repository these folders lie outside the checkout, where
	// ~/.claude may hold an installed skill, so first make sure this is the full one.
	root := filepath.Join("..", "..", "..", "..")
	here, err := os.Stat("SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	inRepo, err := os.Stat(filepath.Join(root, "apps", "cli", "internal", "skill", "SKILL.md"))
	if err != nil || !os.SameFile(here, inRepo) {
		t.Skip("not in the full repository")
	}
	source, err := os.ReadFile(filepath.Join(root, ".claude", "skills", "clank", "SKILL.md"))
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
