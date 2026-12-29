// Package update updates an explicitly selected umlgen installation.
package update

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"
)

// Run never replaces an executable built by go install or a local build.
func Run(current string, releaseBuild, check bool, stdout, stderr io.Writer) error {
	var target string
	if !check {
		if !releaseBuild {
			return errors.New("source build: rebuild from source or run go install github.com/Mino829/umlgen/cmd/umlgen@latest")
		}
		exe, err := os.Executable()
		if err != nil {
			return err
		}
		target, err = filepath.EvalSymlinks(exe)
		if err != nil {
			return err
		}
		if args := managerCommand(target, runtime.GOOS); args != nil {
			cmd := exec.Command(args[0], args[1:]...)
			cmd.Stdout, cmd.Stderr = stdout, stderr
			if err := cmd.Run(); err != nil {
				return fmt.Errorf("%s failed: %w", strings.Join(args, " "), err)
			}
			return nil
		}
	}
	client := &http.Client{
		Timeout: 2 * time.Minute,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if req.URL.Scheme != "https" || len(via) >= 10 {
				return errors.New("refusing insecure or excessive release redirects")
			}
			return nil
		},
	}
	return updateRelease(client, current, target, stdout, stderr)
}

func managerCommand(target, platform string) []string {
	path := strings.ToLower(filepath.ToSlash(target))
	switch {
	case platform == "darwin" && strings.Contains(path, "/cellar/umlgen/"):
		return []string{"brew", "upgrade", "mino829/umlgen/umlgen"}
	case platform == "windows" && strings.Contains(path, "/apps/umlgen/") && strings.HasSuffix(path, "/umlgen-windows-amd64.exe"):
		return []string{"powershell.exe", "-NoProfile", "-NonInteractive", "-Command", "scoop update umlgen"}
	}
	return nil
}

// The release workflow validates full SemVer. The remote candidate must be
// stable, so only the local version can have a prerelease suffix.
var stableTag = regexp.MustCompile(`^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(?:\+[0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*)?$`)

func newerStable(current, tag string) (bool, error) {
	latest := stableTag.FindStringSubmatch(tag)
	if latest == nil {
		return false, fmt.Errorf("invalid stable release tag %q", tag)
	}
	core, _, _ := strings.Cut(current, "+")
	core, _, prerelease := strings.Cut(core, "-")
	local := stableTag.FindStringSubmatch("v" + core)
	if local == nil {
		return false, fmt.Errorf("invalid installed version %q", current)
	}
	// Compare decimal strings without a machine-integer limit.
	for i := 1; i <= 3; i++ {
		if len(latest[i]) != len(local[i]) {
			return len(latest[i]) > len(local[i]), nil
		}
		if latest[i] != local[i] {
			return latest[i] > local[i], nil
		}
	}
	return prerelease, nil
}
