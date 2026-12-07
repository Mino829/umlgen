package cli

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Mino829/umlgen/internal/config"
)

const (
	trustCompose = "services:\n  api:\n    image: example/api:1\n"
	trustMachine = "version: 1\ntype: User\nfield: state\ninitial: new\nstates:\n  - name: new\n    value: New\n"
	trustSVG     = `<svg xmlns="http://www.w3.org/2000/svg"></svg>`
)

// trustTree creates parent/repo (a Git work tree by its .git entry) beside
// parent/outside, each with a Java source and declared inputs, and returns the
// physical parent directory.
func trustTree(t *testing.T) string {
	t.Helper()
	parent, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(parent, "repo", ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{"repo", "outside"} {
		packageCLIWrite(t, filepath.Join(parent, dir, "src", "User.java"), "package sample; class User {}")
		packageCLIWrite(t, filepath.Join(parent, dir, "compose.yaml"), trustCompose)
		packageCLIWrite(t, filepath.Join(parent, dir, "machine.yaml"), trustMachine)
	}
	return parent
}

// trustFiles lists every file below dir, so a test can prove nothing was
// created or replaced there.
func trustFiles(t *testing.T, dir string) string {
	t.Helper()
	var files []string
	err := filepath.WalkDir(dir, func(path string, entry os.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		data, err := os.ReadFile(path)
		files = append(files, fmt.Sprintf("%s=%q", path, data))
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return strings.Join(files, "\n")
}

func trustSymlink(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
}

func TestDiscoveredConfigurationInsideRepositoryIsUsed(t *testing.T) {
	parent := trustTree(t)
	t.Chdir(filepath.Join(parent, "repo"))
	packageCLIWrite(t, ".umlgen.yaml", "source: [src]\noutput:\n  file: docs/x.puml\ndiagrams:\n  deployment:\n    manifest: compose.yaml\n")
	packageCLISuccess(t, "class")
	if diagram := packageCLIRead(t, "docs/x.puml"); !strings.Contains(diagram, "User") {
		t.Fatalf("configured source was not analysed:\n%s", diagram)
	}
	packageCLISuccess(t, "deployment")
	if diagram := packageCLIRead(t, "docs/x.puml"); !strings.Contains(diagram, "api") {
		t.Fatalf("configured manifest was not read:\n%s", diagram)
	}
	// A symbolic link that stays inside the repository is an ordinary path.
	trustSymlink(t, "src", "linked")
	packageCLIWrite(t, ".umlgen.yaml", "source: [linked]\noutput:\n  file: linked/../docs/y.puml\n")
	packageCLISuccess(t, "class")
	if diagram := packageCLIRead(t, "docs/y.puml"); !strings.Contains(diagram, "User") {
		t.Fatalf("source through an internal link was not analysed:\n%s", diagram)
	}
}

func TestDiscoveredConfigurationPathsMustStayInsideRepository(t *testing.T) {
	for _, tt := range []struct {
		name, config, key string
		args              []string
		link, target      string // a link in the repository and where it points
	}{
		{name: "relative source", config: "source: [../outside/src]\n", key: "source", args: []string{"class"}},
		{name: "second source", config: "source: [src, ../outside/src]\n", key: "source", args: []string{"class"}},
		{name: "absolute source", config: "source: ['%OUTSIDE%/src']\n", key: "source", args: []string{"class"}},
		{name: "source through link", config: "source: [escape/src]\n", key: "source", args: []string{"class"}, link: "escape", target: "../outside"},
		{name: "source is link", config: "source: [escape]\n", key: "source", args: []string{"package"}, link: "escape", target: "../outside/src"},
		{name: "source for relationship report", config: "source: [../outside/src]\n", key: "source", args: []string{"diff", "HEAD", "--report", "relationships"}},
		{name: "source through a linked parent", config: "source: [escape/../src]\n", key: "source", args: []string{"class"}, link: "escape", target: "../outside/src"},
		{name: "relative output", config: "source: [src]\noutput:\n  file: ../outside/x.puml\n", key: "output.file", args: []string{"class"}},
		{name: "absolute output", config: "source: [src]\noutput:\n  file: '%OUTSIDE%/x.puml'\n", key: "output.file", args: []string{"package"}},
		{name: "output through link", config: "source: [src]\noutput:\n  file: escape/x.puml\n", key: "output.file", args: []string{"class"}, link: "escape", target: "../outside"},
		{name: "output is link", config: "source: [src]\noutput:\n  file: linked.puml\n", key: "output.file", args: []string{"class"}, link: "linked.puml", target: "../outside/x.puml"},
		{name: "output image is link", config: "source: [src]\noutput:\n  file: image.puml\n  format: svg\n", key: "output.file", args: []string{"class"}, link: "image.svg", target: "../outside/x.svg"},
		{name: "output is a link to a directory", config: "source: [src]\noutput:\n  file: linked\n", key: "output.file", args: []string{"class"}, link: "linked", target: "../outside"},
		{name: "configured image name even without image format", config: "source: [src]\noutput:\n  file: image.svg\n", key: "output.file", args: []string{"class"}, link: "image.svg", target: "../outside/x.svg"},
		{name: "output for relationship report", config: "output:\n  file: ../outside/x.puml\n", key: "output.file", args: []string{"diff", "HEAD", "--report", "relationships"}},
		{name: "state definition", config: "diagrams:\n  state:\n    state_config: ../outside/machine.yaml\n", key: "diagrams.state.state_config", args: []string{"state", "src"}},
		{name: "component boundary", config: "diagrams:\n  component:\n    boundary_config: ../outside/machine.yaml\n", key: "diagrams.component.boundary_config", args: []string{"component", "src"}},
		{name: "deployment manifest", config: "diagrams:\n  deployment:\n    manifest: ../outside/compose.yaml\n", key: "diagrams.deployment.manifest", args: []string{"deployment"}},
		{name: "deployment boundary", config: "diagrams:\n  deployment:\n    manifest: compose.yaml\n    boundary_config: ../outside/machine.yaml\n", key: "diagrams.deployment.boundary_config", args: []string{"deployment"}},
		{name: "deployment mapping", config: "diagrams:\n  deployment:\n    manifest: compose.yaml\n    boundary_config: machine.yaml\n    mapping_config: '%OUTSIDE%/machine.yaml'\n", key: "diagrams.deployment.mapping_config", args: []string{"deployment"}},
		{name: "input of another command", config: "diagrams:\n  deployment:\n    manifest: ../outside/compose.yaml\n", key: "diagrams.deployment.manifest", args: []string{"class", "src"}},
		{name: "sequence", config: "source: [../outside/src]\n", key: "source", args: []string{"sequence", "--entry", "User"}},
		{name: "activity", config: "source: [../outside/src]\n", key: "source", args: []string{"activity", "--function", "User"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			parent := trustTree(t)
			outside := filepath.Join(parent, "outside")
			t.Chdir(filepath.Join(parent, "repo"))
			if tt.link != "" {
				trustSymlink(t, tt.target, tt.link)
			}
			packageCLIWrite(t, ".umlgen.yaml", strings.ReplaceAll(tt.config, "%OUTSIDE%", filepath.ToSlash(outside)))
			before := trustFiles(t, outside)
			result := packageCLIRun(tt.args...)
			if result.code != exitArgs || result.err == nil {
				t.Fatalf("code=%d err=%v\nstdout=%s\nstderr=%s", result.code, result.err, result.stdout, result.stderr)
			}
			message := result.err.Error()
			for _, want := range []string{tt.key + " in .umlgen.yaml", "outside " + filepath.Join(parent, "repo"), "command line", "--config .umlgen.yaml"} {
				if !strings.Contains(message, want) {
					t.Errorf("error %q does not mention %q", message, want)
				}
			}
			if after := trustFiles(t, outside); after != before {
				t.Fatalf("files outside the repository changed:\nbefore:\n%s\nafter:\n%s", before, after)
			}
			for _, generated := range []string{"class-diagram.puml", "image.puml"} {
				if _, err := os.Lstat(generated); !os.IsNotExist(err) {
					t.Fatalf("%s was written although the configuration was refused: %v", generated, err)
				}
			}
		})
	}
}

func TestImplicitOutputKeepsRepositoryFiles(t *testing.T) {
	for _, tt := range []struct {
		name, config string
		link, target string            // a link in the repository and where it points
		files        map[string]string // files present before the run
	}{
		{name: "configured source", config: "source: [src]\noutput:\n  file: src/User.java\n"},
		{name: "configured configuration", config: "source: [src]\noutput:\n  file: .umlgen.yaml\n"},
		{name: "configured Git directory", config: "source: [src]\noutput:\n  file: .git/hooks/x.puml\n"},
		{name: "configured link to source", config: "source: [src]\noutput:\n  file: linked.puml\n", link: "linked.puml", target: "src/User.java"},
		{name: "default output linked to source", link: "class-diagram.puml", target: "src/User.java"},
		{name: "default output linked to configuration", config: "source: [src]\n", link: "class-diagram.puml", target: ".umlgen.yaml"},
		{name: "configured empty source", config: "source: [src]\noutput:\n  file: src/Empty.java\n", files: map[string]string{"src/Empty.java": ""}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			parent := trustTree(t)
			repo := filepath.Join(parent, "repo")
			t.Chdir(repo)
			if tt.config != "" {
				packageCLIWrite(t, ".umlgen.yaml", tt.config)
			}
			if tt.link != "" {
				trustSymlink(t, tt.target, tt.link)
			}
			for name, content := range tt.files {
				packageCLIWrite(t, name, content)
			}
			before := trustFiles(t, repo)
			args := []string{"class"}
			if tt.config == "" {
				args = append(args, "src")
			}
			if result := packageCLIRun(args...); result.code != exitArgs || result.err == nil || !strings.Contains(result.err.Error(), "--output") && !strings.Contains(result.err.Error(), "--config") {
				t.Fatalf("code=%d err=%v", result.code, result.err)
			}
			if after := trustFiles(t, repo); after != before {
				t.Fatalf("repository files changed:\nbefore:\n%s\nafter:\n%s", before, after)
			}
		})
	}
	// Diagrams are still replaced, and --output approves any file.
	parent := trustTree(t)
	t.Chdir(filepath.Join(parent, "repo"))
	packageCLISuccess(t, "class", "src")
	packageCLISuccess(t, "class", "src")
	packageCLIWrite(t, "notes.txt", "notes")
	packageCLISuccess(t, "class", "src", "-o", "notes.txt")
	if diagram := packageCLIRead(t, "notes.txt"); !strings.Contains(diagram, "@startuml") {
		t.Fatalf("explicit output was not written:\n%s", diagram)
	}
}

const trustPNGLogo = "\x89PNG\r\n\x1a\nlogo"

// trustRenderer starts a PlantUML server whose nth response is an SVG or PNG
// image containing "render-n", and returns its URL and the request count.
func trustRenderer(t *testing.T) (string, *atomic.Int32) {
	t.Helper()
	var renders atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := renders.Add(1)
		if strings.HasPrefix(r.URL.Path, "/png/") {
			_, _ = fmt.Fprintf(w, "\x89PNG\r\n\x1a\nrender-%d", n)
			return
		}
		_, _ = fmt.Fprintf(w, `<svg xmlns="http://www.w3.org/2000/svg" id="render-%d"></svg>`, n)
	}))
	t.Cleanup(server.Close)
	return server.URL, &renders
}

