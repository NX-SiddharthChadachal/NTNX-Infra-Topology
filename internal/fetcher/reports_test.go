package fetcher

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nutanix/ntnx-topo/internal/api"
	v3client "github.com/nutanix/ntnx-topo/internal/api/v3"
	"github.com/nutanix/ntnx-topo/internal/config"
	"github.com/nutanix/ntnx-topo/internal/model"
)

// reportFetcher wires a Fetcher to srv and redirects report writes into a temp
// directory, so no test ever writes into the repository.
func reportFetcher(t *testing.T, srv *httptest.Server) (*Fetcher, string, string) {
	t.Helper()

	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatalf("parse test server URL: %v", err)
	}

	// The API port is hardcoded to 9440 in production; point it at the test
	// server for the duration of this test.
	prevPort := api.DefaultPort
	api.DefaultPort = u.Port()
	t.Cleanup(func() { api.DefaultPort = prevPort })

	dir := t.TempDir()
	prevDir := ReportsDir
	ReportsDir = filepath.Join(dir, "reports")
	t.Cleanup(func() { ReportsDir = prevDir })

	host := u.Hostname()
	f := New(&config.Config{
		PrismCentrals:  []config.PrismEndpoint{{IP: host, Username: "admin", Password: "pw"}},
		PollInterval:   time.Hour,
		RequestTimeout: 5 * time.Second,
		Insecure:       true,
	}, make(chan model.StateSnapshot, 32))

	return f, host, ReportsDir
}

// drain empties the update channel so a publish can never block the goroutine
// under test.
func drain(f *Fetcher) chan struct{} {
	done := make(chan struct{})
	go func() {
		for {
			select {
			case <-f.UpdateCh:
			case <-done:
				return
			}
		}
	}()
	return done
}

// A generation that Prism answers with a task: POST, poll until SUCCEEDED,
// then download and write the file.
func TestGenerateReportPollsTaskThenDownloads(t *testing.T) {
	var polls int32
	const pdf = "%PDF-1.4 generated"

	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == v3client.PathReportInstances && r.Method == "POST":
			w.WriteHeader(http.StatusAccepted)
			fmt.Fprint(w, `{"metadata":{"uuid":"inst-9"},
			                "status":{"execution_context":{"task_uuid":"task-7"}}}`)
		case strings.HasPrefix(r.URL.Path, "/api/nutanix/v3/tasks/"):
			// First poll is still running, second succeeds, so the polling
			// loop is genuinely exercised rather than short-circuited.
			if atomic.AddInt32(&polls, 1) == 1 {
				fmt.Fprint(w, `{"uuid":"task-7","status":"RUNNING","percentage_complete":40}`)
				return
			}
			fmt.Fprint(w, `{"uuid":"task-7","status":"SUCCEEDED",
			                "entity_reference_list":[{"kind":"report_instance","uuid":"inst-9"}]}`)
		case strings.Contains(r.URL.Path, "/reports/download/"):
			w.Header().Set("Content-Type", "application/pdf")
			fmt.Fprint(w, pdf)
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	f, host, dir := reportFetcher(t, srv)
	stop := drain(f)
	defer close(stop)

	f.GenerateReport(host, "cfg-1", "Cluster Efficiency Summary", []string{v3client.FormatPDF}, 24*60*60)
	f.waitReportWrites()

	snap := f.state.Snapshot()
	if snap.ReportState != model.ReportSaved {
		t.Fatalf("report state = %v (%q), want ReportSaved", snap.ReportState, snap.ReportMessage)
	}
	if atomic.LoadInt32(&polls) < 2 {
		t.Errorf("task was polled %d times, want at least 2", polls)
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read reports dir: %v", err)
	}
	if len(entries) != 1 {
		t.Fatalf("got %d files in %s, want 1", len(entries), dir)
	}
	name := entries[0].Name()
	if !strings.HasSuffix(name, ".pdf") {
		t.Errorf("file %q should end in .pdf", name)
	}
	if !strings.HasPrefix(name, "Cluster-Efficiency-Summary-") {
		t.Errorf("file %q should start from the report name", name)
	}

	full := filepath.Join(dir, name)
	if snap.ReportMessage != full {
		t.Errorf("footer path = %q, want %q", snap.ReportMessage, full)
	}
	body, err := os.ReadFile(full)
	if err != nil {
		t.Fatalf("read report: %v", err)
	}
	if string(body) != pdf {
		t.Errorf("file contents = %q, want the downloaded bytes", body)
	}

	// Reports can carry the same infrastructure detail as the cache, so they
	// must be owner-only rather than the log file's 0644.
	info, err := os.Stat(full)
	if err != nil {
		t.Fatalf("stat report: %v", err)
	}
	if perm := info.Mode().Perm(); perm != reportFileMode {
		t.Errorf("report mode = %v, want %v", perm, reportFileMode)
	}
	if di, err := os.Stat(dir); err == nil {
		if perm := di.Mode().Perm(); perm != reportDirMode {
			t.Errorf("reports dir mode = %v, want %v", perm, reportDirMode)
		}
	}
}

