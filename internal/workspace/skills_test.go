package workspace

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Every shipped skill hides its description from the model's skill listing.
// Roles are started with "/<skill>" in the prompt, which still works, and
// support skills are read by path. A listed description is re-sent on every
// model call of every run, for every role.
func TestFactorySkillsHiddenFromListing(t *testing.T) {
	m := &Manager{SkillsDir: filepath.Join("..", "..", "factory-skills")}
	skills, err := m.FactorySkills()
	if err != nil || len(skills) == 0 {
		t.Fatalf("skills: %v %v", skills, err)
	}
	for _, s := range skills {
		b, err := os.ReadFile(filepath.Join(m.SkillsDir, s, "SKILL.md"))
		if err != nil {
			t.Fatal(err)
		}
		text := string(b)
		end := strings.Index(text[3:], "\n---")
		if !strings.HasPrefix(text, "---\n") || end < 0 {
			t.Fatalf("%s: no frontmatter", s)
		}
		if !strings.Contains(text[:end+3]+"\n", "\ndisable-model-invocation: true\n") {
			t.Errorf("%s: frontmatter lacks disable-model-invocation: true", s)
		}
	}
}
