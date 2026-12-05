package imapadapter

import (
	"errors"
	"net"
	"strconv"
	"strings"
	"sync/atomic"
)

const (
	maxSessionBytes = 4 * 1024 * 1024
	maxProtocolLine = 1024 * 1024
	// FETCH adds protocol lists around BODYSTRUCTURE's maximum MIME depth.
	maxProtocolDepth = 24
	maxProtocolLists = 512
	maxQuotedWire    = 2*4*1024 + 2
)

var errInboundLimit = errors.New("IMAP inbound limit exceeded")

// guardedConn rejects oversized sessions and deeply nested protocol lists
// before go-imap materializes recursive BODYSTRUCTURE values. Literal payloads
// are excluded from protocol nesting checks.
//
// The same byte scan can report completed protocol lines to one optional
// observation, which records the tagged status of one guarded STORE command.
// The observation never changes a byte, a limit, or an error. It is nil for
// every command except the guarded STORE it brackets.
type guardedConn struct {
	net.Conn
	total            int
	line             []byte
	literalRemaining int64
	depth            int
	lists            int
	quoted           bool
	quotedLength     int
	escaped          bool
	observation      atomic.Pointer[storeObservation]
	// greeting keeps a bounded prefix of the first protocol line. NewSession
	// reads it only after go-imap stopped reading.
	greeting atomic.Pointer[[]byte]
	greeted  bool
}

const maxGreetingRecord = 256

// firstLine returns the recorded greeting prefix, or nil.
func (c *guardedConn) firstLine() []byte {
	if line := c.greeting.Load(); line != nil {
		return *line
	}
	return nil
}

func newGuardedConn(conn net.Conn) *guardedConn {
	return &guardedConn{Conn: conn, line: make([]byte, 0, 4096)}
}

// watch scopes the wire observation to one command, or to no command.
func (c *guardedConn) watch(observation *storeObservation) {
	c.observation.Store(observation)
}

// Write forwards one outbound chunk and reports it to the active observation.
func (c *guardedConn) Write(p []byte) (int, error) {
	if observation := c.observation.Load(); observation != nil {
		observation.noteWrite(p)
	}
	return c.Conn.Write(p)
}

func (c *guardedConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	accepted := 0
	for accepted < n {
		if c.total >= maxSessionBytes {
			return accepted, errInboundLimit
		}
		b := p[accepted]
		c.total++
		accepted++
		if c.literalRemaining > 0 {
			c.literalRemaining--
			continue
		}
		if scanErr := c.scanProtocolByte(b); scanErr != nil {
			return accepted - 1, scanErr
		}
	}
	return n, err
}

func (c *guardedConn) scanProtocolByte(b byte) error {
	c.line = append(c.line, b)
	if len(c.line) > maxProtocolLine {
		return errInboundLimit
	}
	if c.quoted {
		c.quotedLength++
		if c.quotedLength > maxQuotedWire {
			return errInboundLimit
		}
		if c.escaped {
			c.escaped = false
		} else if b == '\\' {
			c.escaped = true
		} else if b == '"' {
			c.quoted = false
		}
	} else {
		switch b {
		case '"':
			c.quoted = true
			c.quotedLength = 0
		case '(':
			c.depth++
			c.lists++
			if c.depth > maxProtocolDepth {
				return errInboundLimit
			}
			if c.lists > maxProtocolLists {
				return errInboundLimit
			}
		case ')':
			c.depth--
			if c.depth < 0 {
				return errInboundLimit
			}
		}
	}
	if len(c.line) >= 2 && c.line[len(c.line)-2] == '\r' && b == '\n' {
		size, err := literalSize(c.line[:len(c.line)-2])
		if err != nil {
			return err
		}
		if !c.greeted {
			record := c.line[:len(c.line)-2]
			if len(record) > maxGreetingRecord {
				record = record[:maxGreetingRecord]
			}
			record = append([]byte(nil), record...)
			c.greeting.Store(&record)
			c.greeted = true
		}
		if c.literalRemaining == 0 {
			if observation := c.observation.Load(); observation != nil {
				observation.noteStatus(c.line[:len(c.line)-2])
			}
		}
		c.literalRemaining = size
		c.line = c.line[:0]
		c.quoted = false
		c.quotedLength = 0
		c.escaped = false
		if c.literalRemaining == 0 && c.depth == 0 {
			c.lists = 0
		}
	}
	return nil
}

func literalSize(line []byte) (int64, error) {
	s := string(line)
	end := strings.LastIndexByte(s, '}')
	if end <= 0 || end != len(s)-1 {
		return 0, nil
	}
	start := strings.LastIndexByte(s[:end], '{')
	if start < 0 {
		return 0, nil
	}
	number := strings.TrimSuffix(s[start+1:end], "+")
	size, err := strconv.ParseInt(number, 10, 64)
	if err != nil || size < 0 {
		return 0, nil
	}
	if size > maxSessionBytes {
		return 0, errInboundLimit
	}
	return size, nil
}
