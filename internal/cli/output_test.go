package cli

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func TestValidateOutputPath(t *testing.T) {
	root := t.TempDir()
	diagrams := filepath.Join(root, "diagrams")
	if err := os.Mkdir(diagrams, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(root, "image.puml"), 0o755); err != nil {
		t.Fatal(err)
	}
	sep := string(filepath.Separator)
	for _, test := range []struct {
		output, want string
	}{
		{"", "must not be empty"},
		{filepath.Join(root, "out") + sep, "not a directory"},
		{"out/", "not a directory"},
		{".", "not a directory"},
		{root + sep + "missing" + sep + "..", "not a directory"},
		{diagrams, "existing directory"},
		{filepath.Join(root, "image.svg"), "existing directory"},
		{filepath.Join(root, "diagram.puml"), ""},
		{filepath.Join(root, "missing", "diagram"), ""},
		{filepath.Join(diagrams, "classes.svg"), ""},
	} {
		err := validateOutputPath(test.output)
		if test.want == "" {
			if err != nil {
				t.Errorf("validateOutputPath(%q) = %v", test.output, err)
			}
			continue
		}
		if err == nil || !strings.Contains(err.Error(), test.want) {
			t.Errorf("validateOutputPath(%q) = %v, want error containing %q", test.output, err, test.want)
		}
	}
}

func TestDiagramOutputPath(t *testing.T) {
	for output, want := range map[string]string{
		"diagram":       "diagram.puml",
		"diagram.puml":  "diagram.puml",
		"diagram.svg":   "diagram.puml",
		"diagram.PNG":   "diagram.puml",
		"docs/view.txt": "docs/view.txt",
	} {
		if got := diagramOutputPath(output); got != want {
			t.Errorf("diagramOutputPath(%q) = %q, want %q", output, got, want)
		}
	}
}

func TestWriteDiagramReplacesExistingFileWithoutStagingResidue(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "diagram.puml")
	if err := os.WriteFile(path, []byte("previous diagram that is longer than the new one"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := writeDiagram(path, "@startuml\n@enduml\n"); err != nil {
		t.Fatal(err)
	}
	if got := packageCLIRead(t, path); got != "@startuml\n"+generatedMarker+"\n@enduml\n" {
		t.Fatalf("content = %q", got)
	}
	if info, err := os.Stat(path); err != nil {
		t.Fatal(err)
	} else if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatalf("existing mode changed to %v", info.Mode().Perm())
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "diagram.puml" {
		t.Fatalf("staging residue left: %v", entries)
	}
}

func TestWriteDiagramWritesThroughSymlink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symbolic links require extra privileges on Windows")
	}
	dir := t.TempDir()
	target := filepath.Join(dir, "docs", "diagram.puml")
	packageCLIWrite(t, target, "previous")
	link := filepath.Join(dir, "diagram.puml")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	if err := writeDiagram(link, "updated"); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Lstat(link); err != nil || info.Mode()&fs.ModeSymlink == 0 {
		t.Fatalf("symbolic link replaced: %v %v", info, err)
	}
	if got := packageCLIRead(t, target); got != "updated" {
		t.Fatalf("link target = %q", got)
	}
}

func TestWriteDiagramCreatesDanglingSymlinkTarget(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symbolic links require extra privileges on Windows")
	}
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "docs", "nested"), 0o755); err != nil {
		t.Fatal(err)
	}
	// A relative target names a file beside the link, and a chain of
	// dangling links ends at the file that is finally created.
	link := filepath.Join(dir, "diagram.puml")
	middle := filepath.Join(dir, "docs", "nested", "middle.puml")
	if err := os.Symlink(filepath.Join("docs", "nested", "middle.puml"), link); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join("..", "diagram.puml"), middle); err != nil {
		t.Fatal(err)
	}
	if err := writeDiagram(link, "created"); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{link, middle} {
		if info, err := os.Lstat(path); err != nil || info.Mode()&fs.ModeSymlink == 0 {
			t.Fatalf("symbolic link %s replaced: %v %v", path, info, err)
		}
	}
	if got := packageCLIRead(t, filepath.Join(dir, "docs", "diagram.puml")); got != "created" {
		t.Fatalf("link target = %q", got)
	}
}

func TestWriteDiagramUsesPhysicalDirectory(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("requires symbolic links and POSIX directory permissions enforced for the current user")
	}
	root := t.TempDir()
	lexical := filepath.Join(root, "lexical")
	physical := filepath.Join(root, "physical")
	if err := os.MkdirAll(filepath.Join(physical, "child"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(lexical, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(physical, "child"), filepath.Join(lexical, "link")); err != nil {
		t.Fatal(err)
	}
	// link/.. is physical/, not lexical/: creating directories or staging in
	// the lexically cleaned directory would fail here (and could cross
	// filesystems in general).
	if err := os.Chmod(lexical, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(lexical, 0o755) })
	for _, name := range []string{"diagram.puml", "new/diagram.puml"} {
		if err := writeDiagram(lexical+"/link/../"+name, "content"); err != nil {
			t.Fatal(err)
		}
		want := filepath.Join(physical, filepath.FromSlash(name))
		if got := packageCLIRead(t, want); got != "content" {
			t.Fatalf("physical diagram %s = %q", want, got)
		}
		entries, err := os.ReadDir(filepath.Dir(want))
		if err != nil {
			t.Fatal(err)
		}
		for _, entry := range entries {
			if strings.HasPrefix(entry.Name(), ".umlgen-output-") {
				t.Fatalf("staging residue left: %v", entries)
			}
		}
	}
}

