package memory

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSelect(t *testing.T) {
	root := t.TempDir()
	d := filepath.Join(root, Dir)
	os.MkdirAll(filepath.Join(d, "decisions"), 0o755)
	os.WriteFile(filepath.Join(d, "project.md"), []byte("# Project\nA todo app."), 0o644)
	os.WriteFile(filepath.Join(d, "gotchas.md"), []byte("# Gotchas\n## Migrations\nRun migrations before seed.\n## Styling\nUse tokens for colors."), 0o644)
	os.WriteFile(filepath.Join(d, "decisions", "0001-use-sqlite.md"), []byte("# Use SQLite\nWe use sqlite for storage."), 0o644)
	secs := Load(root)
	out := Select(secs, Keywords("Change button colors", "styling"), 10000)
	if !strings.Contains(out, "A todo app") || !strings.Contains(out, "tokens for colors") {
		t.Fatal(out)
	}
	if strings.Contains(out, "migrations before seed") || strings.Contains(out, "sqlite") {
		t.Fatal("irrelevant sections included:\n" + out)
	}
}
