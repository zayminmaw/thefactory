package engine

import (
	"bufio"
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// DefaultSourceRoot is where compose bind-mounts the user's repos (FACTORY_SOURCE).
const DefaultSourceRoot = "/mnt/source"

// Source is a git repo found under the source root, offered by the New project picker
// and matched by `factory add`.
type Source struct {
	Name          string `json:"name"`           // suggested project name
	Path          string `json:"path"`           // source_path to create the project with
	Rel           string `json:"rel"`            // path under the root, for display
	Branch        string `json:"branch"`         // suggested default branch
	CurrentBranch string `json:"current_branch"` // the branch checked out in the user's repo
	Head          string `json:"head"`           // commit of HEAD; empty when HEAD has no commits or can't be read
	Empty         bool   `json:"empty"`          // certainly no commits on any branch: the project starts greenfield
	HasConfig     bool   `json:"has_config"`     // .factory/factory.yaml exists, so no onboarding scan
	KeyPrefix     string `json:"key_prefix"`     // suggested card key prefix
	ProjectID     *int64 `json:"project_id"`     // set when a project already uses this repo
}

var nameJunk = regexp.MustCompile(`[^a-z0-9._-]+`)

// projectName turns a folder name into a valid project name ("My App" -> "my-app").
func projectName(folder string) string {
	n := strings.Trim(nameJunk.ReplaceAllString(strings.ToLower(folder), "-"), "-._")
	if len(n) > 63 {
		n = strings.TrimRight(n[:63], "-._")
	}
	return n
}

// defaultKeyPrefix is the first four letters of the project name, upper-cased.
func defaultKeyPrefix(name string) string {
	k := strings.ToUpper(regexp.MustCompile(`[^a-zA-Z]`).ReplaceAllString(name, ""))
	if len(k) > 4 {
		k = k[:4]
	}
	if k == "" {
		k = "FAC"
	}
	return k
}

// ListSources finds git repos in the source root and one level below it (so
// FACTORY_SOURCE=~/code works with ~/code/org/repo). Hidden folders are skipped.
// It reads .git files directly rather than running git: the repos belong to the
// host user, and the scan must stay fast for folders with many repos.
func (e *Engine) ListSources(ctx context.Context) ([]Source, error) {
	root := e.SourceRoot
	if root == "" {
		root = DefaultSourceRoot
	}
	used := map[string]int64{}
	if ps, err := e.Store.ListProjects(ctx); err == nil {
		for _, p := range ps {
			if p.SourcePath != "" {
				used[filepath.Clean(p.SourcePath)] = p.ID
			}
		}
	}
	out := []Source{}
	var scan func(dir, rel string, depth int)
	scan = func(dir, rel string, depth int) {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return
		}
		for _, en := range entries {
			if strings.HasPrefix(en.Name(), ".") {
				continue
			}
			p := filepath.Join(dir, en.Name())
			if fi, err := os.Stat(p); err != nil || !fi.IsDir() { // follows symlinks; skips broken ones
				continue
			}
			r := filepath.Join(rel, en.Name())
			gitDir, ok := resolveGitDir(p)
			if !ok {
				if depth < 1 {
					scan(p, r, depth+1)
				}
				continue
			}
			s := Source{Name: projectName(en.Name()), Path: p, Rel: r}
			var herr error
			s.CurrentBranch, s.Head, herr = readHead(gitDir)
			s.Empty = herr == nil && s.Head == "" && noCommits(gitDir)
			s.Branch = suggestBranch(gitDir, s.CurrentBranch)
			_, err := os.Stat(filepath.Join(p, ".factory", "factory.yaml"))
			s.HasConfig = err == nil
			s.KeyPrefix = defaultKeyPrefix(s.Name)
			if id, ok := used[filepath.Clean(p)]; ok {
				s.ProjectID = &id
			}
			out = append(out, s)
		}
	}
	scan(root, "", 0)
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i].Rel) < strings.ToLower(out[j].Rel) })
	return out, nil
}

