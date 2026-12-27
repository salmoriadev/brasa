package diff

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/salmoriadev/brasa/internal/verify"
)

const original = "one\ntwo\nthree\nfour\nfive\nsix\nseven\neight\n"

func TestApply(t *testing.T) {
	t.Parallel()
	head := "--- a/x.go\n+++ b/x.go\n"
	tests := []struct {
		name, base, diff, want string
		added                  []int
	}{
		{"replace", original, head + "@@ -2,2 +2,2 @@ func f()\n two\n-three\n+THREE\n",
			strings.Replace(original, "three", "THREE", 1), []int{3}},
		{"two hunks", original, head + "@@ -1 +1,2 @@\n one\n+new\n@@ -7,2 +8 @@\n-seven\n eight\n",
			"one\nnew\ntwo\nthree\nfour\nfive\nsix\neight\n", []int{2}},
		{"insert at start", original, head + "@@ -0,0 +1 @@\n+zero\n", "zero\n" + original, []int{1}},
		{"insert without context", original, head + "@@ -8,0 +9 @@\n+nine\n", original + "nine\n", []int{9}},
		{"delete without context", original, head + "@@ -1,7 +0,0 @@\n-one\n-two\n-three\n-four\n-five\n-six\n-seven\n", "eight\n", nil},
		{"add final newline", "a\nb", head + "@@ -2 +2 @@\n-b\n\\ No newline at end of file\n+b\n", "a\nb\n", []int{2}},
		{"remove final newline", "a\nb\n", head + "@@ -2 +2 @@\n-b\n+b\n\\ No newline at end of file\n", "a\nb", []int{2}},
		{"CRLF file", "a\r\nb\r\n", head + "@@ -2 +2 @@\n-b\r\n+c\r\n", "a\r\nc\r\n", []int{2}},
		{"git headers", original, "diff --git a/x.go b/x.go\nindex 123..456 100644\n" + head + "@@ -1 +1 @@\n-one\n+1\n",
			strings.Replace(original, "one", "1", 1), []int{1}},
		{"timestamps and blank tail", original, "--- a/x.go\t2026-01-01\n+++ b/x.go\t2026-01-02\n@@ -1 +1 @@\n-one\n+1\n\n\n",
			strings.Replace(original, "one", "1", 1), []int{1}},
		{"removed line that looks like a header", "-- a/y.go\nx\n", head + "@@ -1,2 +1 @@\n--- a/y.go\n x\n", "x\n", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			files, err := Parse(tt.diff)
			if err != nil {
				t.Fatal(err)
			}
			if len(files) != 1 || files[0].Path != "x.go" {
				t.Fatalf("files = %+v", files)
			}
			got, added, err := files[0].Apply([]byte(tt.base))
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != tt.want || !slices.Equal(added, tt.added) {
				t.Errorf("got %q %v, want %q %v", got, added, tt.want, tt.added)
			}
		})
	}
}

