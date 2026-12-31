package v3

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"sync/atomic"
	"time"
)

// Report formats, as the API spells them.
const (
	FormatPDF = "PDF"
	FormatCSV = "CSV"
)

// Download kinds accepted by /reports/download/{type}/{uuid}.
const (
	DownloadPDF = "report_instance_pdf"
	DownloadCSV = "report_instance_csv"
)

// Task statuses. QUEUED and RUNNING are the only non-terminal ones.
const (
	TaskSucceeded = "SUCCEEDED"
	TaskFailed    = "FAILED"
	TaskAborted   = "ABORTED"
	TaskSuspended = "SUSPENDED"
)

// instanceTimeLayout is the format Prism accepts for data_start_time and
// data_end_time. The swagger is self-contradictory here: the human-readable
// description says UTC "%Y-%m-%d %H:%M:%S" (a space-separated form), but the
// machine schema declares "format": "date-time" (RFC 3339). A live Prism
// Central rejects the space-separated form with "End time parse error"; the
// known-good request body uses millisecond RFC 3339 in UTC, e.g.
// 2006-01-02T15:04:05.000Z, so that is what we send.
const instanceTimeLayout = "2006-01-02T15:04:05.000Z"

// apiVersion is the intentful API version these calls declare.
const apiVersion = "3.1.0"

// reportRequestLogger is configured by the application to write only report
// generation requests. It remains nil in tests and library use unless a
// caller explicitly enables it.
var reportRequestLogger atomic.Pointer[slog.Logger]

// SetReportRequestLogger sets the destination for outbound report-generation
// request details. Passing nil disables this dedicated log.
func SetReportRequestLogger(logger *slog.Logger) {
	reportRequestLogger.Store(logger)
}

// localTimezone returns the IANA name Prism should render the report in. The
// known-good request carries the caller's local zone (e.g. "Asia/Kolkata"); we
// fall back to UTC when the system zone is unnamed ("Local") or empty, since
// the data window itself is always sent in UTC.
func localTimezone() string {
	tz := time.Now().Location().String()
	if tz == "" || tz == "Local" {
		return "UTC"
	}
	return tz
}

// DownloadKind maps a generation format to the download type for that format.
func DownloadKind(format string) string {
	if strings.EqualFold(format, FormatCSV) {
		return DownloadCSV
	}
	return DownloadPDF
}

// ReportConfig is one report definition, reduced to what the UI shows.
type ReportConfig struct {
	UUID     string
	Name     string
	OutOfBox bool // a report Prism ships, as opposed to one somebody created
	State    string
}

// ReportInstance is one generated report.
type ReportInstance struct {
	UUID       string
	Name       string
	ConfigUUID string
	Status     string // generation_status
	Formats    []string
	CreatedAt  time.Time
}

// Task is a Prism task, reduced to what polling a report generation needs.
type Task struct {
	UUID        string
	Status      string
	Percent     int
	Message     string
	ErrorDetail string
	// Entities are the entity references the task produced, keyed by kind.
	// A finished report generation names the report_instance it created.
	Entities map[string]string
}

// Done reports whether the task has reached a terminal state.
func (t Task) Done() bool {
	switch strings.ToUpper(t.Status) {
	case TaskSucceeded, TaskFailed, TaskAborted, TaskSuspended:
		return true
	}
	return false
}

// OK reports whether the task finished successfully.
func (t Task) OK() bool { return strings.EqualFold(t.Status, TaskSucceeded) }

// ListReportConfigs returns the report configs defined on this Prism Central,
// including the ones it ships out of the box.
func (c *Client) ListReportConfigs() ([]ReportConfig, error) {
	body := ListRequest{Kind: "report_config", Length: 500}
	var resp reportConfigListResponse
	if _, err := c.base.DoJSON("POST", PathReportConfigsList, body, &resp); err != nil {
		return nil, err
	}
	out := make([]ReportConfig, 0, len(resp.Entities))
	for _, e := range resp.Entities {
		name := e.Status.Name
		if name == "" {
			name = e.Spec.Name
		}
		out = append(out, ReportConfig{
			UUID:     e.Metadata.UUID,
			Name:     name,
			OutOfBox: e.Status.Resources.OutOfBoxReport,
			State:    e.Status.State,
		})
	}
	return out, nil
}

