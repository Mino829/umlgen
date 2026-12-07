package cli

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"

	"github.com/Mino829/umlgen/internal/config"
	"github.com/Mino829/umlgen/internal/deployment"
	"github.com/Mino829/umlgen/internal/explain"
	"github.com/Mino829/umlgen/internal/plantuml"
	"github.com/Mino829/umlgen/internal/textsafe"
)

func runDeployment(args []string, common commonOptions, stdout, stderr io.Writer) (int, error) {
	var manifest, manifestFormat, boundary, mapping, title string
	var flags diagramFlags
	var showExplain bool
	fs := flag.NewFlagSet("deployment", flag.ContinueOnError)
	fs.StringVar(&manifest, "manifest", "", "")
	fs.StringVar(&manifestFormat, "manifest-format", "", "")
	fs.StringVar(&boundary, "boundary-config", "", "")
	fs.StringVar(&mapping, "mapping-config", "", "")
	fs.StringVar(&title, "title", "", "")
	fs.BoolVar(&showExplain, "explain", false, "")
	flags.registerOutput(fs)
	registerCommonFlags(fs, &common)
	set, err := parseDiagramFlags(fs, args)
	if errors.Is(err, flag.ErrHelp) {
		printDeploymentHelp(stdout)
		return exitOK, nil
	}
	if err != nil {
		return exitArgs, err
	}
	if fs.NArg() != 0 {
		return exitArgs, errors.New("deployment accepts no positional targets; use --manifest")
	}
	if common.quiet && common.verbose {
		return exitArgs, errors.New("--verbose and --quiet cannot be used together")
	}
	cfg, _, err := loadConfig(common.configPath, "deployment-diagram.puml", suppliedPaths(set, false,
		"manifest", config.KeyDeploymentManifest, "boundary-config", config.KeyDeploymentBoundary, "mapping-config", config.KeyDeploymentMapping)...)
	if err != nil {
		return exitArgs, err
	}
	settings := cfg.Diagrams.Deployment
	if set["manifest"] {
		settings.Manifest = manifest
	}
	if set["manifest-format"] {
		settings.ManifestFormat = manifestFormat
	}
	if set["boundary-config"] {
		settings.BoundaryConfig = boundary
	}
	if set["mapping-config"] {
		settings.MappingConfig = mapping
	}
	if settings.Manifest == "" {
		return exitArgs, errors.New("deployment requires --manifest or diagrams.deployment.manifest")
	}
	settings.ManifestFormat = strings.ToLower(strings.TrimSpace(settings.ManifestFormat))
	switch settings.ManifestFormat {
	case "auto", "compose", "kubernetes":
	default:
		return exitArgs, errors.New("manifest format must be auto, compose or kubernetes")
	}
	if settings.MappingConfig != "" && settings.BoundaryConfig == "" {
		return exitArgs, errors.New("deployment mapping requires a boundary configuration")
	}
	renderOpts, err := applyDiagramFlags(common.ctx, &cfg, flags, set)
	if err != nil {
		return exitArgs, err
	}
	graph, err := deployment.LoadManifest(settings.Manifest, settings.ManifestFormat)
	if err != nil {
		return deploymentError(err)
	}
	if len(graph.Nodes) == 0 {
		return exitArgs, errors.New("manifest has no supported deployment nodes; previous diagram preserved")
	}
	graph, err = deployment.BindComponents(graph, settings.BoundaryConfig, settings.MappingConfig)
	if err != nil {
		return deploymentError(err)
	}
	for _, d := range graph.Diagnostics {
		textsafe.Fprintf(stderr, "Warning: %s:%d: %s: %s\n", d.Origin.File, d.Origin.Line, d.Code, d.Message)
	}
	result := diagramResult{summary: textsafe.Sprintf("Declared deployment nodes: %d; declared relationships: %d\n", len(graph.Nodes), len(graph.Edges))}
	if result.content, err = plantuml.GenerateDeployment(graph, plantuml.DeploymentOptions{Title: title}); err != nil {
		return exitError, err
	}
	if showExplain {
		result.explanation = explain.FormatDeployment(graph)
	}
	if graph.Incomplete {
		result.incomplete = errors.New("declared deployment topology is incomplete; diagram and diagnostics were preserved")
	}
	return finishDiagram(cfg, renderOpts, common.quiet, result, stdout, stderr)
}

func deploymentError(err error) (int, error) {
	if errors.Is(err, deployment.ErrInput) {
		return exitArgs, err
	}
	return exitError, err
}

func printDeploymentHelp(w io.Writer) {
	fmt.Fprintln(w, `Usage:
  umlgen deployment [options]

Specify the manifest with --manifest or set diagrams.deployment.manifest in .umlgen.yaml.

Draw declared Compose or Kubernetes topology, never observed runtime state.
No source scan, environment expansion, build or runtime tools are used.

Options:
  --manifest FILE                Explicit manifest (YAML: diagrams.deployment.manifest)
  --manifest-format FORMAT       auto, compose or kubernetes (YAML: diagrams.deployment.manifest_format)
  --boundary-config FILE         Explicit component boundaries (YAML: diagrams.deployment.boundary_config)
  --mapping-config FILE          Explicit bindings (requires boundaries) (YAML: diagrams.deployment.mapping_config)
  --output, -o FILE              Output (default deployment-diagram.puml) (YAML: output.file)
  --format, -f FORMAT             plantuml, svg or png (YAML: output.format)
  --title TEXT                   Diagram title
  --explain                      Explain declared evidence and limitations
  --renderer TYPE                auto, local, jar or server (YAML: renderer.type)
  --server-url URL               PlantUML server (YAML: renderer.server_url)
  --render-timeout DURATION      Rendering timeout (default 30s; 0 disables timeout) (YAML: renderer.timeout)
  --config FILE                  Shared YAML configuration file
  --quiet, -q                    Suppress progress
  --verbose, -v                  Verbose output

Incomplete supported topology writes a diagram and exits 3.
Invalid input exits 2 and preserves the previous diagram.`)
}
