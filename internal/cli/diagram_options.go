package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"time"

	"github.com/Mino829/umlgen/internal/config"
	"github.com/Mino829/umlgen/internal/fsidentity"
	"github.com/Mino829/umlgen/internal/renderer"
)

// diagramFlags are the output, source and renderer flags shared by diagram
// commands. applyDiagramFlags is the only place they override configuration.
type diagramFlags struct {
	output, format, language string
	excludes                 stringList
	rendererType, serverURL  string
	renderTimeout            time.Duration
}

// registerOutput registers the output, format and renderer flags accepted by
// every diagram command.
func (f *diagramFlags) registerOutput(fs *flag.FlagSet) {
	fs.StringVar(&f.output, "output", "", "")
	fs.StringVar(&f.output, "o", "", "")
	fs.StringVar(&f.format, "format", "", "")
	fs.StringVar(&f.format, "f", "", "")
	fs.StringVar(&f.rendererType, "renderer", "", "")
	fs.StringVar(&f.serverURL, "server-url", "", "")
	fs.DurationVar(&f.renderTimeout, "render-timeout", 0, "")
}

// registerSources registers the language and exclude flags of commands that
// select source files.
func (f *diagramFlags) registerSources(fs *flag.FlagSet) {
	fs.StringVar(&f.language, "language", "", "")
	fs.Var(&f.excludes, "exclude", "")
}

func registerCommonFlags(fs *flag.FlagSet, o *commonOptions) {
	fs.StringVar(&o.configPath, "config", o.configPath, "")
	fs.BoolVar(&o.verbose, "verbose", o.verbose, "")
	fs.BoolVar(&o.verbose, "v", o.verbose, "")
	fs.BoolVar(&o.quiet, "quiet", o.quiet, "")
	fs.BoolVar(&o.quiet, "q", o.quiet, "")
}

// parseDiagramFlags parses a diagram command's arguments and returns the flags
// given on the command line. flag.ErrHelp is returned unchanged so each
// command prints its own help.
func parseDiagramFlags(fs *flag.FlagSet, args []string) (map[string]bool, error) {
	fs.SetOutput(io.Discard)
	normalized, err := normalizeDiagramArgs(args, fs)
	if err != nil {
		return nil, err
	}
	if err := fs.Parse(normalized); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil, err
		}
		return nil, cleanFlagError(err)
	}
	set := make(map[string]bool)
	fs.Visit(func(f *flag.Flag) { set[f.Name] = true })
	return set, nil
}

// applyDiagramFlags overrides cfg with the explicitly set diagram flags (CLI >
// YAML > default) and validates the resulting output path, format and
// renderer, so every command and the watch plan accept the same values. An
// output the user did not name must stay inside cfg.Output.Within, and a
// configuration found automatically cannot send diagrams to a server.
func applyDiagramFlags(ctx context.Context, cfg *config.Config, f diagramFlags, set map[string]bool) (renderer.Config, error) {
	if set["language"] {
		cfg.Language = strings.ToLower(strings.TrimSpace(f.language))
	}
	if set["output"] || set["o"] {
		cfg.Output.File, cfg.Output.Within = f.output, ""
	}
	if set["format"] || set["f"] {
		cfg.Output.Format = strings.ToLower(strings.TrimSpace(f.format))
	}
	if set["exclude"] {
		cfg.Exclude = append([]string(nil), f.excludes...)
	}
	if set["renderer"] {
		cfg.Renderer.Type = strings.ToLower(strings.TrimSpace(f.rendererType))
	}
	if set["server-url"] {
		cfg.Renderer.ServerURL = f.serverURL
	}
	if set["render-timeout"] {
		cfg.Renderer.Timeout = f.renderTimeout
	}
	render := renderer.Config{Type: renderer.Type(cfg.Renderer.Type), ServerURL: cfg.Renderer.ServerURL, Timeout: cfg.Renderer.Timeout, Context: ctx}
	if cfg.Output.Within != "" && cfg.Output.File != "" {
		if err := confineOutput(cfg); err != nil {
			return render, err
		}
	}
	if err := validateOutputPath(cfg.Output.File); err != nil {
		return render, err
	}
	switch cfg.Output.Format {
	case "plantuml", "svg", "png":
	default:
		return render, fmt.Errorf("unsupported format %q: expected plantuml, svg or png", cfg.Output.Format)
	}
	if cfg.Output.Within != "" {
		// The diagram and its sibling image must use the same parent even
		// in renderers that clean the input path before opening it.
		if clean := filepath.Clean(cfg.Output.File); clean != cfg.Output.File {
			parent, name := filepath.Split(cfg.Output.File)
			physical, err := fsidentity.Resolve(parent)
			if err != nil {
				return render, err
			}
			cleanPhysical, err := fsidentity.Resolve(filepath.Dir(clean))
			if err != nil || cleanPhysical != physical {
				cfg.Output.File = filepath.Join(physical, name)
			} else {
				cfg.Output.File = clean
			}
		}
	}
	if cfg.Implicit && render.Type == renderer.TypeServer && !set["renderer"] {
		return render, fmt.Errorf("renderer.type: server in %s is not used because the file was found automatically; pass --renderer server or trust the file with --config %s", config.DefaultFile, config.DefaultFile)
	}
	return render, render.Validate()
}

// applySkinParams adds --skinparam key=value settings to params, allocating
// it when nil.
func applySkinParams(params map[string]string, settings []string) (map[string]string, error) {
	for _, setting := range settings {
		key, value, ok := strings.Cut(setting, "=")
		if !ok || strings.ContainsAny(setting, "\r\n") {
			return params, errors.New("--skinparam requires a single-line key=value")
		}
		if params == nil {
			params = make(map[string]string)
		}
		params[strings.TrimSpace(key)] = strings.TrimSpace(value)
	}
	return params, nil
}

// diagramTargets returns the positional target, else the configured sources,
// else the current directory.
func diagramTargets(configured, positional []string) []string {
	if len(positional) > 0 {
		return positional
	}
	if len(configured) > 0 {
		return configured
	}
	return []string{"."}
}
