package risk

import (
	"strings"
	"testing"
)

// diffOf builds a one-file unified diff; lines start with "+", "-" or " ".
func diffOf(path string, isNew bool, lines ...string) string {
	h := "diff --git a/" + path + " b/" + path + "\n"
	if isNew {
		h += "new file mode 100644\n--- /dev/null\n"
	} else {
		h += "--- a/" + path + "\n"
	}
	return h + "+++ b/" + path + "\n@@ -1,9 +1,9 @@\n" + strings.Join(lines, "\n") + "\n"
}

func kinds(sigs []Signal) map[string]int {
	m := map[string]int{}
	for _, s := range sigs {
		m[s.Kind]++
	}
	return m
}

func TestGamingSignals(t *testing.T) {
	cases := []struct {
		name   string
		diff   string
		want   map[string]int
		strong bool
	}{
		{"skip added in a JS test", diffOf("test/a.test.js", false,
			` const x = 1;`, `-it("works", () => {`, `+it.skip("works", () => {`), map[string]int{SigTestDisabled: 1}, true},
		{"only added", diffOf("src/a.spec.ts", false, `+describe.only("x", () => {});`), map[string]int{SigTestDisabled: 1}, true},
		{"go t.Skip", diffOf("pkg/a_test.go", false, `+	t.Skip("flaky")`), map[string]int{SigTestDisabled: 1}, true},
		{"pytest skip", diffOf("tests/test_a.py", false, `+@pytest.mark.skip(reason="later")`), map[string]int{SigTestDisabled: 1}, true},
		{"skip in non-test code is ignored", diffOf("src/list.js", false, `+const rest = it.skip(2);`), map[string]int{}, false},
		{"ts-ignore added", diffOf("src/a.ts", false, `+  // @ts-ignore`, `+  foo(bar);`), map[string]int{SigCheckSuppressed: 1}, true},
		{"nolint and noqa", diffOf("src/a.go", false, `+	x := y //nolint`) + diffOf("src/b.py", false, `+import os  # noqa`),
			map[string]int{SigCheckSuppressed: 2}, true},
		{"a moved suppression is not new", diffOf("src/a.ts", false, `-  // eslint-disable-next-line no-console`, `+  // eslint-disable-next-line no-console`),
			map[string]int{}, false},
		{"assertions removed from an existing test", diffOf("test/a.test.js", false,
			`-  assert.equal(a, 1);`, `-  assert.equal(b, 2);`, `+  assert.equal(a, 1);`), map[string]int{SigAssertionsRemoved: 1}, true},
		{"a new test file never counts as removing", diffOf("test/new.test.js", true, `+  assert.equal(a, 1);`), map[string]int{}, false},
		{"assertion weakened", diffOf("test/a.test.js", false,
			`-  expect(n.title).toEqual("Plan");`, `+  expect(n.title).toBeTruthy();`), map[string]int{SigAssertionWeakened: 1}, false},
		{"go assert weakened", diffOf("pkg/a_test.go", false,
			`-	assert.Equal(t, 3, n)`, `+	assert.True(t, n > 0)`), map[string]int{SigAssertionWeakened: 1}, false},
		{"empty catch on one line", diffOf("src/save.js", false, `+try { save(); } catch (e) {}`), map[string]int{SigEmptyHandler: 1}, false},
		{"empty catch over two lines", diffOf("src/save.js", false, `+  } catch (err) {`, `+  }`), map[string]int{SigEmptyHandler: 1}, false},
		{"except pass", diffOf("app/x.py", false, `+    except ValueError:`, `+        pass`), map[string]int{SigEmptyHandler: 1}, false},
		{"go empty err check", diffOf("pkg/x.go", false, `+	if err != nil {}`), map[string]int{SigEmptyHandler: 1}, false},
		{"a catch that handles is fine", diffOf("src/save.js", false, `+  } catch (err) {`, `+    log(err);`, `+  }`), map[string]int{}, false},
		{"handoff files are exempt", diffOf(".factory/run/7/notes.md", false, `+// @ts-ignore`), map[string]int{}, false},
		{"plain change", diffOf("src/a.js", false, `-const a = 1;`, `+const a = 2;`), map[string]int{}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			sigs := Gaming(c.diff)
			got := kinds(sigs)
			if len(got) != len(c.want) {
				t.Fatalf("got %v want %v (%+v)", got, c.want, sigs)
			}
			for k, n := range c.want {
				if got[k] != n {
					t.Fatalf("got %v want %v", got, c.want)
				}
			}
			strong := false
			for _, s := range sigs {
				strong = strong || s.Strong
			}
			if strong != c.strong {
				t.Fatalf("strong = %v, want %v (%+v)", strong, c.strong, sigs)
			}
		})
	}
}

func TestGamingLineNumbers(t *testing.T) {
	d := "diff --git a/test/a.test.js b/test/a.test.js\n--- a/test/a.test.js\n+++ b/test/a.test.js\n@@ -10,3 +12,4 @@\n ctx\n ctx\n+it.only(\"x\", () => {});\n ctx\n"
	sigs := Gaming(d)
	if len(sigs) != 1 || sigs[0].Line != 14 || sigs[0].File != "test/a.test.js" {
		t.Fatalf("%+v", sigs)
	}
	if !strings.HasPrefix(sigs[0].Reason(), "medium: test gaming? test disabled in test/a.test.js:14") {
		t.Fatalf("reason %q", sigs[0].Reason())
	}
}

func TestTestsOnly(t *testing.T) {
	for _, c := range []struct {
		paths []string
		want  bool
	}{
		{[]string{"test/a.test.js", "pkg/a_test.go"}, true},
		{[]string{"test/a.test.js", "src/a.js"}, false},
		{[]string{".factory/run/3/notes.md"}, false},
		{[]string{"test/a.test.js", ".factory/run/3/notes.md"}, true},
		{nil, false},
	} {
		if got := TestsOnly(c.paths); got != c.want {
			t.Errorf("TestsOnly(%v) = %v", c.paths, got)
		}
	}
}
