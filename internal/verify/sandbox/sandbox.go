// Package sandbox runs untrusted Go code in Docker containers, through the
// docker command line.
//
// Preparation has network and never sees a patch. Execution sees the patch and
// has no network, no secrets and limited resources. Every command gets a new
// container that sees a single version of the code.
package sandbox

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/salmoriadev/brasa/internal/verify"
	"github.com/salmoriadev/brasa/internal/verify/scope/diff"
)

// DefaultImage is the official golang:1.27 image, which has the C compiler that
// the race detector needs.
const DefaultImage = "golang@sha256:3e9fdd830830e9c6005d172aefd8a14aa1fd193c9975c6cb244b7810173f6d1a"

// Config holds the limits of a Docker sandbox. Zero values mean the defaults.
type Config struct {
	// WorkDir is where workspaces are created. It is required, must be visible
	// to the Docker daemon at the same path, and is created when missing.
	WorkDir string
	// Image must be pinned by digest.
	Image string
	// CPUSet pins containers to CPUs, as in "0-1" (the default) or "2,3". There
	// is no CPU quota, because a quota pauses the process and distorts
	// benchmarks.
	CPUSet string
	// Tags are the build tags of the module, separated by commas. Both versions
	// are compiled, checked and tested with them.
	Tags string
	// MemoryMB is the memory limit, without swap. Default 2048.
	MemoryMB int64
	// TmpMB is the size of the temporary area. What it holds counts towards
	// MemoryMB. Default 1024.
	TmpMB int64
	// Processes limits processes and threads together. Default 512.
	Processes int
	// MaxOutputBytes limits stdout and stderr, each. Default 10 MiB.
	MaxOutputBytes int
	// Timeout is used by commands that do not set one. Default 10 minutes.
	Timeout time.Duration
	// GoProxy is used only by Prepare. The default leaves "direct" out, so that
	// no version control tool runs.
	GoProxy string
	// NamePrefix starts the name of every container. Default "brasa-sandbox".
	NamePrefix string
}

// Docker implements verify.Sandbox.
type Docker struct {
	cfg  Config
	user string
	// chown is set when brasa runs as root: containers never do, so they need
	// to own what they write.
	chown bool

	mu         sync.Mutex
	workspaces map[string]*workspace
}

var _ verify.Sandbox = (*Docker)(nil)

type workspace struct {
	verify.Workspace
	root    string // holds Dir and OutDir
	cache   *moduleCache
	cleaned bool
}

// moduleCache is shared by a prepared workspace and the ones derived from it. No
// Run can write to it. It is removed with the last workspace that uses it.
type moduleCache struct {
	root string
	refs int
}

// unprivileged is the "nobody" user.
const unprivileged = 65534

var (
	pinnedImage = regexp.MustCompile(`^[a-z0-9][\w./:-]*@sha256:[0-9a-f]{64}$`)
	cpuSet      = regexp.MustCompile(`^\d+(-\d+)?(,\d+(-\d+)?)*$`)
	buildTags   = regexp.MustCompile(`^[\w.]+(,[\w.]+)*$`)
	namePrefix  = regexp.MustCompile(`^[a-zA-Z0-9][\w.-]*$`)
)

func orDefault[T comparable](v *T, def T) {
	var zero T
	if *v == zero {
		*v = def
	}
}

