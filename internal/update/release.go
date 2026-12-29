package update

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

const latestURL = "https://api.github.com/repos/Mino829/umlgen/releases/latest"

const maxArchive = 64 << 20

type release struct {
	Tag        string `json:"tag_name"`
	Draft      bool   `json:"draft"`
	Prerelease bool   `json:"prerelease"`
	Assets     []struct {
		Name   string `json:"name"`
		Digest string `json:"digest"`
	} `json:"assets"`
}

func get(client *http.Client, url string) (io.ReadCloser, error) {
	resp, err := client.Get(url)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, fmt.Errorf("GET %s: %s", url, resp.Status)
	}
	return resp.Body, nil
}

// An empty target is a read-only check, including for package-managed builds.
func updateRelease(client *http.Client, current, target string, stdout, stderr io.Writer) error {
	body, err := get(client, latestURL)
	if err != nil {
		return err
	}
	var r release
	err = json.NewDecoder(io.LimitReader(body, 1<<20)).Decode(&r)
	body.Close()
	if err != nil {
		return fmt.Errorf("reading latest GitHub release: %w", err)
	}
	if r.Draft || r.Prerelease {
		return errors.New("expected a published stable release")
	}
	newer, err := newerStable(current, r.Tag)
	if err != nil {
		return err
	}
	if !newer {
		fmt.Fprintf(stdout, "No update available (installed v%s, latest stable %s).\n", current, r.Tag)
		return nil
	}
	if target == "" {
		fmt.Fprintf(stdout, "Update available: v%s -> %s\n", current, r.Tag)
		return nil
	}

	member := "umlgen-" + runtime.GOOS + "-" + runtime.GOARCH
	archive := member + ".tar.gz"
	if runtime.GOOS == "windows" {
		archive = member + ".zip"
		member += ".exe"
	}
	var digest string
	for _, a := range r.Assets {
		if a.Name == archive {
			if digest != "" || len(a.Digest) != len("sha256:")+sha256.Size*2 || !strings.HasPrefix(a.Digest, "sha256:") {
				return fmt.Errorf("expected one SHA-256 digest for %s", archive)
			}
			digest = a.Digest
		}
	}
	if digest == "" {
		return fmt.Errorf("no %s asset in release %s", archive, r.Tag)
	}
	old, err := os.Lstat(target)
	if err != nil {
		return err
	}
	if !old.Mode().IsRegular() {
		return fmt.Errorf("not a regular executable: %s", target)
	}
	stage, err := os.MkdirTemp(filepath.Dir(target), ".umlgen-update-*")
	if err != nil {
		return err
	}
	defer os.Remove(stage)
	fmt.Fprintf(stdout, "Downloading %s (%s)...\n", r.Tag, archive)
	file, err := os.Create(filepath.Join(stage, archive))
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	defer file.Close()
	url := "https://github.com/Mino829/umlgen/releases/download/" + r.Tag + "/" + archive
	size, err := download(client, url, digest, file)
	if err != nil {
		return err
	}
	binary := filepath.Join(stage, member)
	defer os.Remove(binary)
	if err := extract(file, size, member, binary, old.Mode().Perm()); err != nil {
		return err
	}
	if err := install(binary, target, old, strings.TrimPrefix(r.Tag, "v"), stderr); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "Updated umlgen: v%s -> %s\n", current, r.Tag)
	return nil
}

func download(client *http.Client, url, digest string, file *os.File) (int64, error) {
	body, err := get(client, url)
	if err != nil {
		return 0, err
	}
	defer body.Close()
	hash := sha256.New()
	n, err := io.Copy(io.MultiWriter(file, hash), io.LimitReader(body, maxArchive+1))
	if err != nil {
		return 0, err
	}
	if n > maxArchive {
		return 0, errors.New("release archive exceeds 64 MiB")
	}
	if fmt.Sprintf("sha256:%x", hash.Sum(nil)) != digest {
		return 0, errors.New("release archive SHA-256 verification failed")
	}
	return n, nil
}