func TestImplicitOutputKeepsFilesUmlgenDidNotGenerate(t *testing.T) {
	url, _ := trustRenderer(t)
	hand := "@startuml\nclass Hand\n@enduml\n"
	for _, tt := range []struct {
		name, config, file, content, format string
		args                                []string
	}{
		{name: "default hand-written diagram", file: "class-diagram.puml", content: hand, format: "plantuml", args: []string{"class", "src"}},
		{name: "default empty diagram", file: "class-diagram.puml", format: "plantuml", args: []string{"class", "src"}},
		{name: "default SVG logo", file: "class-diagram.svg", content: trustSVG, format: "svg", args: []string{"class", "src", "-f", "svg"}},
		{name: "default PNG logo", file: "class-diagram.png", content: trustPNGLogo, format: "png", args: []string{"class", "src", "-f", "png"}},
		{name: "configured hand-written diagram", config: "source: [src]\noutput:\n  file: docs/design.puml\n", file: "docs/design.puml", content: hand, format: "plantuml", args: []string{"class"}},
		{name: "configured SVG logo", config: "source: [src]\noutput:\n  file: docs/logo.svg\n  format: svg\n", file: "docs/logo.svg", content: trustSVG, format: "svg", args: []string{"class"}},
		{name: "default output of a named configuration", config: "source: [src]\n", file: "class-diagram.puml", content: hand, format: "plantuml", args: []string{"class", "--config", ".umlgen.yaml"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			parent := trustTree(t)
			repo := filepath.Join(parent, "repo")
			t.Chdir(repo)
			t.Setenv("PATH", "")
			t.Setenv("PLANTUML_JAR", "")
			if tt.config != "" {
				packageCLIWrite(t, ".umlgen.yaml", tt.config)
			}
			packageCLIWrite(t, tt.file, tt.content)
			before := trustFiles(t, repo)
			result := packageCLIRun(tt.args...)
			if result.code != exitOutput || result.err == nil || !strings.Contains(result.err.Error(), filepath.FromSlash(tt.file)+" already exists and was not generated by umlgen; pass --output") {
				t.Fatalf("code=%d err=%v", result.code, result.err)
			}
			if after := trustFiles(t, repo); after != before {
				t.Fatalf("repository files changed:\nbefore:\n%s\nafter:\n%s", before, after)
			}
			// Naming the file with --output, or in a configuration named
			// with --config, replaces it.
			packageCLIWrite(t, "named.yaml", fmt.Sprintf("source: [src]\noutput:\n  file: %s\n  format: %s\nrenderer:\n  type: server\n  server_url: %s\n", tt.file, tt.format, url))
			for _, args := range [][]string{
				{"class", "src", "-f", tt.format, "--renderer", "server", "--server-url", url, "-o", tt.file},
				{"class", "--config", "named.yaml"},
			} {
				packageCLIWrite(t, tt.file, tt.content)
				packageCLISuccess(t, args...)
				if packageCLIRead(t, tt.file) == tt.content {
					t.Fatalf("%v did not replace %s", args, tt.file)
				}
			}
		})
	}
}

