package cli

import (
	"errors"
	"flag"
	"fmt"
	"io"

	"github.com/Mino829/umlgen/internal/update"
)

func runUpdate(args []string, common commonOptions, stdout, stderr io.Writer) (int, error) {
	fs := flag.NewFlagSet("update", flag.ContinueOnError)
	registerCommonFlags(fs, &common)
	check := fs.Bool("check", false, "")
	if _, err := parseDiagramFlags(fs, args); errors.Is(err, flag.ErrHelp) {
		printUpdateHelp(stdout)
		return exitOK, nil
	} else if err != nil {
		return exitArgs, err
	}
	if fs.NArg() != 0 {
		return exitArgs, errors.New("update accepts no positional arguments")
	}
	if common.quiet && common.verbose {
		return exitArgs, errors.New("--verbose and --quiet cannot be used together")
	}
	if common.quiet {
		stdout = io.Discard
	}
	if err := update.Run(Version, releaseBuild, *check, stdout, stderr); err != nil {
		return exitError, err
	}
	return exitOK, nil
}

func printUpdateHelp(w io.Writer) {
	fmt.Fprint(w, `Update umlgen to the latest stable release.

Usage:
  umlgen update [--check]

Flags:
      --check   compare with GitHub Releases without installing anything

Homebrew and Scoop installations use their package manager. Standalone releases
verify the archive's SHA-256 and the new binary's version before replacement.
For source builds, rerun go install or rebuild from source.
`)
}