func TestCommandsRefuseReadOnlyDiagram(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root bypasses file permissions")
	}
	for _, command := range []string{"class", "package"} {
		t.Run(command, func(t *testing.T) {
			root := t.TempDir()
			writeJava(t, root, "User.java", "package app; class User {}")
			dir := filepath.Join(root, "docs")
			output := filepath.Join(dir, "diagram.puml")
			packageCLIWrite(t, output, "previous")
			if err := os.Chmod(output, 0o444); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { os.Chmod(output, 0o644) })
			result := packageCLIRun(command, root, "--language", "java", "--output", output)
			// Error text is OS-specific ("permission denied" / "Access is denied").
			if result.code != exitOutput || !errors.Is(result.err, fs.ErrPermission) {
				t.Fatalf("code=%d err=%v, want exit %d permission error", result.code, result.err, exitOutput)
			}
			if got := packageCLIRead(t, output); got != "previous" {
				t.Fatalf("read-only diagram replaced: %q", got)
			}
			if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 {
				t.Fatalf("staging residue left: %v %v", entries, err)
			}
		})
	}
}

func TestWriteDiagramReportsCauseAndKeepsPreviousDiagram(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("requires POSIX directory permissions enforced for the current user")
	}
	dir := filepath.Join(t.TempDir(), "locked")
	path := filepath.Join(dir, "diagram.puml")
	packageCLIWrite(t, path, "previous")
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(dir, 0o755) })
	err := writeDiagram(path, "updated")
	if !errors.Is(err, fs.ErrPermission) || !strings.Contains(err.Error(), path) {
		t.Fatalf("error = %v, want wrapped permission error naming %s", err, path)
	}
	if got := packageCLIRead(t, path); got != "previous" {
		t.Fatalf("failed write changed previous diagram: %q", got)
	}
}

func TestWriteDiagramReportsDirectoryCreationCause(t *testing.T) {
	root := t.TempDir()
	blocked := filepath.Join(root, "blocked")
	packageCLIWrite(t, blocked, "not a directory")
	err := writeDiagram(filepath.Join(blocked, "diagram.puml"), "content")
	var pathErr *fs.PathError
	if !errors.As(err, &pathErr) || !strings.Contains(err.Error(), "failed to create output directory "+blocked) {
		t.Fatalf("error = %v, want wrapped OS error naming %s", err, blocked)
	}
}

func TestCommandsRejectDirectoryLikeOutputs(t *testing.T) {
	sep := string(filepath.Separator)
	for _, command := range []string{"class", "package"} {
		for _, test := range []struct {
			name, output, config, want string
		}{
			{name: "empty flag", output: "", want: "must not be empty"},
			{name: "trailing separator", output: "out" + sep, want: "not a directory"},
			{name: "existing directory", output: "diagrams", want: "existing directory"},
			{name: "empty config", config: "output:\n  file: \"\"\n", want: "must not be empty"},
			{name: "config trailing separator", config: "output:\n  file: out/\n", want: "not a directory"},
		} {
			t.Run(command+"/"+test.name, func(t *testing.T) {
				root := t.TempDir()
				t.Chdir(root)
				writeJava(t, root, "User.java", "package app; class User {}")
				if err := os.Mkdir("diagrams", 0o755); err != nil {
					t.Fatal(err)
				}
				args := []string{command, root, "--language", "java"}
				if test.config != "" {
					args = append(args, "--config", packageCLIConfig(t, root, test.config))
				} else {
					args = append(args, "--output", test.output)
				}
				before := outputTestEntries(t, root)
				result := packageCLIRun(args...)
				if result.code != exitArgs || result.err == nil || !strings.Contains(result.err.Error(), test.want) {
					t.Fatalf("code=%d err=%v, want exit %d containing %q", result.code, result.err, exitArgs, test.want)
				}
				if after := outputTestEntries(t, root); !slices.Equal(before, after) {
					t.Fatalf("rejected output created files: before=%v after=%v", before, after)
				}
			})
		}
	}
}

func TestClassValidatesRendererBeforeWriting(t *testing.T) {
	for _, test := range []struct {
		name string
		args []string
		want string
	}{
		{"unknown renderer", []string{"--renderer", "bogus"}, "unsupported renderer"},
		{"unknown renderer with image", []string{"--renderer", "bogus", "--format", "svg"}, "unsupported renderer"},
		{"server without URL", []string{"--renderer", "server", "--format", "png"}, "server_url"},
	} {
		t.Run(test.name, func(t *testing.T) {
			root := t.TempDir()
			writeJava(t, root, "User.java", "package app; class User {}")
			output := filepath.Join(root, "docs", "class.puml")
			result := packageCLIRun(append([]string{"class", root, "--output", output}, test.args...)...)
			if result.code != exitArgs || result.err == nil || !strings.Contains(result.err.Error(), test.want) {
				t.Fatalf("code=%d err=%v, want exit %d containing %q", result.code, result.err, exitArgs, test.want)
			}
			if _, err := os.Stat(filepath.Dir(output)); !os.IsNotExist(err) {
				t.Fatalf("invalid renderer still wrote output: %v", err)
			}
		})
	}
}

func outputTestEntries(t *testing.T, root string) []string {
	t.Helper()
	var entries []string
	err := filepath.WalkDir(root, func(path string, _ fs.DirEntry, err error) error {
		entries = append(entries, path)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return entries
}
