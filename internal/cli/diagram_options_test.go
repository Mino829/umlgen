package cli

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Mino829/umlgen/internal/config"
)

func TestApplyDiagramFlags(t *testing.T) {
	yaml := func() config.Config {
		cfg := config.Defaults()
		cfg.Language = "go"
		cfg.Output.File = "yaml.puml"
		cfg.Output.Format = "svg"
		cfg.Exclude = []string{"yaml"}
		cfg.Renderer.Type = "local"
		cfg.Renderer.ServerURL = "https://yaml.invalid"
		cfg.Renderer.Timeout = 3 * time.Second
		return cfg
	}
	all := map[string]bool{"language": true, "o": true, "f": true, "exclude": true, "renderer": true, "server-url": true, "render-timeout": true}
	cli := diagramFlags{output: "cli.puml", format: " PNG ", language: " Java ", excludes: stringList{"cli"}, rendererType: " LOCAL ", serverURL: "https://cli.invalid", renderTimeout: 7 * time.Second}
	for _, test := range []struct {
		name  string
		flags diagramFlags
		set   map[string]bool
		want  config.Config
		err   string
	}{
		{name: "unset flags keep configuration", flags: diagramFlags{format: "pdf", rendererType: "bogus"}, want: yaml()},
		{name: "explicit flags override and normalize", flags: cli, set: all, want: func() config.Config {
			cfg := yaml()
			cfg.Language, cfg.Output.File, cfg.Output.Format, cfg.Exclude = "java", "cli.puml", "png", []string{"cli"}
			cfg.Renderer.ServerURL, cfg.Renderer.Timeout = "https://cli.invalid", 7*time.Second
			return cfg
		}()},
		{name: "explicit empty language overrides configuration", set: map[string]bool{"language": true}, want: func() config.Config {
			cfg := yaml()
			cfg.Language = ""
			return cfg
		}()},
		{name: "long output and format spellings", flags: diagramFlags{output: "long.puml", format: "PlantUML"}, set: map[string]bool{"output": true, "format": true}, want: func() config.Config {
			cfg := yaml()
			cfg.Output.File, cfg.Output.Format = "long.puml", "plantuml"
			return cfg
		}()},
		{name: "empty output", set: map[string]bool{"o": true}, err: "output path must not be empty"},
		{name: "unsupported format", flags: diagramFlags{format: " PDF "}, set: map[string]bool{"f": true}, err: `unsupported format "pdf": expected plantuml, svg or png`},
		{name: "unsupported renderer", flags: diagramFlags{rendererType: " Bogus "}, set: map[string]bool{"renderer": true}, err: `unsupported renderer: "bogus" (supported: auto, local, jar, server)`},
		{name: "negative timeout", flags: diagramFlags{renderTimeout: -time.Second}, set: map[string]bool{"render-timeout": true}, err: "renderer timeout must not be negative (use 0 for no timeout)"},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			cfg := yaml()
			render, err := applyDiagramFlags(ctx, &cfg, test.flags, test.set)
			if test.err != "" {
				if err == nil || err.Error() != test.err {
					t.Fatalf("err = %v, want %q", err, test.err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if cfg.Language != test.want.Language || cfg.Output != test.want.Output || !slices.Equal(cfg.Exclude, test.want.Exclude) || cfg.Renderer != test.want.Renderer {
				t.Fatalf("resolved %+v %+v %v %+v, want %+v %+v %v %+v", cfg.Language, cfg.Output, cfg.Exclude, cfg.Renderer, test.want.Language, test.want.Output, test.want.Exclude, test.want.Renderer)
			}
			if string(render.Type) != cfg.Renderer.Type || render.ServerURL != cfg.Renderer.ServerURL || render.Timeout != cfg.Renderer.Timeout || render.Context != ctx {
				t.Fatalf("renderer config %+v does not match resolved %+v with the command context", render, cfg.Renderer)
			}
		})
	}
}

// Every command and the watch plan must resolve output, format and renderer
// through one path: same precedence (CLI > YAML > default), normalization and
// error text. Each case fails before analysis, except accepted renderers.
func TestDiagramCommandsShareOptionResolution(t *testing.T) {
	commands := []struct {
		name, defaultOutput string
		args                func(t *testing.T, root string) []string
	}{
		{"class", "class-diagram.puml", func(t *testing.T, root string) []string { return []string{"class", root} }},
		{"package", "package-diagram.puml", func(t *testing.T, root string) []string { return []string{"package", root} }},
		{"package diff", "package-change-diagram.puml", func(t *testing.T, root string) []string {
			return []string{"diff", "HEAD~1..HEAD", "--diagram=package", root}
		}},
		{"watch class", "class-diagram.puml", func(t *testing.T, root string) []string { return []string{"watch", "class", root} }},
		{"watch package", "package-diagram.puml", func(t *testing.T, root string) []string { return []string{"watch", "package", root} }},
		{"sequence", "sequence-diagram.puml", func(t *testing.T, root string) []string { return []string{"sequence", root, "--entry", "Main"} }},
		{"activity", "activity-diagram.puml", func(t *testing.T, root string) []string { return []string{"activity", root, "--function", "Main"} }},
		{"state", "state-diagram.puml", func(t *testing.T, root string) []string {
			return []string{"state", root, "--state-config", stateFixture(t, "go", root)}
		}},
		{"component", "component-diagram.puml", func(t *testing.T, root string) []string {
			return []string{"component", root, "--boundary-config", componentFixture(t, "go", root)}
		}},
		{"deployment", "deployment-diagram.puml", func(t *testing.T, root string) []string {
			manifest := filepath.Join(root, "compose.yaml")
			packageCLIWrite(t, manifest, "services:\n  api:\n    image: example/api\n")
			return []string{"deployment", "--manifest", manifest}
		}},
	}
	cases := []struct {
		name   string
		config string   // settings.yaml content, empty for none
		dirs   []string // directories created below the working directory
		flags  []string
		want   string // exact usage error; empty means the renderer must be accepted
	}{
		{name: "CLI format is normalized", flags: []string{"--format", " PDF "}, want: `unsupported format "pdf": expected plantuml, svg or png`},
		{name: "YAML format", config: "output:\n  format: gif\n", want: `unsupported format "gif": expected plantuml, svg or png`},
		{name: "CLI format overrides YAML", config: "output:\n  format: gif\n", flags: []string{"-f", "TIFF"}, want: `unsupported format "tiff": expected plantuml, svg or png`},
		{name: "CLI renderer is normalized", flags: []string{"--renderer", " Bogus "}, want: `unsupported renderer: "bogus" (supported: auto, local, jar, server)`},
		{name: "CLI renderer overrides YAML", config: "renderer:\n  type: bogus\n", flags: []string{"--renderer", " LOCAL "}},
		{name: "default output", dirs: []string{"DEFAULT"}, want: "output path must name a file, but DEFAULT is an existing directory"},
		{name: "YAML output overrides default", config: "output:\n  file: yaml-out\n", dirs: []string{"DEFAULT", "yaml-out"}, want: "output path must name a file, but " + filepath.Join("ROOT", "yaml-out") + " is an existing directory"},
		{name: "CLI output overrides YAML", config: "output:\n  file: yaml-out\n", dirs: []string{"yaml-out", "cli-out"}, flags: []string{"-o", "cli-out"}, want: "output path must name a file, but cli-out is an existing directory"},
	}
	for _, command := range commands {
		for _, test := range cases {
			t.Run(command.name+"/"+test.name, func(t *testing.T) {
				root := watchTestRoot(t)
				t.Chdir(root)
				args := command.args(t, root)
				for _, dir := range test.dirs {
					if err := os.Mkdir(strings.ReplaceAll(dir, "DEFAULT", command.defaultOutput), 0o755); err != nil {
						t.Fatal(err)
					}
				}
				if test.config != "" {
					args = append(args, "--config", packageCLIConfig(t, root, test.config))
				}
				code, err := runResolvedCommand(append(args, test.flags...))
				if test.want == "" {
					if err != nil && strings.Contains(err.Error(), "renderer") {
						t.Fatalf("renderer was rejected: code=%d err=%v", code, err)
					}
					return
				}
				want := strings.NewReplacer("DEFAULT", command.defaultOutput, "ROOT", root).Replace(test.want)
				if code != exitArgs || err == nil || err.Error() != want {
					t.Fatalf("code=%d err=%v, want exit %d with %q", code, err, exitArgs, want)
				}
			})
		}
	}
}

// runResolvedCommand runs a diagram command, or for watch only resolves its
// plan, so watch shares the cases without starting a polling loop.
func runResolvedCommand(args []string) (int, error) {
	if args[0] != "watch" {
		result := packageCLIRun(args...)
		return result.code, result.err
	}
	req, _, err := parseWatchRequest(args[1:], commonOptions{})
	if err == nil {
		_, err = resolveWatchPlan(req)
	}
	if err != nil {
		return watchError(err)
	}
	return exitOK, nil
}

func TestDiagramHelpListsEveryRenderer(t *testing.T) {
	for _, command := range []string{"class", "package", "sequence", "activity", "state", "component", "deployment"} {
		result := packageCLIRun(command, "--help")
		if result.code != exitOK || !strings.Contains(result.stdout, "auto, local, jar") {
			t.Errorf("%s help does not list every renderer: code=%d\n%s", command, result.code, result.stdout)
		}
	}
}
