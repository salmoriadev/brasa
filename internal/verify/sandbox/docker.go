package sandbox

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/salmoriadev/brasa/internal/verify"
)

const (
	// controlTimeout bounds each docker command that manages a container.
	controlTimeout = time.Minute
	// stopGrace is how long the client may take to notice a dead container.
	stopGrace = 15 * time.Second
	// maxFileBytes limits each file a container writes, to protect the disk
	// behind OutMount.
	maxFileBytes = 1 << 30
)

type mount struct {
	source, target string
	writable       bool
}

// flag formats the value of --mount, which docker reads as one CSV record.
func (m mount) flag() (string, error) {
	fields := []string{"type=bind", "src=" + m.source, "dst=" + m.target}
	if !m.writable {
		fields = append(fields, "readonly")
	}
	var b strings.Builder
	w := csv.NewWriter(&b)
	if err := w.Write(fields); err != nil {
		return "", err
	}
	w.Flush()
	return strings.TrimSuffix(b.String(), "\n"), w.Error()
}

// spec is one container.
type spec struct {
	args    []string
	env     map[string]string
	mounts  []mount
	network bool
	timeout time.Duration
}

// createArgs are the arguments of "docker create". Everything that isolates a
// container is here.
func (d *Docker) createArgs(name string, s spec) ([]string, error) {
	network := "none"
	if s.network {
		network = "bridge"
	}
	memory := strconv.FormatInt(d.cfg.MemoryMB, 10) + "m"
	args := []string{
		"create",
		"--name", name,
		"--label", "brasa.sandbox=" + d.cfg.NamePrefix,
		"--pull", "never",
		"--network", network,
		"--user", d.user,
		"--read-only",
		"--cap-drop", "ALL",
		"--security-opt", "no-new-privileges",
		"--ipc", "none",
		"--cgroupns", "private",
		"--cpuset-cpus", d.cfg.CPUSet,
		"--memory", memory,
		"--memory-swap", memory, // the same value means no swap
		"--pids-limit", strconv.Itoa(d.cfg.Processes),
		"--ulimit", "core=0",
		"--ulimit", fmt.Sprintf("fsize=%d", maxFileBytes),
		// go test runs binaries from here, so it needs exec.
		"--tmpfs", fmt.Sprintf("/tmp:rw,exec,nosuid,nodev,size=%dm,mode=1777", d.cfg.TmpMB),
		// Output goes only to the attached client, never to the disk of the
		// daemon.
		"--log-driver", "none",
		// Reaps orphans and keeps the command from being PID 1, which ignores
		// signals.
		"--init",
		"--workdir", workdir(s),
	}
	for _, m := range s.mounts {
		v, err := m.flag()
		if err != nil {
			return nil, err
		}
		args = append(args, "--mount", v)
	}
	keys := make([]string, 0, len(s.env))
	for k := range s.env {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		args = append(args, "--env", k+"="+s.env[k])
	}
	// An explicit entrypoint, so that the image cannot wrap the command.
	args = append(args, "--entrypoint", s.args[0], d.cfg.Image)
	return append(args, s.args[1:]...), nil
}

func workdir(s spec) string {
	if len(s.mounts) == 0 {
		return "/tmp"
	}
	return verify.SourceMount
}

// state is the part of "docker inspect" that says how a container ended.
type state struct {
	Status     string
	ExitCode   int
	OOMKilled  bool
	Error      string
	StartedAt  time.Time
	FinishedAt time.Time
}

// run executes one command in a new container and always removes it. The
// container is created before the clock starts and never while ctx can interrupt
// it, so there is no moment in which it could be left behind.
func (d *Docker) run(ctx context.Context, s spec) (_ verify.Execution, err error) {
	if err := ctx.Err(); err != nil {
		return verify.Execution{}, err
	}
	control := context.WithoutCancel(ctx)
	name := randomName(d.cfg.NamePrefix)
	args, err := d.createArgs(name, s)
	if err != nil {
		return verify.Execution{}, fmt.Errorf("sandbox: %w", err)
	}
	if _, err := docker(control, args...); err != nil {
		// The daemon may have created it even if the client failed.
		_, _ = docker(control, "rm", "--force", "--volumes", name)
		return verify.Execution{}, err
	}
	defer func() {
		if _, rmErr := docker(control, "rm", "--force", "--volumes", name); rmErr != nil {
			err = errors.Join(err, fmt.Errorf("container %s may still exist: %w", name, rmErr))
		}
	}()

	stdout := &limitedBuffer{limit: d.cfg.MaxOutputBytes}
	stderr := &limitedBuffer{limit: d.cfg.MaxOutputBytes}
	timedOut, err := attach(ctx, name, s.timeout, stdout, stderr)
	if err != nil {
		return verify.Execution{}, err
	}

	look := func() (state, error) { return inspect(control, name) }
	st, err := look()
	if err == nil && !timedOut {
		st, err = lateOOM(st, look, oomGrace)
	}
	if err != nil {
		return verify.Execution{}, err
	}
	if st.Status != "exited" || st.StartedAt.IsZero() || st.Error != "" {
		return verify.Execution{}, fmt.Errorf("sandbox: container did not run to the end (status %s): %s %s",
			st.Status, st.Error, tail(stderr.Bytes()))
	}
	return verify.Execution{
		ExitCode:  st.ExitCode,
		Stdout:    stdout.Bytes(),
		Stderr:    stderr.Bytes(),
		Duration:  st.FinishedAt.Sub(st.StartedAt),
		TimedOut:  timedOut,
		OOMKilled: st.OOMKilled,
		Truncated: stdout.truncated || stderr.truncated,
	}, nil
}

