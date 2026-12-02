//go:build unix

package config

import (
	"os"
	"syscall"
)

func openImplicitConfig(root *os.Root, path string) (*os.File, error) {
	// A FIFO could replace a regular file between the stat and open.
	return root.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
}
