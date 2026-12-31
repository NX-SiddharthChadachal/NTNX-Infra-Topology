package v3

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

// testClient points a v3 client at srv instead of a real Prism on 9440.
func testClient(t *testing.T, srv *httptest.Server) *Client {
	t.Helper()
	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatalf("parse test server URL: %v", err)
	}
	c := NewClient(u.Hostname(), "admin", "pw", true, 5*time.Second)
	c.base.Port = u.Port()
	return c
}

// Prism returns task_uuid as a bare string in some versions and as an array in
// others, the same looseness internal/api/prism already copes with.
func TestFirstUUIDAcceptsStringOrArray(t *testing.T) {
	cases := map[string]string{
		`"abc-123"`:            "abc-123",
		`["abc-123","def"]`:    "abc-123",
		`[]`:                   "",
		`null`:                 "",
		`{"uuid":"abc"}`:       "",
		`"  "`:                 "  ",
		`["only"]`:             "only",
		`12345`:                "",
		`"0e09cf83-ac68-4f28"`: "0e09cf83-ac68-4f28",
	}
	for raw, want := range cases {
		if got := firstUUID(json.RawMessage(raw)); got != want {
			t.Errorf("firstUUID(%s) = %q, want %q", raw, got, want)
		}
	}
	if got := firstUUID(nil); got != "" {
		t.Errorf("firstUUID(nil) = %q, want empty", got)
	}
}

func TestDownloadKind(t *testing.T) {
	cases := map[string]string{
		FormatPDF: DownloadPDF,
		FormatCSV: DownloadCSV,
		"csv":     DownloadCSV,
		"pdf":     DownloadPDF,
		"":        DownloadPDF, // default rather than an empty URL segment
		"xlsx":    DownloadPDF,
	}
	for format, want := range cases {
		if got := DownloadKind(format); got != want {
			t.Errorf("DownloadKind(%q) = %q, want %q", format, got, want)
		}
	}
}

func TestTaskTerminalStates(t *testing.T) {
	cases := []struct {
		status   string
		done, ok bool
	}{
		{"QUEUED", false, false},
		{"RUNNING", false, false},
		{"SUCCEEDED", true, true},
		{"succeeded", true, true},
		{"FAILED", true, false},
		{"ABORTED", true, false},
		{"SUSPENDED", true, false},
		{"", false, false},
	}
	for _, tc := range cases {
		task := Task{Status: tc.status}
		if got := task.Done(); got != tc.done {
			t.Errorf("Task{%q}.Done() = %v, want %v", tc.status, got, tc.done)
		}
		if got := task.OK(); got != tc.ok {
			t.Errorf("Task{%q}.OK() = %v, want %v", tc.status, got, tc.ok)
		}
	}
}

func TestListReportConfigs(t *testing.T) {
	const body = `{"entities":[
	  {"metadata":{"uuid":"cfg-1","kind":"report_config"},
	   "status":{"name":"Cluster Efficiency Summary","state":"COMPLETE",
	             "resources":{"out_of_box_report":true}}},
	  {"metadata":{"uuid":"cfg-2","kind":"report_config"},
	   "spec":{"name":"Nightly Ops"},
	   "status":{"state":"COMPLETE","resources":{}}}
	]}`

	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != PathReportConfigsList {
			t.Errorf("path = %q, want %q", r.URL.Path, PathReportConfigsList)
		}
		if r.Method != "POST" {
			t.Errorf("method = %q, want POST", r.Method)
		}
		if _, _, ok := r.BasicAuth(); !ok {
			t.Error("request carried no basic auth")
		}
		w.Write([]byte(body))
	}))
	defer srv.Close()

	configs, err := testClient(t, srv).ListReportConfigs()
	if err != nil {
		t.Fatalf("ListReportConfigs: %v", err)
	}
	if len(configs) != 2 {
		t.Fatalf("got %d configs, want 2", len(configs))
	}
	if configs[0].Name != "Cluster Efficiency Summary" || !configs[0].OutOfBox {
		t.Errorf("first config = %+v, want the built-in one", configs[0])
	}
	// The name is only in spec for the second entity, so the status/spec
	// fallback has to work.
	if configs[1].Name != "Nightly Ops" {
		t.Errorf("second config name = %q, want the spec fallback %q", configs[1].Name, "Nightly Ops")
	}
	if configs[1].OutOfBox {
		t.Error("a user-created config must not be marked built-in")
	}
}

