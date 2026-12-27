package sandbox

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/salmoriadev/brasa/internal/verify"
)

// maxSourceBytes limits the size of a checked out module.
const maxSourceBytes = 1 << 30

var fullHash = regexp.MustCompile(`^([0-9a-f]{40}|[0-9a-f]{64})$`)

type treeEntry struct {
	mode, hash, name string
	size             int64
}

// checkout writes the module at the exact commit into dir. It reads the objects
// of the repository directly instead of using "git checkout" or "git archive", so
// no hook, filter or attribute of the repository has any effect.
func checkout(ctx context.Context, src verify.Source, dir string) error {
	if !fullHash.MatchString(src.Commit) {
		return fmt.Errorf("sandbox: %q is not a full commit hash", src.Commit)
	}
	module := filepath.ToSlash(filepath.Clean(src.ModuleDir))
	if !filepath.IsLocal(filepath.FromSlash(module)) {
		return fmt.Errorf("sandbox: module directory %q is outside the repository", src.ModuleDir)
	}
	if kind, err := git(ctx, src.RepoDir, "cat-file", "-t", src.Commit); err != nil {
		return err
	} else if strings.TrimSpace(string(kind)) != "commit" {
		return fmt.Errorf("sandbox: %s is not a commit", src.Commit)
	}
	tree := src.Commit + "^{tree}"
	if module != "." {
		tree = src.Commit + ":" + module
	}
	listing, err := git(ctx, src.RepoDir, "ls-tree", "-r", "-l", "-z", "--full-tree", tree)
	if err != nil {
		return err
	}
	entries, err := parseTree(listing)
	if err != nil {
		return err
	}
	return writeTree(ctx, src.RepoDir, dir, entries)
}

func parseTree(listing []byte) ([]treeEntry, error) {
	var entries []treeEntry
	var total int64
	hasModule := false
	for record := range strings.SplitSeq(strings.TrimSuffix(string(listing), "\x00"), "\x00") {
		meta, name, ok := strings.Cut(record, "\t")
		fields := strings.Fields(meta)
		if !ok || len(fields) != 4 {
			return nil, fmt.Errorf("sandbox: unexpected git ls-tree record %q", record)
		}
		e := treeEntry{mode: fields[0], hash: fields[2], name: name}
		if e.mode != "160000" { // a submodule has no size
			var err error
			if e.size, err = strconv.ParseInt(fields[3], 10, 64); err != nil {
				return nil, fmt.Errorf("sandbox: unexpected git ls-tree record %q", record)
			}
		}
		if total += e.size; total > maxSourceBytes {
			return nil, fmt.Errorf("sandbox: the module has more than %d bytes", maxSourceBytes)
		}
		hasModule = hasModule || name == "go.mod"
		entries = append(entries, e)
	}
	if !hasModule {
		return nil, errors.New("sandbox: there is no go.mod in the module directory")
	}
	return entries, nil
}

// writeTree copies the blobs of the entries into dir.
func writeTree(ctx context.Context, repo, dir string, entries []treeEntry) (err error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return fmt.Errorf("sandbox: %w", err)
	}
	defer func() { _ = root.Close() }()

	var request strings.Builder
	for _, e := range entries {
		if e.mode != "160000" {
			request.WriteString(e.hash + "\n")
		}
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd := gitCommand(ctx, repo, "cat-file", "--batch")
	cmd.Stdin = strings.NewReader(request.String())
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	pipe, err := cmd.StdoutPipe()
	if err != nil {
		return fmt.Errorf("sandbox: %w", err)
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("sandbox: git cat-file: %w", err)
	}
	blobs := bufio.NewReader(pipe)
	for _, e := range entries {
		if err := writeEntry(root, e, blobs); err != nil {
			cancel()
			_ = cmd.Wait()
			return fmt.Errorf("sandbox: check out %s: %w", e.name, err)
		}
	}
	if err := cmd.Wait(); err != nil {
		return fmt.Errorf("sandbox: git cat-file: %w: %s", err, tail(stderr.Bytes()))
	}
	return nil
}

func writeEntry(root *os.Root, e treeEntry, blobs *bufio.Reader) error {
	name := filepath.FromSlash(e.name)
	if !filepath.IsLocal(name) {
		return errors.New("path leaves the module")
	}
	if e.mode == "160000" {
		return root.MkdirAll(name, 0o755) // git also leaves submodules empty
	}
	header, err := blobs.ReadString('\n')
	if err != nil {
		return err
	}
	if want := fmt.Sprintf("%s blob %d\n", e.hash, e.size); header != want {
		return fmt.Errorf("unexpected git object %q", strings.TrimSpace(header))
	}
	if err := root.MkdirAll(filepath.Dir(name), 0o755); err != nil {
		return err
	}
	content := io.LimitReader(blobs, e.size)
	switch e.mode {
	case "100644", "100755":
		perm := os.FileMode(0o644)
		if e.mode == "100755" {
			perm = 0o755
		}
		// Exclusive: on a case-insensitive disk, two names could be one file.
		f, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
		if err != nil {
			return err
		}
		n, err := io.Copy(f, content)
		if err := errors.Join(err, f.Close()); err != nil {
			return err
		}
		if n != e.size {
			return io.ErrUnexpectedEOF
		}
	case "120000":
		target, err := io.ReadAll(content)
		if err != nil {
			return err
		}
		if err := checkLink(e.name, string(target)); err != nil {
			return err
		}
		if err := root.Symlink(string(target), name); err != nil {
			return err
		}
	default:
		return fmt.Errorf("unsupported file mode %s", e.mode)
	}
	if end, err := blobs.ReadByte(); err != nil || end != '\n' {
		return errors.New("unexpected end of git object")
	}
	return nil
}

// checkLink accepts only links that stay inside the module, because tools on the
// host may follow them. A target with ".." after a name is refused, since that
// name could be another link and lead somewhere else.
func checkLink(name, target string) error {
	if path.IsAbs(target) || path.Clean(target) != target || !filepath.IsLocal(path.Join(path.Dir(name), target)) {
		return fmt.Errorf("symbolic link to %q leaves the module", target)
	}
	return nil
}

func gitCommand(ctx context.Context, repo string, args ...string) *exec.Cmd {
	args = append([]string{"--no-replace-objects", "-C", repo, "-c", "core.hooksPath=/dev/null", "-c", "core.fsmonitor=false"}, args...)
	cmd := exec.CommandContext(ctx, "git", args...) //nolint:gosec // arguments are a list, there is no shell
	cmd.Env = []string{
		"PATH=" + os.Getenv("PATH"),
		"LC_ALL=C",
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_NO_LAZY_FETCH=1",
		"GIT_OPTIONAL_LOCKS=0",
		"GIT_TERMINAL_PROMPT=0",
	}
	return cmd
}

func git(ctx context.Context, repo string, args ...string) ([]byte, error) {
	cmd := gitCommand(ctx, repo, args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("sandbox: git %s: %w: %s", args[0], err, tail(stderr.Bytes()))
	}
	return out, nil
}