// attach starts the container and waits for its end, for the timeout or for the
// cancellation of ctx. In the last two cases it kills the container: killing the
// docker client alone would leave it running.
func attach(ctx context.Context, name string, timeout time.Duration, stdout, stderr *limitedBuffer) (timedOut bool, err error) {
	control := context.WithoutCancel(ctx)
	clientCtx, stopClient := context.WithCancel(control)
	defer stopClient()
	client := command(clientCtx, "start", "--attach", name)
	client.Stdout, client.Stderr = stdout, stderr
	client.WaitDelay = time.Second
	if err := client.Start(); err != nil {
		return false, fmt.Errorf("sandbox: docker start: %w", err)
	}
	// The exit code of the client is not used: it cannot tell its own failures
	// from those of the command. The state of the container can.
	done := make(chan struct{})
	go func() {
		_ = client.Wait()
		close(done)
	}()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-done:
		return false, ctx.Err()
	case <-timer.C:
		timedOut = true
	case <-ctx.Done():
	}

	// Repeated until the client ends, because a container that is still starting
	// cannot be killed yet.
	giveUp := time.NewTimer(stopGrace)
	defer giveUp.Stop()
	for {
		_, _ = docker(control, "kill", name)
		select {
		case <-done:
			return timedOut, ctx.Err()
		case <-giveUp.C:
			stopClient()
			<-done
			return timedOut, ctx.Err()
		case <-time.After(50 * time.Millisecond):
		}
	}
}

// The daemon learns that the memory ran out from an event of its own, which can
// arrive after the one that says the container ended.
const oomGrace = 2 * time.Second

// lateOOM looks again at a container that was killed without a known reason,
// until the daemon says that the memory ran out or the grace period ends. Exit
// code 137 alone never counts as out of memory.
func lateOOM(st state, look func() (state, error), grace time.Duration) (state, error) {
	const killed = 128 + int(syscall.SIGKILL)
	for end := time.Now().Add(grace); st.ExitCode == killed && !st.OOMKilled && time.Now().Before(end); {
		time.Sleep(50 * time.Millisecond)
		var err error
		if st, err = look(); err != nil {
			return state{}, err
		}
	}
	return st, nil
}

func inspect(ctx context.Context, name string) (state, error) {
	out, err := docker(ctx, "inspect", "--type", "container", "--format", "{{json .State}}", name)
	if err != nil {
		return state{}, err
	}
	var st state
	if err := json.Unmarshal(out, &st); err != nil {
		return state{}, fmt.Errorf("sandbox: docker inspect: %w", err)
	}
	return st, nil
}

// ensureImage pulls the pinned image when the daemon does not have it.
func (d *Docker) ensureImage(ctx context.Context) error {
	if _, err := docker(ctx, "image", "inspect", "--format", "{{.Id}}", d.cfg.Image); err == nil {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	pull := command(ctx, "pull", "--quiet", d.cfg.Image)
	if out, err := pull.CombinedOutput(); err != nil {
		return fmt.Errorf("sandbox: docker pull: %w: %s", err, tail(out))
	}
	return nil
}

// command builds a docker command. The client keeps the host environment, which
// selects the context; the container never receives it.
func command(ctx context.Context, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "docker", args...) //nolint:gosec // arguments are a list, there is no shell
	// Its own process group, so that Ctrl-C reaches only brasa, which then
	// removes the containers.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	return cmd
}

// docker runs a short docker command and returns its output.
func docker(ctx context.Context, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, controlTimeout)
	defer cancel()
	cmd := command(ctx, args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("sandbox: docker %s: %w: %s", args[0], err, tail(stderr.Bytes()))
	}
	return out, nil
}

// limitedBuffer keeps the first bytes and drops the rest. It never fails, so the
// command does not block or die because of its output. The buffer is not embedded
// because its ReadFrom method would let io.Copy skip the limit.
type limitedBuffer struct {
	buf       bytes.Buffer
	limit     int
	truncated bool
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	keep := p
	if room := b.limit - b.buf.Len(); len(p) > room {
		b.truncated = true
		keep = p[:room]
	}
	b.buf.Write(keep)
	return len(p), nil
}

func (b *limitedBuffer) Bytes() []byte { return b.buf.Bytes() }