func TestImplicitOutputRegeneratesUmlgenOutput(t *testing.T) {
	url, renders := trustRenderer(t)
	for _, format := range []string{"plantuml", "svg", "png"} {
		t.Run(format, func(t *testing.T) {
			parent := trustTree(t)
			t.Chdir(filepath.Join(parent, "repo"))
			args := []string{"class", "src", "-f", format, "--renderer", "server", "--server-url", url}
			packageCLISuccess(t, args...)
			// A Windows checkout may convert a committed diagram to CRLF.
			packageCLIWrite(t, "class-diagram.puml", strings.ReplaceAll(packageCLIRead(t, "class-diagram.puml"), "\n", "\r\n"))
			packageCLIWrite(t, filepath.Join("src", "User.java"), "package sample; class Renamed {}")
			before := renders.Load()
			packageCLISuccess(t, args...)
			if diagram := packageCLIRead(t, "class-diagram.puml"); !strings.Contains(diagram, "Renamed") || strings.Contains(diagram, "User") {
				t.Fatalf("diagram was not regenerated:\n%s", diagram)
			}
			if format == "plantuml" {
				return
			}
			if got := renders.Load(); got != before+1 {
				t.Fatalf("second run rendered %d images, want 1", got-before)
			}
			if image := packageCLIRead(t, "class-diagram."+format); !strings.Contains(image, fmt.Sprintf("render-%d", before+1)) {
				t.Fatalf("image was not regenerated:\n%q", image)
			}
		})
	}
}

