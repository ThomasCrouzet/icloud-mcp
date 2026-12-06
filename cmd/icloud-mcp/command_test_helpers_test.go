package main

import (
	"os"
	"testing"
)

// commandStore is a secret store that records one save without any side
// effect.
type commandStore struct {
	kind   string
	source string
	fail   bool
	saved  bool
	secret string
}

func (c *commandStore) Kind() string             { return c.kind }
func (c *commandStore) CredentialSource() string { return c.source }
func (c *commandStore) Location() string         { return "the test store" }

func (c *commandStore) Save(_, secret string) error {
	if c.fail {
		return os.ErrPermission
	}
	c.saved, c.secret = true, secret
	return nil
}

// writeInput writes one standard input line set and returns the reader.
func writeInput(t *testing.T, text string) *os.File {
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
