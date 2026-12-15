package engine

import (
	"fmt"
	"path"
	"strings"
)

// lockfiles are generated dependency locks. Their hunks are hashes and
// version pins that no reviewer reads line by line, and they are often the
// largest part of a diff. The manifest next to them (package.json, go.mod)
// still shows the dependency change in full.
var lockfiles = map[string]bool{
	"pnpm-lock.yaml": true, "package-lock.json": true, "npm-shrinkwrap.json": true, "yarn.lock": true,
	"bun.lock": true, "bun.lockb": true, "go.sum": true, "Cargo.lock": true, "poetry.lock": true,
	"uv.lock": true, "Pipfile.lock": true, "Gemfile.lock": true, "composer.lock": true, "mix.lock": true,
	"pubspec.lock": true, "Podfile.lock": true, "packages.lock.json": true, "flake.lock": true,
	"gradle.lockfile": true,
}

type diffFile struct {
	path       string
	text       string
	added, del int
}

// packDiff fits a unified diff into about limit bytes for a context pack.
// Lockfile hunks become one line with their counts. If the rest is still
// too long, every file is cut to the same byte cap, so each changed file
// keeps its header and its first hunks, and a note says how much is cut.
// (Cutting the whole diff from one end, as before, could drop every source
// file and keep only a lockfile.) The limit is soft by a note per file.
func packDiff(diff string, limit int) string {
	files := splitDiff(diff)
	if len(files) == 0 {
		return diff
	}
	for i, f := range files {
		if lockfiles[path.Base(f.path)] {
			header, _, _ := strings.Cut(f.text, "\n")
			files[i].text = fmt.Sprintf("%s\n… lockfile: +%d −%d lines, hunks left out\n", header, f.added, f.del)
		}
	}
	total := 0
	for _, f := range files {
		total += len(f.text)
	}
	if total > limit {
		capBytes := fairCap(files, limit)
		for i, f := range files {
			if len(f.text) > capBytes {
				files[i].text = cutFile(f.text, capBytes)
			}
		}
	}
	var b strings.Builder
	for _, f := range files {
		b.WriteString(f.text)
	}
	return b.String()
}

// splitDiff splits git diff output into one entry per file. Text before the
// first "diff --git" line, which git does not print, is dropped.
func splitDiff(diff string) []diffFile {
	var out []diffFile
	rest := diff
	if !strings.HasPrefix(rest, "diff --git ") {
		i := strings.Index(rest, "\ndiff --git ")
		if i < 0 {
			return nil
		}
		rest = rest[i+1:]
	}
	for rest != "" {
		end := strings.Index(rest, "\ndiff --git ")
		chunk := rest
		if end >= 0 {
			chunk, rest = rest[:end+1], rest[end+1:]
		} else {
			rest = ""
		}
		f := diffFile{text: chunk}
		header, body, _ := strings.Cut(chunk, "\n")
		if i := strings.LastIndex(header, " b/"); i >= 0 {
			f.path = strings.Trim(header[i+3:], `"`)
		}
		// Only lockfiles show their counts, so only they are counted.
		if lockfiles[path.Base(f.path)] {
			for l := range strings.SplitSeq(body, "\n") {
				switch {
				case strings.HasPrefix(l, "+++ "), strings.HasPrefix(l, "--- "):
				case strings.HasPrefix(l, "+"):
					f.added++
				case strings.HasPrefix(l, "-"):
					f.del++
				}
			}
		}
		out = append(out, f)
	}
	return out
}

// fairCap is the largest per-file byte cap c with sum(min(len, c)) <= limit.
func fairCap(files []diffFile, limit int) int {
	lo, hi := 0, 0
	for _, f := range files {
		hi = max(hi, len(f.text))
	}
	for lo < hi {
		mid := (lo + hi + 1) / 2
		sum := 0
		for _, f := range files {
			sum += min(len(f.text), mid)
		}
		if sum <= limit {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	return lo
}

// cutFile keeps whole lines of one file's diff up to capBytes (at least its
// header line) and notes how many lines were left out.
func cutFile(text string, capBytes int) string {
	keep := text[:capBytes]
	if i := strings.LastIndex(keep, "\n"); i >= 0 {
		keep = keep[:i+1]
	} else {
		header, _, _ := strings.Cut(text, "\n")
		keep = header + "\n"
	}
	left := strings.Count(text[len(keep):], "\n")
	return keep + fmt.Sprintf("… [%d more lines of this file's diff cut to fit; read the file for the rest]\n", left)
}
