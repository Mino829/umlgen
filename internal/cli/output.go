package cli

import (
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/Mino829/umlgen/internal/config"
	"github.com/Mino829/umlgen/internal/fsidentity"
	"github.com/Mino829/umlgen/internal/renderer"
	"github.com/Mino829/umlgen/internal/textsafe"
)

// validateOutputPath rejects output values that cannot name a diagram file
// before analysis starts, so every command reports them as usage errors.
func validateOutputPath(output string) error {
	if output == "" {
		return errors.New("output path must not be empty")
	}
	base := filepath.Base(output)
	if os.IsPathSeparator(output[len(output)-1]) || base == "." || base == ".." {
		return fmt.Errorf("output path must name a file, not a directory: %s", output)
	}
	for _, path := range []string{output, diagramOutputPath(output)} {
		if info, err := os.Stat(path); err == nil && info.IsDir() {
			return fmt.Errorf("output path must name a file, but %s is an existing directory", path)
		}
	}
	return nil
}

func diagramOutputPath(output string) string {
	ext := strings.ToLower(filepath.Ext(output))
	if ext == ".svg" || ext == ".png" {
		output = strings.TrimSuffix(output, filepath.Ext(output)) + ".puml"
	}
	if filepath.Ext(output) == "" {
		output += ".puml"
	}
	return output
}

func writeDiagram(path, content string) error {
	// MkdirAll resolves an uncleaned directory as the OS does, while
	// filepath.Dir would turn link/../new into ./new before link resolves.
	if dir := strings.TrimSuffix(path, filepath.Base(path)); dir != "" {
		if err := os.MkdirAll(dir, 0755); err != nil {
			return fmt.Errorf("failed to create output directory %s: %w", filepath.Dir(path), err)
		}
	}
	if err := replaceFile(path, []byte(content)); err != nil {
		return fmt.Errorf("failed to write output file %s: %w", path, err)
	}
	return nil
}

// replaceFile stages data beside the physical destination and renames it into
// place, so a failed write never leaves a truncated diagram. Like
// os.WriteFile, it writes through symbolic links (creating a missing link
// target), refuses a file the user cannot write, and creates a new file as
// 0644 subject to the umask; an existing file keeps its permissions.
func replaceFile(path string, data []byte) (err error) {
	if path, err = outputTarget(path); err != nil {
		return err
	}
	info, err := os.Stat(path)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	if info != nil && info.Mode().IsRegular() {
		// Renaming needs only directory access; keep the file's own write
		// permission authoritative without truncating it.
		file, err := os.OpenFile(path, os.O_WRONLY, 0)
		if err != nil {
			return err
		}
		file.Close()
	}
	staged, err := createStagedFile(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			os.Remove(staged.Name())
		}
	}()
	_, err = staged.Write(data)
	if err == nil && info != nil {
		err = staged.Chmod(info.Mode().Perm())
	}
	if err = errors.Join(err, staged.Close()); err != nil {
		return err
	}
	return os.Rename(staged.Name(), path)
}

// outputTarget returns the physical file that writing path would create or
// replace. fsidentity.Resolve keeps a dangling final link as is, so its target
// is followed here, relative to the link's own directory.
func outputTarget(path string) (string, error) {
	for range 255 {
		resolved, err := fsidentity.Resolve(path)
		if err != nil {
			return "", err
		}
		info, err := os.Lstat(resolved)
		if os.IsNotExist(err) || err == nil && info.Mode()&os.ModeSymlink == 0 {
			return resolved, nil
		}
		if err != nil {
			return "", err
		}
		target, err := os.Readlink(resolved)
		if err != nil {
			return "", err
		}
		if !filepath.IsAbs(target) {
			// Join would clean target's ../ before the links in it resolve.
			target = filepath.Dir(resolved) + string(os.PathSeparator) + target
		}
		path = target
	}
	return "", &os.PathError{Op: "resolve", Path: path, Err: errors.New("too many levels of symbolic links")}
}

func createStagedFile(dir string) (*os.File, error) {
	for {
		name := filepath.Join(dir, ".umlgen-output-"+strconv.FormatUint(rand.Uint64(), 36))
		file, err := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
		if !os.IsExist(err) {
			return file, err
		}
	}
}

func renderDiagram(format, path string, cfg renderer.Config, quiet bool, stdout, stderr io.Writer) (int, error) {
	if format != "svg" && format != "png" {
		return exitOK, nil
	}
	if cfg.Type == renderer.TypeServer && !quiet {
		fmt.Fprintf(stdout, "Note: the PlantUML server %s receives the generated PlantUML, which may include private identifiers. The default renderer keeps it local.\n", cfg.ServerHost())
	}
	image, err := renderer.Render(format, path, cfg)
	if err != nil {
		fmt.Fprintf(stderr, "Warning: PlantUML file was generated, but %s rendering failed: %s\n", strings.ToUpper(format), textsafe.Block(err.Error()))
		return exitRender, nil
	}
	if !quiet {
		textsafe.Fprintf(stdout, "Generated %s\n", image)
	}
	return exitOK, nil
}

// diagramResult is generated diagram content with its progress summary and
// requested explanation.
type diagramResult struct {
	content     string
	summary     string // progress lines printed before "Generated <path>" unless quiet
	explanation string // printed after the summary even when quiet; empty without --explain
	incomplete  error  // non-nil when the diagram was generated from partial analysis
}

// finishDiagram writes and reports a diagram, then renders the requested
// image. Incomplete analysis (exit 3) outranks a render failure (exit 5): the
// render warning is still printed and the incomplete error is returned.
func finishDiagram(cfg config.Config, render renderer.Config, quiet bool, result diagramResult, stdout, stderr io.Writer) (int, error) {
	path := diagramOutputPath(cfg.Output.File)
	if err := writeDiagram(path, result.content); err != nil {
		return exitOutput, err
	}
	if !quiet {
		fmt.Fprint(stdout, result.summary)
		textsafe.Fprintf(stdout, "Generated %s\n", path)
	}
	fmt.Fprint(stdout, result.explanation)
	code, err := renderDiagram(cfg.Output.Format, path, render, quiet, stdout, stderr)
	if result.incomplete != nil {
		return exitParse, result.incomplete
	}
	return code, err
}