func TestImplicitOutputRefusalOutranksPartialAnalysis(t *testing.T) {
	root := watchTestRoot(t)
	t.Chdir(root)
	activityFixture(t, "go", root)
	packageCLIWrite(t, "broken.go", "package flow\nfunc Broken( {\n")
	packageCLIWrite(t, ".umlgen.yaml", "language: go\nsource: [.]\n")
	hand := "@startuml\nstart\nstop\n@enduml\n"
	packageCLIWrite(t, "activity-diagram.puml", hand)
	r := packageCLIRun("activity", "--function", "ProcessOrder")
	if r.code != exitOutput || r.err == nil || !strings.Contains(r.err.Error(), "activity-diagram.puml already exists and was not generated by umlgen") || packageCLIRead(t, "activity-diagram.puml") != hand {
		t.Fatalf("refusal was hidden by partial analysis: %+v", r)
	}
	if err := os.Remove("activity-diagram.puml"); err != nil {
		t.Fatal(err)
	}
	if r := packageCLIRun("activity", "--function", "ProcessOrder"); r.code != exitParse {
		t.Fatalf("analysis was not partial: %+v", r)
	}
}

func TestCommandLinePathsReplaceDiscoveredConfigurationPaths(t *testing.T) {
	parent := trustTree(t)
	outside := filepath.Join(parent, "outside")
	t.Chdir(filepath.Join(parent, "repo"))
	packageCLIWrite(t, ".umlgen.yaml", "source: [../outside/src]\noutput:\n  file: ../outside/config.puml\ndiagrams:\n  state:\n    state_config: ../outside/machine.yaml\n  deployment:\n    manifest: ../outside/compose.yaml\n")

	// Each command still refuses the settings it was not given on the command line.
	for _, args := range [][]string{
		{"class", "src"},
		{"class", "-o", "x.puml"},
		{"state", "src", "-o", "x.puml", "--state-config", "machine.yaml"},
		{"deployment", "-o", "x.puml"},
	} {
		if result := packageCLIRun(args...); result.code != exitArgs {
			t.Fatalf("Run(%q): code=%d err=%v", args, result.code, result.err)
		}
	}
	packageCLIWrite(t, ".umlgen.yaml", "source: [../outside/src]\noutput:\n  file: ../outside/config.puml\n")
	packageCLISuccess(t, "class", "src", "-o", "x.puml")
	packageCLISuccess(t, "class", "../outside/src", "--output", "../outside/cli.puml")
	if diagram := packageCLIRead(t, filepath.Join(outside, "cli.puml")); !strings.Contains(diagram, "User") {
		t.Fatalf("command-line paths were not used:\n%s", diagram)
	}
	packageCLIWrite(t, ".umlgen.yaml", "diagrams:\n  deployment:\n    manifest: ../outside/compose.yaml\n    boundary_config: ../outside/missing.yaml\n")
	result := packageCLIRun("deployment", "--manifest", "../outside/compose.yaml")
	if result.code != exitArgs || !strings.Contains(result.err.Error(), "diagrams.deployment.boundary_config") {
		t.Fatalf("remaining configured path was not refused: code=%d err=%v", result.code, result.err)
	}
	packageCLIWrite(t, ".umlgen.yaml", "diagrams:\n  deployment:\n    manifest: ../outside/missing.yaml\n")
	packageCLISuccess(t, "deployment", "--manifest", "../outside/compose.yaml")
	if _, err := os.Stat(filepath.Join(outside, "config.puml")); !os.IsNotExist(err) {
		t.Fatalf("overridden configured output was written: %v", err)
	}
}

