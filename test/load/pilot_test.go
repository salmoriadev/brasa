package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Exercise the real signal and cleanup path with fake executables only.
// No Docker daemon, credentials or network is involved.
func TestPilotCleanup(t *testing.T) {
	for _, mode := range []string{"success", "interrupt", "create", "failure", "timeout"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			t.Setenv("TRACE", filepath.Join(dir, "steps"))
			t.Setenv("MODE", mode)
			t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
			for name, script := range map[string]string{
				"curl": "exit 0",
				"docker": `test "$DOCKER_CONTEXT" = colima-brasa
case "$1" in
 run) echo "id-$8" > "$6";;
 port) echo "127.0.0.1:5000";;
 rm) echo "remove" >> "$TRACE";;
esac`,
				"go": `if [ "$1" = build ]; then
cat > "$3" <<'SCRIPT'
#!/bin/sh
set -eu
case "$1" in
  check) echo check >> "$TRACE";;
  create) echo create >> "$TRACE"; if [ "$MODE" = create ]; then exit 1; fi;;
  destroy)
    echo destroy >> "$TRACE"
    while [ "$1" != "-usage" ];do shift;done
    echo '{"cost_usd":0,"usage":[]}' > "$2";;
  -run)
    echo load >> "$TRACE"
    case "$MODE" in
      interrupt) kill -INT "$PPID"; sleep 10;;
      failure) exit 1;;
      timeout) sleep 10;;
    esac;;
esac
SCRIPT
chmod +x "$3"
fi`,
			} {
				if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\nset -eu\n"+script+"\n"), 0700); err != nil {
					t.Fatal(err)
				}
			}
			ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, "bash", "scripts/aws-pilot.sh", "10", filepath.Join(dir, "output"))
			if mode == "timeout" {
				cmd.Args = append(cmd.Args, "--timeout", "1")
			}
			cmd.Dir = "../.."
			out, err := cmd.CombinedOutput()
			if (err == nil) != (mode == "success") {
				t.Fatalf("%v %s", err, out)
			}
			data, err := os.ReadFile(os.Getenv("TRACE"))
			expected := "check create load destroy remove remove"
			if mode == "create" {
				expected = "check create destroy remove remove"
			}
			if err != nil || strings.Join(strings.Fields(string(data)), " ") != expected {
				t.Fatalf("cleanup %s %v %s", data, err, out)
			}
		})
	}
}
