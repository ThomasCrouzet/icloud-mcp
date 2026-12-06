package onboard

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMergeSectionKeepsUnrelatedKeys(t *testing.T) {
	current := []byte(`{
  "theme": "dark",
  "mcpServers": {
    "other": {
      "command": "/usr/bin/other"
    }
  }
}
`)
	merged, err := MergeSection(current, "mcpServers", "icloud", map[string]any{
		"command": "/usr/local/bin/icloud-mcp",
		"args":    []string{},
		"env":     map[string]string{"ICLOUD_EMAIL": "owner@example.invalid"},
	})
	if err != nil {
		t.Fatal(err)
	}
	var document struct {
		Theme      string `json:"theme"`
		McpServers map[string]struct {
			Command string            `json:"command"`
			Env     map[string]string `json:"env"`
		} `json:"mcpServers"`
	}
	if err := json.Unmarshal(merged, &document); err != nil {
		t.Fatalf("the merged file does not parse: %v", err)
	}
	if document.Theme != "dark" {
		t.Fatalf("an unrelated key was rewritten: %q", document.Theme)
	}
	if document.McpServers["other"].Command != "/usr/bin/other" {
		t.Fatal("an unrelated server entry was rewritten")
	}
	if document.McpServers["icloud"].Command != "/usr/local/bin/icloud-mcp" {
		t.Fatal("the icloud entry is missing")
	}
	if document.McpServers["icloud"].Env["ICLOUD_EMAIL"] != "owner@example.invalid" {
		t.Fatal("the environment of the icloud entry is missing")
	}
}

func TestMergeSectionReplacesTheSameEntry(t *testing.T) {
	current := []byte(`{"mcpServers": {"icloud": {"command": "/old/icloud-mcp"}}}`)
	merged, err := MergeSection(current, "mcpServers", "icloud", map[string]any{"command": "/new/icloud-mcp"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(merged), "icloud-mcp") != 1 {
		t.Fatalf("the merge duplicated the entry: %s", merged)
	}
	if !strings.Contains(string(merged), "/new/icloud-mcp") {
		t.Fatalf("the merge kept the old entry: %s", merged)
	}
}

func TestMergeSectionRefusesBrokenFiles(t *testing.T) {
	if _, err := MergeSection([]byte("{not json"), "mcpServers", "icloud", map[string]any{}); err == nil {
		t.Fatal("an unparsable file was merged")
	}
	if _, err := MergeSection([]byte(`{"mcpServers": []}`), "mcpServers", "icloud", map[string]any{}); err == nil {
		t.Fatal("a section that is not an object was merged")
	}
}

func TestWriteHostFileKeepsATimestampedBackup(t *testing.T) {
	directory := t.TempDir()
	path := filepath.Join(directory, "config.json")
	if err := os.WriteFile(path, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	backup, err := WriteHostFile(path, []byte("{\"mcpServers\":{}}\n"), "20260101T000000Z")
	if err != nil {
		t.Fatal(err)
	}
	if backup != path+BackupMarker+"20260101T000000Z.bak" {
		t.Fatalf("backup = %q", backup)
	}
	content, err := os.ReadFile(backup)
	if err != nil {
		t.Fatal(err)
	}
	if string(content) != "{}\n" {
		t.Fatalf("the backup content = %q", content)
	}
	info, err := os.Stat(backup)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("backup mode = %v, want 0600", info.Mode().Perm())
	}
	written, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(written) != "{\"mcpServers\":{}}\n" {
		t.Fatalf("the host file content = %q", written)
	}
}

func TestWriteHostFileKeepsTheOriginalMode(t *testing.T) {
	directory := t.TempDir()
	path := filepath.Join(directory, "config.json")
	if err := os.WriteFile(path, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	backup, err := WriteHostFile(path, []byte("{\"mcpServers\":{}}\n"), "20260101T000000Z")
	if err != nil {
		t.Fatal(err)
	}
	for label, name := range map[string]string{"host file": path, "backup": backup} {
		info, err := os.Stat(name)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0o644 {
			t.Fatalf("%s mode = %v, want 0644", label, info.Mode().Perm())
		}
	}
}

func TestWriteHostFileDropsGroupAndOtherWrite(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o666); err != nil {
		t.Fatal(err)
	}
	backup, err := WriteHostFile(path, []byte("{\"mcpServers\":{}}\n"), "20260101T000000Z")
	if err != nil {
		t.Fatal(err)
	}
	for label, name := range map[string]string{"host file": path, "backup": backup} {
		info, err := os.Stat(name)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0o644 {
			t.Fatalf("%s mode = %v, want the group and other write bits removed", label, info.Mode().Perm())
		}
	}
}

func TestNewHostFileStaysOwnerOnly(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	if _, err := WriteHostFile(path, []byte("{}\n"), "20260101T000000Z"); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("new host file mode = %v, want 0600", info.Mode().Perm())
	}
}

func TestWriteHostFileCreatesTheDirectory(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "config.json")
	backup, err := WriteHostFile(path, []byte("{}\n"), "20260101T000000Z")
	if err != nil {
		t.Fatal(err)
	}
	if backup != "" {
		t.Fatalf("a new file must have no backup: %q", backup)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatal(err)
	}
}

func TestWriteHostFileNeedsAPathAndATimestamp(t *testing.T) {
	if _, err := WriteHostFile("", []byte("{}\n"), "20260101T000000Z"); err == nil {
		t.Fatal("an empty path was accepted")
	}
	if _, err := WriteHostFile(filepath.Join(t.TempDir(), "config.json"), []byte("{}\n"), ""); err == nil {
		t.Fatal("a missing timestamp was accepted")
	}
}

// TestHostFileWritableMatchesTheWriter keeps the question gate and the write
// step on one definition: a format is offered only when this test proves that
// the writer accepts it.
func TestHostFileWritableMatchesTheWriter(t *testing.T) {
	for _, host := range Hosts() {
		generated := Generated{Host: host, Entry: Entry{Name: "icloud", Command: "/usr/local/bin/icloud-mcp"}}
		path := filepath.Join(t.TempDir(), "host-config")
		_, _, err := writeHostBlock(generated, path, fixedClock)
		if HostFileWritable(host.Format) {
			if err != nil {
				t.Fatalf("%s: the writer refused a format that the question offers: %v", host.Name, err)
			}
			continue
		}
		if err == nil {
			t.Fatalf("%s: the writer accepted a format that the question skips", host.Name)
		}
		if !strings.Contains(err.Error(), "paste") {
			t.Fatalf("%s: refusal = %v, want the paste instruction", host.Name, err)
		}
	}
}

func TestReadHostFileReportsAMissingFile(t *testing.T) {
	data, err := ReadHostFile(filepath.Join(t.TempDir(), "absent.json"))
	if err != nil {
		t.Fatalf("error = %v", err)
	}
	if data != nil {
		t.Fatalf("data = %q, want nothing", data)
	}
}