// ListReportInstances returns the reports already generated here.
func (c *Client) ListReportInstances() ([]ReportInstance, error) {
	body := ListRequest{Kind: "report_instance", Length: 500}
	var resp reportInstanceListResponse
	if _, err := c.base.DoJSON("POST", PathReportInstancesList, body, &resp); err != nil {
		return nil, err
	}
	out := make([]ReportInstance, 0, len(resp.Entities))
	for _, e := range resp.Entities {
		out = append(out, instanceFrom(e))
	}
	return out, nil
}

// GetReportInstance fetches one generated report.
func (c *Client) GetReportInstance(uuid string) (ReportInstance, error) {
	if uuid == "" {
		return ReportInstance{}, fmt.Errorf("empty report instance uuid")
	}
	var e reportInstanceEntity
	if _, err := c.base.DoJSON("GET", fmt.Sprintf(PathReportInstanceGet, uuid), nil, &e); err != nil {
		return ReportInstance{}, err
	}
	return instanceFrom(e), nil
}

// GenerateReport asks Prism Central to generate a report from configUUID over
// the window ending now and starting rangeSecs earlier.
//
// This is the one write the tool makes. It returns the new instance UUID and,
// when Prism supplies one, the task to poll. Either may be empty: some versions
// answer with only a task, others with only the instance.
func (c *Client) GenerateReport(configUUID, name string, formats []string, rangeSecs int64) (instanceUUID, taskUUID string, err error) {
	if configUUID == "" {
		return "", "", fmt.Errorf("empty report config uuid")
	}
	if len(formats) == 0 {
		return "", "", fmt.Errorf("no report format selected")
	}
	if rangeSecs <= 0 {
		return "", "", fmt.Errorf("report window must be positive, got %ds", rangeSecs)
	}

	upper := make([]string, len(formats))
	for i, f := range formats {
		upper[i] = strings.ToUpper(f)
	}

	end := time.Now().UTC()
	start := end.Add(-time.Duration(rangeSecs) * time.Second)

	resources := map[string]any{
		"report_config_reference": map[string]any{
			"kind": "report_config",
			"uuid": configUUID,
		},
		"generation_format":  upper,
		"save_instance":      true,
		"data_start_time":    start.Format(instanceTimeLayout),
		"data_end_time":      end.Format(instanceTimeLayout),
		"timezone":           localTimezone(),
		"runtime_key_values": map[string]any{},
	}
	spec := map[string]any{"resources": resources}
	if name = strings.TrimSpace(name); name != "" {
		spec["name"] = name
	}
	body := map[string]any{
		"api_version": apiVersion,
		"metadata":    map[string]any{"kind": "report_instance"},
		"spec":        spec,
	}

	// Log the exact outbound payload to the dedicated report-request log so a
	// rejected generation can be diagnosed against what Prism received. The
	// body carries no credentials.
	if logger := reportRequestLogger.Load(); logger != nil {
		if payload, mErr := json.Marshal(body); mErr == nil {
			logger.Info("report request",
				"method", "POST",
				"path", PathReportInstances,
				"payload", string(payload))
		}
	}

	var resp reportInstanceCreateResponse
	if _, err := c.base.DoJSON("POST", PathReportInstances, body, &resp); err != nil {
		return "", "", err
	}
	return resp.Metadata.UUID, firstUUID(resp.Status.ExecutionContext.TaskUUID), nil
}

// DeleteReportInstance removes a generated report.
func (c *Client) DeleteReportInstance(uuid string) error {
	if uuid == "" {
		return fmt.Errorf("empty report instance uuid")
	}
	_, err := c.base.DoJSON("DELETE", fmt.Sprintf(PathReportInstanceGet, uuid), nil, nil)
	return err
}

// DownloadInstance fetches a generated report's bytes. kind is one of the
// Download* constants.
func (c *Client) DownloadInstance(kind, uuid string) (data []byte, contentType string, err error) {
	if uuid == "" {
		return nil, "", fmt.Errorf("empty report instance uuid")
	}
	if kind == "" {
		kind = DownloadPDF
	}
	return c.base.DoRaw("GET", fmt.Sprintf(PathReportDownload, kind, uuid), "")
}