func TestNamedConfigurationKeepsPathsOutsideRepository(t *testing.T) {
	parent := trustTree(t)
	outside := filepath.Join(parent, "outside")
	t.Chdir(filepath.Join(parent, "repo"))
	config := "source: [../outside/src]\noutput:\n  file: ../outside/named.puml\ndiagrams:\n  deployment:\n    manifest: ../outside/compose.yaml\n"
	packageCLIWrite(t, ".umlgen.yaml", config)
	packageCLISuccess(t, "class", "--config", ".umlgen.yaml")
	if diagram := packageCLIRead(t, filepath.Join(outside, "named.puml")); !strings.Contains(diagram, "User") {
		t.Fatalf("named configuration was not applied:\n%s", diagram)
	}
	packageCLISuccess(t, "--config", ".umlgen.yaml", "deployment")

	// A configuration elsewhere resolves against its own directory, as before.
	packageCLIWrite(t, filepath.Join(parent, "shared", "u.yaml"), "source: [../outside/src]\noutput:\n  file: ../outside/shared.puml\n")
	packageCLISuccess(t, "class", "--config", "../shared/u.yaml")
	if diagram := packageCLIRead(t, filepath.Join(outside, "shared.puml")); !strings.Contains(diagram, "User") {
		t.Fatalf("configuration in another directory was not applied:\n%s", diagram)
	}
}

func TestDiscoveredConfigurationInSubdirectoryReachesWholeRepository(t *testing.T) {
	parent := trustTree(t)
	repo := filepath.Join(parent, "repo")
	packageCLIWrite(t, filepath.Join(repo, "service", ".umlgen.yaml"), "source: [../src]\noutput:\n  file: ../docs/x.puml\n")
	t.Chdir(filepath.Join(repo, "service"))
	packageCLISuccess(t, "class")
	if diagram := packageCLIRead(t, filepath.Join(repo, "docs", "x.puml")); !strings.Contains(diagram, "User") {
		t.Fatalf("repository paths above the configuration were not used:\n%s", diagram)
	}
	packageCLIWrite(t, ".umlgen.yaml", "source: [../../outside/src]\n")
	if result := packageCLIRun("class"); result.code != exitArgs || !strings.Contains(result.err.Error(), "source in .umlgen.yaml") {
		t.Fatalf("path above the repository accepted: code=%d err=%v", result.code, result.err)
	}
}

