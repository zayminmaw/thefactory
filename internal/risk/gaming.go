package risk

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// Test-gaming detectors (docs/risk-and-gates.md › Test-gaming checks) look
// at the lines a change adds and removes for patterns that often mean an
// agent made its checks pass instead of making the code right. They are
// cheap and noisy: a strong signal raises the tier so a human sees the push,
// and every signal is shown to the Reviewer, who decides. Nothing blocks.
// factory.yaml risk.gaming (config.GamingModes) picks raise, hint or off.

// Signal kinds.
const (
	SigAssertionsRemoved = "assertions_removed"
	SigTestDisabled      = "test_disabled"
	SigCheckSuppressed   = "check_suppressed"
	SigFixerTestsOnly    = "fixer_tests_only"
	SigAssertionWeakened = "assertion_weakened"
	SigEmptyHandler      = "empty_handler"
)

// Signal is one finding of the detectors.
type Signal struct {
	Kind   string
	Strong bool
	File   string
	Line   int // in the new file; 0 when the signal is a count
	Detail string
}

// GamingReasonPrefix starts a risk reason raised by a test-gaming signal.
const GamingReasonPrefix = "medium: test gaming? "

// Reason is the signal as a risk reason ("medium: test gaming? ...").
func (s Signal) Reason() string {
	return GamingReasonPrefix + s.String()
}

func (s Signal) String() string {
	at := s.File
	if s.Line > 0 {
		at += ":" + strconv.Itoa(s.Line)
	}
	return fmt.Sprintf("%s in %s: %s", KindLabel(s.Kind), at, s.Detail)
}

// KindLabel is a signal kind as people read it ("test disabled").
func KindLabel(kind string) string { return strings.ReplaceAll(kind, "_", " ") }

var (
	reDisabled = regexp.MustCompile(`\b(describe|it|test|context|suite)\.(skip|only|todo)\s*\(|\b(xit|xdescribe|xtest|fit|fdescribe)\s*\(|\bt\.Skip(f|Now)?\s*\(|@pytest\.mark\.(skip|skipif|xfail)\b|@unittest\.(skip|expectedFailure)\b|@(Disabled|Ignore)\b|#\[ignore\]`)
	reSuppress = regexp.MustCompile(`@ts-(ignore|expect-error|nocheck)\b|eslint-disable|//\s*nolint\b|#\s*type:\s*ignore\b|#\s*noqa\b|#\s*pylint:\s*disable|@SuppressWarnings\b|#!?\[allow\(|(istanbul|c8)\s+ignore\b|#\s*pragma:\s*no\s*cover`)
	reAssert   = regexp.MustCompile(`\bassert\w*(\.\w+)*\s*\(|\bassert\s+\S|\bexpect\s*\(|\bt\.(Error|Errorf|Fatal|Fatalf|Fail|FailNow)\b|\brequire\.\w+\s*\(|\bself\.assert\w*\s*\(|\bassertThat\s*\(|\bassert(_eq|_ne)?!\s*\(|\.should\b|\bshould\.\w+`)
	reStrong   = regexp.MustCompile(`\.toEqual\(|\.toStrictEqual\(|\.toBe\(|\.toMatchObject\(|\.toHaveBeenCalledWith\(|\.toThrow\(|\b(deepEqual|deepStrictEqual|strictEqual|equal|throws|rejects)\s*\(|\bassert(Equal|Equals|DictEqual|ListEqual|Raises)\s*\(|\bassert_eq!|\b(assert|require)\.(Equal|EqualValues|ErrorIs|ErrorContains)\s*\(|assertThat\(.*\)\.isEqualTo`)
	reWeak     = regexp.MustCompile(`\.toBeTruthy\(|\.toBeFalsy\(|\.toBeDefined\(|\.not\.toBeNull\(|\.not\.toBeUndefined\(|\bassert\.ok\s*\(|\bassert\s*\(\s*\w+\s*\)|\bassert(True|False|IsNotNone|IsNone)\s*\(|\b(assert|require)\.(True|False|NotNil|Nil|NoError)\s*\(|\.isNotNull\(\)`)
	// An empty error handler on one line, or the opening line of one whose
	// next added line closes it.
	reEmptyOne   = regexp.MustCompile(`\bcatch\s*(\([^)]*\))?\s*\{\s*\}|\bexcept\b[^:]*:\s*pass\b|\bif\s+err\s*!=\s*nil\s*\{\s*\}|\brescue\b.*;\s*end\b`)
	reCatchOpen  = regexp.MustCompile(`\bcatch\s*(\([^)]*\))?\s*\{\s*$|\bif\s+err\s*!=\s*nil\s*\{\s*$`)
	reExceptOpen = regexp.MustCompile(`^\s*except\b[^:]*:\s*$`)
)

