// Package memory reads the persistent memory in a repo's .factory/memory/
// and assembles each run's context pack (SPEC.md › Memory layer).
// Agents never write memory directly.
package memory

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

const Dir = ".factory/memory"

// Section is one heading-delimited part of a memory file.
type Section struct {
	File    string
	Heading string
	Body    string
}

// Load reads every markdown file under .factory/memory, split by heading.
func Load(root string) []Section {
	var out []Section
	base := filepath.Join(root, Dir)
	filepath.WalkDir(base, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".md") || d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil || len(b) > 256*1024 {
			return nil
		}
		rel, _ := filepath.Rel(root, p)
		out = append(out, split(rel, string(b))...)
		return nil
	})
	return out
}

var headingRe = regexp.MustCompile(`(?m)^#{1,3} .*$`)

func split(file, text string) []Section {
	idx := headingRe.FindAllStringIndex(text, -1)
	if len(idx) == 0 {
		return []Section{{File: file, Body: strings.TrimSpace(text)}}
	}
	var out []Section
	if pre := strings.TrimSpace(text[:idx[0][0]]); pre != "" {
		out = append(out, Section{File: file, Body: pre})
	}
	for i, ix := range idx {
		end := len(text)
		if i+1 < len(idx) {
			end = idx[i+1][0]
		}
		out = append(out, Section{File: file, Heading: strings.TrimSpace(text[ix[0]:ix[1]]), Body: strings.TrimSpace(text[ix[1]:end])})
	}
	return out
}

var wordRe = regexp.MustCompile(`[A-Za-z][A-Za-z0-9_-]{3,}`)

var stop = map[string]bool{"that": true, "this": true, "with": true, "when": true, "then": true, "given": true, "should": true,
	"from": true, "have": true, "will": true, "user": true, "into": true, "page": true, "there": true, "their": true, "they": true,
	"what": true, "which": true, "were": true, "been": true, "also": true, "only": true, "each": true, "some": true, "more": true}

// Keywords extracts lowercase words and path segments from texts.
func Keywords(texts ...string) map[string]bool {
	kw := map[string]bool{}
	for _, t := range texts {
		for _, w := range wordRe.FindAllString(t, -1) {
			w = strings.ToLower(w)
			if !stop[w] {
				kw[w] = true
			}
		}
	}
	return kw
}

// alwaysFiles are included whole (they should stay short).
var alwaysFiles = map[string]bool{".factory/memory/project.md": true, ".factory/memory/conventions.md": true}

// Select picks the sections relevant to the keywords, within budget bytes.
func Select(secs []Section, kw map[string]bool, budget int) string {
	type scored struct {
		s     Section
		score int
		order int
	}
	var picked []scored
	for i, s := range secs {
		score := 0
		if alwaysFiles[s.File] {
			score = 1000
		} else {
			text := strings.ToLower(s.Heading + " " + s.Body)
			for w := range kw {
				if strings.Contains(text, w) {
					score++
				}
			}
		}
		if score > 0 {
			picked = append(picked, scored{s, score, i})
		}
	}
	sort.SliceStable(picked, func(a, b int) bool { return picked[a].score > picked[b].score })
	var keep []scored
	used := 0
	for _, p := range picked {
		n := len(p.s.Body) + len(p.s.Heading) + 40
		if used+n > budget {
			continue
		}
		used += n
		keep = append(keep, p)
	}
	sort.SliceStable(keep, func(a, b int) bool { return keep[a].order < keep[b].order })
	var b strings.Builder
	last := ""
	for _, k := range keep {
		if k.s.File != last {
			fmt.Fprintf(&b, "\n### From %s\n", k.s.File)
			last = k.s.File
		}
		if k.s.Heading != "" {
			b.WriteString("#" + k.s.Heading + "\n")
		}
		b.WriteString(k.s.Body + "\n")
	}
	return strings.TrimSpace(b.String())
}
