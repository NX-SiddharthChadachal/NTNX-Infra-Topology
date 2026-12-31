// Package logging writes the application's log files: one per day, split again
// at a size cap, with errors copied to a matching .ERR file. Older files are
// gzipped and eventually deleted.
package logging

import (
	"bufio"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	// Dir is where log files live, relative to the working directory.
	Dir = "logs"

	maxFileBytes  = 20 << 20
	compressAfter = 2  // full days a file stays uncompressed once its day ends
	deleteAfter   = 30 // days

	dirMode  os.FileMode = 0o700
	fileMode os.FileMode = 0o600

	dayLayout  = "2006-01-02"
	nameLayout = "2006-01-02-150405" // no colons: Windows forbids them
	nameSuffix = "-NTNX-OneView"
)

// ownFile matches only files this package created. logs/ is shared with other
// tools, whose files must never be compressed or deleted.
var ownFile = regexp.MustCompile(`^(\d{4}-\d{2}-\d{2})-\d{6}-NTNX-OneView\.(?:log|ERR)(\.gz(?:\.tmp-\d+)?)?$`)

// Logger is a rotating log file. Writing to it appends to the main log.
type Logger struct {
	dir      string
	maxBytes int64
	now      func() time.Time

	mu      sync.Mutex
	base    string // current file name without its extension
	day     string
	file    *os.File
	size    int64
	errFile *os.File // opened on the first error, so quiet days have no .ERR

	sweepMu sync.Mutex
	jobs    sync.WaitGroup
	closing atomic.Bool

	oldStderr  *os.File
	stderrPipe *os.File
	stderrDone chan struct{}
}

// Open starts logging in dir, continuing today's latest file if it has room.
func Open(dir string) (*Logger, error) {
	return open(dir, maxFileBytes, time.Now)
}

func open(dir string, maxBytes int64, now func() time.Time) (*Logger, error) {
	if err := os.MkdirAll(dir, dirMode); err != nil {
		return nil, err
	}
	l := &Logger{dir: dir, maxBytes: maxBytes, now: now}
	l.mu.Lock()
	defer l.mu.Unlock()
	if err := l.rotate(0); err != nil {
		return nil, err
	}
	return l, nil
}

// Handler is the slog handler: every level to the main log, errors to .ERR too.
func (l *Logger) Handler() slog.Handler {
	return slog.NewMultiHandler(
		slog.NewTextHandler(l, &slog.HandlerOptions{Level: slog.LevelDebug}),
		slog.NewTextHandler(writerFunc(l.writeErr), &slog.HandlerOptions{Level: slog.LevelError}),
	)
}

// Raw accepts already formatted lines from logrus and the Nutanix SDK, copying
// the ones marked as errors to .ERR.
func (l *Logger) Raw() io.Writer {
	return writerFunc(func(p []byte) (int, error) {
		n, err := l.Write(p)
		if err == nil && isErrorLine(string(p)) {
			_, err = l.writeErr(p)
		}
		return n, err
	})
}

// CaptureStderr sends os.Stderr to the log. It goes through a pipe because
// callers keep the *os.File they were given, which would pin them to one day's
// file.
func (l *Logger) CaptureStderr() error {
	r, w, err := os.Pipe()
	if err != nil {
		return err
	}
	l.oldStderr, l.stderrPipe, l.stderrDone = os.Stderr, w, make(chan struct{})
	os.Stderr = w
	go func() {
		defer close(l.stderrDone)
		defer r.Close()
		raw, br := l.Raw(), bufio.NewReader(r)
		for {
			line, err := br.ReadString('\n')
			if line != "" {
				// A failed write must not stop the reads: a full pipe would
				// block whoever is writing to stderr.
				_, _ = io.WriteString(raw, line)
			}
			if err != nil {
				return
			}
		}
	}()
	return nil
}

// Close restores stderr, waits for background work and closes the files.
func (l *Logger) Close() error {
	l.closing.Store(true)
	if l.stderrPipe != nil {
		os.Stderr = l.oldStderr
		l.stderrPipe.Close()
		<-l.stderrDone
		l.stderrPipe = nil
	}
	l.jobs.Wait()

	l.mu.Lock()
	defer l.mu.Unlock()
	return l.closeFiles()
}

// Write appends p to the main log, rotating first when the day has changed or
// p would push the file past the cap.
func (l *Logger) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.now().Format(dayLayout) != l.day || (l.size > 0 && l.size+int64(len(p)) > l.maxBytes) {
		// On failure keep using the old file: a late line beats a lost one.
		if err := l.rotate(int64(len(p))); err != nil && l.file == nil {
			return 0, err
		}
	}
	if l.file == nil {
		return 0, os.ErrClosed
	}
	n, err := l.file.Write(p)
	l.size += int64(n)
	return n, err
}

