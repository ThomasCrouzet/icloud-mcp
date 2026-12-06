package onboard

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// BackupMarker separates the original file name from the timestamp of a
// backup copy.
const BackupMarker = ".icloud-mcp-"

// errNotAnObject reports a host file whose section is not a JSON object.
var errNotAnObject = errors.New("the host file has a JSON section that is not an object")

// MergeSection inserts one entry into a named JSON object section of a host
// file. Every other key keeps its value. A file that does not parse, or whose
// section is another type, is refused.
func MergeSection(data []byte, section, name string, entry any) ([]byte, error) {
	if len(data) == 0 {
		return nil, errors.New("the host file is empty")
	}
	var document map[string]json.RawMessage
	if err := json.Unmarshal(data, &document); err != nil {
		return nil, fmt.Errorf("the host file is not valid JSON")
	}
	sectionData, exists := document[section]
	members := make(map[string]json.RawMessage)
	if exists && len(sectionData) > 0 {
		if err := json.Unmarshal(sectionData, &members); err != nil {
			return nil, errNotAnObject
		}
	}
	encodedEntry, err := json.Marshal(entry)
	if err != nil {
		return nil, fmt.Errorf("encoding the server entry failed")
	}
	members[name] = encodedEntry
	encodedSection, err := json.Marshal(members)
	if err != nil {
		return nil, fmt.Errorf("encoding the host section failed")
	}
	document[section] = encodedSection
	merged, err := json.MarshalIndent(document, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("rendering the merged host file failed")
	}
	return append(merged, '\n'), nil
}

// WriteHostFile writes content to path. An existing file is copied to a
// timestamped backup first, and the new content replaces it atomically. Both
// files keep the mode of the previous file, without the group and other write
// bits, so a host file that another user could change stays closed.
func WriteHostFile(path string, content []byte, stamp string) (string, error) {
	if path == "" {
		return "", errors.New("the host file location is not documented")
	}
	if !filepath.IsAbs(path) {
		// A project-relative location resolves against the working directory.
		absolute, err := filepath.Abs(path)
		if err != nil {
			return "", fmt.Errorf("resolving the host file path failed")
		}
		path = absolute
	}
	directory := filepath.Dir(path)
	if err := os.MkdirAll(directory, 0o700); err != nil {
		return "", fmt.Errorf("creating the host directory failed (%s)", storeReason(err))
	}
	if stamp == "" {
		return "", errors.New("a backup timestamp is required")
	}
	mode, err := hostFileMode(path)
	if err != nil {
		return "", err
	}
	backup := ""
	previous, err := os.ReadFile(path) // #nosec G304 -- operator-selected host configuration path
	switch {
	case err == nil:
		backup = path + BackupMarker + stamp + ".bak"
		if writeErr := writeExclusive(backup, previous, mode); writeErr != nil {
			return "", writeErr
		}
	case errors.Is(err, os.ErrNotExist):
	default:
		return "", fmt.Errorf("reading the host file failed (%s)", storeReason(err))
	}
	if err := replaceExclusive(path, content, mode); err != nil {
		return "", err
	}
	return backup, nil
}

// hostFileMode returns the mode of the previous host file without the group
// and other write bits, and 0600 for a new file. A file that grants no owner
// permission gains owner read and write, so the next run can read it.
func hostFileMode(path string) (os.FileMode, error) {
	info, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		return 0o600, nil
	}
	if err != nil {
		return 0, fmt.Errorf("reading the host file mode failed (%s)", storeReason(err))
	}
	mode := info.Mode().Perm() &^ 0o022
	if mode&0o600 != 0o600 {
		mode |= 0o600
	}
	return mode, nil
}

