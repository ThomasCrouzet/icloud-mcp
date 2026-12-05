package onboard

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
)

// errNoInput reports a closed or exhausted input stream.
var errNoInput = errors.New("input ended before an answer")

// Prompter reads one answer at a time from a terminal or a pipe.
type Prompter struct {
	in  *os.File
	out io.Writer
	buf *bufio.Reader
}

// NewPrompter returns a prompter over in that writes questions to out.
func NewPrompter(in *os.File, out io.Writer) *Prompter {
	return &Prompter{in: in, out: out, buf: bufio.NewReader(in)}
}

// Line asks a question and returns the trimmed answer.
func (p *Prompter) Line(question string) (string, error) {
	if err := p.write("%s: ", question); err != nil {
		return "", err
	}
	answer, err := p.line()
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(answer), nil
}

// Default asks a question and returns fallback for an empty answer.
func (p *Prompter) Default(question, fallback string) (string, error) {
	label := question
	if fallback != "" {
		label = fmt.Sprintf("%s [%s]", question, fallback)
	}
	answer, err := p.Line(label)
	if err != nil || answer == "" {
		return fallback, err
	}
	return answer, nil
}

// Secret asks for a value. A terminal does not echo the typed answer.
func (p *Prompter) Secret(question string) (string, error) {
	if err := p.write("%s: ", question); err != nil {
		return "", err
	}
	answer, err := p.secret()
	if err != nil {
		return "", err
	}
	return answer, nil
}

// Choice shows numbered options and returns the zero-based selection.
func (p *Prompter) Choice(question string, options []string, fallback int) (int, error) {
	if len(options) == 0 {
		return 0, errors.New("no option to choose from")
	}
	if err := p.write("%s\n", question); err != nil {
		return 0, err
	}
	for index, option := range options {
		if err := p.write("  %d) %s\n", index+1, option); err != nil {
			return 0, err
		}
	}
	for attempt := 0; attempt < 3; attempt++ {
		answer, err := p.Line(fmt.Sprintf("Number [%d]", fallback+1))
		if err != nil {
			return 0, err
		}
		if answer == "" {
			return fallback, nil
		}
		number, err := strconv.Atoi(answer)
		if err == nil && number >= 1 && number <= len(options) {
			return number - 1, nil
		}
		if err := p.write("Choose a number between 1 and %d.\n", len(options)); err != nil {
			return 0, err
		}
	}
	return 0, errors.New("no valid choice")
}

// Confirm asks a yes or no question.
func (p *Prompter) Confirm(question string, fallback bool) (bool, error) {
	label := "y/N"
	if fallback {
		label = "Y/n"
	}
	answer, err := p.Line(fmt.Sprintf("%s [%s]", question, label))
	if err != nil {
		return false, err
	}
	switch strings.ToLower(answer) {
	case "":
		return fallback, nil
	case "y", "yes":
		return true, nil
	case "n", "no":
		return false, nil
	default:
		return fallback, nil
	}
}

func (p *Prompter) secret() (string, error) {
	if p.in == nil || !isTerminal(p.in.Fd()) {
		line, err := p.line()
		return strings.TrimSpace(line), err
	}
	state, err := disableEcho(p.in.Fd())
	if err != nil {
		return "", err
	}
	defer restoreEcho(p.in.Fd(), state)
	line, err := p.line()
	if writeErr := p.write("\n"); writeErr != nil && err == nil {
		return "", writeErr
	}
	return strings.TrimSpace(line), err
}

func (p *Prompter) line() (string, error) {
	if p.buf == nil {
		return "", errNoInput
	}
	line, err := p.buf.ReadString('\n')
	if err != nil && line == "" {
		if errors.Is(err, io.EOF) {
			return "", errNoInput
		}
		return "", err
	}
	return strings.TrimRight(line, "\r\n"), nil
}

func (p *Prompter) write(format string, args ...any) error {
	if p.out == nil {
		return nil
	}
	_, err := fmt.Fprintf(p.out, format, args...)
	return err
}
