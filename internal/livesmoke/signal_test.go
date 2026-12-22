package livesmoke

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/ThomasCrouzet/icloud-mcp/internal/icloud"
)

const signalHelperVariable = "ICLOUD_MCP_LIVESMOKE_SIGNAL_HELPER"

// signalCalendar is the fake calendar of the helper process. Its create never
// answers, as when a signal arrives with the request in flight. Its delete is
// slow, so that a second signal can arrive in the middle of the cleanup.
type signalCalendar struct {
	Calendar
	name string
}

func (c *signalCalendar) CreateCalendar(ctx context.Context, nc *icloud.NewCalendar) (string, error) {
	c.name = nc.Name
	fmt.Println("FAKE create calendar " + nc.Name)
	fmt.Println("FAKE ready")
	<-ctx.Done()
	return "", ctx.Err()
}

func (c *signalCalendar) ListCalendars(context.Context) ([]icloud.Calendar, error) {
	return []icloud.Calendar{
		{Name: "pre-existing calendar", Path: "/cal/pre-existing/"},
		{Name: c.name, Path: "/cal/" + c.name + "/"},
	}, nil
}

func (c *signalCalendar) DeleteCalendar(ctx context.Context, path string, _ *icloud.DeleteCalendarOptions) (icloud.DeleteCalendarResult, error) {
	fmt.Println("FAKE delete start " + path)
	select {
	case <-time.After(700 * time.Millisecond):
	case <-ctx.Done():
		fmt.Println("FAKE delete aborted")
		return icloud.DeleteCalendarResult{}, ctx.Err()
	}
	fmt.Println("FAKE deleted " + path)
	return icloud.DeleteCalendarResult{}, nil
}

// TestSignalHelperProcess is the child of the subprocess tests below. It does
// nothing in a normal run.
func TestSignalHelperProcess(t *testing.T) {
	if os.Getenv(signalHelperVariable) != "1" {
		t.Skip("helper process of the signal tests")
	}
	logf := func(format string, args ...any) { fmt.Printf("LOG "+format+"\n", args...) }
	report := RunLocal(context.Background(), Services{Calendar: &signalCalendar{}}, "icloud-mcp-test-5151aaaa", logf)
	fmt.Print(report.String())
}

func TestInterruptedRunCleansUpAndSurvivesASecondSignal(t *testing.T) {
	for _, sig := range []syscall.Signal{syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP} {
		t.Run(sig.String(), func(t *testing.T) {
			// The test re-runs its own binary as the suite process. The suite
			// holds no credential and the fake holds no socket.
			// os.StartProcess, not os/exec: the network guard allows os/exec in no test.
			readEnd, writeEnd, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = readEnd.Close() }()
			binary, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			proc, err := os.StartProcess(binary, []string{binary, "-test.run=^TestSignalHelperProcess$", "-test.count=1"}, &os.ProcAttr{
				Env:   append(os.Environ(), signalHelperVariable+"=1"),
				Files: []*os.File{nil, writeEnd, os.Stderr},
			})
			_ = writeEnd.Close()
			if err != nil {
				t.Fatal(err)
			}
			watchdog := time.AfterFunc(40*time.Second, func() { _ = proc.Kill() })
			defer watchdog.Stop()
			out := readEnd

			lines := make(chan string, 64)
			go func() {
				defer close(lines)
				scanner := bufio.NewScanner(out)
				for scanner.Scan() {
					lines <- scanner.Text()
				}
			}()
			var seen []string
			waitFor := func(prefix string) {
				t.Helper()
				for line := range lines {
					seen = append(seen, line)
					if strings.HasPrefix(line, prefix) {
						return
					}
				}
				t.Fatalf("the process ended before %q; output:\n%s", prefix, strings.Join(seen, "\n"))
			}
			waitFor("FAKE ready")
			if err := proc.Signal(sig); err != nil {
				t.Fatal(err)
			}
			waitFor("FAKE delete start")
			if err := proc.Signal(sig); err != nil { // the second signal, in the middle of the cleanup
				t.Fatal(err)
			}
			for line := range lines {
				seen = append(seen, line)
			}
			state, err := proc.Wait()
			if err != nil || !state.Success() {
				t.Fatalf("the process did not end normally after the signals (%v, %v); output:\n%s", state, err, strings.Join(seen, "\n"))
			}
			text := strings.Join(seen, "\n")
			runLine, createLine := strings.Index(text, "LOG run icloud-mcp-test-5151aaaa"), strings.Index(text, "FAKE create calendar")
			if runLine < 0 || createLine < 0 || runLine > createLine {
				t.Fatalf("the run name is not logged before the first create:\n%s", text)
			}
			for _, want := range []string{
				"FAKE deleted /cal/icloud-mcp-test-5151aaaa/",
				"FAIL run stopped before the end (canceled)",
				"PASS cleanup calendar icloud-mcp-test-5151aaaa",
			} {
				if !strings.Contains(text, want) {
					t.Fatalf("output lacks %q:\n%s", want, text)
				}
			}
			for _, bad := range []string{"LEFTOVER", "FAKE delete aborted", "pre-existing"} {
				if strings.Contains(text, bad) {
					t.Fatalf("output holds %q:\n%s", bad, text)
				}
			}
		})
	}
}

func TestRunLocalLogsTheRunNameBeforeTheFirstCreate(t *testing.T) {
	var events []string
	calendar := &orderCalendar{events: &events}
	RunLocal(context.Background(), Services{Calendar: calendar}, "icloud-mcp-test-0a0a0a0a", func(format string, args ...any) {
		events = append(events, "log "+fmt.Sprintf(format, args...))
	})
	if len(events) < 2 || !strings.HasPrefix(events[0], "log run icloud-mcp-test-0a0a0a0a") || events[1] != "create" {
		t.Fatalf("events = %v, want the run name logged before the first create", events)
	}
	if !strings.Contains(events[0], NamePrefix) {
		t.Fatalf("the log line does not tell how to find a leftover: %q", events[0])
	}
}

type orderCalendar struct {
	Calendar
	events *[]string
}

func (c *orderCalendar) CreateCalendar(context.Context, *icloud.NewCalendar) (string, error) {
	*c.events = append(*c.events, "create")
	return "", fmt.Errorf("stop here")
}

func (c *orderCalendar) ListCalendars(context.Context) ([]icloud.Calendar, error) { return nil, nil }
