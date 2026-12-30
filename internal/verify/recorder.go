package verify

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
)

// cacheName is the directory of the build cache inside the output directory.
const cacheName = "gocache"

// cacheEnv points the go command to the build cache of the workspace.
const cacheEnv = "GOCACHE=" + OutMount + "/" + cacheName

// tmpEnv keeps the temporary files of a compilation on the disk. The temporary
// area of the sandbox is memory, and a large module does not fit in it.
const tmpEnv = "GOTMPDIR=" + OutMount

// Recorder is a Sandbox that remembers the commands it ran, for Step.Commands,
// and keeps the build cache of a workspace between its compilations. The
// pipeline, the comparator and the mutation tester must share one Recorder.
//
// The cache is in the output directory, so only commands with WritableOut, which
// compile and never execute patched code, can change it.
type Recorder struct {
	Sandbox

	mu       sync.Mutex
	commands [][]string
}

// NewRecorder wraps a sandbox.
func NewRecorder(s Sandbox) *Recorder { return &Recorder{Sandbox: s} }

// Run implements Runner.
func (r *Recorder) Run(ctx context.Context, ws Workspace, cmd Command) (Execution, error) {
	r.mu.Lock()
	// A benchmark repeats the same command many times: each is listed once.
	if !slices.ContainsFunc(r.commands, func(c []string) bool { return slices.Equal(c, cmd.Args) }) {
		r.commands = append(r.commands, slices.Clone(cmd.Args))
	}
	r.mu.Unlock()
	hasCache := slices.ContainsFunc(cmd.Env, func(kv string) bool { return strings.HasPrefix(kv, "GOCACHE=") })
	if cmd.WritableOut && !hasCache {
		cmd.Env = append(slices.Clone(cmd.Env), cacheEnv, tmpEnv)
	}
	return r.Sandbox.Run(ctx, ws, cmd)
}

// take returns the distinct commands since the last call, in order.
func (r *Recorder) take() [][]string {
	r.mu.Lock()
	defer r.mu.Unlock()
	commands := r.commands
	r.commands = nil
	return commands
}

// seedCache copies the build cache of the original version to the patched one,
// so that the standard library is not compiled again for the race detector. It
// must run before anything patched does. The copy goes one way only.
func seedCache(from, to Workspace) error {
	source := filepath.Join(from.OutDir, cacheName)
	target := filepath.Join(to.OutDir, cacheName)
	if _, err := os.Lstat(source); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err := os.CopyFS(target, os.DirFS(source)); err != nil {
		return err
	}
	// When brasa runs as root, containers have another user. The workspace
	// itself stays closed to the other users of the machine.
	return filepath.WalkDir(target, func(p string, e fs.DirEntry, err error) error {
		if err != nil || !e.IsDir() {
			return err
		}
		return os.Chmod(p, 0o777) //nolint:gosec // see above
	})
}
