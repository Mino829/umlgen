package renderer

import (
	"bytes"
	"compress/flate"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/Mino829/umlgen/internal/fsidentity"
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
	// imageSniffBytes is how much output is inspected to recognise an image.
	imageSniffBytes  = 1024
	imageStagePrefix = ".umlgen-render-"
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

// ServerHost returns the scheme and host that receive diagrams, without the
// credentials, path or query of the configured address.
func (c Config) ServerHost() string {
	endpoint, err := serverEndpoint(c.ServerURL)
	if err != nil {
		return ""
	}
	return endpoint.Scheme + "://" + endpoint.Host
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
	if c.Type == TypeServer {
		if _, err := serverEndpoint(c.ServerURL); err != nil {
			return err
		}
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
  2. Set PLANTUML_JAR to the absolute path of plantuml.jar.
  3. Pass --renderer server with --server-url URL.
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
	return runPlantUML(ctx, format, pumlPath, binary)
}

func renderJar(ctx context.Context, format, pumlPath string) (string, error) {
	jar := os.Getenv("PLANTUML_JAR")
	if jar == "" {
		return "", errors.New("PLANTUML_JAR is not set")
	}
	// A relative path would name a JAR in the working directory, which may be
	// an untrusted checkout; the JVM would run it with the user's privileges.
	if !filepath.IsAbs(jar) {
		return "", fmt.Errorf("PLANTUML_JAR must be an absolute path: %s", jar)
	}
	return runPlantUML(ctx, format, pumlPath, "java", "-jar", jar)
}

// runPlantUML renders pumlPath with the PlantUML launcher name and its leading
// arguments.
func runPlantUML(ctx context.Context, format, pumlPath, name string, args ...string) (string, error) {
	// An absolute path is never read as an option, whatever the file is called.
	input, err := fsidentity.Absolute(pumlPath)
	if err != nil {
		return "", err
	}
	// Stage on the destination filesystem so publishing needs only a rename.
	parent, base := filepath.Split(input)
	parent, err = fsidentity.Resolve(parent)
	if err != nil {
		return "", fmt.Errorf("failed to resolve output directory: %w", err)
	}
	stage, err := os.MkdirTemp(parent, imageStagePrefix)
	if err != nil {
		return "", fmt.Errorf("failed to create rendering output directory: %w", err)
	}
	defer os.RemoveAll(stage)

	cmd := exec.CommandContext(ctx, name, append(args, "-o", stage, typeFlag(format), input)...)
	// The launcher starts in an empty private directory, never the working
	// directory, which may be an untrusted checkout: a relative path in the
	// user's JVM environment (a JAVA_TOOL_OPTIONS agent, CLASSPATH) cannot
	// load code from it.
	work, err := os.MkdirTemp("", "umlgen-render-")
	if err != nil {
		return "", fmt.Errorf("failed to create rendering directory: %w", err)
	}
	defer os.RemoveAll(work)
	cmd.Dir = work
	// Generated diagrams include no files and fetch no URLs, so PlantUML runs
	// in its most restrictive profile unless the user chose one.
	if _, chosen := os.LookupEnv("PLANTUML_SECURITY_PROFILE"); !chosen {
		cmd.Env = append(os.Environ(), "PLANTUML_SECURITY_PROFILE=SANDBOX")
	}
	return runCommand(ctx, cmd, format, filepath.Join(stage, outputPath(base, format)), outputPath(pumlPath, format))
}

func typeFlag(format string) string {
	if format == "png" {
		return "-tpng"
	}
	return "-tsvg"
}

func runCommand(ctx context.Context, cmd *exec.Cmd, format, stagedPath, outPath string) (string, error) {
	// A wrapper's descendants can keep the output pipes open after it exits or
	// is killed. Bound that drain so CombinedOutput cannot defeat the deadline.
	cmd.WaitDelay = 100 * time.Millisecond

	out, err := cmd.CombinedOutput()
	// ErrWaitDelay reports a renderer that exited successfully while its
	// console output was still draining, as on a loaded machine. That output
	// is diagnostic only; the output file decides the result.
	if err != nil && !(errors.Is(err, exec.ErrWaitDelay) && ctx.Err() == nil) {
		if ctx.Err() == context.DeadlineExceeded {
			return "", fmt.Errorf("rendering timed out: %w: %w: %s", ctx.Err(), err, strings.TrimSpace(string(out)))
		}
		return "", fmt.Errorf("%w: %s", err, strings.TrimSpace(string(out)))
	}
	info, err := os.Lstat(stagedPath)
	if err != nil {
		return "", fmt.Errorf("renderer did not produce output file %q: %w", outPath, err)
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("renderer output path %q is not a regular file", outPath)
	}
	file, err := os.Open(stagedPath)
	if err != nil {
		return "", fmt.Errorf("failed to open rendered image: %w", err)
	}
	defer file.Close()

	var head [imageSniffBytes]byte
	n, err := io.ReadFull(file, head[:])
	if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
		return "", fmt.Errorf("failed to read rendered image: %w", err)
	}
	if n == 0 {
		return "", fmt.Errorf("renderer produced empty output file %q", outPath)
	}
	if !isImage(format, head[:n]) {
		return "", fmt.Errorf("renderer output is not %s data; nothing was written", strings.ToUpper(format))
	}
	return publishImage(ctx, file, outPath)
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

	endpoint, err := serverEndpoint(serverURL)
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint.JoinPath(format, encoded).String(), nil)
	if err != nil {
		return "", fmt.Errorf("failed to build PlantUML server request: %w", withoutDiagram(err, encoded))
	}
	// The diagram is sent only to the configured address, never to one a
	// redirect names.
	client := *http.DefaultClient
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("PlantUML server request failed: %w", withoutDiagram(err, encoded))
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		return "", fmt.Errorf("PlantUML server returned %d %s; redirects are not followed, so renderer.server_url must name the final address", resp.StatusCode, http.StatusText(resp.StatusCode))
	}
	if resp.StatusCode != http.StatusOK {
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, maxServerErrorBytes+1))
		truncated := len(body) > maxServerErrorBytes
		if truncated {
			body = body[:maxServerErrorBytes]
		}
		diagnostic := redactDiagram(strings.TrimSpace(string(body)), encoded)
		if truncated {
			diagnostic += " (truncated)"
		}
		status := fmt.Sprintf("%d %s", resp.StatusCode, http.StatusText(resp.StatusCode))
		if readErr != nil {
			return "", fmt.Errorf("PlantUML server returned %s: %s; reading diagnostic: %w", status, diagnostic, withoutDiagram(readErr, encoded))
		}
		return "", fmt.Errorf("PlantUML server returned %s: %s", status, diagnostic)
	}
	if resp.ContentLength > maxServerImageBytes {
		return "", fmt.Errorf("PlantUML server image exceeds the 32 MiB limit")
	}

	outPath := outputPath(pumlPath, format)
	head := make([]byte, imageSniffBytes)
	n, err := io.ReadFull(resp.Body, head)
	if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
		return "", fmt.Errorf("failed to read output file response: %w", withoutDiagram(err, encoded))
	}
	if head = head[:n]; n == 0 {
		return "", fmt.Errorf("renderer produced empty output file %q", outPath)
	}
	if !isImage(format, head) {
		return "", fmt.Errorf("PlantUML server response is not %s data; nothing was written", strings.ToUpper(format))
	}
	body := io.MultiReader(bytes.NewReader(head), resp.Body)
	// Stage the bounded response beside the destination so an oversized or
	// interrupted response never destroys a previously successful image.
	parent, _ := filepath.Split(outPath)
	if parent == "" {
		parent = "."
	}
	// A new server image keeps CreateTemp's private mode, subject to umask.
	outFile, err := os.CreateTemp(parent, imageStagePrefix+"*")
	if err != nil {
		return "", fmt.Errorf("failed to create output file: %w", err)
	}
	defer os.Remove(outFile.Name())
	defer outFile.Close()

	size, err := io.Copy(outFile, io.LimitReader(body, maxServerImageBytes))
	if err != nil {
		return "", fmt.Errorf("failed to copy image response: %w", withoutDiagram(err, encoded))
	}
	if size == maxServerImageBytes {
		var extra [1]byte
		n, err := io.ReadFull(body, extra[:])
		if n != 0 {
			return "", fmt.Errorf("PlantUML server image exceeds the 32 MiB limit")
		}
		if err != io.EOF {
			return "", fmt.Errorf("failed to read output file response: %w", withoutDiagram(err, encoded))
		}
	}
	return publishImage(ctx, outFile, outPath)
}