func TestGenerateReportRequestAndResponse(t *testing.T) {
	var got map[string]any
	var gotBody string
	var logBuf bytes.Buffer
	SetReportRequestLogger(slog.New(slog.NewJSONHandler(&logBuf, nil)))
	defer SetReportRequestLogger(nil)

	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != PathReportInstances {
			t.Errorf("path = %q, want %q", r.URL.Path, PathReportInstances)
		}
		b, _ := io.ReadAll(r.Body)
		gotBody = string(b)
		if err := json.Unmarshal(b, &got); err != nil {
			t.Errorf("request body is not JSON: %v", err)
		}
		w.WriteHeader(http.StatusAccepted)
		w.Write([]byte(`{"metadata":{"uuid":"inst-9"},
		                 "status":{"state":"PENDING",
		                           "execution_context":{"task_uuid":["task-7"]}}}`))
	}))
	defer srv.Close()

	instanceUUID, taskUUID, err := testClient(t, srv).GenerateReport("cfg-1", "Weekly Ops", []string{FormatPDF, FormatCSV}, 7*24*60*60)
	if err != nil {
		t.Fatalf("GenerateReport: %v", err)
	}
	if instanceUUID != "inst-9" {
		t.Errorf("instance = %q, want inst-9", instanceUUID)
	}
	if taskUUID != "task-7" {
		t.Errorf("task = %q, want task-7 (from the array form)", taskUUID)
	}

	var logged map[string]any
	if err := json.Unmarshal(logBuf.Bytes(), &logged); err != nil {
		t.Fatalf("report request log is not JSON: %v", err)
	}
	if logged["method"] != "POST" || logged["path"] != PathReportInstances {
		t.Errorf("logged request = %v %v, want POST %s", logged["method"], logged["path"], PathReportInstances)
	}
	if logged["payload"] != gotBody {
		t.Errorf("logged payload differs from request body\nlogged: %v\nsent:   %s", logged["payload"], gotBody)
	}
	lowerLog := strings.ToLower(logBuf.String())
	if strings.Contains(lowerLog, "password") || strings.Contains(lowerLog, "authorization") {
		t.Error("report request log must not contain credentials")
	}

	spec, _ := got["spec"].(map[string]any)
	res, _ := spec["resources"].(map[string]any)
	if res == nil {
		t.Fatalf("request had no spec.resources: %v", got)
	}
	ref, _ := res["report_config_reference"].(map[string]any)
	if ref["uuid"] != "cfg-1" || ref["kind"] != "report_config" {
		t.Errorf("config reference = %v, want cfg-1/report_config", ref)
	}
	formats, _ := res["generation_format"].([]any)
	if len(formats) != 2 || formats[0] != FormatPDF || formats[1] != FormatCSV {
		t.Errorf("generation_format = %v, want [PDF CSV]", formats)
	}
	if spec["name"] != "Weekly Ops" {
		t.Errorf("spec.name = %v, want Weekly Ops", spec["name"])
	}
	if _, ok := res["runtime_key_values"].(map[string]any); !ok {
		t.Errorf("runtime_key_values missing or wrong type: %v", res["runtime_key_values"])
	}
	if tz, _ := res["timezone"].(string); tz == "" {
		t.Errorf("timezone missing: %v", res["timezone"])
	}
	// The window must be sent as millisecond RFC 3339 UTC (schema
	// "format": "date-time"). A live Prism rejects the space-separated
	// "%Y-%m-%d %H:%M:%S" form with "End time parse error".
	start, _ := res["data_start_time"].(string)
	end, _ := res["data_end_time"].(string)
	for _, stamp := range []string{start, end} {
		if _, err := time.Parse(instanceTimeLayout, stamp); err != nil {
			t.Errorf("timestamp %q is not in %q layout: %v", stamp, instanceTimeLayout, err)
		}
		if !strings.Contains(stamp, "T") || !strings.HasSuffix(stamp, "Z") || !strings.Contains(stamp, ".") {
			t.Errorf("timestamp %q is not millisecond RFC 3339 UTC", stamp)
		}
	}
	st, _ := time.Parse(instanceTimeLayout, start)
	en, _ := time.Parse(instanceTimeLayout, end)
	if d := en.Sub(st); d < 6*24*time.Hour || d > 8*24*time.Hour {
		t.Errorf("window is %s, want about 7 days", d)
	}
}

