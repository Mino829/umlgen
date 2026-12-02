//go:build !unix

package config

import "os"

func openImplicitConfig(root *os.Root, path string) (*os.File, error) {
	return root.Open(path)
}