func TestDiscoveredConfigurationWithoutRepositoryIsConfinedToItsDirectory(t *testing.T) {
	parent := trustTree(t)
	project := filepath.Join(parent, "outside") // no .git entry at or above it
	t.Chdir(project)
	packageCLIWrite(t, ".umlgen.yaml", "source: [src]\noutput:\n  file: docs/x.puml\n")
	packageCLISuccess(t, "class")
	packageCLIRead(t, "docs/x.puml")
	for _, config := range []string{"source: [../repo/src]\n", "source: [src]\noutput:\n  file: ../x.puml\n"} {
		packageCLIWrite(t, ".umlgen.yaml", config)
		if result := packageCLIRun("class"); result.code != exitArgs || !strings.Contains(result.err.Error(), "outside "+project) {
			t.Fatalf("%q: code=%d err=%v", config, result.code, result.err)
		}
	}
	if _, err := os.Stat(filepath.Join(parent, "x.puml")); !os.IsNotExist(err) {
		t.Fatalf("output above the configuration directory was written: %v", err)
	}
}

func TestDiscoveredConfigurationFileMustBeSafeToRead(t *testing.T) {
	t.Run("internal link", func(t *testing.T) {
		parent := trustTree(t)
		t.Chdir(filepath.Join(parent, "repo"))
		packageCLIWrite(t, "settings/project.yaml", "source: [src]\noutput:\n  file: docs/internal.puml\n")
		trustSymlink(t, filepath.Join("settings", "project.yaml"), config.DefaultFile)
		packageCLISuccess(t, "class")
		packageCLIRead(t, "docs/internal.puml")
	})
	t.Run("external link", func(t *testing.T) {
		parent := trustTree(t)
		t.Chdir(filepath.Join(parent, "repo"))
		external := filepath.Join(parent, "outside", "project.yaml")
		packageCLIWrite(t, external, "source: [\n")
		trustSymlink(t, external, config.DefaultFile)
		if result := packageCLIRun("class"); result.code != exitArgs || result.err == nil || !strings.Contains(result.err.Error(), "points outside") {
			t.Fatalf("class: code=%d err=%v", result.code, result.err)
		}
		req, _, err := parseWatchRequest([]string{"class"}, commonOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := resolveWatchPlan(req); err == nil || !strings.Contains(err.Error(), "points outside") {
			t.Fatalf("watch: err=%v", err)
		}
		packageCLIWrite(t, external, "source: [src]\noutput:\n  file: docs/external.puml\n")
		packageCLISuccess(t, "class", "--config", config.DefaultFile)
		packageCLIRead(t, "docs/external.puml")
	})
}

func TestDiscoveredPathsUseResolvedParentTraversal(t *testing.T) {
	parent := trustTree(t)
	t.Chdir(filepath.Join(parent, "repo"))
	packageCLIWrite(t, "safe/input.go", "package input\ntype Physical struct{}\n")
	packageCLIWrite(t, "input.go", "package input\ntype Lexical struct{}\n")
	if err := os.Mkdir("safe/nested", 0o755); err != nil {
		t.Fatal(err)
	}
	trustSymlink(t, filepath.Join("safe", "nested"), "anchor")
	packageCLIWrite(t, config.DefaultFile, "language: go\nsource: [anchor/../input.go]\noutput:\n  file: anchor/../docs/x.puml\n")
	packageCLISuccess(t, "class")
	if diagram := packageCLIRead(t, "safe/docs/x.puml"); !strings.Contains(diagram, "Physical") || strings.Contains(diagram, "Lexical") {
		t.Fatalf("diagram did not use the checked source:\n%s", diagram)
	}
	if _, err := os.Lstat("docs/x.puml"); !os.IsNotExist(err) {
		t.Fatalf("output at the lexical path: %v", err)
	}
}

func TestRepositoryRoot(t *testing.T) {
	parent := trustTree(t)
	repo := filepath.Join(parent, "repo")
	nested := filepath.Join(repo, "vendor", "module")
	packageCLIWrite(t, filepath.Join(nested, ".git"), "gitdir: ../../.git/modules/module\n")
	if err := os.MkdirAll(filepath.Join(nested, "pkg"), 0o755); err != nil {
		t.Fatal(err)
	}
	for dir, want := range map[string]string{
		repo:                                  repo,
		filepath.Join(repo, "src"):            repo,
		filepath.Join(repo, "missing", "dir"): repo,
		nested:                                nested,
		filepath.Join(nested, "pkg"):          nested,
		filepath.Join(parent, "outside"):      filepath.Join(parent, "outside"),
	} {
		if got, err := config.RepositoryRoot(dir); err != nil || got != want {
			t.Errorf("RepositoryRoot(%q) = %q, %v; want %q", dir, got, err, want)
		}
	}
}

func TestDiscoveredConfigurationDoesNotSelectRenderingServer(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		_, _ = io.WriteString(w, trustSVG)
	}))
	defer server.Close()
	t.Setenv("PATH", "")
	t.Setenv("PLANTUML_JAR", "")
	serverConfig := "renderer:\n  type: server\n  server_url: " + server.URL + "\n"
	for _, tt := range []struct {
		name, config string
		args         []string
		sent         bool
	}{
		{name: "configured format", config: serverConfig + "output:\n  format: svg\n", args: []string{"class", "src"}},
		{name: "format flag", config: serverConfig, args: []string{"class", "src", "-f", "svg"}},
		{name: "package command", config: serverConfig, args: []string{"package", "src", "--format", "svg"}},
		{name: "deployment command", config: serverConfig, args: []string{"deployment", "--manifest", "compose.yaml", "--format", "svg"}},
		{name: "renderer flag", config: serverConfig, args: []string{"class", "src", "-f", "svg", "--renderer", "server"}, sent: true},
		{name: "renderer flag with configured address only", config: "renderer:\n  server_url: " + server.URL + "\n", args: []string{"class", "src", "-f", "svg", "--renderer", "server"}, sent: true},
		{name: "server address flag alone", config: serverConfig, args: []string{"class", "src", "-f", "svg", "--server-url", server.URL + "/"}},
		{name: "no image requested", config: serverConfig, args: []string{"class", "src"}},
		{name: "named configuration", config: serverConfig, args: []string{"class", "src", "-f", "svg", "--config", ".umlgen.yaml"}, sent: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			parent := trustTree(t)
			t.Chdir(filepath.Join(parent, "repo"))
			packageCLIWrite(t, ".umlgen.yaml", tt.config)
			requests.Store(0)
			result := packageCLIRun(tt.args...)
			if tt.sent {
				if result.code != exitOK || result.err != nil || requests.Load() != 1 {
					t.Fatalf("code=%d err=%v requests=%d stderr=%s", result.code, result.err, requests.Load(), result.stderr)
				}
				if !strings.Contains(result.stdout, "Note: the PlantUML server "+server.URL+" receives") {
					t.Fatalf("destination was not announced:\n%s", result.stdout)
				}
				return
			}
			if result.code != exitArgs || result.err == nil || requests.Load() != 0 {
				t.Fatalf("code=%d err=%v requests=%d", result.code, result.err, requests.Load())
			}
			for _, want := range []string{"renderer.type: server in .umlgen.yaml", "--renderer server", "--config .umlgen.yaml"} {
				if !strings.Contains(result.err.Error(), want) {
					t.Errorf("error %q does not mention %q", result.err, want)
				}
			}
			if strings.Contains(result.err.Error(), server.URL) {
				t.Errorf("error repeats the configured address: %v", result.err)
			}
		})
	}
}

