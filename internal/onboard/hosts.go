package onboard

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// HostFormat selects the exact text of a host configuration.
type HostFormat int

// Supported host formats. Each one follows the public documentation of that
// host; docs/setup.md records the sources.
const (
	// FormatJSONMCP is the "mcpServers" object that Claude Code, Claude
	// Desktop, Cursor, and most other stdio hosts read.
	FormatJSONMCP HostFormat = iota
	// FormatJSONCopilot is the portable "mcpServers" object that the VS Code
	// Copilot harness reads. Its stdio entry names the transport in "type".
	FormatJSONCopilot
	// FormatJSONZed is the "context_servers" object of the Zed settings file.
	FormatJSONZed
	// FormatYAMLHermes is the "mcp_servers" mapping of the Hermes Agent
	// configuration.
	FormatYAMLHermes
	// FormatTOMLCodex is the "[mcp_servers.name]" table of the Codex CLI
	// configuration.
	FormatTOMLCodex
)

// clientFormats is the single definition of the shipped host formats.
var clientFormats = []Host{
	{
		Name:     "claude-code",
		Title:    "Claude Code",
		Format:   FormatJSONMCP,
		FilePath: projectFile(".mcp.json"),
		Note:     "Project scope file at the repository root. Claude Code also accepts the printed claude mcp add command.",
	},
	{
		Name:     "claude-desktop",
		Title:    "Claude Desktop",
		FilePath: claudeDesktopPath,
		Format:   FormatJSONMCP,
		Note:     "The application reads this file at launch. The MCPB bundle is the simpler path for Claude Desktop.",
	},
	{
		Name:     "hermes",
		Title:    "Hermes Agent",
		Format:   FormatYAMLHermes,
		FilePath: homeFile(".hermes", "config.yaml"),
		Note:     "Hermes reads this file at start. An unquoted YAML boolean fails host validation, so every value stays quoted.",
	},
	{
		Name:     "codex",
		Title:    "Codex CLI",
		Format:   FormatTOMLCodex,
		FilePath: homeFile(".codex", "config.toml"),
		Note:     "Codex reads this file at start. Keep the file out of version control when it names private paths.",
	},
	{
		Name:     "cursor",
		Title:    "Cursor",
		Format:   FormatJSONMCP,
		FilePath: projectFile(filepath.Join(".cursor", "mcp.json")),
		Note:     "Project scope file. Cursor also reads ~/.cursor/mcp.json for every project.",
	},
	{
		Name:     "vscode",
		Title:    "VS Code",
		Format:   FormatJSONCopilot,
		FilePath: copilotConfigPath,
		Note:     "Copilot user configuration. The deprecated Local harness reads .vscode/mcp.json instead, and it is removed in February 2027.",
	},
	{
		Name:     "zed",
		Title:    "Zed",
		Format:   FormatJSONZed,
		FilePath: homeFile(filepath.Join(".config", "zed"), "settings.json"),
		Note:     "Zed settings file. The block is the context_servers object, not the complete settings file.",
	},
	{
		Name:   "generic",
		Title:  "Any stdio host",
		Format: FormatJSONMCP,
		Note:   "Portable mcpServers object for a host without a documented file location.",
	},
}

// Host identifies one MCP host and the configuration it reads.
type Host struct {
	// Name is the value of the host flag.
	Name string
	// Title is the product name.
	Title string
	// Format selects the renderer.
	Format HostFormat
	// FilePath returns the documented file location, or an empty string when
	// the host has none.
	FilePath func(home, goos string) string
	// Note is one short operational remark.
	Note string
}

// Hosts returns a copy of the shipped host table.
func Hosts() []Host { return append([]Host(nil), clientFormats...) }

// HostByName returns one host.
func HostByName(name string) (Host, bool) {
	for _, host := range clientFormats {
		if host.Name == name {
			return host, true
		}
	}
	return Host{}, false
}

// HostNames lists the shipped host names in table order.
func HostNames() []string {
	names := make([]string, 0, len(clientFormats))
	for _, host := range clientFormats {
		names = append(names, host.Name)
	}
	return names
}

// DocumentedPath returns the host file location, or an empty string when the
// host has no documented file.
func (h Host) DocumentedPath(home, goos string) string {
	if h.FilePath == nil {
		return ""
	}
	return h.FilePath(home, goos)
}

// projectFile returns a path relative to the working directory.
func projectFile(relative string) func(string, string) string {
	return func(string, string) string { return relative }
}

// homeFile returns a path below the home directory.
func homeFile(elements ...string) func(string, string) string {
	return func(home, _ string) string {
		if home == "" {
			return ""
		}
		return filepath.Join(append([]string{home}, elements...)...)
	}
}

// copilotConfigPath returns the Copilot user configuration file of VS Code.
// COPILOT_HOME replaces the default directory, as the host documentation says.
func copilotConfigPath(home, _ string) string {
	if directory := strings.TrimSpace(os.Getenv("COPILOT_HOME")); directory != "" {
		return filepath.Join(directory, "mcp-config.json")
	}
	if home == "" {
		return ""
	}
	return filepath.Join(home, ".copilot", "mcp-config.json")
}

// claudeDesktopPath returns the Claude Desktop configuration file.
func claudeDesktopPath(home, goos string) string {
	if home == "" {
		return ""
	}
	switch goos {
	case "darwin":
		return filepath.Join(home, "Library", "Application Support", "Claude", "claude_desktop_config.json")
	case "windows":
		return filepath.Join(home, "AppData", "Roaming", "Claude", "claude_desktop_config.json")
	default:
		return filepath.Join(home, ".config", "Claude", "claude_desktop_config.json")
	}
}

