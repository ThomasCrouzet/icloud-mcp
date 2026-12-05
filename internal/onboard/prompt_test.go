package onboard

import (
	"bytes"
	"errors"
	"os"
	"strings"
	"testing"
)

// inputPipe returns a read end that yields the given text.
func inputPipe(t *testing.T, text string) *os.File {
	t.Helper()
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		_, _ = writer.WriteString(text)
		_ = writer.Close()
	}()
	t.Cleanup(func() { _ = reader.Close() })
	return reader
}

func TestPromptLineAndDefault(t *testing.T) {
	var out bytes.Buffer
	prompt := NewPrompter(inputPipe(t, "owner@example.invalid\n\nsecond answer\n"), &out)
	answer, err := prompt.Line("Apple ID")
	if err != nil || answer != "owner@example.invalid" {
		t.Fatalf("Line = %q, %v", answer, err)
	}
	fallback, err := prompt.Default("Timezone", "UTC")
	if err != nil || fallback != "UTC" {
		t.Fatalf("Default with an empty answer = %q, %v", fallback, err)
	}
	answer, err = prompt.Default("Timezone", "UTC")
	if err != nil || answer != "second answer" {
		t.Fatalf("Default = %q, %v", answer, err)
	}
	if !strings.Contains(out.String(), "Apple ID: ") {
		t.Fatalf("the prompt text was not written: %q", out.String())
	}
}

func TestPromptSecretOnAPipeReadsOneLine(t *testing.T) {
	var out bytes.Buffer
	prompt := NewPrompter(inputPipe(t, "app-specific-password\n"), &out)
	secret, err := prompt.Secret("Password")
	if err != nil || secret != "app-specific-password" {
		t.Fatalf("Secret = %q, %v", secret, err)
	}
	if strings.Contains(out.String(), "app-specific-password") {
		t.Fatal("the secret appeared in the prompt output")
	}
}

func TestPromptChoiceAndConfirm(t *testing.T) {
	var out bytes.Buffer
	prompt := NewPrompter(inputPipe(t, "9\n2\ny\n"), &out)
	selected, err := prompt.Choice("Preset", []string{"read-only", "assistant", "full"}, 0)
	if err != nil || selected != 1 {
		t.Fatalf("Choice = %d, %v", selected, err)
	}
	confirmed, err := prompt.Confirm("Write", false)
	if err != nil || !confirmed {
		t.Fatalf("Confirm = %t, %v", confirmed, err)
	}
	if !strings.Contains(out.String(), "Choose a number between 1 and 3.") {
		t.Fatal("an invalid choice was not reported")
	}
}

func TestPromptReportsEndedInput(t *testing.T) {
	prompt := NewPrompter(inputPipe(t, ""), &bytes.Buffer{})
	if _, err := prompt.Line("Apple ID"); !errors.Is(err, errNoInput) {
		t.Fatalf("error = %v, want errNoInput", err)
	}
}

func TestPromptChoiceRejectsAnEmptyMenu(t *testing.T) {
	prompt := NewPrompter(inputPipe(t, "\n"), &bytes.Buffer{})
	if _, err := prompt.Choice("Preset", nil, 0); err == nil {
		t.Fatal("an empty menu was accepted")
	}
}

func TestPipeIsNotATerminal(t *testing.T) {
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reader.Close() }()
	defer func() { _ = writer.Close() }()
	if isTerminal(reader.Fd()) {
		t.Fatal("a pipe was reported as a terminal")
	}
}
