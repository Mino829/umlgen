package config

import (
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/Mino829/umlgen/internal/fsidentity"
)

const maxImplicitConfigBytes = 16 << 20

// ReadImplicit reads an automatically discovered configuration, returning nil
// data if it is absent. Relative settings are still based on the discovery
// path, even when the file itself is a symlink into the same repository.
func ReadImplicit(path string) (data []byte, root string, err error) {
	absolute, err := fsidentity.Absolute(path)
	if err != nil {
		return nil, "", err
	}
	if _, err := os.Lstat(absolute); err != nil {
		if os.IsNotExist(err) {
			return nil, "", nil
		}
		return nil, "", err
	}
	root, err = RepositoryRoot(filepath.Dir(absolute))
	if err != nil {
		return nil, "", err
	}
	physical, err := filepath.EvalSymlinks(absolute)
	if err != nil {
		return nil, "", err
	}
	relative, inside := fsidentity.Within(root, physical, false)
	if !inside {
		return nil, "", fmt.Errorf("points outside %s; pass --config %s to trust the file", root, path)
	}
	boundary, err := os.OpenRoot(root)
	if err != nil {
		return nil, "", err
	}
	defer boundary.Close()
	info, err := boundary.Stat(relative)
	if err != nil {
		return nil, "", err
	}
	if err := checkImplicitConfigFile(info); err != nil {
		return nil, "", err
	}
	file, err := openImplicitConfig(boundary, relative)
	if err != nil {
		return nil, "", err
	}
	defer file.Close()
	info, err = file.Stat()
	if err != nil {
		return nil, "", err
	}
	if err := checkImplicitConfigFile(info); err != nil {
		return nil, "", err
	}
	data, err = io.ReadAll(io.LimitReader(file, maxImplicitConfigBytes+1))
	if len(data) > maxImplicitConfigBytes {
		return nil, "", fmt.Errorf("exceeds the %d MiB limit for automatically loaded configurations", maxImplicitConfigBytes>>20)
	}
	return data, root, err
}

func checkImplicitConfigFile(info os.FileInfo) error {
	if !info.Mode().IsRegular() {
		return fmt.Errorf("automatically loaded configuration must be a regular file")
	}
	if info.Size() > maxImplicitConfigBytes {
		return fmt.Errorf("exceeds the %d MiB limit for automatically loaded configurations", maxImplicitConfigBytes>>20)
	}
	return nil
}

// RepositoryRoot returns the physical work tree containing dir, or dir itself
// outside one. It looks for Git's work tree marker without reading its config.
func RepositoryRoot(dir string) (string, error) {
	dir, err := fsidentity.Resolve(dir)
	if err != nil {
		return "", err
	}
	for current := dir; ; {
		if _, err := os.Lstat(filepath.Join(current, ".git")); err == nil {
			return current, nil
		}
		parent := filepath.Dir(current)
		if parent == current {
			return dir, nil
		}
		current = parent
	}
}
