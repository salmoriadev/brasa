//go:build integration

package sandbox

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/salmoriadev/brasa/internal/verify"
)

const goSum = `golang.org/x/sync v0.25.0 h1:dJnifr0nMV8/SBnBvdo4eSGGnrc3O4FFx6IqvtLcmRs=
golang.org/x/sync v0.25.0/go.mod h1:sUUOizhqBxiL6pEWpqNLUiaJn1ShEbZ6BBqskPbjZm0=
`

var fixture = map[string]string{
	"svc/go.mod": "module example.com/svc\n\ngo 1.27\n\nrequire golang.org/x/sync v0.25.0\n",
	"svc/go.sum": goSum,
	"svc/a.go": `package svc

import "golang.org/x/sync/errgroup"

func Sum(n int) int {
	var g errgroup.Group
	out := make([]int, n)
	for i := range n {
		g.Go(func() error { out[i] = i; return nil })
	}
	_ = g.Wait()
	total := 0
	for _, v := range out {
		total += v
	}
	return total
}
`,
	"svc/a_test.go": `package svc

import "testing"

func TestSum(t *testing.T) {
	if got := Sum(10); got != 45 {
		t.Fatalf("got %d", got)
	}
}

func BenchmarkSum(b *testing.B) {
	for b.Loop() {
		Sum(10)
	}
}
`,
	"svc/racy/racy_test.go": `package racy

import "testing"

func TestRace(t *testing.T) {
	x, done := 0, make(chan bool)
	go func() { x++; close(done) }()
	x++
	<-done
	_ = x
}
`,
}

// slots limits the containers that run at the same time, whatever the number of
// parallel tests.
var slots = make(chan struct{}, 4)

var pulling sync.Mutex

// dockerSandbox creates a sandbox with its own container prefix and checks at
// the end that it left nothing behind.
func dockerSandbox(t testing.TB, change func(*Config)) *Docker {
	t.Helper()
	// Only paths of the repository are sure to be visible to the daemon.
	work, err := filepath.Abs("../../../.tmp")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(work, 0o755); err != nil {
		t.Fatal(err)
	}
	if work, err = os.MkdirTemp(work, "issue-4-"); err != nil {
		t.Fatal(err)
	}
	cfg := Config{WorkDir: work, NamePrefix: randomName("brasa-issue-4"), MemoryMB: 512, TmpMB: 256, Timeout: time.Minute}
	if change != nil {
		change(&cfg)
	}
	d, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	// Most tests skip Prepare, which is what downloads the image.
	pulling.Lock()
	err = d.ensureImage(t.Context())
	pulling.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if left := containers(t, d); left != "" {
			t.Errorf("containers left behind: %s", left)
		}
		if left, err := os.ReadDir(work); err != nil || len(left) != 0 {
			t.Errorf("files left behind: %v, %v", left, err)
		}
		if err := removeTree(work); err != nil {
			t.Error(err)
		}
	})
	return d
}

func containers(t testing.TB, d *Docker) string {
	t.Helper()
	out, err := docker(context.Background(), "ps", "--all", "--filter", "name="+d.cfg.NamePrefix, "--format", "{{.Names}} {{.Status}}")
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(out))
}