// Entry is one server entry of a generated configuration.
type Entry struct {
	// Name is the server key. It stays "icloud" in every shipped block.
	Name string
	// Command is the absolute path of the binary.
	Command string
	// Env holds the product variables. It carries no secret.
	Env []Variable
}

// envMap returns the environment as a sorted map.
func (e Entry) envMap() map[string]string {
	env := make(map[string]string, len(e.Env))
	for _, variable := range e.Env {
		env[variable.Name] = variable.Value
	}
	return env
}

// sortedEnv returns the environment sorted by name.
func (e Entry) sortedEnv() []Variable {
	env := append([]Variable(nil), e.Env...)
	sort.Slice(env, func(i, j int) bool { return env[i].Name < env[j].Name })
	return env
}

// jsonEntry is the stdio server entry of the JSON host formats.
type jsonEntry struct {
	Type    string            `json:"type,omitempty"`
	Command string            `json:"command"`
	Args    []string          `json:"args"`
	Env     map[string]string `json:"env"`
}

// Render returns the exact block for this host. The block never contains a
// secret: the credential source names the store instead.
func (h Host) Render(entry Entry) (string, error) {
	if strings.TrimSpace(entry.Command) == "" {
		return "", fmt.Errorf("the server command path is empty")
	}
	if !filepath.IsAbs(entry.Command) {
		return "", fmt.Errorf("the server command path must be absolute")
	}
	if entry.Name == "" {
		entry.Name = "icloud"
	}
	switch h.Format {
	case FormatJSONMCP:
		body, err := renderJSON(map[string]any{"mcpServers": map[string]any{entry.Name: h.jsonEntry(entry)}})
		if err != nil {
			return "", err
		}
		if h.Name == "claude-code" {
			return "claude mcp add --transport stdio " + entry.Name + " " + entry.envFlags() + " -- " + shellQuote(entry.Command) + "\n\n" + body, nil
		}
		return body, nil
	case FormatJSONCopilot:
		copilot := h.jsonEntry(entry)
		copilot.Type = "stdio"
		return renderJSON(map[string]any{"mcpServers": map[string]any{entry.Name: copilot}})
	case FormatJSONZed:
		return renderJSON(map[string]any{"context_servers": map[string]any{entry.Name: h.jsonEntry(entry)}})
	case FormatYAMLHermes:
		return renderHermesYAML(entry), nil
	case FormatTOMLCodex:
		return renderCodexTOML(entry), nil
	default:
		return "", fmt.Errorf("unsupported host format")
	}
}

// jsonEntry returns the entry of the JSON host formats.
func (h Host) jsonEntry(entry Entry) jsonEntry {
	return jsonEntry{Command: entry.Command, Args: []string{}, Env: entry.envMap()}
}

// envFlags returns the claude mcp add environment flags.
func (e Entry) envFlags() string {
	flags := make([]string, 0, len(e.Env))
	for _, variable := range e.sortedEnv() {
		flags = append(flags, "--env "+shellQuote(variable.Name+"="+variable.Value))
	}
	return strings.Join(flags, " ")
}

// renderJSON renders one JSON document with two-space indentation.
func renderJSON(document map[string]any) (string, error) {
	encoded, err := json.MarshalIndent(document, "", "  ")
	if err != nil {
		return "", fmt.Errorf("rendering the JSON block failed")
	}
	return string(encoded) + "\n", nil
}

// renderHermesYAML renders the mcp_servers mapping of the Hermes Agent
// configuration.
func renderHermesYAML(entry Entry) string {
	var builder strings.Builder
	builder.WriteString("mcp_servers:\n")
	builder.WriteString("  " + entry.Name + ":\n")
	builder.WriteString("    command: " + yamlString(entry.Command) + "\n")
	builder.WriteString("    args: []\n")
	if len(entry.Env) == 0 {
		builder.WriteString("    env: {}\n")
		return builder.String()
	}
	builder.WriteString("    env:\n")
	for _, variable := range entry.sortedEnv() {
		builder.WriteString("      " + variable.Name + ": " + yamlString(variable.Value) + "\n")
	}
	return builder.String()
}

// renderCodexTOML renders the mcp_servers table of the Codex CLI
// configuration.
func renderCodexTOML(entry Entry) string {
	var builder strings.Builder
	builder.WriteString("[mcp_servers." + entry.Name + "]\n")
	builder.WriteString("command = " + tomlString(entry.Command) + "\n")
	builder.WriteString("args = []\n")
	if len(entry.Env) == 0 {
		return builder.String()
	}
	builder.WriteString("\n[mcp_servers." + entry.Name + ".env]\n")
	for _, variable := range entry.sortedEnv() {
		builder.WriteString(variable.Name + " = " + tomlString(variable.Value) + "\n")
	}
	return builder.String()
}

// yamlString quotes one YAML scalar, so that no value reads as a boolean or a
// number.
func yamlString(value string) string {
	replacer := strings.NewReplacer("\\", "\\\\", "\"", "\\\"", "\n", "\\n", "\t", "\\t")
	return "\"" + replacer.Replace(value) + "\""
}

// tomlString quotes one TOML basic string.
func tomlString(value string) string {
	replacer := strings.NewReplacer("\\", "\\\\", "\"", "\\\"", "\n", "\\n", "\t", "\\t")
	return "\"" + replacer.Replace(value) + "\""
}

// shellQuote quotes one command line word when it holds a character that a
// shell would interpret.
func shellQuote(value string) string {
	safe := true
	for _, r := range value {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		case strings.ContainsRune("@._:/,+-=", r):
		default:
			safe = false
		}
	}
	if safe && value != "" {
		return value
	}
	return "'" + strings.ReplaceAll(value, "'", `'\''`) + "'"
}
