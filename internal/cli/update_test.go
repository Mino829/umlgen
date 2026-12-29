package cli

import (
	"strings"
	"testing"
)

func TestUpdateArguments(t *testing.T) {
	for _, args := range [][]string{{"help", "update"}, {"update", "-h"}, {"update", "--check", "--help"}} {
		got := packageCLISuccess(t, args...)
		if !strings.Contains(got.stdout, "umlgen update [--check]") {
			t.Errorf("%v: missing update usage: %s", args, got.stdout)
		}
	}
	for _, args := range [][]string{{"update", "v1.2.3"}, {"update", "--force"}, {"update", "--check=invalid"}, {"-q", "update", "-v"}} {
		if got := packageCLIRun(args...); got.code != exitArgs || got.err == nil {
			t.Errorf("%v: expected argument error, got %+v", args, got)
		}
	}
}

func TestUpdateRefusesSourceBuild(t *testing.T) {
	got := packageCLIRun("update")
	if got.code != exitError || got.err == nil || !strings.Contains(got.err.Error(), "go install github.com/Mino829/umlgen/cmd/umlgen@latest") {
		t.Fatalf("expected source update instructions, got %+v", got)
	}
}