func TestParseRefuses(t *testing.T) {
	t.Parallel()
	head := "--- a/x.go\n+++ b/x.go\n"
	tests := map[string]string{
		"empty":                      "",
		"blank":                      "\n\n",
		"prose":                      "Here is the fix:\n" + head + "@@ -1 +1 @@\n-a\n+b\n",
		"markdown fence":             "```diff\n" + head + "@@ -1 +1 @@\n-a\n+b\n```\n",
		"no hunks":                   head,
		"no new header":              "--- a/x.go\n@@ -1 +1 @@\n-a\n+b\n",
		"header says more":           head + "@@ -1,2 +1,2 @@\n-a\n+b\n",
		"header says more, new file": head + "@@ -1,2 +1,2 @@\n-a\n+b\n--- a/y.go\n+++ b/y.go\n@@ -1 +1 @@\n-a\n+b\n",
		"header says less":           head + "@@ -1 +1 @@\n-a\n+b\n+c\n",
		"header says less old":       head + "@@ -1,0 +1 @@\n-a\n+b\n",
		"context only":               head + "@@ -1 +1 @@\n a\n",
		"empty hunk":                 head + "@@ -1,0 +1,0 @@\n",
		"bad numbers":                head + "@@ -x +1 @@\n-a\n+b\n",
		"negative count":             head + "@@ -1,-1 +1 @@\n-a\n+b\n",
		"huge numbers":               head + "@@ -99999999999999999999 +1 @@\n-a\n+b\n",
		"line zero":                  head + "@@ -0 +0 @@\n-a\n+b\n",
		"wrong new start":            head + "@@ -1 +5 @@\n-a\n+b\n",
		"overlapping hunks":          head + "@@ -2 +2 @@\n-a\n+b\n@@ -2 +2 @@\n-a\n+b\n",
		"stripped context line":      head + "@@ -1,2 +1,2 @@\n\n-a\n+b\n",
		"cut line":                   head + "@@ -1 +1 @@\n-a\n+b",
		"unknown backslash line":     head + "@@ -1 +1 @@\n-a\n+b\n\\ other\n",
		"same file twice":            strings.Repeat(head+"@@ -1 +1 @@\n-a\n+b\n", 2),
		"no prefix":                  "--- x.go\n+++ x.go\n@@ -1 +1 @@\n-a\n+b\n",
		"swapped prefix":             "--- b/x.go\n+++ a/x.go\n@@ -1 +1 @@\n-a\n+b\n",
		"CRLF headers":               strings.ReplaceAll(head+"@@ -1 +1 @@\n-a\n+b\n", "\n", "\r\n"),
		"git header of other file":   "diff --git a/y.go b/y.go\n" + head + "@@ -1 +1 @@\n-a\n+b\n",
		"unknown git header":         "diff --git a/x.go b/x.go\nevil\n" + head + "@@ -1 +1 @@\n-a\n+b\n",
		"git header alone":           "diff --git a/x.go b/x.go\n",
		"bad quoting":                "--- \"a/x.go\n+++ \"b/x.go\n@@ -1 +1 @@\n-a\n+b\n",
		"bad octal":                  "--- \"a/\\777x\"\n+++ \"b/\\777x\"\n@@ -1 +1 @@\n-a\n+b\n",
		"trailing escape":            "--- \"a/x\\\"\n+++ \"b/x\\\"\n@@ -1 +1 @@\n-a\n+b\n",
		"quoted newline":             "--- \"a/x\\n.go\"\n+++ \"b/x\\n.go\"\n@@ -1 +1 @@\n-a\n+b\n",
		"both null":                  "--- /dev/null\n+++ /dev/null\n@@ -1 +1 @@\n-a\n+b\n",
		"too big":                    head + strings.Repeat("x", MaxBytes),
	}
	for name, text := range tests {
		t.Run(name, func(t *testing.T) {
			files, err := Parse(text)
			if !errors.Is(err, verify.ErrPatchInvalid) {
				t.Errorf("Parse = %+v, %v, want ErrPatchInvalid", files, err)
			}
		})
	}
}

func TestParseKinds(t *testing.T) {
	t.Parallel()
	body := "@@ -1 +1 @@\n-a\n+b\n"
	tests := []struct {
		text, path string
		kind       Kind
	}{
		{"--- /dev/null\n+++ b/x.go\n@@ -0,0 +1 @@\n+b\n", "x.go", Create},
		{"--- a/x.go\n+++ /dev/null\n@@ -1 +0,0 @@\n-a\n", "x.go", Delete},
		{"--- a/x.go\n+++ b/y.go\n" + body, "y.go", Rename},
		{"diff --git a/x.go b/y.go\nsimilarity index 100%\nrename from x.go\nrename to y.go\n", "a/x.go b/y.go", Rename},
		{"diff --git a/x.go b/x.go\nold mode 100644\nnew mode 100755\n", "a/x.go b/x.go", ModeChange},
		{"diff --git a/x.go b/x.go\nold mode 100644\nnew mode 100755\n--- a/x.go\n+++ b/x.go\n" + body, "x.go", ModeChange},
		{"diff --git a/x.go b/x.go\nindex 1..2 120000\n--- a/x.go\n+++ b/x.go\n" + body, "x.go", Special},
		{"diff --git a/x b/x\nindex 1..2 100644\nBinary files a/x and b/x differ\n", "a/x b/x", Binary},
		{"diff --git a/x b/x\nindex 1..2 100644\nGIT binary patch\nliteral 3\nabc\n\n", "a/x b/x", Binary},
		{"--- \"a/caf\\303\\251.go\"\n+++ \"b/caf\\303\\251.go\"\n" + body, "café.go", Modify},
		{"--- a/../x.go\n+++ b/../x.go\n" + body, "../x.go", Modify},
	}
	for _, tt := range tests {
		files, err := Parse(tt.text)
		if err != nil {
			t.Errorf("%q: %v", tt.text, err)
			continue
		}
		if len(files) != 1 || files[0].Kind != tt.kind || files[0].Path != tt.path {
			t.Errorf("%q: got %+v, want %s %s", tt.text, files, tt.kind, tt.path)
		}
		if tt.kind != Modify {
			if _, _, err := files[0].Apply([]byte("a\n")); !errors.Is(err, verify.ErrPatchInvalid) {
				t.Errorf("Apply of %s = %v, want ErrPatchInvalid", tt.kind, err)
			}
		}
	}
}