// publishImage replaces the destination only after the image has been staged
// and validated. Callers clean up the staged file if publication fails.
func publishImage(ctx context.Context, outFile *os.File, outPath string) (string, error) {
	if info, err := os.Stat(outPath); err == nil {
		if err := outFile.Chmod(info.Mode().Perm()); err != nil {
			return "", fmt.Errorf("failed to set output file permissions: %w", err)
		}
	} else if !os.IsNotExist(err) {
		return "", fmt.Errorf("failed to inspect output file: %w", err)
	}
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

// serverEndpoint parses the PlantUML server address, which must be an http or
// https URL naming a host.
func serverEndpoint(serverURL string) (*url.URL, error) {
	if serverURL == "" {
		return nil, errors.New("renderer server requires renderer.server_url")
	}
	endpoint, err := url.Parse(serverURL)
	if err != nil || endpoint.Scheme != "http" && endpoint.Scheme != "https" || endpoint.Hostname() == "" {
		return nil, errors.New("renderer.server_url must be an http or https URL with a host")
	}
	return endpoint, nil
}

// withoutDiagram drops a request URL before formatting a net/http error, and
// redacts any URL quoted in the cause itself.
func withoutDiagram(err error, encoded string) error {
	var requestErr *url.Error
	if errors.As(err, &requestErr) {
		err = requestErr.Err
	}
	if message := err.Error(); encoded != "" && strings.Contains(message, encoded[:min(len(encoded), 16)]) {
		return errors.New(redactDiagram(message, encoded))
	}
	return err
}

// redactDiagram replaces the encoded diagram in a server diagnostic, even when
// the diagnostic was cut short inside it.
func redactDiagram(text, encoded string) string {
	prefix := encoded[:min(len(encoded), 16)]
	if prefix == "" {
		return text
	}
	for {
		start := strings.Index(text, prefix)
		if start < 0 {
			return text
		}
		end := start
		for end < len(text) && isEncodingByte(text[end]) {
			end++
		}
		text = text[:start] + "<diagram>" + text[end:]
	}
}

func isEncodingByte(b byte) bool {
	return b >= '0' && b <= '9' || b >= 'A' && b <= 'Z' || b >= 'a' && b <= 'z' || b == '-' || b == '_'
}

var pngSignature = []byte("\x89PNG\r\n\x1a\n")

// isImage reports whether head begins a document of the requested format, so
// that other content is never stored under the image's name.
func isImage(format string, head []byte) bool {
	if format == "png" {
		return bytes.HasPrefix(head, pngSignature)
	}
	// SVG: an svg root element after an optional byte order mark, XML
	// declaration, processing instructions and comments.
	head = bytes.TrimPrefix(head, []byte("\xef\xbb\xbf"))
	for {
		head = bytes.TrimLeft(head, " \t\r\n")
		terminator := "?>"
		switch {
		case bytes.HasPrefix(head, []byte("<?")):
		case bytes.HasPrefix(head, []byte("<!--")):
			terminator = "-->"
		default:
			rest, ok := bytes.CutPrefix(head, []byte("<svg"))
			return ok && len(rest) > 0 && bytes.IndexByte([]byte(" \t\r\n>/"), rest[0]) >= 0
		}
		var found bool
		if _, head, found = bytes.Cut(head, []byte(terminator)); !found {
			return false
		}
	}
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