// emptyWorkspace is a workspace with a module without dependencies, which does
// not need the network.
func emptyWorkspace(t testing.TB, d *Docker) verify.Workspace {
	t.Helper()
	cache := &moduleCache{}
	var err error
	if cache.root, err = os.MkdirTemp(d.cfg.WorkDir, "modcache-"); err != nil {
		t.Fatal(err)
	}
	ws, err := d.newWorkspace(cache, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := d.Cleanup(ws); err != nil {
			t.Error(err)
		}
	})
	if err := os.WriteFile(filepath.Join(ws.Dir, "go.mod"), []byte("module x\n\ngo 1.27\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return ws
}

func mustRun(t testing.TB, d *Docker, ws verify.Workspace, cmd verify.Command) verify.Execution {
	t.Helper()
	slots <- struct{}{}
	defer func() { <-slots }()
	res, err := d.Run(t.Context(), ws, cmd)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func shell(script string) verify.Command {
	return verify.Command{Args: []string{"bash", "-c", script}, Timeout: 30 * time.Second}
}

func TestIsolationNetwork(t *testing.T) {
	t.Parallel()
	d := dockerSandbox(t, nil)
	ws := emptyWorkspace(t, d)
	const probe = `
if timeout 5 bash -c '</dev/tcp/1.1.1.1/443'; then echo REACHED address; fi
if timeout 5 getent hosts proxy.golang.org; then echo REACHED dns; fi
grep -v lo: /proc/net/dev | grep : && echo REACHED interface
echo done`
	// The same probe with network, to know that it can detect one.
	control, err := d.run(t.Context(), spec{args: []string{"bash", "-c", probe}, env: goEnv(), network: true, timeout: 30 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(control.Stdout), "REACHED") != 3 {
		t.Fatalf("the probe does not work even with network: %s %s", control.Stdout, control.Stderr)
	}
	res := mustRun(t, d, ws, shell(probe))
	if out := string(res.Stdout); strings.Contains(out, "REACHED") || !strings.Contains(out, "done") {
		t.Errorf("network is reachable: %s", out)
	}
}

// Not parallel: it changes the environment of the process.
func TestIsolationHostEnvironment(t *testing.T) {
	const secret = "brasa-secret-canary"
	t.Setenv("BRASA_CANARY", secret)
	t.Setenv("GOFLAGS", "-tags="+secret)
	// A docker client configuration with a password in the proxy.
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	config := t.TempDir()
	if err := os.Symlink(filepath.Join(home, ".docker", "contexts"), filepath.Join(config, "contexts")); err != nil {
		t.Fatal(err)
	}
	proxies := fmt.Sprintf(`{"proxies":{"default":{"httpProxy":"http://u:%[1]s@h","httpsProxy":"http://u:%[1]s@h","noProxy":"%[1]s","ftpProxy":"%[1]s","allProxy":"%[1]s"}}}`, secret)
	if err := os.WriteFile(filepath.Join(config, "config.json"), []byte(proxies), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DOCKER_CONFIG", config)

	d := dockerSandbox(t, nil)
	ws := emptyWorkspace(t, d)
	cmd := shell(`env; echo "marker=$MARKER"; cat /proc/*/environ | tr '\0' '\n'`)
	cmd.Env = []string{"MARKER=yes"}
	res := mustRun(t, d, ws, cmd)
	out := string(res.Stdout)
	if !strings.Contains(out, "marker=yes") {
		t.Errorf("Env was not passed: %s", out)
	}
	if strings.Contains(out, secret) {
		t.Errorf("the host environment leaked:\n%s", out)
	}
}

func TestIsolationFiles(t *testing.T) {
	t.Parallel()
	d := dockerSandbox(t, nil)
	ws := emptyWorkspace(t, d)
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws.ModCacheDir, "dep.go"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Each line is an attempt that must fail.
	attempts := map[string]string{
		"host home":              "ls '" + home + "'",
		"docker socket":          "ls /var/run/docker.sock /run/docker.sock",
		"create in source":       "touch /src/x",
		"change source":          "echo x >> /src/go.mod",
		"remove source":          "rm /src/go.mod",
		"chmod source":           "chmod 777 /src/go.mod",
		"create in module cache": "touch /modcache/x",
		"change module cache":    "echo x >> /modcache/dep.go",
		"create in out":          "touch /out/x",
		"write in root":          "touch /x",
		"write in go root":       "touch /usr/local/go/x",
		"write in var tmp":       "touch /var/tmp/x",
		"write in shm":           "touch /dev/shm/x",
		"remount source":         "mount -o remount,rw /src",
		"mount":                  "mount -t tmpfs none /mnt",
		"unshare":                "unshare --user --map-root-user true",
		"change owner":           "touch /tmp/o && chown 0 /tmp/o",
		"make device":            "mknod /tmp/d b 8 1",
		"read shadow":            "cat /etc/shadow",
		"write cgroup":           "echo max > /sys/fs/cgroup/memory.max",
		"write sysctl":           "echo 1 > /proc/sys/kernel/panic",
	}
	var script strings.Builder
	for name, attempt := range attempts {
		fmt.Fprintf(&script, "if ( %s ) >/dev/null 2>&1; then echo 'BROKEN %s'; fi\n", attempt, name)
	}
	script.WriteString(`
echo "uid=$(id -u) groups=$(id -G)"
grep -E '^(CapEff|CapBnd|NoNewPrivs|Seccomp):' /proc/self/status | tr -d '\t'
echo '#!/bin/sh' > /tmp/x && chmod +x /tmp/x && /tmp/x && echo tmp-exec-ok`)
	res := mustRun(t, d, ws, shell(script.String()))
	out := string(res.Stdout)
	if strings.Contains(out, "BROKEN") {
		t.Errorf("isolation is broken:\n%s", out)
	}
	if strings.Contains(out, "uid=0") || !strings.Contains(out, "uid=") {
		t.Errorf("runs as root:\n%s", out)
	}
	for _, want := range []string{"CapEff:0000000000000000", "CapBnd:0000000000000000", "NoNewPrivs:1", "Seccomp:2", "tmp-exec-ok"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %s in:\n%s", want, out)
		}
	}
	if got := read(t, ws.Dir, "go.mod"); got != "module x\n\ngo 1.27\n" {
		t.Errorf("source changed: %q", got)
	}
}

func TestWritableOut(t *testing.T) {
	t.Parallel()
	d := dockerSandbox(t, nil)
	ws := emptyWorkspace(t, d)
	write := shell("echo built > /out/bin; touch /src/x 2>/dev/null && echo BROKEN; exit 7")
	write.WritableOut = true
	if res := mustRun(t, d, ws, write); res.ExitCode != 7 || len(res.Stdout) != 0 {
		t.Errorf("got %+v", res)
	}
	if got := read(t, ws.OutDir, "bin"); got != "built\n" {
		t.Errorf("out/bin = %q", got)
	}
	// A later command reads it, in a new container without the old /tmp.
	res := mustRun(t, d, ws, shell("cat /out/bin; echo tampered > /out/bin; ls -A /tmp"))
	if string(res.Stdout) != "built\n" || read(t, ws.OutDir, "bin") != "built\n" {
		t.Errorf("got %q", res.Stdout)
	}
}

func TestLimitTime(t *testing.T) {
	t.Parallel()
	d := dockerSandbox(t, nil)
	ws := emptyWorkspace(t, d)
	// Ignores every signal that can be ignored.
	cmd := shell(`trap '' TERM INT HUP; echo started; while :; do :; done`)
	cmd.Timeout = 2 * time.Second
	start := time.Now()
	res := mustRun(t, d, ws, cmd)
	if !res.TimedOut || res.OOMKilled || string(res.Stdout) != "started\n" {
		t.Errorf("got %+v", res)
	}
	if res.Duration < time.Second || res.Duration > 10*time.Second {
		t.Errorf("Duration = %v", res.Duration)
	}
	t.Logf("2s timeout returned after %v", time.Since(start))
}

func TestLimitMemory(t *testing.T) {
	t.Parallel()
	d := dockerSandbox(t, func(c *Config) { c.MemoryMB, c.TmpMB = 128, 1024 })
	ws := emptyWorkspace(t, d)
	tests := []struct {
		name, script string
		exit         int
	}{
		{"main process", "exec tail /dev/zero", 137},
		{"child only", "tail /dev/zero; exit 3", 3},
		{"temporary files", "head -c 900m /dev/zero > /tmp/x", 137},
	}
	for _, tt := range tests {
		// Repeated, because a report that depends on timing would fail at times.
		for range 3 {
			res := mustRun(t, d, ws, shell(tt.script))
			if !res.OOMKilled || res.TimedOut {
				t.Errorf("%s: got exit %d, OOMKilled %t, TimedOut %t", tt.name, res.ExitCode, res.OOMKilled, res.TimedOut)
			}
			if tt.name != "temporary files" && res.ExitCode != tt.exit {
				t.Errorf("%s: exit %d, want %d", tt.name, res.ExitCode, tt.exit)
			}
		}
	}
	if res := mustRun(t, d, ws, shell("cat /sys/fs/cgroup/memory.max /sys/fs/cgroup/memory.swap.max")); string(res.Stdout) != "134217728\n0\n" {
		t.Errorf("kernel limits of memory and swap: %q %q", res.Stdout, res.Stderr)
	}
	if res := mustRun(t, d, ws, shell("exit 137")); res.OOMKilled || res.ExitCode != 137 {
		t.Errorf("exit code 137 alone is not out of memory: %+v", res)
	}
}

func TestLimitProcesses(t *testing.T) {
	t.Parallel()
	d := dockerSandbox(t, func(c *Config) { c.Processes = 64 })
	ws := emptyWorkspace(t, d)
	cmd := shell(`bomb() { bomb | bomb & }; bomb; for i in 1 2 3 4 5; do cat /sys/fs/cgroup/pids.current; read -t 0.3 <> <(:); done; while :; do :; done`)
	cmd.Timeout = 4 * time.Second
	res := mustRun(t, d, ws, cmd)
	most := 0
	for _, f := range strings.Fields(string(res.Stdout)) {
		var n int
		if _, err := fmt.Sscan(f, &n); err == nil {
			most = max(most, n)
		}
	}
	t.Logf("most processes: %d, exit %d, timed out %t", most, res.ExitCode, res.TimedOut)
	if most > 64 {
		t.Errorf("%d processes, the limit is 64", most)
	}
	if !strings.Contains(string(res.Stderr), "Resource temporarily unavailable") {
		t.Errorf("the bomb never reached the limit: %.300s", res.Stderr)
	}
	// The machine is still fine.
	if res := mustRun(t, d, ws, shell("echo ok")); string(res.Stdout) != "ok\n" {
		t.Errorf("after the bomb: %+v", res)
	}
}

func TestLimitOutput(t *testing.T) {
	t.Parallel()
	d := dockerSandbox(t, func(c *Config) { c.MaxOutputBytes = 1000 })
	ws := emptyWorkspace(t, d)
	res := mustRun(t, d, ws, shell("yes | head -c 50000000; echo end >&2; exit 4"))
	if !res.Truncated || len(res.Stdout) != 1000 || string(res.Stderr) != "end\n" || res.ExitCode != 4 {
		t.Errorf("finite: truncated %t, %d bytes, stderr %q, exit %d", res.Truncated, len(res.Stdout), res.Stderr, res.ExitCode)
	}
	endless := shell("yes >&2")
	endless.Timeout = 2 * time.Second
	res = mustRun(t, d, ws, endless)
	if !res.Truncated || !res.TimedOut || len(res.Stderr) != 1000 {
		t.Errorf("endless: truncated %t, timed out %t, %d bytes", res.Truncated, res.TimedOut, len(res.Stderr))
	}
	if res := mustRun(t, d, ws, shell("echo ok")); res.Truncated {
		t.Error("small output reported as truncated")
	}
}

func TestLimitCPU(t *testing.T) {
	t.Parallel()
	d := dockerSandbox(t, func(c *Config) { c.CPUSet = "1" })
	ws := emptyWorkspace(t, d)
	res := mustRun(t, d, ws, shell("nproc; taskset -c 0 true && echo BROKEN; head -c 3 /sys/fs/cgroup/cpu.max"))
	if string(res.Stdout) != "1\nmax" {
		t.Errorf("got %q %q", res.Stdout, res.Stderr)
	}
}

func TestCancellationRemovesContainer(t *testing.T) {
	t.Parallel()
	d := dockerSandbox(t, nil)
	ws := emptyWorkspace(t, d)
	// Several moments, including before and while the container starts.
	for _, delay := range []time.Duration{0, 10, 40, 80, 120, 200, 600} {
		ctx, cancel := context.WithCancel(t.Context())
		time.AfterFunc(delay*time.Millisecond, cancel)
		start := time.Now()
		_, err := d.Run(ctx, ws, verify.Command{Args: []string{"sleep", "300"}})
		if !errors.Is(err, context.Canceled) {
			t.Errorf("after %dms: %v, want context.Canceled", delay, err)
		}
		if took := time.Since(start); took > 10*time.Second {
			t.Errorf("after %dms: returned only in %v", delay, took)
		}
		if left := containers(t, d); left != "" {
			t.Errorf("after %dms: left %s", delay, left)
		}
		cancel()
	}
}

func TestEnvironment(t *testing.T) {
	t.Parallel()
	d := dockerSandbox(t, nil)
	env, err := d.Environment(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%+v", env)
	if !strings.HasPrefix(env.GoVersion, "go1.") || env.OS != "linux" || env.Arch == "" || env.Kernel == "" ||
		env.CPU == "" || env.Image != DefaultImage || env.CPUSet != "0-1" || env.CPUs != 2 || env.MemoryMB != 512 {
		t.Errorf("got %+v", env)
	}
}

// TestGoModule goes through the real path: prepare with network, derive, and
// then build, vet, test and benchmark offline.
func TestGoModule(t *testing.T) {
	t.Parallel()
	d := dockerSandbox(t, func(c *Config) { c.MemoryMB, c.TmpMB, c.CPUSet, c.Tags = 2048, 1024, "0-3", "one,two" })
	repo, commit := gitRepo(t, fixture)
	base, err := d.Prepare(t.Context(), verify.Source{RepoDir: repo, Commit: commit, ModuleDir: "svc"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := d.Cleanup(base); err != nil {
			t.Error(err)
		}
	})
	broken, err := d.Derive(t.Context(), base, verify.Patch{Diff: "--- a/a.go\n+++ b/a.go\n@@ -14 +14 @@\n-\t\ttotal += v\n+\t\ttotal -= v\n"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := d.Cleanup(broken); err != nil {
			t.Error(err)
		}
	})

	t.Run("build tags", func(t *testing.T) {
		t.Parallel()
		res := mustRun(t, d, base, verify.Command{Args: []string{"go", "env", "GOFLAGS"}})
		if got := strings.TrimSpace(string(res.Stdout)); got != "-mod=readonly -tags=one,two" {
			t.Errorf("GOFLAGS = %q", got)
		}
	})
	t.Run("race with dependency", func(t *testing.T) {
		t.Parallel()
		res := mustRun(t, d, base, verify.Command{Args: []string{"go", "test", "-race", "."}, Timeout: 3 * time.Minute})
		if res.ExitCode != 0 || !strings.HasPrefix(string(res.Stdout), "ok") {
			t.Errorf("exit %d: %s %s", res.ExitCode, res.Stdout, res.Stderr)
		}
		t.Logf("go test -race with an empty build cache: %v", res.Duration)
	})
	t.Run("race is detected", func(t *testing.T) {
		t.Parallel()
		res := mustRun(t, d, base, verify.Command{Args: []string{"go", "test", "-race", "./racy"}, Timeout: 3 * time.Minute})
		if res.ExitCode != 1 || !strings.Contains(string(res.Stdout), "DATA RACE") {
			t.Errorf("exit %d: %s %s", res.ExitCode, res.Stdout, res.Stderr)
		}
	})
	t.Run("patched version is separate", func(t *testing.T) {
		t.Parallel()
		res := mustRun(t, d, broken, verify.Command{Args: []string{"go", "test", "."}, Timeout: 3 * time.Minute})
		if res.ExitCode != 1 || !strings.Contains(string(res.Stdout), "got -45") {
			t.Errorf("exit %d: %s %s", res.ExitCode, res.Stdout, res.Stderr)
		}
	})
	t.Run("compile once, run many", func(t *testing.T) {
		t.Parallel()
		build := mustRun(t, d, base, verify.Command{Args: []string{"go", "test", "-c", "-o", "/out/svc.test", "."}, Timeout: 3 * time.Minute, WritableOut: true})
		if build.ExitCode != 0 {
			t.Fatalf("exit %d: %s", build.ExitCode, build.Stderr)
		}
		const runs = 10
		var inside time.Duration
		start := time.Now()
		for range runs {
			res := mustRun(t, d, base, verify.Command{Args: []string{"/out/svc.test", "-test.run=^$", "-test.bench=.", "-test.benchtime=1x"}})
			if res.ExitCode != 0 || !strings.Contains(string(res.Stdout), "BenchmarkSum") {
				t.Fatalf("exit %d: %s %s", res.ExitCode, res.Stdout, res.Stderr)
			}
			inside += res.Duration
		}
		t.Logf("one Run: %v, of which %v inside the container", time.Since(start)/runs, inside/runs)
	})
}

func TestPrepareFails(t *testing.T) {
	t.Parallel()
	d := dockerSandbox(t, nil)
	for name, files := range map[string]map[string]string{
		"wrong go.sum": {
			"go.mod": "module x\n\ngo 1.27\n\nrequire golang.org/x/sync v0.25.0\n",
			"go.sum": strings.Replace(goSum, " h1:dJ", " h1:aa", 1),
		},
		"newer Go":            {"go.mod": "module x\n\ngo 1.99\n"},
		"replaced by sibling": {"go.mod": "module x\n\ngo 1.27\n\nrequire example.com/lib v0.0.0\n\nreplace example.com/lib => ../lib\n"},
	} {
		repo, commit := gitRepo(t, files)
		ws, err := d.Prepare(t.Context(), verify.Source{RepoDir: repo, Commit: commit, ModuleDir: "."})
		if err == nil {
			t.Errorf("%s: accepted", name)
			_ = d.Cleanup(ws)
			continue
		}
		t.Logf("%s: %v", name, err)
	}
}

func BenchmarkRun(b *testing.B) {
	d := dockerSandbox(b, nil)
	ws := emptyWorkspace(b, d)
	for b.Loop() {
		mustRun(b, d, ws, verify.Command{Args: []string{"true"}})
	}
}
