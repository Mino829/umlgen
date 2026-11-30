package cli

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestPackageDiffUnrelatedLibraryReferenceDoesNotHideRemoval(t *testing.T) {
	for _, tc := range []struct{ language, replacement string }{
		{"go", "package a\nimport \"time\"\ntype First struct { At time.Time }\n"},
		{"java", "package a; import java.time.Instant; class First { Instant at; }\n"},
	} {
		t.Run(tc.language, func(t *testing.T) {
			root := packageDiffRepo(t, tc.language)
			file := packageDiffSource(t, root, tc.language, "a", "First", "b.Model")
			packageDiffSource(t, root, tc.language, "b", "Model", "")
			base := packageDiffCommit(t, root, "add the internal edge")
			packageCLIWrite(t, file, tc.replacement)
			head := packageDiffCommit(t, root, "keep only a standard-library reference")
			output := filepath.Join(t.TempDir(), "removed.puml")
			packageCLISuccess(t, "diff", base+".."+head, "--diagram=package", "--language", tc.language, "--quiet", "-o", output)
			diagram := packageCLIRead(t, output)
			if !strings.Contains(diagram, "[removed]") || strings.Contains(diagram, "[uncertain; incomplete analysis]") {
				t.Fatalf("unrelated library reference masked the internal removal:\n%s", diagram)
			}
		})
	}
}