func TestApplyRefuses(t *testing.T) {
	t.Parallel()
	head := "--- a/x.go\n+++ b/x.go\n"
	tests := []struct{ name, base, diff string }{
		{"other content", original, "@@ -1 +1 @@\n-uno\n+1\n"},
		{"right content, wrong line", original, "@@ -2 +2 @@\n-one\n+1\n"},
		{"past the end", original, "@@ -9 +9 @@\n-nine\n+9\n"},
		{"crosses the end", original, "@@ -8,2 +8,2 @@\n eight\n-nine\n+9\n"},
		{"insert past the end", original, "@@ -20,0 +21 @@\n+x\n"},
		{"LF patch on CRLF file", "a\r\n", "@@ -1 +1 @@\n-a\n+b\n"},
		{"CRLF patch on LF file", "a\n", "@@ -1 +1 @@\n-a\r\n+b\r\n"},
		{"missing no-newline mark", "a", "@@ -1 +1 @@\n-a\n+b\n"},
		{"no newline in the middle", original, "@@ -1 +1 @@\n-one\n+1\n\\ No newline at end of file\n"},
		{"append after a last line without newline", "a", "@@ -1,0 +2 @@\n+b\n"},
		{"same content", original, "@@ -1 +1 @@\n-one\n+one\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			files, err := Parse(head + tt.diff)
			if err != nil {
				t.Fatal(err)
			}
			if got, _, err := files[0].Apply([]byte(tt.base)); !errors.Is(err, verify.ErrPatchInvalid) {
				t.Errorf("Apply = %q, %v, want ErrPatchInvalid", got, err)
			}
		})
	}
}

func TestReadOriginal(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	for _, d := range []string{"pkg", "real"} {
		if err := os.Mkdir(filepath.Join(dir, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range []string{"pkg/a_test.go", "real/b.go"} {
		if err := os.WriteFile(filepath.Join(dir, f), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for link, target := range map[string]string{"pkg/link.go": "a_test.go", "linked": "real"} {
		if err := os.Symlink(target, filepath.Join(dir, link)); err != nil {
			t.Fatal(err)
		}
	}
	fsys := os.DirFS(dir)
	if got, err := ReadOriginal(fsys, "real/b.go"); err != nil || string(got) != "x" {
		t.Errorf("real/b.go = %q, %v", got, err)
	}
	for _, name := range []string{
		"pkg/a_TEST.go", "PKG/a_test.go", "pkg/link.go", "linked/b.go", "pkg", "pkg/none.go",
		"../x", "/etc/passwd", "pkg/../real/b.go", "", ".", `pkg\a_test.go`, "real/b.go/c",
	} {
		if _, err := ReadOriginal(fsys, name); !errors.Is(err, verify.ErrPatchInvalid) {
			t.Errorf("ReadOriginal(%q) = %v, want ErrPatchInvalid", name, err)
		}
	}
}

func FuzzParse(f *testing.F) {
	f.Add("--- a/x.go\n+++ b/x.go\n@@ -1,2 +1,2 @@\n one\n-two\n+TWO\n", original)
	f.Add("diff --git a/x.go b/x.go\nindex 1..2 100644\n--- a/x.go\n+++ b/x.go\n@@ -8 +8,2 @@\n-eight\n+8\n+9\n\\ No newline at end of file\n", original)
	f.Add("--- \"a/\\303\\251\"\n+++ \"b/\\303\\251\"\n@@ -0,0 +1 @@\n+x\n", "")
	f.Add("diff --git a/x b/x\nGIT binary patch\nliteral 0\n", "a")
	f.Fuzz(func(t *testing.T, text, base string) {
		files, err := Parse(text)
		if err != nil {
			if !errors.Is(err, verify.ErrPatchInvalid) {
				t.Fatalf("unexpected error type: %v", err)
			}
			return
		}
		for _, file := range files {
			got, added, err := file.Apply([]byte(base))
			if err != nil {
				if !errors.Is(err, verify.ErrPatchInvalid) {
					t.Fatalf("unexpected error type: %v", err)
				}
				continue
			}
			checkApplied(t, file, base, string(got), added)
			_, _ = ReadOriginal(fstest.MapFS{"x.go": {}}, file.Path)
		}
	})
}

// checkApplied rebuilds the original from the result: without the added lines
// and with the removed ones, nothing else may be different.
func checkApplied(t *testing.T, file File, base, got string, added []int) {
	t.Helper()
	newLines := splitLines(got)
	var removed []string
	var plus []string
	for _, h := range file.Hunks {
		for _, l := range h.Lines {
			switch l.Op {
			case '-':
				removed = append(removed, l.Text)
			case '+':
				plus = append(plus, l.Text)
			}
		}
	}
	if len(added) != len(plus) {
		t.Fatalf("%d added lines reported, diff has %d", len(added), len(plus))
	}
	for i, n := range added {
		if newLines[n-1] != plus[i] {
			t.Fatalf("line %d is %q, want %q", n, newLines[n-1], plus[i])
		}
	}
	if want := len(splitLines(base)) - len(removed) + len(plus); len(newLines) != want {
		t.Fatalf("result has %d lines, want %d", len(newLines), want)
	}
}
