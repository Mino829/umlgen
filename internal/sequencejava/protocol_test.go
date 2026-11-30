package sequencejava

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Mino829/umlgen/internal/sequence"
)

// protocolModes runs each handshake mode against a fake helper process.
var protocolModes = []struct {
	name string
	run  func(context.Context, *exec.Cmd) error
}{
	{"activity", func(ctx context.Context, cmd *exec.Cmd) error {
		_, err := runActivity(cmd, &bytes.Buffer{}, sequence.Program{}, &activityRequest{selector: "entry", maxNodes: 20}, ctx)
		return err
	}},
	{"state", func(ctx context.Context, cmd *exec.Cmd) error {
		_, err := runState(cmd, &bytes.Buffer{}, sequence.Program{}, &stateRequest{selector: "Machine", field: "state", maxNodes: 20}, ctx)
		return err
	}},
}

func fakeHelperShell(t *testing.T) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("POSIX fake helper fixture")
	}
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("POSIX shell unavailable")
	}
	return sh
}

func TestProtocolDeadlineClosesInheritedPipes(t *testing.T) {
	sh := fakeHelperShell(t)
	for _, mode := range protocolModes {
		t.Run(mode.name, func(t *testing.T) {
			pidFile := filepath.Join(t.TempDir(), "child.pid")
			ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
			defer cancel()
			cmd := exec.CommandContext(ctx, sh, "-c", `sleep 5 & printf '%s' "$!" > "$UMLGEN_CHILD_PID"`)
			cmd.Env = append(os.Environ(), "UMLGEN_CHILD_PID="+pidFile)
			cmd.WaitDelay = 100 * time.Millisecond
			t.Cleanup(func() {
				data, err := os.ReadFile(pidFile)
				if err != nil {
					return
				}
				pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
				if err != nil {
					t.Fatal(err)
				}
				if child, err := os.FindProcess(pid); err == nil {
					_ = child.Kill()
				}
			})
			started := time.Now()
			if err := mode.run(ctx, cmd); !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("lost protocol deadline: %v", err)
			}
			if time.Since(started) > 2*time.Second {
				t.Fatal("analysis waited for a descendant's inherited stdout instead of its deadline")
			}
		})
	}
}

func TestProtocolReportsOutputLimitForTruncatedValue(t *testing.T) {
	sh := fakeHelperShell(t)
	// An unterminated JSON string longer than the limit, after an optional
	// complete metadata value, is cut mid-value by the output limit. Each mode
	// covers one shared decode site; scanning 64 MiB costs seconds per case.
	for i, phase := range []struct{ name, prefix string }{{"metadata", ""}, {"response", "{}"}} {
		mode := protocolModes[i]
		t.Run(phase.name+"/"+mode.name, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, sh, "-c", `printf '%s"' "$UMLGEN_PREFIX"; head -c 67108865 /dev/zero | tr '\0' a`)
			cmd.Env = append(os.Environ(), "UMLGEN_PREFIX="+phase.prefix)
			cmd.WaitDelay = 100 * time.Millisecond
			err := mode.run(ctx, cmd)
			if !errors.Is(err, errOutputLimit) {
				t.Fatalf("oversized output was not reported as the output limit: %v", err)
			}
			if want := "trusted Java " + mode.name + " compiler protocol: Java compiler model exceeds 64 MiB output limit"; !strings.HasPrefix(err.Error(), want) {
				t.Fatalf("error = %q, want prefix %q", err, want)
			}
		})
	}
}