// resolveGitDir returns the repo's git directory: <dir>/.git, or the target of
// a "gitdir:" file (worktrees, submodules). A gitdir target that does not exist
// here (an absolute host path outside the mount) is not a repo.
func resolveGitDir(dir string) (string, bool) {
	g := filepath.Join(dir, ".git")
	fi, err := os.Stat(g)
	if err != nil {
		return "", false
	}
	if fi.IsDir() {
		return g, true
	}
	b, err := os.ReadFile(g)
	if err != nil {
		return "", false
	}
	t, ok := strings.CutPrefix(strings.TrimSpace(string(b)), "gitdir:")
	if !ok {
		return "", false
	}
	t = strings.TrimSpace(t)
	if !filepath.IsAbs(t) {
		t = filepath.Join(dir, t)
	}
	if fi, err := os.Stat(t); err != nil || !fi.IsDir() {
		return "", false
	}
	return t, true
}

// readHead returns the checked-out branch (empty when detached or unknown) and
// HEAD's commit (empty when the branch has no commits, or its ref is stored in
// a format not read here, such as reftable). It fails when HEAD can't be read.
func readHead(gitDir string) (branch, commit string, err error) {
	b, err := os.ReadFile(filepath.Join(gitDir, "HEAD"))
	if err != nil {
		return "", "", err
	}
	head := strings.TrimSpace(string(b))
	ref, ok := strings.CutPrefix(head, "ref: ")
	if !ok {
		return "", head, nil // detached
	}
	if ref == "refs/heads/.invalid" { // reftable keeps the real HEAD in its tables
		return "", "", nil
	}
	return strings.TrimPrefix(ref, "refs/heads/"), resolveRef(gitDir, ref), nil
}

// refDirs is the git dir, plus the common directory where worktrees keep
// shared refs.
func refDirs(gitDir string) []string {
	dirs := []string{gitDir}
	if b, err := os.ReadFile(filepath.Join(gitDir, "commondir")); err == nil {
		c := strings.TrimSpace(string(b))
		if !filepath.IsAbs(c) {
			c = filepath.Join(gitDir, c)
		}
		dirs = append(dirs, c)
	}
	return dirs
}

// resolveRef reads a ref from its loose file or packed-refs.
func resolveRef(gitDir, ref string) string {
	for _, d := range refDirs(gitDir) {
		if b, err := os.ReadFile(filepath.Join(d, filepath.FromSlash(ref))); err == nil {
			return strings.TrimSpace(string(b))
		}
		f, err := os.Open(filepath.Join(d, "packed-refs"))
		if err != nil {
			continue
		}
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			if sha, name, ok := strings.Cut(sc.Text(), " "); ok && name == ref {
				f.Close()
				return sha
			}
		}
		f.Close()
	}
	return ""
}

// noCommits reports whether the repo certainly has no refs at all: no loose
// ref files, no packed refs and no reftable. Anything it can't read counts as
// "has commits", so an unreadable repo is never mistaken for an empty one.
func noCommits(gitDir string) bool {
	for _, d := range refDirs(gitDir) {
		if _, err := os.Lstat(filepath.Join(d, "reftable")); !errors.Is(err, fs.ErrNotExist) {
			return false
		}
		found := false
		err := filepath.WalkDir(filepath.Join(d, "refs"), func(_ string, en fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if !en.IsDir() {
				found = true
				return fs.SkipAll
			}
			return nil
		})
		if found || err != nil && !errors.Is(err, fs.ErrNotExist) {
			return false
		}
		f, err := os.Open(filepath.Join(d, "packed-refs"))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return false
		}
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			if l := sc.Text(); l != "" && l[0] != '#' && l[0] != '^' {
				f.Close()
				return false
			}
		}
		f.Close()
		if sc.Err() != nil {
			return false
		}
	}
	return true
}

// suggestBranch prefers main, then master, then the checked-out branch: the
// user may have a feature branch checked out, and cards should start from the
// trunk.
func suggestBranch(gitDir, current string) string {
	for _, b := range []string{"main", "master"} {
		if resolveRef(gitDir, "refs/heads/"+b) != "" {
			return b
		}
	}
	if current != "" {
		return current
	}
	return "main"
}