func TestGenerateReportRejectsBadInput(t *testing.T) {
	c := NewClient("127.0.0.1", "admin", "pw", true, time.Second)
	if _, _, err := c.GenerateReport("", "", []string{FormatPDF}, 3600); err == nil {
		t.Error("an empty config uuid must be refused before any request")
	}
	if _, _, err := c.GenerateReport("cfg-1", "", nil, 3600); err == nil {
		t.Error("an empty format set must be refused before any request")
	}
	if _, _, err := c.GenerateReport("cfg-1", "", []string{FormatPDF}, 0); err == nil {
		t.Error("a non-positive window must be refused before any request")
	}
}

func TestGetTaskCollectsEntities(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/api/nutanix/v3/tasks/") {
			t.Errorf("path = %q, want a task path", r.URL.Path)
		}
		w.Write([]byte(`{"uuid":"task-7","status":"SUCCEEDED","percentage_complete":100,
		                 "progress_message":"done","entity_reference_list":[
		                   {"kind":"Report_Instance","uuid":"inst-9"},
		                   {"kind":"cluster","uuid":"cl-1"}]}`))
	}))
	defer srv.Close()

	task, err := testClient(t, srv).GetTask("task-7")
	if err != nil {
		t.Fatalf("GetTask: %v", err)
	}
	if !task.Done() || !task.OK() {
		t.Errorf("task = %+v, want done and OK", task)
	}
	// Kinds are lowercased on the way in so lookups do not depend on casing.
	if task.Entities["report_instance"] != "inst-9" {
		t.Errorf("entities = %v, want report_instance inst-9", task.Entities)
	}
}

func TestDownloadInstanceReturnsBytesAndType(t *testing.T) {
	const pdf = "%PDF-1.4 fake report"
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		want := "/api/nutanix/v3/reports/download/" + DownloadPDF + "/inst-9"
		if r.URL.Path != want {
			t.Errorf("path = %q, want %q", r.URL.Path, want)
		}
		w.Header().Set("Content-Type", "application/pdf")
		w.Write([]byte(pdf))
	}))
	defer srv.Close()

	data, contentType, err := testClient(t, srv).DownloadInstance(DownloadPDF, "inst-9")
	if err != nil {
		t.Fatalf("DownloadInstance: %v", err)
	}
	if string(data) != pdf {
		t.Errorf("body = %q, want %q", data, pdf)
	}
	if contentType != "application/pdf" {
		t.Errorf("content type = %q, want application/pdf", contentType)
	}
}

func TestDownloadInstanceSurfacesHTTPError(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		w.Write([]byte(`{"state":"ERROR"}`))
	}))
	defer srv.Close()

	if _, _, err := testClient(t, srv).DownloadInstance(DownloadPDF, "missing"); err == nil {
		t.Fatal("a 404 download must be an error")
	}
	if _, _, err := testClient(t, srv).DownloadInstance(DownloadPDF, ""); err == nil {
		t.Error("an empty uuid must be refused before any request")
	}
}

func TestInstanceFromFallsBackToSpec(t *testing.T) {
	var e reportInstanceEntity
	const body = `{"metadata":{"uuid":"inst-1","creation_time":"2026-10-31T01:40:00Z"},
	               "spec":{"name":"Nightly","resources":{
	                 "report_config_reference":{"uuid":"cfg-2","kind":"report_config"},
	                 "generation_format":["CSV"]}},
	               "status":{"resources":{"generation_status":"COMPLETED"}}}`
	if err := json.Unmarshal([]byte(body), &e); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	inst := instanceFrom(e)
	if inst.Name != "Nightly" {
		t.Errorf("name = %q, want the spec fallback", inst.Name)
	}
	if inst.ConfigUUID != "cfg-2" {
		t.Errorf("config uuid = %q, want the spec fallback cfg-2", inst.ConfigUUID)
	}
	if len(inst.Formats) != 1 || inst.Formats[0] != FormatCSV {
		t.Errorf("formats = %v, want [CSV] from spec", inst.Formats)
	}
	if inst.Status != "COMPLETED" {
		t.Errorf("status = %q, want COMPLETED", inst.Status)
	}
	if inst.CreatedAt.IsZero() {
		t.Error("creation_time did not decode")
	}
}
