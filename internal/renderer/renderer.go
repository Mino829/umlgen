package renderer

import (
	"bytes"
	"compress/flate"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// Type selects how PlantUML diagrams are rendered.
type Type string

const (
	TypeAuto   Type = "auto"
	TypeLocal  Type = "local"
	TypeJar    Type = "jar"
	TypeServer Type = "server"
)

// Server responses are bounded independently of the rendering timeout.
const (
	maxServerImageBytes = 32 << 20
	maxServerErrorBytes = 8 << 10
)

// Config controls rendering behaviour.
type Config struct {
	// Context allows a caller to cancel rendering independently of its timeout.
	// A nil context means an ordinary non-cancellable invocation.
	Context   context.Context
	Type      Type
	ServerURL string
	// Timeout limits rendering; zero disables the deadline without disabling
	// cancellation through Context. Negative durations are invalid.
	Timeout time.Duration
}

// Defaults returns a Config that auto-detects a local renderer.
func Defaults() Config {
	return Config{Type: TypeAuto, Timeout: 30 * time.Second}
}

// Validate checks the renderer configuration.
func (c Config) Validate() error {
	if c.Timeout < 0 {
		return errors.New("renderer timeout must not be negative (use 0 for no timeout)")
	}
	switch c.Type {
	case TypeAuto, TypeLocal, TypeJar, TypeServer:
	default:
		return fmt.Errorf("unsupported renderer: %q (supported: auto, local, jar, server)", c.Type)
	}
	if c.Type == TypeServer && c.ServerURL == "" {
		return errors.New("renderer server requires a server_url or PLANTUML_SERVER environment variable")
	}
	return nil
}

// Render converts the PlantUML file at pumlPath to the requested format and
// returns the path of the generated image. The original .puml file is kept.
// Supported formats are "svg" and "png".
func Render(format, pumlPath string, cfg Config) (string, error) {
	format = strings.ToLower(format)
	if format != "svg" && format != "png" {
		return "", fmt.Errorf("unsupported render format: %q (supported: svg, png)", format)
	}

	if err := cfg.Validate(); err != nil {
		return "", err
	}

	outPath := outputPath(pumlPath, format)
	if outPath == pumlPath {
		return "", fmt.Errorf("output path %q would overwrite the input .puml file", outPath)
	}

	ctx := cfg.Context
	if ctx == nil {
		ctx = context.Background()
	}
	if cfg.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, cfg.Timeout)
		defer cancel()
	}

	switch cfg.Type {
	case TypeServer:
		return renderServer(ctx, format, pumlPath, cfg.ServerURL)
	case TypeJar:
		return renderJar(ctx, format, pumlPath)
	case TypeLocal:
		return renderLocal(ctx, format, pumlPath)
	default: // auto
		return renderAuto(ctx, format, pumlPath, cfg)
	}
}

func renderAuto(ctx context.Context, format, pumlPath string, cfg Config) (string, error) {
	localPath, localErr := renderLocal(ctx, format, pumlPath)
	if localErr == nil {
		return localPath, nil
	}
	// A diagram error or an expired deadline would fail the same way with the
	// JAR; launcher failures such as a broken batch shim may still recover.
	if jar := os.Getenv("PLANTUML_JAR"); jar != "" && !isDiagramFailure(ctx, localErr) {
		jarPath, jarErr := renderJar(ctx, format, pumlPath)
		if jarErr == nil {
			return jarPath, nil
		}
		return "", fmt.Errorf("PlantUML renderer failed. local command: %w; PLANTUML_JAR: %w", localErr, jarErr)
	}
	if !errors.Is(localErr, exec.ErrNotFound) {
		return "", fmt.Errorf("PlantUML renderer failed. local command: %w", localErr)
	}
	return "", fmt.Errorf(`PlantUML renderer was not found.
local command error: %w
To render images, choose one of:
  1. Install the plantuml command and add it to PATH.
  2. Set PLANTUML_JAR to the path of plantuml.jar.
  3. Set renderer to "server" in .umlgen.yaml and provide server_url.
The .puml file has still been generated.`, localErr)
}

