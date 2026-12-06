package cli

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Mino829/umlgen/internal/config"
	"github.com/Mino829/umlgen/internal/fsidentity"
)

// loadConfig loads the shared configuration for a command, applies the
// command's default output name and resolves configured paths.
//
// The user chooses a path by naming it, or the --config file that sets it, on
// the command line. Everything else is confined to the Git work tree holding
// the configuration (its directory outside Git): the input paths of a
// configuration found as ./.umlgen.yaml are checked here, and the output is
// checked by applyDiagramFlags once --output is known. supplied lists the
// input keys this invocation takes from the command line instead of the file.
func loadConfig(configPath, defaultOutput string, supplied ...string) (config.Config, string, error) {
	cfg, loaded, err := config.Load(configPath, configPath != "")
	if err != nil {
		return cfg, loaded, err
	}
	if !cfg.Output.FileSet && defaultOutput != "" {
		cfg.Output.File = defaultOutput
	}
	config.ResolvePaths(&cfg, loaded)
	if !cfg.Implicit {
		if !cfg.Output.FileSet && defaultOutput != "" {
			cfg.Output.Within, err = config.RepositoryRoot(filepath.Dir(loaded))
		}
		return cfg, loaded, err
	}
	for key, path := range cfg.InputPaths {
		if slices.Contains(supplied, key) {
			continue
		}
		physical, err := outputTarget(*path)
		if err != nil {
			return cfg, loaded, fmt.Errorf("%s in %s: %w; %s", key, loaded, err, untrustedConfigHint)
		}
		if _, inside := fsidentity.Within(cfg.Output.Within, physical, false); !inside {
			return cfg, loaded, fmt.Errorf("%s in %s points outside %s: %s; %s", key, loaded, cfg.Output.Within, physical, untrustedConfigHint)
		}
		// Some consumers clean paths before opening them. If that would
		// change this path's identity, use the checked physical spelling.
		if clean := filepath.Clean(*path); clean != *path {
			cleanPhysical, err := outputTarget(clean)
			if err != nil || cleanPhysical != physical {
				*path = physical
			} else {
				*path = clean
			}
		}
	}
	return cfg, loaded, nil
}

const untrustedConfigHint = "a configuration found automatically may only use paths inside its repository, so pass the path on the command line or trust the file with --config " + config.DefaultFile

// suppliedPaths returns the configuration input keys that the command line
// supplies: positional targets replace source, and each flag/key pair names a
// path flag of the command with the setting it overrides.
func suppliedPaths(set map[string]bool, targets bool, flagKeys ...string) []string {
	var keys []string
	if targets {
		keys = append(keys, config.KeySource)
	}
	for i := 0; i+1 < len(flagKeys); i += 2 {
		if set[flagKeys[i]] {
			keys = append(keys, flagKeys[i+1])
		}
	}
	return keys
}

// confineOutput rejects an output the user did not name when writing the
// diagram, or the image rendered beside it, would leave cfg.Output.Within,
// including through a symbolic link at the output path itself.
//
// Inside it, such an output may not enter Git's own directory, and a file it
// writes must resolve to a diagram or image name (.puml, .svg, .png), so it
// cannot replace sources or configuration, directly or through a link.
func confineOutput(cfg *config.Config) error {
	path := diagramOutputPath(cfg.Output.File)
	if cfg.Implicit && cfg.Output.FileSet && cfg.Output.File != path {
		if err := confineOutputPath(cfg, cfg.Output.File, false); err != nil {
			return err
		}
	}
	if err := confineOutputPath(cfg, path, true); err != nil {
		return err
	}
	if cfg.Output.Format == "svg" || cfg.Output.Format == "png" {
		return confineOutputPath(cfg, watchImagePath(path, cfg.Output.Format), true)
	}
	return nil
}

// confineOutputPath checks one output path; written is true for a path the
// command writes, which must then resolve to a diagram or image name.
func confineOutputPath(cfg *config.Config, path string, written bool) error {
	physical, err := outputTarget(path)
	if err != nil {
		if cfg.Implicit && cfg.Output.FileSet {
			return fmt.Errorf("output.file in %s: %w; %s", config.DefaultFile, err, untrustedConfigHint)
		}
		return fmt.Errorf("output %s: %w", path, err)
	}
	relative, inside := fsidentity.Within(cfg.Output.Within, physical, false)
	if !inside {
		if cfg.Implicit && cfg.Output.FileSet {
			return fmt.Errorf("output.file in %s points outside %s: %s resolves to %s; %s", config.DefaultFile, cfg.Output.Within, path, physical, untrustedConfigHint)
		}
		return fmt.Errorf("default output %s resolves outside %s: %s; pass --output to write there", path, cfg.Output.Within, physical)
	}
	problem := ""
	if inGitDirectory(relative) {
		problem = "lies in Git's own directory"
	} else if written && !diagramFileName(physical) {
		problem = "is not a .puml, .svg or .png file"
	}
	if problem == "" {
		return nil
	}
	if cfg.Implicit && cfg.Output.FileSet {
		return fmt.Errorf("output.file in %s: %s resolves to %s, which %s; %s", config.DefaultFile, path, physical, problem, untrustedConfigHint)
	}
	return fmt.Errorf("default output %s resolves to %s, which %s; pass --output to write there", path, physical, problem)
}

func inGitDirectory(relative string) bool {
	for part := range strings.SplitSeq(relative, string(filepath.Separator)) {
		if strings.EqualFold(part, ".git") {
			return true
		}
	}
	return false
}

func diagramFileName(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".puml", ".svg", ".png":
		return true
	}
	return false
}