// GetTask fetches one task, used to poll a report generation to completion.
func (c *Client) GetTask(uuid string) (Task, error) {
	if uuid == "" {
		return Task{}, fmt.Errorf("empty task uuid")
	}
	var t taskEntity
	if _, err := c.base.DoJSON("GET", fmt.Sprintf(PathTaskGet, uuid), nil, &t); err != nil {
		return Task{}, err
	}
	out := Task{
		UUID:        t.UUID,
		Status:      t.Status,
		Percent:     t.PercentageComplete,
		Message:     t.ProgressMessage,
		ErrorDetail: t.ErrorDetail,
	}
	if len(t.EntityReferenceList) > 0 {
		out.Entities = make(map[string]string, len(t.EntityReferenceList))
		for _, ref := range t.EntityReferenceList {
			if ref.Kind != "" && ref.UUID != "" {
				out.Entities[strings.ToLower(ref.Kind)] = ref.UUID
			}
		}
	}
	return out, nil
}

func instanceFrom(e reportInstanceEntity) ReportInstance {
	name := e.Status.Name
	if name == "" {
		name = e.Spec.Name
	}
	res := e.Status.Resources
	if res.ReportConfigRef.UUID == "" && e.Spec.Resources.ReportConfigRef.UUID != "" {
		res.ReportConfigRef = e.Spec.Resources.ReportConfigRef
	}
	if len(res.GenerationFormat) == 0 {
		res.GenerationFormat = e.Spec.Resources.GenerationFormat
	}
	return ReportInstance{
		UUID:       e.Metadata.UUID,
		Name:       name,
		ConfigUUID: res.ReportConfigRef.UUID,
		Status:     res.GenerationStatus,
		Formats:    res.GenerationFormat,
		CreatedAt:  e.Metadata.CreationTime,
	}
}

// firstUUID reads a task_uuid that Prism returns either as a bare string or as
// an array of strings depending on version, the same string-or-collection
// looseness the registration parsing in internal/api/prism already handles.
func firstUUID(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var one string
	if err := json.Unmarshal(raw, &one); err == nil {
		return one
	}
	var many []string
	if err := json.Unmarshal(raw, &many); err == nil && len(many) > 0 {
		return many[0]
	}
	return ""
}

// Wire types. These decode only the fields the UI needs, like the rest of this
// package.

type reportConfigListResponse struct {
	Entities []reportConfigEntity `json:"entities"`
}

type reportConfigEntity struct {
	Metadata V3EntityMetadata `json:"metadata"`
	Spec     struct {
		Name string `json:"name"`
	} `json:"spec"`
	Status struct {
		Name      string `json:"name"`
		State     string `json:"state"`
		Resources struct {
			OutOfBoxReport bool `json:"out_of_box_report"`
		} `json:"resources"`
	} `json:"status"`
}

type reportInstanceListResponse struct {
	Entities []reportInstanceEntity `json:"entities"`
}

type reportInstanceEntity struct {
	Metadata reportInstanceMetadata `json:"metadata"`
	Spec     struct {
		Name      string                 `json:"name"`
		Resources reportInstanceResource `json:"resources"`
	} `json:"spec"`
	Status struct {
		Name      string                 `json:"name"`
		State     string                 `json:"state"`
		Resources reportInstanceResource `json:"resources"`
	} `json:"status"`
}

type reportInstanceMetadata struct {
	UUID         string    `json:"uuid"`
	Kind         string    `json:"kind"`
	CreationTime time.Time `json:"creation_time"`
}

type reportInstanceResource struct {
	ReportConfigRef  V3ClusterRef `json:"report_config_reference"`
	GenerationStatus string       `json:"generation_status"`
	GenerationFormat []string     `json:"generation_format"`
}

type reportInstanceCreateResponse struct {
	Metadata reportInstanceMetadata `json:"metadata"`
	Status   struct {
		State            string `json:"state"`
		ExecutionContext struct {
			TaskUUID json.RawMessage `json:"task_uuid"`
		} `json:"execution_context"`
	} `json:"status"`
}

type taskEntity struct {
	UUID                string      `json:"uuid"`
	Status              string      `json:"status"`
	PercentageComplete  int         `json:"percentage_complete"`
	ProgressMessage     string      `json:"progress_message"`
	ErrorDetail         string      `json:"error_detail"`
	EntityReferenceList []reference `json:"entity_reference_list"`
}

type reference struct {
	Kind string `json:"kind"`
	UUID string `json:"uuid"`
	Name string `json:"name"`
}