func (l *Logger) writeErr(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.file == nil {
		return 0, os.ErrClosed
	}
	if l.errFile == nil {
		f, err := os.OpenFile(filepath.Join(l.dir, l.base+".ERR"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, fileMode)
		if err != nil {
			return 0, err
		}
		l.errFile = f
	}
	return l.errFile.Write(p)
}

// rotate switches to a file for today with room for need more bytes, then
// starts a cleanup. The caller holds mu.
func (l *Logger) rotate(need int64) error {
	now := l.now()
	f, size, err := l.openFor(now, need)
	if err != nil {
		return err
	}
	_ = l.closeFiles()
	l.file, l.size, l.day = f, size, now.Format(dayLayout)
	l.base = strings.TrimSuffix(filepath.Base(f.Name()), ".log")

	if !l.closing.Load() {
		l.jobs.Add(1)
		go func() {
			defer l.jobs.Done()
			l.sweep(now)
		}()
	}
	return nil
}

func (l *Logger) openFor(now time.Time, need int64) (*os.File, int64, error) {
	// Glob sorts its results, and the names sort by time.
	today, err := filepath.Glob(filepath.Join(l.dir, now.Format(dayLayout)+"-*"+nameSuffix+".log"))
	if err != nil {
		return nil, 0, err
	}
	if len(today) > 0 {
		latest := today[len(today)-1]
		if info, err := os.Stat(latest); err == nil && info.Size()+need <= l.maxBytes {
			f, err := os.OpenFile(latest, os.O_WRONLY|os.O_APPEND, fileMode)
			return f, info.Size(), err
		}
	}
	// Two rotations within one second would collide, so take the next free one.
	for t := now; ; t = t.Add(time.Second) {
		path := filepath.Join(l.dir, t.Format(nameLayout)+nameSuffix+".log")
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY|os.O_APPEND, fileMode)
		if !errors.Is(err, fs.ErrExist) {
			return f, 0, err
		}
	}
}

func (l *Logger) closeFiles() error {
	var err error
	if l.file != nil {
		err = l.file.Close()
		l.file = nil
	}
	if l.errFile != nil {
		err = errors.Join(err, l.errFile.Close())
		l.errFile = nil
	}
	return err
}

// sweep compresses and deletes old files. Anything that fails, such as a file
// Windows still has locked, is left for the next sweep.
func (l *Logger) sweep(now time.Time) {
	l.sweepMu.Lock()
	defer l.sweepMu.Unlock()

	entries, err := os.ReadDir(l.dir)
	if err != nil {
		return
	}
	compressDay := now.AddDate(0, 0, -compressAfter-1).Format(dayLayout)
	deleteDay := now.AddDate(0, 0, -deleteAfter-1).Format(dayLayout)
	for _, e := range entries {
		if l.closing.Load() {
			return
		}
		m := ownFile.FindStringSubmatch(e.Name())
		if m == nil || !e.Type().IsRegular() {
			continue
		}
		day, ext, path := m[1], m[2], filepath.Join(l.dir, e.Name())
		switch {
		case day <= deleteDay:
			err = os.Remove(path)
		case day <= compressDay && ext == "":
			err = compress(path)
		default:
			continue
		}
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			fmt.Fprintf(l, "time=%s level=WARN msg=\"log cleanup failed\" file=%s error=%q\n",
				now.Format(time.RFC3339), e.Name(), err.Error())
		}
	}
}

// compress replaces path with path.gz. The original goes only once the archive
// is complete, so an interruption cannot lose a log.
func compress(path string) (err error) {
	src, err := os.Open(path)
	if err != nil {
		return err
	}
	defer src.Close()

	tmp, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".gz.tmp-*")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			tmp.Close()
			os.Remove(tmp.Name())
		}
	}()

	zw := gzip.NewWriter(tmp)
	if _, err = io.Copy(zw, src); err != nil {
		return err
	}
	if err = zw.Close(); err != nil {
		return err
	}
	if err = tmp.Close(); err != nil {
		return err
	}
	if err = os.Rename(tmp.Name(), path+".gz"); err != nil {
		return err
	}
	// Windows cannot delete a file that is still open.
	src.Close()
	return os.Remove(path)
}

// isErrorLine recognises the SDK's "<date> <time> ERROR - ..." and logrus's
// "time=... level=error ...". Only the level position counts, so a message that
// merely mentions an error is not copied.
func isErrorLine(s string) bool {
	f := strings.Fields(s)
	if len(f) > 1 && strings.HasPrefix(f[0], "time=") {
		return isErrorLevel(strings.TrimPrefix(f[1], "level="))
	}
	return len(f) > 2 && isErrorLevel(f[2])
}

func isErrorLevel(s string) bool {
	switch strings.ToUpper(s) {
	case "ERROR", "FATAL", "PANIC":
		return true
	}
	return false
}

type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(p []byte) (int, error) { return f(p) }