// plantumlDiagramErrorExit is PlantUML's exit status for diagram (syntax) errors.
const plantumlDiagramErrorExit = 200

// isDiagramFailure reports whether a local render failed because of the
// diagram itself or the caller's deadline/cancellation rather than the launcher.
func isDiagramFailure(ctx context.Context, err error) bool {
	if ctx.Err() != nil {
		return true
	}
	var exitErr *exec.ExitError
	return errors.As(err, &exitErr) && exitErr.ExitCode() == plantumlDiagramErrorExit
}

func renderLocal(ctx context.Context, format, pumlPath string) (string, error) {
	binary, err := exec.LookPath("plantuml")
	if err != nil {
		return "", err
	}
	return runCommand(ctx, exec.CommandContext(ctx, binary, typeFlag(format), pumlPath), format, pumlPath)
}

func renderJar(ctx context.Context, format, pumlPath string) (string, error) {
	jar := os.Getenv("PLANTUML_JAR")
	if jar == "" {
		return "", errors.New("PLANTUML_JAR is not set")
	}
	return runCommand(ctx, exec.CommandContext(ctx, "java", "-jar", jar, typeFlag(format), pumlPath), format, pumlPath)
}

func typeFlag(format string) string {
	if format == "png" {
		return "-tpng"
	}
	return "-tsvg"
}

func runCommand(ctx context.Context, cmd *exec.Cmd, format, pumlPath string) (string, error) {
	outPath := outputPath(pumlPath, format)
	// Remove a stale output file so that a previous successful render is not
	// mistaken for the result of this invocation.
	_ = os.Remove(outPath)
	path, err := runRenderer(ctx, cmd, outPath)
	if err != nil {
		// PlantUML writes an error image before exiting non-zero; never leave
		// it behind as if it were the rendered diagram.
		if info, statErr := os.Lstat(outPath); statErr == nil && !info.IsDir() {
			_ = os.Remove(outPath)
		}
		return "", err
	}
	return path, nil
}

func runRenderer(ctx context.Context, cmd *exec.Cmd, outPath string) (string, error) {
	// A wrapper's descendants can keep the output pipes open after it exits or
	// is killed. Bound that drain so CombinedOutput cannot defeat the deadline.
	cmd.WaitDelay = 100 * time.Millisecond

	out, err := cmd.CombinedOutput()
	if err != nil {
		if ctx.Err() == context.DeadlineExceeded {
			return "", fmt.Errorf("rendering timed out: %w: %w: %s", ctx.Err(), err, strings.TrimSpace(string(out)))
		}
		return "", fmt.Errorf("%w: %s", err, strings.TrimSpace(string(out)))
	}
	info, err := os.Stat(outPath)
	if err != nil {
		return "", fmt.Errorf("renderer did not produce output file %q: %w", outPath, err)
	}
	if info.IsDir() {
		return "", fmt.Errorf("renderer output path %q is a directory", outPath)
	}
	if info.Size() == 0 {
		return "", fmt.Errorf("renderer produced empty output file %q", outPath)
	}
	return outPath, nil
}

func outputPath(pumlPath, format string) string {
	return strings.TrimSuffix(pumlPath, filepath.Ext(pumlPath)) + "." + format
}