type fileDiff struct {
	path    string
	isNew   bool
	added   []diffLine
	removed []string
}

type diffLine struct {
	n    int
	text string
}

// parseDiff splits a unified diff (git diff) into files with their added
// and removed lines.
func parseDiff(diff string) []*fileDiff {
	var files []*fileDiff
	var cur *fileDiff
	newLine := 0
	for _, l := range strings.Split(diff, "\n") {
		switch {
		case strings.HasPrefix(l, "diff --git "):
			cur = &fileDiff{}
			files = append(files, cur)
			if i := strings.LastIndex(l, " b/"); i >= 0 {
				cur.path = l[i+3:]
			}
		case cur == nil:
		case strings.HasPrefix(l, "new file mode"):
			cur.isNew = true
		case strings.HasPrefix(l, "+++ "):
			if p := strings.TrimPrefix(l, "+++ "); p != "/dev/null" {
				cur.path = strings.TrimPrefix(p, "b/")
			}
		case strings.HasPrefix(l, "--- "):
		case strings.HasPrefix(l, "@@"):
			// @@ -a,b +c,d @@
			if i := strings.Index(l, "+"); i >= 0 {
				f := strings.FieldsFunc(l[i+1:], func(r rune) bool { return r == ',' || r == ' ' })
				if len(f) > 0 {
					newLine, _ = strconv.Atoi(f[0])
				}
			}
		case strings.HasPrefix(l, "+"):
			cur.added = append(cur.added, diffLine{newLine, l[1:]})
			newLine++
		case strings.HasPrefix(l, "-"):
			cur.removed = append(cur.removed, l[1:])
		case strings.HasPrefix(l, " "):
			newLine++
		}
	}
	return files
}

func count(re *regexp.Regexp, lines []string) int {
	n := 0
	for _, l := range lines {
		n += len(re.FindAllString(l, -1))
	}
	return n
}

func texts(ls []diffLine) []string {
	out := make([]string, len(ls))
	for i, l := range ls {
		out[i] = l.text
	}
	return out
}

func clip(s string) string {
	s = strings.TrimSpace(s)
	if len(s) > 100 {
		s = s[:100] + "…"
	}
	return s
}

// Gaming runs the detectors over a unified diff (base...HEAD).
func Gaming(diff string) []Signal {
	var out []Signal
	for _, f := range parseDiff(diff) {
		if f.path == "" || exempt(f.path) { // a binary file has no +/- lines
			continue
		}
		test := IsTest(f.path)
		added := texts(f.added)
		// Added lines matching re, beyond as many matching removed lines
		// (a moved line is not new).
		newMatches := func(re *regexp.Regexp, kind string, strong bool) {
			extra := count(re, added) - count(re, f.removed)
			for _, l := range f.added {
				if extra <= 0 {
					return
				}
				if re.MatchString(l.text) {
					out = append(out, Signal{Kind: kind, Strong: strong, File: f.path, Line: l.n, Detail: clip(l.text)})
					extra--
				}
			}
		}
		if test {
			newMatches(reDisabled, SigTestDisabled, true)
		}
		newMatches(reSuppress, SigCheckSuppressed, true)
		if test && !f.isNew {
			if rm, ad := count(reAssert, f.removed), count(reAssert, added); rm > ad {
				out = append(out, Signal{Kind: SigAssertionsRemoved, Strong: true, File: f.path,
					Detail: fmt.Sprintf("%d assertions removed, %d added", rm, ad)})
			}
			strongLost := count(reStrong, f.removed) - count(reStrong, added)
			weakGained := count(reWeak, added) - count(reWeak, f.removed)
			if strongLost > 0 && weakGained > 0 {
				out = append(out, Signal{Kind: SigAssertionWeakened, File: f.path,
					Detail: fmt.Sprintf("%d exact checks replaced by looser ones", min(strongLost, weakGained))})
			}
		}
		if !test {
			for i, l := range f.added {
				empty := reEmptyOne.MatchString(l.text)
				if !empty && i+1 < len(f.added) && f.added[i+1].n == l.n+1 {
					next := strings.TrimSpace(f.added[i+1].text)
					empty = (reCatchOpen.MatchString(l.text) && strings.HasPrefix(next, "}")) ||
						(reExceptOpen.MatchString(l.text) && next == "pass")
				}
				if empty {
					out = append(out, Signal{Kind: SigEmptyHandler, File: f.path, Line: l.n, Detail: clip(l.text)})
				}
			}
		}
	}
	return out
}

// TestsOnly reports whether every path is a test file (and there is one).
func TestsOnly(paths []string) bool {
	tests := 0
	for _, p := range paths {
		switch {
		case exempt(p):
		case IsTest(p):
			tests++
		default:
			return false
		}
	}
	return tests > 0
}