// New validates the configuration and creates the work directory. It does not
// contact Docker.
func New(cfg Config) (*Docker, error) {
	orDefault(&cfg.Image, DefaultImage)
	orDefault(&cfg.CPUSet, "0-1")
	orDefault(&cfg.MemoryMB, 2048)
	orDefault(&cfg.TmpMB, 1024)
	orDefault(&cfg.Processes, 512)
	orDefault(&cfg.MaxOutputBytes, 10<<20)
	orDefault(&cfg.Timeout, 10*time.Minute)
	orDefault(&cfg.GoProxy, "https://proxy.golang.org")
	orDefault(&cfg.NamePrefix, "brasa-sandbox")
	switch {
	case cfg.WorkDir == "":
		return nil, errors.New("sandbox: WorkDir is required")
	case !pinnedImage.MatchString(cfg.Image):
		return nil, fmt.Errorf("sandbox: image %q is not pinned by digest", cfg.Image)
	case !cpuSet.MatchString(cfg.CPUSet):
		return nil, fmt.Errorf("sandbox: invalid CPU set %q", cfg.CPUSet)
	case cfg.Tags != "" && !buildTags.MatchString(cfg.Tags):
		return nil, fmt.Errorf("sandbox: invalid build tags %q", cfg.Tags)
	case !namePrefix.MatchString(cfg.NamePrefix):
		return nil, fmt.Errorf("sandbox: invalid name prefix %q", cfg.NamePrefix)
	case cfg.MemoryMB < 0 || cfg.TmpMB < 0 || cfg.Processes < 0 || cfg.MaxOutputBytes < 0 || cfg.Timeout < 0:
		// Docker reads some negative values as "unlimited".
		return nil, errors.New("sandbox: limits cannot be negative")
	}
	dir, err := filepath.Abs(cfg.WorkDir)
	if err != nil {
		return nil, fmt.Errorf("sandbox: %w", err)
	}
	cfg.WorkDir = dir
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("sandbox: %w", err)
	}
	d := &Docker{cfg: cfg, workspaces: map[string]*workspace{}}
	// The user of brasa owns the files, so that it can also remove them.
	uid, gid := os.Getuid(), os.Getgid()
	if uid == 0 {
		uid, gid, d.chown = unprivileged, unprivileged, true
	}
	d.user = fmt.Sprintf("%d:%d", uid, gid)
	return d, nil
}

// Prepare implements verify.Sandbox.
func (d *Docker) Prepare(ctx context.Context, src verify.Source) (_ verify.Workspace, err error) {
	if err := d.ensureImage(ctx); err != nil {
		return verify.Workspace{}, err
	}
	cache := &moduleCache{}
	if cache.root, err = os.MkdirTemp(d.cfg.WorkDir, "modcache-"); err != nil {
		return verify.Workspace{}, fmt.Errorf("sandbox: %w", err)
	}
	ws, err := d.newWorkspace(cache, src.Commit)
	if err != nil {
		return verify.Workspace{}, errors.Join(err, removeTree(cache.root))
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, d.Cleanup(ws))
		}
	}()
	if err := checkout(ctx, src, ws.Dir); err != nil {
		return verify.Workspace{}, err
	}
	if err := d.giveAway(ws.Dir, ws.OutDir, ws.ModCacheDir); err != nil {
		return verify.Workspace{}, err
	}

	env := goEnv()
	env["GOPROXY"] = d.cfg.GoProxy
	delete(env, "GOSUMDB") // the default database checks what go.sum does not have
	res, err := d.run(ctx, spec{
		args:    []string{"go", "mod", "download"},
		env:     env,
		network: true,
		mounts: []mount{
			{source: ws.Dir, target: verify.SourceMount},
			{source: ws.ModCacheDir, target: modCacheMount, writable: true},
		},
		timeout: d.cfg.Timeout,
	})
	if err != nil {
		return verify.Workspace{}, err
	}
	if res.ExitCode != 0 || res.TimedOut || res.OOMKilled {
		return verify.Workspace{}, fmt.Errorf("sandbox: go mod download failed (exit %d, timed out %t, out of memory %t): %s",
			res.ExitCode, res.TimedOut, res.OOMKilled, tail(res.Stderr))
	}
	return ws, nil
}

// Derive implements verify.Sandbox. Only edits of existing regular files can be
// applied. Whether they may be edited is decided by the scope check.
func (d *Docker) Derive(ctx context.Context, base verify.Workspace, patch verify.Patch) (_ verify.Workspace, err error) {
	parent, err := d.lookup(base)
	if err != nil {
		return verify.Workspace{}, err
	}
	files, err := diff.Parse(patch.Diff)
	if err != nil {
		return verify.Workspace{}, err
	}
	original := os.DirFS(parent.Dir)
	contents := map[string][]byte{}
	for _, f := range files {
		before, err := diff.ReadOriginal(original, f.Path)
		if err != nil {
			return verify.Workspace{}, err
		}
		if contents[f.Path], _, err = f.Apply(before); err != nil {
			return verify.Workspace{}, err
		}
	}
	if err := ctx.Err(); err != nil {
		return verify.Workspace{}, err
	}

	ws, err := d.newWorkspace(parent.cache, parent.Commit)
	if err != nil {
		return verify.Workspace{}, err
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, d.Cleanup(ws))
		}
	}()
	if err := os.CopyFS(ws.Dir, original); err != nil {
		return verify.Workspace{}, fmt.Errorf("sandbox: copy workspace: %w", err)
	}
	if err := overwrite(ws.Dir, contents); err != nil {
		return verify.Workspace{}, fmt.Errorf("sandbox: apply patch: %w", err)
	}
	if err := d.giveAway(ws.Dir, ws.OutDir); err != nil {
		return verify.Workspace{}, err
	}
	return ws, nil
}

