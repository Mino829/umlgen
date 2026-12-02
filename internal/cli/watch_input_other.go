//go:build !windows

package cli

import "os"

func openWatchInput(path string) (*os.File, error) {
	return os.Open(path)
}
