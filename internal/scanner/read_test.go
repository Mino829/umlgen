package scanner

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestReadSourceAcceptsRegularFilesUpToTheLimit(t *testing.T) {
	directory := t.TempDir()
	path := filepath.Join(directory, "A.java")
	if err := os.WriteFile(path, []byte("class A {}"), 0o644); err != nil {
		t.Fatal(err)
	}
	if content, err := ReadSource(path); err != nil || string(content) != "class A {}" {
		t.Fatalf("ReadSource = %q, %v", content, err)
	}
	if !IsRegularFile(path) || IsRegularFile(directory) || IsRegularFile(filepath.Join(directory, "missing")) {
		t.Fatal("IsRegularFile must accept only an existing regular file")
	}
	atLimit := filepath.Join(directory, "limit.json")
	if err := os.WriteFile(atLimit, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(atLimit, MaxConfigBytes); err != nil {
		t.Fatal(err)
	}
	if content, err := ReadConfig(atLimit); err != nil || len(content) != MaxConfigBytes {
		t.Fatalf("ReadConfig at the limit = %d bytes, %v", len(content), err)
	}
}

func TestReadSourceRejectsOversizedFiles(t *testing.T) {
	for name, test := range map[string]struct {
		read  func(string) ([]byte, error)
		limit int64
	}{
		"source": {ReadSource, MaxSourceBytes},
		"config": {ReadConfig, MaxConfigBytes},
	} {
		path := filepath.Join(t.TempDir(), name)
		if err := os.WriteFile(path, nil, 0o644); err != nil {
			t.Fatal(err)
		}
		// A sparse file has the size without the disk usage.
		if err := os.Truncate(path, test.limit+1); err != nil {
			t.Fatal(err)
		}
		if content, err := test.read(path); !errors.Is(err, ErrTooLarge) || content != nil {
			t.Errorf("%s: read %d bytes, err = %v; want ErrTooLarge", name, len(content), err)
		}
	}
	if _, err := ReadSource(filepath.Join(t.TempDir(), "missing.java")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("missing file: err = %v", err)
	}
}

func TestReadSourceRejectsLinksAndSpecialFiles(t *testing.T) {
	directory := t.TempDir()
	regular := filepath.Join(directory, "Real.java")
	if err := os.WriteFile(regular, []byte("class Real {}"), 0o644); err != nil {
		t.Fatal(err)
	}
	targets := map[string]string{"file link": regular, "directory link": directory}
	if runtime.GOOS != "windows" {
		targets["endless device link"] = "/dev/zero"
	}
	for name, target := range targets {
		link := filepath.Join(directory, "Link"+filepath.Base(target)+".java")
		if err := os.Symlink(target, link); err != nil {
			t.Skipf("symbolic links are unavailable: %v", err)
		}
		for _, read := range []func(string) ([]byte, error){ReadSource, ReadConfig} {
			if content, err := read(link); !errors.Is(err, ErrNotRegular) || content != nil {
				t.Errorf("%s: read %d bytes, err = %v; want ErrNotRegular", name, len(content), err)
			}
		}
		if IsRegularFile(link) {
			t.Errorf("%s reported as a regular file", name)
		}
	}
	if _, err := ReadSource(directory); !errors.Is(err, ErrNotRegular) {
		t.Errorf("directory: err = %v", err)
	}
}