func overwrite(dir string, contents map[string][]byte) error {
	// os.Root refuses any path that leaves dir, also through symbolic links.
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	for name, content := range contents {
		f, err := root.OpenFile(filepath.FromSlash(name), os.O_WRONLY|os.O_TRUNC, 0)
		if err != nil {
			return err
		}
		_, err = f.Write(content)
		if err := errors.Join(err, f.Close()); err != nil {
			return err
		}
	}
	return nil
}

// Run implements verify.Runner.
func (d *Docker) Run(ctx context.Context, ws verify.Workspace, cmd verify.Command) (verify.Execution, error) {
	known, err := d.lookup(ws)
	if err != nil {
		return verify.Execution{}, err
	}
	if len(cmd.Args) == 0 || cmd.Args[0] == "" {
		return verify.Execution{}, errors.New("sandbox: command is empty")
	}
	env := goEnv()
	if d.cfg.Tags != "" {
		env["GOFLAGS"] += " -tags=" + d.cfg.Tags
	}
	for _, kv := range cmd.Env {
		// Without "=", docker would copy the variable from the host.
		k, v, ok := strings.Cut(kv, "=")
		if !ok || k == "" || strings.ContainsAny(kv, "\x00\n") {
			return verify.Execution{}, errors.New("sandbox: environment entries must be KEY=VALUE")
		}
		if reserved[k] {
			return verify.Execution{}, fmt.Errorf("sandbox: %s cannot be changed", k)
		}
		env[k] = v
	}
	timeout := cmd.Timeout
	if timeout <= 0 {
		timeout = d.cfg.Timeout
	}
	return d.run(ctx, spec{
		args: cmd.Args,
		env:  env,
		mounts: []mount{
			{source: known.Dir, target: verify.SourceMount},
			{source: known.OutDir, target: verify.OutMount, writable: cmd.WritableOut},
			{source: known.ModCacheDir, target: modCacheMount},
		},
		timeout: timeout,
	})
}

// Cleanup implements verify.Sandbox. Cleaning a workspace twice is not an error.
func (d *Docker) Cleanup(ws verify.Workspace) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	known, ok := d.workspaces[ws.ID]
	if !ok {
		return fmt.Errorf("sandbox: unknown workspace %q", ws.ID)
	}
	if known.cleaned {
		return nil
	}
	if err := removeTree(known.root); err != nil {
		return fmt.Errorf("sandbox: %w", err)
	}
	if known.cache.refs == 1 {
		if err := removeTree(known.cache.root); err != nil {
			return fmt.Errorf("sandbox: %w", err)
		}
	}
	known.cache.refs--
	known.cleaned = true
	return nil
}

// Environment implements verify.Sandbox. Commit is left empty, because it
// belongs to the workspace.
func (d *Docker) Environment(ctx context.Context) (verify.Environment, error) {
	if err := d.ensureImage(ctx); err != nil {
		return verify.Environment{}, err
	}
	res, err := d.run(ctx, spec{
		args:    []string{"sh", "-c", "go env GOVERSION GOOS GOARCH && uname -r && nproc && LC_ALL=C lscpu"},
		env:     goEnv(),
		timeout: time.Minute,
	})
	if err != nil {
		return verify.Environment{}, err
	}
	lines := strings.Split(string(res.Stdout), "\n")
	if res.ExitCode != 0 || len(lines) < 6 {
		return verify.Environment{}, fmt.Errorf("sandbox: cannot read the environment (exit %d): %s", res.ExitCode, tail(res.Stderr))
	}
	cpus, err := strconv.ParseFloat(lines[4], 64)
	if err != nil {
		return verify.Environment{}, fmt.Errorf("sandbox: cannot read the number of CPUs: %w", err)
	}
	return verify.Environment{
		GoVersion: lines[0],
		OS:        lines[1],
		Arch:      lines[2],
		Kernel:    lines[3],
		CPU:       cpuName(lines[5:]),
		Image:     d.cfg.Image,
		Tags:      d.cfg.Tags,
		CPUSet:    d.cfg.CPUSet,
		CPUs:      cpus,
		MemoryMB:  d.cfg.MemoryMB,
	}, nil
}

