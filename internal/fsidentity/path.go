// Package fsidentity resolves physical filesystem paths without discarding symlink traversal.
package fsidentity

import (
	"os"
	"path/filepath"
	"strings"
)

// Resolve returns an absolute path with existing symlinks resolved. If a suffix
// does not exist, its existing prefix is resolved before that suffix is cleaned.
// Path casing is preserved; callers needing existing-file identity should also
// use os.SameFile.
func Resolve(path string) (string, error) {
	path, err := Absolute(path)
	if err != nil {
		return "", err
	}
	return resolve(path)
}

// Absolute returns path made absolute without cleaning it: Abs and Join would
// clean link/.. before the link is resolved. Windows rooted (\out) and
// drive-relative (C:out) paths keep their own root instead of being appended
// to the working directory.
func Absolute(path string) (string, error) {
	if filepath.IsAbs(path) {
		return path, nil
	}
	volume := filepath.VolumeName(path)
	rest := path[len(volume):]
	if volume == "" && rest != "" && os.IsPathSeparator(rest[0]) {
		// Rooted on the working directory's volume (only reachable on Windows).
		cwd, err := os.Getwd()
		if err != nil {
			return "", err
		}
		return filepath.VolumeName(cwd) + rest, nil
	}
	// Abs of a bare drive returns that drive's working directory; of "", ours.
	base, err := filepath.Abs(volume)
	if err != nil {
		return "", err
	}
	if rest == "" {
		return base, nil
	}
	if !os.IsPathSeparator(base[len(base)-1]) {
		base += string(os.PathSeparator)
	}
	return base + rest, nil
}

// Within returns path relative to root when path is root or lies below it.
// With foldCase (a case-insensitive filesystem, as Git's core.ignorecase
// records), components may differ in case; the result keeps path's spelling.
// Windows paths always compare case-insensitively, as filepath.Rel does there.
func Within(root, path string, foldCase bool) (string, bool) {
	if relative, ok := within(root, path); ok || !foldCase {
		return relative, ok
	}
	folded, ok := within(strings.ToLower(root), strings.ToLower(path))
	if !ok || folded == "." {
		return folded, ok
	}
	// Rel works on cleaned components, so the folded remainder has as many
	// components as path's own suffix.
	path = filepath.Clean(path)
	start := len(path)
	for range strings.Count(folded, string(filepath.Separator)) + 1 {
		if start = strings.LastIndexByte(path[:start], filepath.Separator); start < 0 {
			return "", false
		}
	}
	return path[start+1:], true
}

func within(root, path string) (string, bool) {
	relative, err := filepath.Rel(root, path)
	return relative, err == nil && relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator))
}

func resolve(path string) (string, error) {
	resolved, err := filepath.EvalSymlinks(path)
	if err == nil {
		return resolved, nil
	}
	if !os.IsNotExist(err) {
		return "", err
	}
	// Both '/' and '\\' are separators on Windows, including trailing ones.
	for len(path) > 0 && os.IsPathSeparator(path[len(path)-1]) {
		path = path[:len(path)-1]
	}
	parent, base := filepath.Split(path)
	if parent == "" || base == "" {
		return "", err
	}
	resolved, err = resolve(parent)
	if err != nil {
		return "", err
	}
	// Windows reports a missing child below a regular file as not-exist,
	// unlike Unix ENOTDIR. A resolved existing prefix must still be a directory
	// before we append a future suffix; otherwise it is not a physical path.
	info, inspectErr := os.Stat(resolved)
	if inspectErr == nil && !info.IsDir() {
		return "", &os.PathError{Op: "resolve", Path: parent, Err: os.ErrInvalid}
	}
	if inspectErr != nil && !os.IsNotExist(inspectErr) {
		return "", inspectErr
	}
	return filepath.Join(resolved, base), nil
}