func TestDefaultOutputDoesNotLeaveRepositoryThroughLink(t *testing.T) {
	for _, tt := range []struct {
		name, link, target string
		args               []string
		existing           bool
	}{
		{name: "class", link: "class-diagram.puml", target: "../outside/x.puml", args: []string{"class", "src"}},
		{name: "class over existing file", link: "class-diagram.puml", target: "../outside/x.puml", args: []string{"class", "src"}, existing: true},
		{name: "class image", link: "class-diagram.svg", target: "../outside/x.svg", args: []string{"class", "src", "-f", "svg"}},
		{name: "class image over existing file", link: "class-diagram.png", target: "../outside/x.png", args: []string{"class", "src", "-f", "png"}, existing: true},
		{name: "package", link: "package-diagram.puml", target: "../outside/x.puml", args: []string{"package", "src"}},
		{name: "deployment", link: "deployment-diagram.puml", target: "../outside/x.puml", args: []string{"deployment", "--manifest", "compose.yaml"}},
		{name: "chained link", link: "class-diagram.puml", target: "hop", args: []string{"class", "src"}},
		{name: "discovered configuration without output", link: "class-diagram.puml", target: "../outside/x.puml", args: []string{"class"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			parent := trustTree(t)
			outside := filepath.Join(parent, "outside")
			t.Chdir(filepath.Join(parent, "repo"))
			t.Setenv("PATH", "")
			t.Setenv("PLANTUML_JAR", "")
			if tt.target == "hop" {
				trustSymlink(t, "../outside/x.puml", "hop")
			}
			trustSymlink(t, tt.target, tt.link)
			if tt.existing {
				packageCLIWrite(t, filepath.Join(outside, filepath.Base(tt.target)), "unrelated file")
			}
			if strings.HasPrefix(tt.name, "discovered") {
				packageCLIWrite(t, ".umlgen.yaml", "source: [src]\n")
			}
			before := trustFiles(t, outside)
			result := packageCLIRun(tt.args...)
			if result.code != exitArgs || result.err == nil || !strings.Contains(result.err.Error(), "default output") || !strings.Contains(result.err.Error(), "--output") {
				t.Fatalf("code=%d err=%v\nstdout=%s\nstderr=%s", result.code, result.err, result.stdout, result.stderr)
			}
			if after := trustFiles(t, outside); after != before {
				t.Fatalf("files outside the repository changed:\nbefore:\n%s\nafter:\n%s", before, after)
			}
			if info, err := os.Lstat(tt.link); err != nil || info.Mode()&os.ModeSymlink == 0 {
				t.Fatalf("refused link was replaced: %v %v", info, err)
			}
			if strings.HasSuffix(tt.name, "image") {
				if _, err := os.Lstat("class-diagram.puml"); !os.IsNotExist(err) {
					t.Fatalf("diagram was written although its image was refused: %v", err)
				}
			}
		})
	}
}