// cpuName reads the output of lscpu. Virtual machines on Apple chips report the
// vendor but no model.
func cpuName(lscpu []string) string {
	fields := map[string]string{}
	for _, l := range lscpu {
		k, v, _ := strings.Cut(l, ":")
		if v = strings.TrimSpace(v); v != "-" {
			fields[strings.TrimSpace(k)] = v
		}
	}
	if model := fields["Model name"]; model != "" {
		return model
	}
	return fields["Vendor ID"]
}

func (d *Docker) newWorkspace(cache *moduleCache, commit string) (verify.Workspace, error) {
	root, err := os.MkdirTemp(d.cfg.WorkDir, "workspace-")
	if err != nil {
		return verify.Workspace{}, fmt.Errorf("sandbox: %w", err)
	}
	ws := &workspace{
		Workspace: verify.Workspace{
			ID:          filepath.Base(root),
			Dir:         filepath.Join(root, "src"),
			OutDir:      filepath.Join(root, "out"),
			ModCacheDir: cache.root,
			Commit:      commit,
		},
		root:  root,
		cache: cache,
	}
	for _, dir := range []string{ws.Dir, ws.OutDir} {
		if err := os.Mkdir(dir, 0o700); err != nil {
			return verify.Workspace{}, errors.Join(fmt.Errorf("sandbox: %w", err), removeTree(root))
		}
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	cache.refs++
	d.workspaces[ws.ID] = ws
	return ws.Workspace, nil
}

// lookup returns what the sandbox knows about a workspace, so that a changed
// value can never mount another directory.
func (d *Docker) lookup(ws verify.Workspace) (*workspace, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	known, ok := d.workspaces[ws.ID]
	if !ok || known.cleaned || known.Workspace != ws {
		return nil, fmt.Errorf("sandbox: unknown workspace %q", ws.ID)
	}
	return known, nil
}

// giveAway makes the container user own the trees when brasa runs as root.
func (d *Docker) giveAway(dirs ...string) error {
	if !d.chown {
		return nil
	}
	for _, dir := range dirs {
		root, err := os.OpenRoot(dir)
		if err != nil {
			return fmt.Errorf("sandbox: %w", err)
		}
		err = fs.WalkDir(root.FS(), ".", func(p string, _ fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			return root.Lchown(p, unprivileged, unprivileged)
		})
		if err := errors.Join(err, root.Close()); err != nil {
			return fmt.Errorf("sandbox: %w", err)
		}
	}
	return nil
}

// removeTree also removes read-only directories, which the module cache is made
// of. It never follows symbolic links.
func removeTree(root string) error {
	err := filepath.WalkDir(root, func(p string, e fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if e.IsDir() {
			return os.Chmod(p, 0o700) //nolint:gosec // a directory needs the execute bit
		}
		return nil
	})
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return os.RemoveAll(root)
}

const modCacheMount = "/modcache"

// reserved variables are part of the isolation or of the reproducibility.
var reserved = map[string]bool{
	"GOTOOLCHAIN": true, "GOPROXY": true, "GOFLAGS": true, "GOMODCACHE": true,
	"GOENV": true, "GOWORK": true, "GOSUMDB": true, "GOVCS": true,
}

// goEnv is the whole environment of a container, besides what the image sets.
func goEnv() map[string]string {
	env := map[string]string{
		"HOME":        "/tmp",
		"GOPATH":      "/tmp/go",
		"GOCACHE":     "/tmp/go-build",
		"GOMODCACHE":  modCacheMount,
		"GOENV":       "off",
		"GOFLAGS":     "-mod=readonly",
		"GOPROXY":     "off",
		"GOSUMDB":     "off",
		"GOTOOLCHAIN": "local",
		"GOVCS":       "*:off",
		"GOWORK":      "off",
	}
	// The docker client copies the proxies of ~/.docker/config.json, which may
	// have a password, into every container that does not set them.
	for _, k := range []string{"HTTP_PROXY", "HTTPS_PROXY", "FTP_PROXY", "NO_PROXY", "ALL_PROXY"} {
		env[k] = ""
		env[strings.ToLower(k)] = ""
	}
	return env
}

func randomName(prefix string) string {
	return prefix + "-" + strings.ToLower(rand.Text())
}

func tail(b []byte) string {
	const limit = 2000
	if len(b) > limit {
		b = b[len(b)-limit:]
	}
	return strings.TrimSpace(string(b))
}
