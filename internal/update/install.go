package update

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

const maxBinary = 128 << 20

// Release archives contain exactly one regular executable. Never use paths
// or permissions supplied by the archive to create files.
func extract(file io.ReaderAt, size int64, member, path string, mode os.FileMode) error {
	out, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	err = unpack(file, size, member, out)
	if err == nil {
		err = out.Chmod(mode)
	}
	if closeErr := out.Close(); err == nil {
		err = closeErr
	}
	return err
}

func unpack(file io.ReaderAt, size int64, member string, out io.Writer) error {
	invalid := fmt.Errorf("release archive must contain only the regular executable %s", member)
	if strings.HasSuffix(member, ".exe") {
		z, err := zip.NewReader(file, size)
		if err != nil {
			return err
		}
		if len(z.File) != 1 || z.File[0].Name != member || !z.File[0].Mode().IsRegular() {
			return invalid
		}
		r, err := z.File[0].Open()
		if err != nil {
			return err
		}
		defer r.Close()
		return copyBinary(out, r)
	}
	gz, err := gzip.NewReader(io.NewSectionReader(file, 0, size))
	if err != nil {
		return err
	}
	defer gz.Close()
	// Allow space for tar headers and padding, including PAX records.
	limited := &io.LimitedReader{R: gz, N: maxBinary + (1 << 20)}
	tr := tar.NewReader(limited)
	h, err := tr.Next()
	if err != nil || h.Name != member || h.Typeflag != tar.TypeReg {
		return invalid
	}
	if err := copyBinary(out, tr); err != nil {
		return err
	}
	if _, err := tr.Next(); err != io.EOF {
		return invalid
	}
	// tar can reach its end marker before gzip checks its trailer.
	if _, err := io.Copy(io.Discard, limited); err != nil {
		return err
	}
	if limited.N == 0 {
		return invalid
	}
	return nil
}

func copyBinary(out io.Writer, src io.Reader) error {
	n, err := io.Copy(out, io.LimitReader(src, maxBinary+1))
	if err != nil {
		return err
	}
	if n == 0 || n > maxBinary {
		return errors.New("expected a nonempty executable of at most 128 MiB")
	}
	return nil
}

func install(binary, target string, old os.FileInfo, version string, stderr io.Writer) error {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, binary, "version")
	cmd.Dir = filepath.Dir(binary)
	output, err := cmd.Output()
	if err != nil {
		return fmt.Errorf("checking downloaded umlgen version: %w", err)
	}
	if strings.TrimSpace(string(output)) != "umlgen version "+version {
		return fmt.Errorf("downloaded executable does not report version %s", version)
	}
	info, err := os.Lstat(target)
	if err != nil || !os.SameFile(old, info) {
		return errors.New("umlgen executable changed during update")
	}
	if runtime.GOOS != "windows" {
		return os.Rename(binary, target)
	}
	// Windows permits renaming the running executable but not overwriting it.
	backup := filepath.Join(filepath.Dir(binary), "previous.exe")
	if err := os.Rename(target, backup); err != nil {
		return err
	}
	if err := os.Rename(binary, target); err != nil {
		if restore := os.Rename(backup, target); restore != nil {
			return fmt.Errorf("install failed: %w; restore %s manually: %w", err, backup, restore)
		}
		return err
	}
	if err := os.Remove(backup); err != nil {
		fmt.Fprintf(stderr, "Remove the previous executable after umlgen exits: %q\n", backup)
	}
	return nil
}