// A version that returns no task: fall back to polling the instance itself.
func TestGenerateReportFallsBackToInstancePolling(t *testing.T) {
	var gets int32

	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == v3client.PathReportInstances && r.Method == "POST":
			w.WriteHeader(http.StatusAccepted)
			fmt.Fprint(w, `{"metadata":{"uuid":"inst-5"},"status":{}}`)
		case strings.Contains(r.URL.Path, "/reports/download/"):
			fmt.Fprint(w, "col-a,col-b\n1,2\n")
		case strings.HasPrefix(r.URL.Path, "/api/nutanix/v3/report_instances/"):
			if atomic.AddInt32(&gets, 1) == 1 {
				fmt.Fprint(w, `{"metadata":{"uuid":"inst-5"},
				                "status":{"resources":{"generation_status":"IN_PROGRESS"}}}`)
				return
			}
			fmt.Fprint(w, `{"metadata":{"uuid":"inst-5"},
			                "status":{"resources":{"generation_status":"COMPLETED"}}}`)
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	f, host, dir := reportFetcher(t, srv)
	stop := drain(f)
	defer close(stop)

	f.GenerateReport(host, "cfg-2", "Nightly Ops", []string{v3client.FormatCSV}, 7*24*60*60)
	f.waitReportWrites()

	if snap := f.state.Snapshot(); snap.ReportState != model.ReportSaved {
		t.Fatalf("report state = %v (%q), want ReportSaved", snap.ReportState, snap.ReportMessage)
	}
	if atomic.LoadInt32(&gets) < 2 {
		t.Errorf("instance was polled %d times, want at least 2", gets)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 || !strings.HasSuffix(entries[0].Name(), ".csv") {
		t.Errorf("want one .csv file, got %v", entries)
	}
}

// A failed task must surface the reason and write nothing.
func TestGenerateReportReportsTaskFailure(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == v3client.PathReportInstances:
			w.WriteHeader(http.StatusAccepted)
			fmt.Fprint(w, `{"metadata":{"uuid":"inst-1"},
			                "status":{"execution_context":{"task_uuid":"task-bad"}}}`)
		case strings.HasPrefix(r.URL.Path, "/api/nutanix/v3/tasks/"):
			fmt.Fprint(w, `{"uuid":"task-bad","status":"FAILED","error_detail":"no data in window"}`)
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
	}))
	defer srv.Close()

	f, host, dir := reportFetcher(t, srv)
	stop := drain(f)
	defer close(stop)

	f.GenerateReport(host, "cfg-1", "Nightly", []string{v3client.FormatPDF}, 3600)
	f.waitReportWrites()

	snap := f.state.Snapshot()
	if snap.ReportState != model.ReportFailed {
		t.Fatalf("report state = %v, want ReportFailed", snap.ReportState)
	}
	if !strings.Contains(snap.ReportMessage, "no data in window") {
		t.Errorf("message = %q, want Prism's error detail", snap.ReportMessage)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Errorf("a failed report must not create %s", dir)
	}
}

// Reporting is a Prism Central feature. A host we have no v3 client for must be
// refused, which is also what keeps a PE out.
func TestReportsSupportedOnlyForKnownPrismCentrals(t *testing.T) {
	f := testFetcher(t, time.Second,
		config.PrismEndpoint{IP: "10.0.0.1", Username: "admin", Password: "pw"},
	)
	if !f.ReportsSupported("10.0.0.1") {
		t.Error("a configured Prism Central must support reports")
	}
	if f.ReportsSupported("10.99.99.99") {
		t.Error("a host we have no credentials for must not claim report support")
	}
	if f.ReportsSupported("") {
		t.Error("an empty host must not claim report support")
	}

	if _, err := f.ListReportConfigs(""); err == nil {
		t.Error("listing configs with no address must fail")
	}
	if _, err := f.ListReportConfigs("10.99.99.99"); err == nil {
		t.Error("listing configs for an unknown host must fail rather than borrow credentials")
	}
}

func TestReportFileName(t *testing.T) {
	now := time.Date(2026, 10, 31, 1, 40, 5, 0, time.UTC)

	cases := []struct {
		name, uuid, format string
		wantPrefix         string
		wantSuffix         string
	}{
		{"Cluster Efficiency Summary", "u1", v3client.FormatPDF, "Cluster-Efficiency-Summary-", ".pdf"},
		{"Nightly Ops", "u2", v3client.FormatCSV, "Nightly-Ops-", ".csv"},
		{"", "u3", v3client.FormatPDF, "report-u3-", ".pdf"},
		// A name from the API is untrusted: path separators must not survive,
		// and the leading separators are trimmed rather than left as dashes.
		{"../../etc/passwd", "u4", v3client.FormatPDF, "etc-passwd-", ".pdf"},
		{"weird/name:with*chars", "u5", v3client.FormatCSV, "weird-name-with-chars-", ".csv"},
	}
	for _, tc := range cases {
		got := reportFileName(tc.name, tc.uuid, tc.format, now)
		if !strings.HasPrefix(got, tc.wantPrefix) {
			t.Errorf("reportFileName(%q) = %q, want prefix %q", tc.name, got, tc.wantPrefix)
		}
		if !strings.HasSuffix(got, tc.wantSuffix) {
			t.Errorf("reportFileName(%q) = %q, want suffix %q", tc.name, got, tc.wantSuffix)
		}
		if strings.ContainsAny(got, `/\`) {
			t.Errorf("reportFileName(%q) = %q, must not contain a path separator", tc.name, got)
		}
	}

	// The name is bounded so a pathological API name cannot blow the limit.
	long := reportFileName(strings.Repeat("a", 500), "u6", v3client.FormatPDF, now)
	if len(long) > 120 {
		t.Errorf("file name is %d chars, want it bounded", len(long))
	}
}

func TestReportPathStaysInReportsDir(t *testing.T) {
	prev := ReportsDir
	ReportsDir = filepath.Join(t.TempDir(), "reports")
	defer func() { ReportsDir = prev }()

	path := reportPath("../escape", "u1", v3client.FormatPDF, time.Now())
	if filepath.Dir(path) != ReportsDir {
		t.Errorf("report path %q escaped %q", path, ReportsDir)
	}
}
