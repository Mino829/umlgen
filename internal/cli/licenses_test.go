package cli

import (
	"bytes"
	"strings"
	"testing"

	"github.com/Mino829/umlgen/internal/licenses"
)

func TestLicensesPrintsProjectAndThirdPartyNotices(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code, err := Run([]string{"licenses"}, &stdout, &stderr)
	if code != exitOK || err != nil {
		t.Fatalf("licenses failed: code=%d err=%v", code, err)
	}
	output := stdout.String()
	if output != licenses.Text {
		t.Fatal("licenses did not print the embedded notices verbatim")
	}
	project := strings.Index(output, "Copyright (c) 2026 Mino829")
	if project < 0 {
		t.Fatal("output does not contain the project copyright notice")
	}
	for _, name := range []string{
		"Go runtime and standard library",
		"github.com/fwcd/tree-sitter-kotlin",
		"github.com/mattn/go-pointer",
		"github.com/tree-sitter/go-tree-sitter",
		"github.com/tree-sitter/tree-sitter-c-sharp",
		"github.com/tree-sitter/tree-sitter-java",
		"github.com/tree-sitter/tree-sitter-python",
		"github.com/tree-sitter/tree-sitter-typescript",
		"gopkg.in/yaml.v3",
	} {
		at := strings.Index(output, "\n"+name+" ")
		if at < 0 {
			t.Errorf("no section for %s", name)
		} else if at < project {
			t.Errorf("%s is printed before the project license", name)
		}
	}
	if stderr.Len() != 0 {
		t.Fatalf("unexpected stderr: %s", stderr.String())
	}
}

func TestLicensesAcceptsNoArguments(t *testing.T) {
	for _, args := range [][]string{{"licenses", "extra"}, {"licenses", "--format", "json"}, {"licenses", "."}} {
		var stdout, stderr bytes.Buffer
		code, err := Run(args, &stdout, &stderr)
		if code != exitArgs || err == nil || !strings.Contains(err.Error(), "accepts no arguments") {
			t.Errorf("%v: code=%d err=%v", args, code, err)
		}
		if stdout.Len() != 0 {
			t.Errorf("%v printed output", args)
		}
	}
}

func TestLicensesHelp(t *testing.T) {
	for _, args := range [][]string{{"licenses", "--help"}, {"licenses", "-h"}, {"help", "licenses"}} {
		var stdout, stderr bytes.Buffer
		code, err := Run(args, &stdout, &stderr)
		if code != exitOK || err != nil || !strings.Contains(stdout.String(), "umlgen licenses") {
			t.Errorf("%v: code=%d err=%v stdout=%s", args, code, err, stdout.String())
		}
		if strings.Contains(stdout.String(), "Permission is hereby granted") {
			t.Errorf("%v printed the notices instead of usage", args)
		}
	}
	var stdout, stderr bytes.Buffer
	if _, err := Run(nil, &stdout, &stderr); err != nil || !strings.Contains(stdout.String(), "\n  licenses  ") {
		t.Fatalf("root help does not list licenses: %v\n%s", err, stdout.String())
	}
}
