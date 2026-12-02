package main

import (
	"fmt"
	"os"

	"github.com/Mino829/umlgen/internal/cli"
	"github.com/Mino829/umlgen/internal/textsafe"
)

func main() {
	code, err := cli.Run(os.Args[1:], os.Stdout, os.Stderr)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %s\n", textsafe.Block(err.Error()))
	}
	os.Exit(code)
}
