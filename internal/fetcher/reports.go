package fetcher

import (
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	v3client "github.com/nutanix/ntnx-topo/internal/api/v3"
	"github.com/nutanix/ntnx-topo/internal/model"
)

// ReportsDir is where generated reports are written, relative to the working
// directory like logs/ and cache/. Tests override it.
var ReportsDir = "reports"

const (
	// reportDirMode and reportFileMode keep downloads owner-only. A report can
	// contain the same infrastructure detail as the cache, so it gets the same
	// treatment rather than the log file's 0644.
	reportDirMode  os.FileMode = 0o700
	reportFileMode os.FileMode = 0o600

	// reportPollEvery is how often a generation task is checked, and
	// reportPollFor caps the wait so a stuck task cannot leak a goroutine.
	reportPollEvery = 2 * time.Second
	reportPollFor   = 5 * time.Minute
)

// reportWriteMu serialises report writes, matching the cache package's habit.
var reportWriteMu sync.Mutex

// ReportsSupported reports whether host can serve the reporting API at all.
// Reporting lives on Prism Central only: a standalone Prism Element is reached
// over v2 and has no report endpoints, so the UI must not offer this for PEs.
func (f *Fetcher) ReportsSupported(host string) bool {
	src := f.sourceByHost(host)
	return src != nil && src.v3 != nil
}

// reportClient resolves the v3 client for host, which also enforces the
// credential rules: sourceByHost refuses a host we have no login of our own
// for rather than borrowing another PC's.
func (f *Fetcher) reportClient(host string) (*v3client.Client, error) {
	host = strings.TrimSpace(host)
	if host == "" {
		return nil, fmt.Errorf("no address for this Prism Central")
	}
	src := f.sourceByHost(host)
	if src == nil || src.v3 == nil {
		return nil, fmt.Errorf("no Prism Central API client for %s", host)
	}
	return src.v3, nil
}

// ListReportConfigs returns the report definitions on host. Synchronous: the
// UI calls it from a tea.Cmd, never from Update.
func (f *Fetcher) ListReportConfigs(host string) ([]v3client.ReportConfig, error) {
	c, err := f.reportClient(host)
	if err != nil {
		return nil, err
	}
	return c.ListReportConfigs()
}

// ListReportInstances returns the reports already generated on host.
func (f *Fetcher) ListReportInstances(host string) ([]v3client.ReportInstance, error) {
	c, err := f.reportClient(host)
	if err != nil {
		return nil, err
	}
	return c.ListReportInstances()
}

// DeleteReportInstance removes a generated report from host.
func (f *Fetcher) DeleteReportInstance(host, uuid string) error {
	c, err := f.reportClient(host)
	if err != nil {
		return err
	}
	return c.DeleteReportInstance(uuid)
}

// GenerateReport asks host to generate configUUID over the last rangeSecs and
// downloads the result, all in the background: generation takes Prism tens of
// seconds and the dashboard must stay responsive. Progress arrives through the
// snapshot's report fields.
func (f *Fetcher) GenerateReport(host, configUUID, name string, formats []string, rangeSecs int64) {
	f.reportWrites.Add(1)
	go func() {
		defer f.reportWrites.Done()
		paths, err := f.generateAndDownload(host, configUUID, name, formats, rangeSecs)
		if err != nil {
			f.reportFailed("report generation failed", err)
			return
		}
		f.reportSaved(paths)
	}()
}

// DownloadReport fetches an already-generated report in the background, saving
// every format the instance holds.
func (f *Fetcher) DownloadReport(host, instanceUUID, name string, formats []string) {
	f.reportWrites.Add(1)
	go func() {
		defer f.reportWrites.Done()
		f.setReport(model.ReportWorking, "downloading report")

		c, err := f.reportClient(host)
		if err != nil {
			f.reportFailed("report download failed", err)
			return
		}
		paths, err := f.downloadAll(c, instanceUUID, name, formats)
		if err != nil {
			f.reportFailed("report download failed", err)
			return
		}
		f.reportSaved(paths)
	}()
}

// waitReportWrites blocks until every background report job has finished.
// Tests use it; the running dashboard never needs to wait.
func (f *Fetcher) waitReportWrites() { f.reportWrites.Wait() }

func (f *Fetcher) generateAndDownload(host, configUUID, name string, formats []string, rangeSecs int64) ([]string, error) {
	c, err := f.reportClient(host)
	if err != nil {
		return nil, err
	}

	f.setReport(model.ReportWorking, "generating report")

	instanceUUID, taskUUID, err := c.GenerateReport(configUUID, name, formats, rangeSecs)
	if err != nil {
		return nil, err
	}

	// Prism answers with a task, an instance UUID, or both, depending on
	// version. Poll whichever we were given.
	switch {
	case taskUUID != "":
		resolved, err := f.awaitTask(c, taskUUID)
		if err != nil {
			return nil, err
		}
		if instanceUUID == "" {
			instanceUUID = resolved
		}
	case instanceUUID != "":
		if err := f.awaitInstance(c, instanceUUID); err != nil {
			return nil, err
		}
	default:
		return nil, fmt.Errorf("Prism accepted the request but named neither a task nor a report")
	}

	if instanceUUID == "" {
		return nil, fmt.Errorf("report generated but Prism did not say which instance")
	}
	return f.downloadAll(c, instanceUUID, name, formats)
}

