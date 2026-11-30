package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMergedDeploymentSettingsCannotBypassSchema(t *testing.T) {
	for _, setting := range []string{"manifest: 123", "unknown: PRIVATE_MERGE_VALUE", "manifest: [PRIVATE_MERGE_VALUE]"} {
		path := filepath.Join(t.TempDir(), "settings.yaml")
		input := "defaults: &base\n  diagrams:\n    deployment:\n      " + setting + "\n<<: *base\n"
		if err := os.WriteFile(path, []byte(input), 0600); err != nil {
			t.Fatal(err)
		}
		_, _, err := Load(path, true)
		if err == nil {
			t.Fatalf("merged invalid setting bypassed deployment schema: %s", setting)
		}
		if strings.Contains(err.Error(), "PRIVATE_MERGE_VALUE") {
			t.Fatal("merged deployment validation disclosed a private value")
		}
	}
}

func TestAliasedDeploymentSettingsFollowSchema(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.yaml")
	input := "x-dep: &dep\n  manifest: compose.yaml\n  manifest_format: &fmt kubernetes\nx-fmt: *fmt\ndiagrams:\n  deployment: *dep\n"
	if err := os.WriteFile(path, []byte(input), 0600); err != nil {
		t.Fatal(err)
	}
	c, _, err := Load(path, true)
	if err != nil {
		t.Fatal(err)
	}
	if c.Diagrams.Deployment.ManifestFormat != "kubernetes" || filepath.Base(c.Diagrams.Deployment.Manifest) != "compose.yaml" {
		t.Fatalf("aliased deployment settings not applied: %+v", c.Diagrams.Deployment)
	}
	for _, setting := range []string{"manifest: [PRIVATE_ALIAS_VALUE]", "unknown: PRIVATE_ALIAS_VALUE"} {
		path := filepath.Join(t.TempDir(), "settings.yaml")
		input := "x-dep: &dep\n  " + setting + "\ndiagrams:\n  deployment: *dep\n"
		if err := os.WriteFile(path, []byte(input), 0600); err != nil {
			t.Fatal(err)
		}
		_, _, err := Load(path, true)
		if err == nil || strings.Contains(err.Error(), "PRIVATE_ALIAS_VALUE") {
			t.Fatalf("aliased invalid deployment setting accepted or disclosed: %v", err)
		}
	}
}
