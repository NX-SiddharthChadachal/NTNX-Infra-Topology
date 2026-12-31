package logging

import (
	"compress/gzip"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *clock) set(t time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = t
}

func at(day, hour, min, sec int) time.Time {
	return time.Date(2026, 12, day, hour, min, sec, 0, time.Local)
}

func openTest(t *testing.T, dir string, max int64, c *clock) *Logger {
	t.Helper()
	l, err := open(dir, max, c.now)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	return l
}

func read(t *testing.T, dir, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func exists(dir, name string) bool {
	_, err := os.Stat(filepath.Join(dir, name))
	return err == nil
}

func TestRotatesAtMidnight(t *testing.T) {
	dir, c := t.TempDir(), &clock{t: at(30, 23, 59, 59)}
	l := openTest(t, dir, 1000, c)
	fmt.Fprintln(l, "before")
	c.set(at(31, 0, 0, 0))
	fmt.Fprintln(l, "after")

	if got := read(t, dir, "2026-12-30-235959-NTNX-OneView.log"); got != "before\n" {
		t.Errorf("old day = %q", got)
	}
	if got := read(t, dir, "2026-12-31-000000-NTNX-OneView.log"); got != "after\n" {
		t.Errorf("new day = %q", got)
	}
}

func TestRotatesAtSizeCap(t *testing.T) {
	dir, c := t.TempDir(), &clock{t: at(31, 1, 0, 0)}
	l := openTest(t, dir, 10, c)
	for range 3 {
		fmt.Fprint(l, "12345678") // two would exceed 10 bytes
	}
	files, _ := filepath.Glob(filepath.Join(dir, "*.log"))
	if len(files) != 3 {
		t.Fatalf("got %v, want 3 files even within one second", files)
	}
	for _, f := range files {
		if got := read(t, dir, filepath.Base(f)); got != "12345678" {
			t.Errorf("%s = %q", f, got)
		}
	}
}

func TestRestartContinuesTodaysFile(t *testing.T) {
	dir, c := t.TempDir(), &clock{t: at(31, 1, 0, 0)}
	l := openTest(t, dir, 1000, c)
	fmt.Fprint(l, "one ")
	l.Close()
	c.set(at(31, 9, 0, 0))
	fmt.Fprint(openTest(t, dir, 1000, c), "two")

	if got := read(t, dir, "2026-12-31-010000-NTNX-OneView.log"); got != "one two" {
		t.Errorf("log = %q", got)
	}
}

func TestErrorsGoToBothFiles(t *testing.T) {
	dir, c := t.TempDir(), &clock{t: at(31, 1, 0, 0)}
	l := openTest(t, dir, 1<<20, c)
	const base = "2026-12-31-010000-NTNX-OneView"
	log := slog.New(l.Handler())

	log.Debug("dbg")
	log.Info("inf")
	log.Warn("wrn", "note", "level=ERROR")
	io.WriteString(l.Raw(), "2026-12-31 01:00:00.000Z INFO - GET /ERROR\n")
	if exists(dir, base+".ERR") {
		t.Fatal(".ERR must not exist before the first error")
	}

	log.Error("app failure")
	io.WriteString(l.Raw(), "2026-12-31 01:00:00.000Z ERROR - sdk failure\n")
	io.WriteString(l.Raw(), "time=\"2026-12-31T01:00:00Z\" level=error msg=\"logrus failure\"\n")

	main, errs := read(t, dir, base+".log"), read(t, dir, base+".ERR")
	for _, s := range []string{"dbg", "inf", "wrn", "app failure", "sdk failure", "logrus failure"} {
		if !strings.Contains(main, s) {
			t.Errorf("main log is missing %q", s)
		}
	}
	if n := strings.Count(errs, "\n"); n != 3 {
		t.Errorf(".ERR has %d lines, want the 3 failures:\n%s", n, errs)
	}
}

func TestCaptureStderrFollowsRotation(t *testing.T) {
	dir, c := t.TempDir(), &clock{t: at(30, 12, 0, 0)}
	l := openTest(t, dir, 1000, c)
	original := os.Stderr
	if err := l.CaptureStderr(); err != nil {
		t.Fatal(err)
	}
	held := os.Stderr // the SDK keeps the handle it saw at startup
	c.set(at(31, 0, 0, 0))
	fmt.Fprintln(held, "from sdk")
	l.Close()

	if os.Stderr != original {
		t.Error("Close did not restore stderr")
	}
	if got := read(t, dir, "2026-12-31-000000-NTNX-OneView.log"); got != "from sdk\n" {
		t.Errorf("log = %q", got)
	}
}

func TestSweep(t *testing.T) {
	dir, c := t.TempDir(), &clock{t: at(31, 1, 0, 0)}
	l := openTest(t, dir, 1000, c)
	l.jobs.Wait()

	const s = "-120000-NTNX-OneView"
	foreign := []string{"nutanix-mcp-20261027-212225-028471.log", "report-requests.log", "2026-10-01.log"}
	for _, n := range append([]string{
		"2026-12-29" + s + ".log", "2026-12-28" + s + ".log", "2026-12-28" + s + ".ERR",
		"2026-12-01" + s + ".log.gz", "2026-11-30" + s + ".log.gz", "2026-11-30" + s + ".ERR.gz.tmp-123",
	}, foreign...) {
		if err := os.WriteFile(filepath.Join(dir, n), []byte("body of "+n), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	l.sweep(c.now())

	for _, n := range append([]string{"2026-12-29" + s + ".log", "2026-12-01" + s + ".log.gz"}, foreign...) {
		if got := read(t, dir, n); got != "body of "+n {
			t.Errorf("%s was changed", n)
		}
	}
	for _, n := range []string{"2026-12-28" + s + ".log", "2026-12-28" + s + ".ERR"} {
		if exists(dir, n) {
			t.Errorf("%s should have been replaced by its archive", n)
		}
		f, err := os.Open(filepath.Join(dir, n+".gz"))
		if err != nil {
			t.Fatal(err)
		}
		zr, err := gzip.NewReader(f)
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(zr)
		f.Close()
		if err != nil || string(b) != "body of "+n {
			t.Errorf("%s.gz = %q, %v", n, b, err)
		}
	}
	for _, n := range []string{"2026-11-30" + s + ".log.gz", "2026-11-30" + s + ".ERR.gz.tmp-123"} {
		if exists(dir, n) {
			t.Errorf("%s is past retention and should be gone", n)
		}
	}
}

func TestConcurrentWritesLoseNothing(t *testing.T) {
	dir, c := t.TempDir(), &clock{t: at(31, 1, 0, 0)}
	l := openTest(t, dir, 500, c)
	var wg sync.WaitGroup
	for range 10 {
		wg.Go(func() {
			for range 50 {
				fmt.Fprintln(l, "a whole line")
			}
		})
	}
	wg.Wait()
	l.Close()

	files, _ := filepath.Glob(filepath.Join(dir, "*.log"))
	n := 0
	for _, f := range files {
		body := read(t, dir, filepath.Base(f))
		if len(body) > 500 {
			t.Errorf("%s exceeds the cap", f)
		}
		n += strings.Count(body, "a whole line\n")
	}
	if n != 500 {
		t.Errorf("found %d lines, want 500", n)
	}
}
