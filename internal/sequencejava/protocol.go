package sequencejava

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strings"
)

var errOutputLimit = errors.New("Java compiler model exceeds 64 MiB output limit")

// runProtocol drives the metadata/selection handshake shared by the activity
// and state bridges over the framed snapshot transport: write input, decode
// metadata, write the uint32-length-prefixed frames returned by selection,
// decode response and wait. Keeping the compiler process alive between the two
// values preserves the exact AST. Selection outcomes stay with the mode; only
// pipe, start and protocol failures are returned.
func runProtocol(ctx context.Context, cmd *exec.Cmd, input *bytes.Buffer, mode string, metadata any, selection func() []string, response any) error {
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		stdin.Close()
		return err
	}
	defer stdout.Close()
	stderr := &boundedBuffer{limit: 64 << 10}
	cmd.Stderr = stderr
	if err = cmd.Start(); err != nil {
		stdin.Close()
		return fmt.Errorf("start trusted Java compiler helper: %w", err)
	}
	// StdoutPipe is read directly for the handshake. WaitDelay cannot bound
	// these reads before Wait is reached if a descendant retains stdout.
	// Cancellation must interrupt both the protocol read and request write.
	stopIO := context.AfterFunc(ctx, func() {
		stdin.Close()
		stdout.Close()
	})
	defer stopIO()
	finished := false
	defer func() {
		stdin.Close()
		if !finished {
			cmd.Process.Kill()
			cmd.Wait()
		}
	}()
	failure := func(err error) error {
		if !finished {
			cmd.Process.Kill()
			cmd.Wait()
			finished = true
		}
		if ctx.Err() != nil {
			return fmt.Errorf("Java compiler analysis interrupted: %w", ctx.Err())
		}
		return fmt.Errorf("trusted Java %s compiler protocol: %w: %s", mode, err, strings.TrimSpace(stderr.String()))
	}
	if _, err = io.Copy(stdin, input); err != nil {
		return failure(err)
	}
	reader := &io.LimitedReader{R: stdout, N: (64 << 20) + 1}
	decoder := json.NewDecoder(reader)
	// The limit cuts an oversized value short, so Decode reports an unexpected
	// EOF; an exhausted reader identifies the real cause.
	decode := func(value any) error {
		if err := decoder.Decode(value); err != nil {
			if reader.N == 0 {
				return errOutputLimit
			}
			return err
		}
		return nil
	}
	if err = decode(metadata); err != nil {
		return failure(err)
	}
	for _, value := range selection() {
		if uint64(len(value)) > uint64(^uint32(0)) {
			return failure(fmt.Errorf("%s selection exceeds framing limits", mode))
		}
		if err = binary.Write(stdin, binary.BigEndian, uint32(len(value))); err != nil {
			return failure(err)
		}
		if _, err = io.WriteString(stdin, value); err != nil {
			return failure(err)
		}
	}
	stdin.Close()
	if err = decode(response); err != nil {
		return failure(err)
	}
	var extra any
	if err = decoder.Decode(&extra); err != io.EOF {
		return failure(fmt.Errorf("trailing or oversized Java %s protocol data", mode))
	}
	if reader.N == 0 {
		return failure(errOutputLimit)
	}
	err = cmd.Wait()
	finished = true
	if err != nil {
		return failure(err)
	}
	return nil
}
