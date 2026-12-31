package main

import (
	"fmt"
	"log/slog"
	"os"
	"path/filepath"

	tea "charm.land/bubbletea/v2"
	v3client "github.com/nutanix/ntnx-topo/internal/api/v3"
	"github.com/nutanix/ntnx-topo/internal/config"
	"github.com/nutanix/ntnx-topo/internal/logging"
	"github.com/nutanix/ntnx-topo/internal/ui"
	"github.com/sirupsen/logrus"
)

func openReportRequestLog() (*os.File, error) {
	const dir = "logs"
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(dir, "report-requests.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return nil, err
	}
	if err := f.Chmod(0o600); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

func main() {
	realStderr := os.Stderr

	appLog, err := logging.Open(logging.Dir)
	if err != nil {
		fmt.Fprintf(realStderr, "warning: cannot open log file: %v\n", err)
		slog.SetDefault(slog.New(slog.NewTextHandler(realStderr, nil)))
	} else {
		defer appLog.Close()
		slog.SetDefault(slog.New(appLog.Handler()))
		logrus.SetOutput(appLog.Raw())
		logrus.SetLevel(logrus.WarnLevel)
	}

	reportLogFile, err := openReportRequestLog()
	if err != nil {
		slog.Warn("cannot open report request log", "error", err)
	} else {
		defer reportLogFile.Close()
		v3client.SetReportRequestLogger(slog.New(slog.NewTextHandler(reportLogFile, nil)))
	}

	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintf(realStderr, "configuration error: %v\n", err)
		os.Exit(1)
	}

	// Redirect after config so startup errors still print. The v4 SDK logs
	// every HTTP call to stderr; that scrolled the TUI after each poll.
	if appLog != nil {
		if err := appLog.CaptureStderr(); err != nil {
			slog.Warn("cannot redirect stderr to the log", "error", err)
		}
	}

	slog.Info("starting Nutanix OneView",
		"pc_ip", cfg.PrismCentralIP,
		"pe_ip", cfg.PrismElementIP,
		"pc_count", len(cfg.PCEndpoints()),
		"needs_wizard", cfg.NeedsWizard(),
		"poll_interval", cfg.PollInterval,
		"tls_verified", !cfg.Insecure,
	)

	if cfg.Insecure {
		slog.Warn("TLS certificate verification is disabled; credentials are sent over an unverified connection. Pass --verify-tls to enable it.")
	}

	// Every other call this tool makes is a read. Generating a report is the
	// one exception, so it is recorded here rather than discovered later in
	// an audit log.
	slog.Info("reporting is available on Prism Central rows only (R); generating a report POSTs to Prism and needs report permissions")

	m := ui.NewRoot(cfg)
	p := tea.NewProgram(m)

	if _, err := p.Run(); err != nil {
		slog.Error("program error", "error", err)
		fmt.Fprintf(realStderr, "error: %v\n", err)
		os.Exit(1)
	}
}
