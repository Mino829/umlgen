package config

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestLoadMarksOnlyDiscoveredConfigurationImplicit(t *testing.T) {
	t.Chdir(t.TempDir())
	if cfg, loaded, err := Load("", false); err != nil || loaded != "" || cfg.Implicit {
		t.Fatalf("without a file: loaded=%q implicit=%t err=%v", loaded, cfg.Implicit, err)
	}
	if err := os.WriteFile(DefaultFile, []byte("language: go\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if cfg, loaded, err := Load("", false); err != nil || loaded != DefaultFile || !cfg.Implicit {
		t.Fatalf("discovered file: loaded=%q implicit=%t err=%v", loaded, cfg.Implicit, err)
	}
	if cfg, loaded, err := Load(DefaultFile, true); err != nil || loaded != DefaultFile || cfg.Implicit {
		t.Fatalf("named file: loaded=%q implicit=%t err=%v", loaded, cfg.Implicit, err)
	}
}

func TestDiscoveredConfigurationReadIsBounded(t *testing.T) {
	t.Run("nonregular", func(t *testing.T) {
		t.Chdir(t.TempDir())
		if err := os.Mkdir(DefaultFile, 0o755); err != nil {
			t.Fatal(err)
		}
		if _, _, err := Load("", false); err == nil || !strings.Contains(err.Error(), "must be a regular file") {
			t.Fatalf("directory configuration: %v", err)
		}
	})
	t.Run("oversized", func(t *testing.T) {
		t.Chdir(t.TempDir())
		if err := os.WriteFile(DefaultFile, nil, 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Truncate(DefaultFile, maxImplicitConfigBytes+1); err != nil {
			t.Fatal(err)
		}
		if _, _, err := Load("", false); err == nil || !strings.Contains(err.Error(), "16 MiB limit") {
			t.Fatalf("oversized configuration: %v", err)
		}
	})
}

func TestInputPathsListsEveryConfiguredInput(t *testing.T) {
	cfg, loaded := loadConfigYAML(t, `source: [src, lib]
output:
  file: out.puml
diagrams:
  state:
    state_config: machine.yaml
  component:
    boundary_config: component.yaml
  deployment:
    manifest: compose.yaml
    boundary_config: boundary.yaml
    mapping_config: mapping.yaml
`)
	ResolvePaths(&cfg, loaded)
	dir := filepath.Dir(loaded)
	type inputPath struct{ key, path string }
	list := func(cfg *Config) []inputPath {
		var paths []inputPath
		for key, path := range cfg.InputPaths {
			paths = append(paths, inputPath{key, *path})
		}
		return paths
	}
	want := []inputPath{
		{KeySource, filepath.Join(dir, "src")},
		{KeySource, filepath.Join(dir, "lib")},
		{KeyStateConfig, filepath.Join(dir, "machine.yaml")},
		{KeyComponentBoundary, filepath.Join(dir, "component.yaml")},
		{KeyDeploymentManifest, filepath.Join(dir, "compose.yaml")},
		{KeyDeploymentBoundary, filepath.Join(dir, "boundary.yaml")},
		{KeyDeploymentMapping, filepath.Join(dir, "mapping.yaml")},
	}
	if got := list(&cfg); !reflect.DeepEqual(got, want) {
		t.Fatalf("InputPaths() = %v, want %v", got, want)
	}
	// Unset inputs are not reported, and an empty source entry still names
	// the configuration's directory.
	cfg, loaded = loadConfigYAML(t, "source: ['']\n")
	ResolvePaths(&cfg, loaded)
	if got, want := list(&cfg), []inputPath{{KeySource, filepath.Dir(loaded)}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("InputPaths() = %v, want %v", got, want)
	}
}