// awaitTask polls a generation task to a terminal state and returns the report
// instance it created, if it named one.
func (f *Fetcher) awaitTask(c *v3client.Client, taskUUID string) (string, error) {
	deadline := time.Now().Add(reportPollFor)
	for {
		task, err := c.GetTask(taskUUID)
		if err != nil {
			return "", err
		}
		if task.Done() {
			if !task.OK() {
				detail := task.ErrorDetail
				if detail == "" {
					detail = task.Message
				}
				if detail == "" {
					detail = task.Status
				}
				return "", fmt.Errorf("%s: %s", strings.ToLower(task.Status), detail)
			}
			return task.Entities["report_instance"], nil
		}
		if msg := strings.TrimSpace(task.Message); msg != "" {
			f.setReport(model.ReportWorking, fmt.Sprintf("generating report · %s", msg))
		} else if task.Percent > 0 {
			f.setReport(model.ReportWorking, fmt.Sprintf("generating report · %d%%", task.Percent))
		}
		if time.Now().After(deadline) {
			return "", fmt.Errorf("gave up after %s waiting for the report", reportPollFor)
		}
		time.Sleep(reportPollEvery)
	}
}

// awaitInstance polls the instance itself, for the versions that return no task.
func (f *Fetcher) awaitInstance(c *v3client.Client, instanceUUID string) error {
	deadline := time.Now().Add(reportPollFor)
	for {
		inst, err := c.GetReportInstance(instanceUUID)
		if err != nil {
			return err
		}
		switch status := strings.ToUpper(inst.Status); {
		case status == "" || strings.Contains(status, "COMPLETE") || strings.Contains(status, "SUCCE"):
			// An empty generation_status means the version does not report one;
			// the instance existing is the best signal available.
			return nil
		case strings.Contains(status, "FAIL") || strings.Contains(status, "ABORT") || strings.Contains(status, "ERROR"):
			return fmt.Errorf("Prism reported generation %s", strings.ToLower(status))
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("gave up after %s waiting for the report", reportPollFor)
		}
		time.Sleep(reportPollEvery)
	}
}

// downloadAll fetches every requested format for one instance and returns the
// saved file paths. When nothing is requested it defaults to PDF.
func (f *Fetcher) downloadAll(c *v3client.Client, instanceUUID, name string, formats []string) ([]string, error) {
	if len(formats) == 0 {
		formats = []string{v3client.FormatPDF}
	}
	paths := make([]string, 0, len(formats))
	for _, format := range formats {
		path, err := f.download(c, instanceUUID, name, format)
		if err != nil {
			return nil, err
		}
		paths = append(paths, path)
	}
	return paths, nil
}

func (f *Fetcher) download(c *v3client.Client, instanceUUID, name, format string) (string, error) {
	data, _, err := c.DownloadInstance(v3client.DownloadKind(format), instanceUUID)
	if err != nil {
		return "", err
	}
	if len(data) == 0 {
		return "", fmt.Errorf("Prism returned an empty report")
	}
	path := reportPath(name, instanceUUID, format, time.Now())
	if err := writeReportFile(path, data); err != nil {
		return "", err
	}
	slog.Info("report saved", "path", path, "bytes", len(data))
	return path, nil
}

func (f *Fetcher) setReport(state model.ReportState, message string) {
	f.state.SetReportStatus(state, message)
	f.publish()
}

func (f *Fetcher) reportSaved(paths []string) {
	switch len(paths) {
	case 0:
		f.setReport(model.ReportSaved, "")
	case 1:
		f.setReport(model.ReportSaved, paths[0])
	default:
		f.setReport(model.ReportSaved, fmt.Sprintf("%s (+%d more)", paths[0], len(paths)-1))
	}
}

func (f *Fetcher) reportFailed(what string, err error) {
	slog.Error(what, "error", err)
	f.setReport(model.ReportFailed, err.Error())
}

// reportFileExt maps a generation format to a file extension.
func reportFileExt(format string) string {
	if strings.EqualFold(format, v3client.FormatCSV) {
		return ".csv"
	}
	return ".pdf"
}

// unsafeFileChars is everything we refuse to put in a file name. Report names
// come from the API, so they are untrusted: without this a name containing a
// path separator could steer the write outside ReportsDir.
var unsafeFileChars = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

// reportPath builds the destination file for a downloaded report.
func reportPath(name, instanceUUID, format string, now time.Time) string {
	return filepath.Join(ReportsDir, reportFileName(name, instanceUUID, format, now))
}

func reportFileName(name, instanceUUID, format string, now time.Time) string {
	slug := unsafeFileChars.ReplaceAllString(strings.TrimSpace(name), "-")
	slug = strings.Trim(slug, "-.")
	if len(slug) > 60 {
		slug = strings.Trim(slug[:60], "-.")
	}
	if slug == "" {
		slug = "report"
		if instanceUUID != "" {
			slug += "-" + unsafeFileChars.ReplaceAllString(instanceUUID, "")
		}
	}
	return fmt.Sprintf("%s-%s%s", slug, now.Format("2006-01-02-150405"), reportFileExt(format))
}

// writeReportFile writes b to path at 0600 via a temp file in the same
// directory, creating the directory 0700 only when a report is actually saved.
func writeReportFile(path string, b []byte) error {
	reportWriteMu.Lock()
	defer reportWriteMu.Unlock()

	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, reportDirMode); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if err := tmp.Chmod(reportFileMode); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, path)
}