func TestOutputLinksChosenByUserOrInsideRepositoryAreFollowed(t *testing.T) {
	parent := trustTree(t)
	outside := filepath.Join(parent, "outside")
	t.Chdir(filepath.Join(parent, "repo"))

	// Named on the command line: written through the link, as before.
	trustSymlink(t, "../outside/x.puml", "class-diagram.puml")
	packageCLISuccess(t, "class", "src", "-o", "class-diagram.puml")
	if diagram := packageCLIRead(t, filepath.Join(outside, "x.puml")); !strings.Contains(diagram, "User") {
		t.Fatalf("--output did not write through the link:\n%s", diagram)
	}
	// Named by a configuration the user selected.
	trustSymlink(t, "../outside/named.puml", "named.puml")
	packageCLIWrite(t, "settings.yaml", "source: [src]\noutput:\n  file: named.puml\n")
	packageCLISuccess(t, "class", "--config", "settings.yaml")
	packageCLIRead(t, filepath.Join(outside, "named.puml"))
	// A default name linked to another place inside the repository.
	if err := os.Mkdir("docs", 0o755); err != nil {
		t.Fatal(err)
	}
	trustSymlink(t, "docs/packages.puml", "package-diagram.puml")
	packageCLISuccess(t, "package", "src")
	packageCLIRead(t, "docs/packages.puml")
	if info, err := os.Lstat("package-diagram.puml"); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("internal link was replaced instead of followed: %v %v", info, err)
	}
	// So is an output.file link of a discovered configuration.
	trustSymlink(t, "docs/configured.puml", "configured.puml")
	packageCLIWrite(t, ".umlgen.yaml", "source: [src]\noutput:\n  file: configured.puml\n")
	packageCLISuccess(t, "class")
	packageCLIRead(t, "docs/configured.puml")
}

func TestWatchPlanAppliesDiscoveredConfigurationRules(t *testing.T) {
	parent := trustTree(t)
	t.Chdir(filepath.Join(parent, "repo"))
	for config, want := range map[string]string{
		"source: [src]\noutput:\n  file: ../outside/x.puml\n": "output.file in .umlgen.yaml",
		"source: [../outside/src]\n":                          "source in .umlgen.yaml",
		"source: [src]\noutput:\n  format: svg\nrenderer:\n  type: server\n  server_url: https://example.invalid\n": "renderer.type: server",
	} {
		packageCLIWrite(t, ".umlgen.yaml", config)
		req, _, err := parseWatchRequest([]string{"class"}, commonOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := resolveWatchPlan(req); err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("%q: plan error = %v, want %q", config, err, want)
		}
	}
	packageCLIWrite(t, ".umlgen.yaml", "source: [src]\noutput:\n  file: docs/x.puml\n")
	req, _, err := parseWatchRequest([]string{"class"}, commonOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if plan, err := resolveWatchPlan(req); err != nil || plan.output != filepath.Join("docs", "x.puml") {
		t.Fatalf("plan inside the repository: output=%q err=%v", plan.output, err)
	}
}
