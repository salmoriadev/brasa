package sandbox

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	"github.com/salmoriadev/brasa/internal/verify"
)

// gitRepo commits files and returns the repository and the commit. A value that
// starts with "->" is a symbolic link.
func gitRepo(t *testing.T, files map[string]string) (dir, commit string) {
	t.Helper()
	dir = t.TempDir()
	runGit(t, dir, "init", "-q")
	for name, content := range files {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		var err error
		if target, ok := strings.CutPrefix(content, "->"); ok {
			err = os.Symlink(target, p)
		} else {
			err = os.WriteFile(p, []byte(content), 0o644)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	runGit(t, dir, "add", "-A")
	runGit(t, dir, "commit", "-q", "-m", "x")
	return dir, runGit(t, dir, "rev-parse", "HEAD")
}

func runGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	args = append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false"}, args...)
	cmd := exec.CommandContext(t.Context(), "git", args...)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v: %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func newSandbox(t *testing.T) *Docker {
	t.Helper()
	d, err := New(Config{WorkDir: filepath.Join(t.TempDir(), "work")})
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// checkedOut returns a workspace as Prepare does, but without Docker.
func checkedOut(t *testing.T, d *Docker, files map[string]string) verify.Workspace {
	t.Helper()
	repo, commit := gitRepo(t, files)
	cache := &moduleCache{root: filepath.Join(d.cfg.WorkDir, "modcache-test")}
	if err := os.MkdirAll(cache.root, 0o700); err != nil {
		t.Fatal(err)
	}
	ws, err := d.newWorkspace(cache, commit)
	if err != nil {
		t.Fatal(err)
	}
	if err := checkout(t.Context(), verify.Source{RepoDir: repo, Commit: commit, ModuleDir: "."}, ws.Dir); err != nil {
		t.Fatal(err)
	}
	return ws
}

func read(t *testing.T, parts ...string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(parts...))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestNewRefusesUnsafeConfig(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	tests := map[string]Config{
		"no work directory": {},
		"image by tag":      {WorkDir: dir, Image: "golang:1.27"},
		"image as a flag":   {WorkDir: dir, Image: "--privileged@sha256:" + strings.Repeat("0", 64)},
		"CPU set":           {WorkDir: dir, CPUSet: "0;1"},
		"name prefix":       {WorkDir: dir, NamePrefix: "--x"},
		"flag in the tags":  {WorkDir: dir, Tags: "a -toolexec=x"},
		"empty tag":         {WorkDir: dir, Tags: "a,"},
		"unlimited memory":  {WorkDir: dir, MemoryMB: -1},
		"unlimited pids":    {WorkDir: dir, Processes: -1},
	}
	for name, cfg := range tests {
		if _, err := New(cfg); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestLateOOM(t *testing.T) {
	t.Parallel()
	killed, oom := state{ExitCode: 137}, state{ExitCode: 137, OOMKilled: true}
	failure := errors.New("no daemon")
	tests := map[string]struct {
		first state
		late  []state // what each new look finds, the last one repeated
		err   error
		grace time.Duration
		want  state
		looks bool
	}{
		"known at once":    {first: oom, grace: time.Minute, want: oom},
		"arrives late":     {first: killed, late: []state{killed, oom}, grace: time.Minute, want: oom, looks: true},
		"killed by itself": {first: killed, late: []state{killed}, grace: 120 * time.Millisecond, want: killed, looks: true},
		"other exit code":  {first: state{ExitCode: 1}, grace: time.Minute, want: state{ExitCode: 1}},
		"success":          {grace: time.Minute},
		"daemon goes away": {first: killed, err: failure, grace: time.Minute, looks: true},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			looks := 0
			got, err := lateOOM(tt.first, func() (state, error) {
				looks++
				if tt.err != nil {
					return state{}, tt.err
				}
				return tt.late[min(looks, len(tt.late))-1], nil
			}, tt.grace)
			if got != tt.want || !errors.Is(err, tt.err) || (looks > 0) != tt.looks {
				t.Errorf("got %+v, %v after %d looks", got, err, looks)
			}
		})
	}
}

func TestCheckoutIgnoresRepositoryConfiguration(t *testing.T) {
	t.Parallel()
	marker := filepath.Join(t.TempDir(), "executed")
	repo, commit := gitRepo(t, map[string]string{
		"svc/go.mod":         "module example.com/svc\n",
		"svc/a.txt":          "$Format:%H$ original\r\n",
		"svc/hidden.txt":     "still here\n",
		"svc/.gitattributes": "a.txt filter=evil export-subst\nhidden.txt export-ignore\n",
		"svc/dir/link":       "->../a.txt",
		"other/secret.txt":   "not part of the module\n",
	})
	runGit(t, repo, "config", "filter.evil.smudge", "touch "+marker)
	runGit(t, repo, "config", "core.fsmonitor", "touch "+marker)
	hook := filepath.Join(repo, ".git", "hooks", "post-checkout")
	if err := os.MkdirAll(filepath.Dir(hook), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(hook, []byte("#!/bin/sh\ntouch "+marker+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	// Uncommitted changes must not leak into the checkout.
	if err := os.WriteFile(filepath.Join(repo, "svc", "a.txt"), []byte("dirty"), 0o644); err != nil {
		t.Fatal(err)
	}

	dir := t.TempDir()
	if err := checkout(t.Context(), verify.Source{RepoDir: repo, Commit: commit, ModuleDir: "svc"}, dir); err != nil {
		t.Fatal(err)
	}
	if got := read(t, dir, "a.txt"); got != "$Format:%H$ original\r\n" {
		t.Errorf("a.txt = %q", got)
	}
	if got := read(t, dir, "hidden.txt"); got != "still here\n" {
		t.Errorf("hidden.txt = %q", got)
	}
	if target, err := os.Readlink(filepath.Join(dir, "dir", "link")); err != nil || target != "../a.txt" {
		t.Errorf("link = %q, %v", target, err)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Error("a hook or filter of the repository was executed")
	}
}

func TestCheckoutRefuses(t *testing.T) {
	t.Parallel()
	const mod = "module example.com/x\n"
	repo, commit := gitRepo(t, map[string]string{
		"ok/go.mod":          mod,
		"absolute/go.mod":    mod,
		"absolute/link":      "->/etc/passwd",
		"parent/go.mod":      mod,
		"parent/link":        "->../ok/go.mod",
		"through/go.mod":     mod,
		"through/d/up":       "->..",
		"through/escape":     "->d/up/../ok",
		"no-module/file.txt": "x\n",
	})
	tree := runGit(t, repo, "rev-parse", "HEAD^{tree}")
	tests := map[string]verify.Source{
		"branch name":              {Commit: "HEAD", ModuleDir: "ok"},
		"short hash":               {Commit: commit[:12], ModuleDir: "ok"},
		"tree instead of commit":   {Commit: tree, ModuleDir: "ok"},
		"unknown commit":           {Commit: strings.Repeat("1", 40), ModuleDir: "ok"},
		"parent directory":         {Commit: commit, ModuleDir: "../x"},
		"absolute directory":       {Commit: commit, ModuleDir: "/etc"},
		"missing directory":        {Commit: commit, ModuleDir: "none"},
		"no go.mod":                {Commit: commit, ModuleDir: "no-module"},
		"absolute link":            {Commit: commit, ModuleDir: "absolute"},
		"link to the parent":       {Commit: commit, ModuleDir: "parent"},
		"link through a directory": {Commit: commit, ModuleDir: "through"},
	}
	for name, src := range tests {
		src.RepoDir = repo
		if err := checkout(t.Context(), src, t.TempDir()); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestDerive(t *testing.T) {
	t.Parallel()
	d := newSandbox(t)
	base := checkedOut(t, d, map[string]string{
		"go.mod":      "module example.com/x\n",
		"a/a.go":      "package a\n\nvar x = 1\n",
		"a/link.go":   "->a.go",
		"a/run.sh":    "x\n",
		"linkdir":     "->a",
		"a/b/c/d.txt": "deep\n",
	})
	patch := verify.Patch{Diff: "--- a/a/a.go\n+++ b/a/a.go\n@@ -3 +3 @@\n-var x = 1\n+var x = 2\n"}
	got, err := d.Derive(t.Context(), base, patch)
	if err != nil {
		t.Fatal(err)
	}
	if s := read(t, got.Dir, "a/a.go"); s != "package a\n\nvar x = 2\n" {
		t.Errorf("patched file = %q", s)
	}
	if s := read(t, base.Dir, "a/a.go"); s != "package a\n\nvar x = 1\n" {
		t.Errorf("the original changed: %q", s)
	}
	if s := read(t, got.Dir, "a/b/c/d.txt"); s != "deep\n" {
		t.Errorf("copied file = %q", s)
	}
	if got.ID == base.ID || got.Dir == base.Dir || got.OutDir == base.OutDir || got.Commit != base.Commit {
		t.Errorf("workspaces are not separate: %+v and %+v", base, got)
	}

	before := len(d.workspaces)
	edit := "\n@@ -1 +1 @@\n-x\n+y\n"
	for name, diff := range map[string]string{
		"empty":             "",
		"other content":     "--- a/a/a.go\n+++ b/a/a.go" + edit,
		"missing file":      "--- a/none.go\n+++ b/none.go" + edit,
		"parent":            "--- a/../x\n+++ b/../x" + edit,
		"absolute":          "--- a//etc/passwd\n+++ b//etc/passwd" + edit,
		"link":              "--- a/a/link.go\n+++ b/a/link.go\n@@ -3 +3 @@\n-var x = 1\n+var x = 2\n",
		"linked directory":  "--- a/linkdir/a.go\n+++ b/linkdir/a.go\n@@ -3 +3 @@\n-var x = 1\n+var x = 2\n",
		"new file":          "--- /dev/null\n+++ b/new.go\n@@ -0,0 +1 @@\n+x\n",
		"second file fails": patch.Diff + "--- a/none.go\n+++ b/none.go" + edit,
	} {
		if _, err := d.Derive(t.Context(), base, verify.Patch{Diff: diff}); !errors.Is(err, verify.ErrPatchInvalid) {
			t.Errorf("%s: %v, want ErrPatchInvalid", name, err)
		}
	}
	if len(d.workspaces) != before {
		t.Error("a failed Derive left a workspace")
	}
}

func TestCleanup(t *testing.T) {
	t.Parallel()
	d := newSandbox(t)
	base := checkedOut(t, d, map[string]string{"go.mod": "module x\n", "a.txt": "1\n"})
	derived, err := d.Derive(t.Context(), base, verify.Patch{Diff: "--- a/a.txt\n+++ b/a.txt\n@@ -1 +1 @@\n-1\n+2\n"})
	if err != nil {
		t.Fatal(err)
	}
	// The module cache is read-only, and links must not be followed.
	outside := filepath.Join(t.TempDir(), "outside")
	if err := os.Mkdir(outside, 0o500); err != nil {
		t.Fatal(err)
	}
	mod := filepath.Join(base.ModCacheDir, "example.com", "m@v1.0.0")
	if err := os.MkdirAll(mod, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(mod, "m.go"), nil, 0o444); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(mod, "link")); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{mod, filepath.Dir(mod)} {
		if err := os.Chmod(p, 0o555); err != nil {
			t.Fatal(err)
		}
	}

	if err := d.Cleanup(base); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(mod, "m.go")); err != nil {
		t.Errorf("the cache was removed while still in use: %v", err)
	}
	if err := d.Cleanup(derived); err != nil {
		t.Fatal(err)
	}
	if err := d.Cleanup(derived); err != nil {
		t.Errorf("second cleanup: %v", err)
	}
	if left, err := os.ReadDir(d.cfg.WorkDir); err != nil || len(left) != 0 {
		t.Errorf("left behind: %v, %v", left, err)
	}
	if info, err := os.Stat(outside); err != nil || info.Mode().Perm() != 0o500 {
		t.Errorf("a link was followed: %v, %v", info, err)
	}
	if err := d.Cleanup(verify.Workspace{ID: "../x"}); err == nil {
		t.Error("cleaned an unknown workspace")
	}
	if _, err := d.Run(t.Context(), base, verify.Command{Args: []string{"true"}}); err == nil {
		t.Error("ran in a cleaned workspace")
	}
}

func TestRunRefusesBadRequests(t *testing.T) {
	t.Parallel()
	d := newSandbox(t)
	ws := checkedOut(t, d, map[string]string{"go.mod": "module x\n"})
	moved := ws
	moved.Dir = os.Getenv("HOME")
	tests := []struct {
		name string
		ws   verify.Workspace
		cmd  verify.Command
	}{
		{"workspace that points elsewhere", moved, verify.Command{Args: []string{"true"}}},
		{"no command", ws, verify.Command{}},
		{"variable taken from the host", ws, verify.Command{Args: []string{"true"}, Env: []string{"HOME"}}},
		{"proxy changed", ws, verify.Command{Args: []string{"true"}, Env: []string{"GOPROXY=direct"}}},
	}
	for _, tt := range tests {
		if _, err := d.Run(t.Context(), tt.ws, tt.cmd); err == nil {
			t.Errorf("%s: accepted", tt.name)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := d.Run(ctx, ws, verify.Command{Args: []string{"true"}}); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled context: %v", err)
	}
}

func TestCreateArgs(t *testing.T) {
	t.Parallel()
	d := newSandbox(t)
	args, err := d.createArgs("n", spec{
		args:   []string{"go", "test", "--privileged"},
		mounts: []mount{{source: `/a,readonly=false,"b`, target: "/src"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if want := `type=bind,"src=/a,readonly=false,""b",dst=/src,readonly`; !slices.Contains(args, want) {
		t.Errorf("mount is not escaped: %q", args)
	}
	image := slices.Index(args, d.cfg.Image)
	if image < 0 || slices.Index(args, "--privileged") < image {
		t.Errorf("command arguments became docker flags: %q", args)
	}
}

func TestLimitedBuffer(t *testing.T) {
	t.Parallel()
	b := &limitedBuffer{limit: 4}
	// io.Copy, as os/exec does, uses ReadFrom when the writer has it.
	if n, err := io.Copy(b, iotest.OneByteReader(strings.NewReader("abcd"))); n != 4 || err != nil {
		t.Fatal(n, err)
	}
	if b.truncated {
		t.Error("truncated at exactly the limit")
	}
	if n, err := io.Copy(b, iotest.DataErrReader(strings.NewReader("efg"))); n != 3 || err != nil {
		t.Fatal(n, err)
	}
	if !b.truncated || string(b.Bytes()) != "abcd" {
		t.Errorf("%q, truncated %t", b.Bytes(), b.truncated)
	}
}

func TestCPUName(t *testing.T) {
	t.Parallel()
	if got := cpuName([]string{"Vendor ID:   GenuineIntel", "Model name:  Xeon"}); got != "Xeon" {
		t.Errorf("got %q", got)
	}
	if got := cpuName([]string{"Vendor ID:   Apple", "Model name:  -"}); got != "Apple" {
		t.Errorf("got %q", got)
	}
}
