//go:build !icloudmcp_dev_adhoc_helper

package reminders

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const devTag = "icloudmcp_dev_adhoc_helper"

func TestDefaultBuildRequiresTheTeamCertificate(t *testing.T) {
	if DevAdhocHelper {
		t.Fatal("the default build accepts an ad hoc helper")
	}
	for _, part := range []string{
		`identifier "io.github.thomascrouzet.icloud-mcp.reminders"`,
		"anchor apple generic",
		`certificate leaf[subject.OU] = "7LJSG2GM3X"`,
	} {
		if !strings.Contains(HelperRequirement, part) {
			t.Fatalf("HelperRequirement lacks %q: %s", part, HelperRequirement)
		}
	}
}

// TestBuildFilesNeverUseTheDevTag keeps the development tag out of the
// Makefile, the scripts, and the workflows, so no CI or release binary
// accepts an ad hoc helper.
func TestBuildFilesNeverUseTheDevTag(t *testing.T) {
	root := filepath.Join("..", "..")
	var files []string
	files = append(files, filepath.Join(root, "Makefile"))
	for _, pattern := range []string{"scripts/*", "scripts/*/*", ".github/workflows/*", ".goreleaser*"} {
		matches, err := filepath.Glob(filepath.Join(root, pattern))
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, matches...)
	}
	checked := 0
	for _, file := range files {
		info, err := os.Stat(file)
		if err != nil || info.IsDir() {
			continue
		}
		data, err := os.ReadFile(file) // #nosec G304 -- repository files
		if err != nil {
			t.Fatal(err)
		}
		checked++
		if strings.Contains(string(data), devTag) {
			t.Fatalf("%s uses the development tag %s", file, devTag)
		}
	}
	if checked < 3 {
		t.Fatalf("checked %d build files, want the Makefile, scripts, and workflows", checked)
	}
}