// writeExclusive creates a new file with the given mode and content.
func writeExclusive(path string, content []byte, mode os.FileMode) error {
	_ = os.Remove(path)
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode) // #nosec G304 -- generated backup path
	if err != nil {
		return fmt.Errorf("creating the backup file failed (%s)", storeReason(err))
	}
	if _, err := file.Write(content); err != nil {
		_ = file.Close()
		_ = os.Remove(path)
		return fmt.Errorf("writing the backup file failed (%s)", storeReason(err))
	}
	if err := file.Close(); err != nil {
		_ = os.Remove(path)
		return fmt.Errorf("closing the backup file failed (%s)", storeReason(err))
	}
	// The umask of the process must not decide the mode of a host file that
	// the operator already owns.
	if err := os.Chmod(path, mode); err != nil {
		_ = os.Remove(path)
		return fmt.Errorf("setting the backup file mode failed (%s)", storeReason(err))
	}
	return nil
}

// replaceExclusive writes content to a temporary file and renames it over
// path, so a reader never sees a partial file.
func replaceExclusive(path string, content []byte, mode os.FileMode) error {
	temporary := path + ".tmp"
	if err := writeExclusive(temporary, content, mode); err != nil {
		return err
	}
	if err := os.Rename(temporary, path); err != nil {
		_ = os.Remove(temporary)
		return fmt.Errorf("installing the host file failed (%s)", storeReason(err))
	}
	return nil
}

// WriteBlock merges one generated block into the documented host file and
// keeps a timestamped backup. It returns the written and backup paths.
func WriteBlock(generated Generated, path string) (string, string, error) {
	return writeHostBlock(generated, path, time.Now)
}

// writeHostBlock merges the block into the host file and keeps a backup. A
// YAML or TOML file stays a paste: a merge without a parser could corrupt it.
func writeHostBlock(generated Generated, path string, now func() time.Time) (string, string, error) {
	if reason := hostFileRefusal(generated.Host.Format); reason != "" {
		return "", "", fmt.Errorf("%s %s; paste the printed block", generated.Host.Title, reason)
	}
	section := jsonSection(generated.Host.Format)
	current, err := ReadHostFile(path)
	if err != nil {
		return "", "", err
	}
	if current == nil {
		current = []byte("{}\n")
	}
	entry := map[string]any{
		"command": generated.Entry.Command,
		"args":    []string{},
		"env":     generated.Entry.envMap(),
	}
	if generated.Host.Format == FormatJSONCopilot {
		entry["type"] = "stdio"
	}
	content, err := MergeSection(current, section, generated.Entry.Name, entry)
	if err != nil {
		return "", "", fmt.Errorf("the host file at %s is not merged: %w", path, err)
	}
	stamp := now().UTC().Format("20060102T150405Z")
	backup, err := WriteHostFile(path, content, stamp)
	if err != nil {
		return "", "", err
	}
	return path, backup, nil
}

// hostFileRefusal returns why the writer cannot merge a host format, or an
// empty string when it can. The write question and the write step both read
// this value, so a format the writer refuses is never offered.
func hostFileRefusal(format HostFormat) string {
	if jsonSection(format) != "" {
		return ""
	}
	switch format {
	case FormatYAMLHermes:
		return "reads a YAML file"
	case FormatTOMLCodex:
		return "reads a TOML file"
	default:
		return "uses a format that the writer does not support"
	}
}

// HostFileWritable reports whether the writer can merge an entry into the
// documented file of a host format. Setup asks the write question only for a
// writable format.
func HostFileWritable(format HostFormat) bool {
	return hostFileRefusal(format) == ""
}

// jsonSection returns the JSON object that holds the server entries, or an
// empty string for a format without a JSON merge.
func jsonSection(format HostFormat) string {
	switch format {
	case FormatJSONMCP:
		return "mcpServers"
	case FormatJSONCopilot:
		return "mcpServers"
	case FormatJSONZed:
		return "context_servers"
	default:
		return ""
	}
}

// ReadHostFile returns the current bytes of a host file. A missing file gives
// nil bytes and no error.
func ReadHostFile(path string) ([]byte, error) {
	data, err := os.ReadFile(path) // #nosec G304 -- operator-selected host configuration path
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("reading the host file failed (%s)", storeReason(err))
	}
	return data, nil
}
