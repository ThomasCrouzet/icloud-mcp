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
	const want = `identifier "io.github.thomascrouzet.icloud-mcp.reminders"` +
		` and anchor apple generic` +
		` and certificate leaf[subject.OU] = "7LJSG2GM3X"` +
		` and certificate 1[field.1.2.840.113635.100.6.2.6] exists` +
		` and certificate leaf[field.1.2.840.113635.100.6.1.13] exists`
	if HelperRequirement != want {
		t.Fatalf("HelperRequirement = %s\nwant %s", HelperRequirement, want)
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

// TestReleaseFilesNeverPinADevClient keeps the development client pin of
// the helper out of the Swift manifests, the Makefile, and the workflows.
// Only scripts/build-reminders-helper.sh sets it, behind its documented
// --dev-client-cdhash flag.
func TestReleaseFilesNeverPinADevClient(t *testing.T) {
	root := filepath.Join("..", "..")
	files := []string{
		filepath.Join(root, "Makefile"),
		filepath.Join(root, "helper", "reminders", "Package.swift"),
		filepath.Join(root, "helper", "reminders", "Package@swift-6.0.swift"),
		filepath.Join(root, "helper", "reminders", "Info.plist"),
	}
	workflows, err := filepath.Glob(filepath.Join(root, ".github", "workflows", "*"))
	if err != nil || len(workflows) == 0 {
		t.Fatalf("workflows: %v %v", workflows, err)
	}
	files = append(files, workflows...)
	for _, file := range files {
		data, err := os.ReadFile(file) // #nosec G304 -- repository files
		if err != nil {
			t.Fatal(err)
		}
		for _, marker := range []string{"ICLOUDMCP_DEV_CLIENT_PIN", "--dev-client-cdhash", "IcloudMcpDevClientCDHash"} {
			if strings.Contains(string(data), marker) {
				t.Fatalf("%s contains the development client pin %s", file, marker)
			}
		}
	}
	script, err := os.ReadFile(filepath.Join(root, "scripts", "build-reminders-helper.sh"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(script), `DEV_CLIENT_CDHASH=""`) {
		t.Fatal("build-reminders-helper.sh must leave the development pin off by default")
	}
}