func renderServer(ctx context.Context, format, pumlPath, serverURL string) (string, error) {
	source, err := os.ReadFile(pumlPath)
	if err != nil {
		return "", fmt.Errorf("failed to read puml file: %w", err)
	}

	encoded, err := encodePlantUML(source)
	if err != nil {
		return "", fmt.Errorf("failed to encode PlantUML diagram: %w", err)
	}

	serverURL = strings.TrimRight(serverURL, "/")
	url := fmt.Sprintf("%s/%s/%s", serverURL, format, encoded)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", fmt.Errorf("failed to build PlantUML server request: %w", err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("PlantUML server request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, maxServerErrorBytes+1))
		truncated := len(body) > maxServerErrorBytes
		if truncated {
			body = body[:maxServerErrorBytes]
		}
		diagnostic := strings.TrimSpace(string(body))
		if truncated {
			diagnostic += " (truncated)"
		}
		if readErr != nil {
			return "", fmt.Errorf("PlantUML server returned %s: %s; reading diagnostic: %w", resp.Status, diagnostic, readErr)
		}
		return "", fmt.Errorf("PlantUML server returned %s: %s", resp.Status, diagnostic)
	}
	if resp.ContentLength > maxServerImageBytes {
		return "", fmt.Errorf("PlantUML server image exceeds the 32 MiB limit")
	}

	outPath := outputPath(pumlPath, format)
	// Stage the bounded response beside the destination so an oversized or
	// interrupted response never destroys a previously successful image.
	outFile, err := os.CreateTemp(filepath.Dir(outPath), ".umlgen-render-*")
	if err != nil {
		return "", fmt.Errorf("failed to create output file: %w", err)
	}
	defer os.Remove(outFile.Name())
	defer outFile.Close()

	size, err := io.Copy(outFile, io.LimitReader(resp.Body, maxServerImageBytes))
	if err != nil {
		return "", fmt.Errorf("failed to write output file: %w", err)
	}
	if size == maxServerImageBytes {
		var extra [1]byte
		n, err := io.ReadFull(resp.Body, extra[:])
		if n != 0 {
			return "", fmt.Errorf("PlantUML server image exceeds the 32 MiB limit")
		}
		if err != io.EOF {
			return "", fmt.Errorf("failed to read output file response: %w", err)
		}
	}
	if size == 0 {
		return "", fmt.Errorf("renderer produced empty output file %q", outPath)
	}
	if info, err := os.Stat(outPath); err == nil {
		if err := outFile.Chmod(info.Mode().Perm()); err != nil {
			return "", fmt.Errorf("failed to set output file permissions: %w", err)
		}
	} else if !os.IsNotExist(err) {
		return "", fmt.Errorf("failed to inspect output file: %w", err)
	}
	// A new image keeps CreateTemp's private mode rather than widening a
	// restrictive umask. Replacements retain the existing image's mode above.
	if err := outFile.Close(); err != nil {
		return "", fmt.Errorf("failed to close output file: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return "", fmt.Errorf("rendering canceled: %w", err)
	}
	if err := os.Rename(outFile.Name(), outPath); err != nil {
		return "", fmt.Errorf("failed to publish output file: %w", err)
	}
	return outPath, nil
}

// encodePlantUML encodes source text using PlantUML's deflate + 6-bit encoding.
func encodePlantUML(source []byte) (string, error) {
	var buf bytes.Buffer
	w, err := flate.NewWriter(&buf, flate.DefaultCompression)
	if err != nil {
		return "", err
	}
	if _, err := w.Write(source); err != nil {
		return "", err
	}
	if err := w.Close(); err != nil {
		return "", err
	}
	return encode6bitGroups(buf.Bytes()), nil
}

func encode6bitGroups(data []byte) string {
	var sb strings.Builder
	for i := 0; i < len(data); i += 3 {
		b1 := int(data[i])
		b2 := 0
		b3 := 0
		if i+1 < len(data) {
			b2 = int(data[i+1])
		}
		if i+2 < len(data) {
			b3 = int(data[i+2])
		}
		v := (b1 << 16) | (b2 << 8) | b3
		sb.WriteByte(encode6bit((v >> 18) & 0x3F))
		sb.WriteByte(encode6bit((v >> 12) & 0x3F))
		sb.WriteByte(encode6bit((v >> 6) & 0x3F))
		sb.WriteByte(encode6bit(v & 0x3F))
	}
	return sb.String()
}

func encode6bit(b int) byte {
	if b < 10 {
		return byte('0' + b)
	}
	b -= 10
	if b < 26 {
		return byte('A' + b)
	}
	b -= 26
	if b < 26 {
		return byte('a' + b)
	}
	if b == 0 {
		return '-'
	}
	return '_'
}
