package scanner

import (
	"errors"
	"fmt"
	"io"
	"os"
	"unicode/utf8"
)

const (
	// MaxSourceBytes is the largest source file that is read and parsed.
	MaxSourceBytes = 16 << 20
	// MaxConfigBytes is the largest project marker or configuration file
	// (tsconfig.json, package.json, go.mod) that is read.
	MaxConfigBytes = 1 << 20
	// MaxManifestBytes is the largest deployment manifest, component mapping
	// or boundary definition that is read.
	MaxManifestBytes = 8 << 20
)

var (
	// ErrNotRegular reports a symbolic link, directory, device or other
	// special file where a regular file is required.
	ErrNotRegular = errors.New("skipped: not a regular file (symbolic links and special files are not read)")
	// ErrTooLarge reports a file above the size limit of its kind.
	ErrTooLarge = errors.New("skipped: file is too large")
	// ErrInvalidSourceEncoding reports source bytes that are not valid UTF-8.
	ErrInvalidSourceEncoding = errors.New("invalid UTF-8 source encoding; convert the source file to UTF-8 and try again")
)

// ValidateSourceEncoding checks source content from any input, including Git blobs.
func ValidateSourceEncoding(content []byte) error {
	if !utf8.Valid(content) {
		return ErrInvalidSourceEncoding
	}
	return nil
}

// ReadSource reads a regular UTF-8 source file of at most MaxSourceBytes.
func ReadSource(path string) ([]byte, error) {
	content, err := ReadRegular(path, MaxSourceBytes)
	if err != nil {
		return nil, err
	}
	if err := ValidateSourceEncoding(content); err != nil {
		return nil, err
	}
	return content, nil
}

// ReadConfig reads a regular project marker or configuration file of at most
// MaxConfigBytes, leaving decoding to its format-specific reader.
func ReadConfig(path string) ([]byte, error) {
	return ReadRegular(path, MaxConfigBytes)
}

// ReadManifest reads a manifest or definition file the user named. A symbolic
// link the user chose is followed, but the file it reaches must be regular
// (never a device or pipe) and of at most MaxManifestBytes. Its YAML is
// rejected with ErrYAMLStructure before decoding when it could exceed
// MaxManifestNodes or MaxManifestDepth, so a decoder never allocates nodes
// beyond those budgets. It also returns the number of YAML documents in the
// content, never fewer than a decoder reads, so a loader can reject excess
// documents before decoding them.
func ReadManifest(path string) (content []byte, documents int, err error) {
	content, err = readFile(path, MaxManifestBytes, os.Stat)
	if err != nil {
		return nil, 0, err
	}
	if documents, err = checkYAMLStructure(content); err != nil {
		return nil, 0, err
	}
	return content, documents, nil
}

// IsRegularFile reports whether path itself, not a link target, is a regular
// file.
func IsRegularFile(path string) bool {
	info, err := os.Lstat(path)
	return err == nil && info.Mode().IsRegular()
}

// ReadRegular reads bounded bytes without applying an encoding or format.
// The path itself must be a regular file, not a symbolic link.
func ReadRegular(path string, limit int64) ([]byte, error) {
	return readFile(path, limit, os.Lstat)
}

func readFile(path string, limit int64, stat func(string) (os.FileInfo, error)) ([]byte, error) {
	info, err := stat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, ErrNotRegular
	}
	tooLarge := fmt.Errorf("%w (limit %d MiB)", ErrTooLarge, limit>>20)
	if info.Size() > limit {
		return nil, tooLarge
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	// The opened file must be the inspected one, so a path replaced after the
	// check is not followed; the limited read bounds a file that grows.
	if opened, err := file.Stat(); err != nil {
		return nil, err
	} else if !os.SameFile(info, opened) {
		return nil, ErrNotRegular
	}
	content, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(content)) > limit {
		return nil, tooLarge
	}
	return content, nil
}
