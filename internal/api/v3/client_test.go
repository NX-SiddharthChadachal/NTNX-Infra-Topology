package v3

import "testing"

// ClusterExtraFields must surface the cluster attributes the Config pane shows,
// skip blanks, and never emit a DHCP row (the v3 schema has no such field).
func TestClusterExtraFields(t *testing.T) {
	e := V3ClusterEntity{}
	e.Status.Resources = map[string]interface{}{
		"config": map[string]interface{}{
			"enabled_feature_list": []interface{}{"SHADOW_CLONES_ENABLED", "ACS_ENABLED"},
			"redundancy_factor":    2,
			"encryption_status":    "ENABLED",
			"timezone":             "Asia/Kolkata",
			"software_map": map[string]interface{}{
				"NCC": map[string]interface{}{"version": "ncc-4.6.1", "status": "INSTALLED"},
				"NOS": map[string]interface{}{"version": "6.5"},
			},
		},
		"network": map[string]interface{}{
			"ntp_server_ip_list":  []interface{}{"10.0.0.1", "10.0.0.2"},
			"name_server_ip_list": []interface{}{"8.8.8.8"},
			"smtp_server": map[string]interface{}{
				"type": "STARTTLS",
				"server": map[string]interface{}{
					"address": map[string]interface{}{"ip": "10.0.0.9"},
				},
			},
		},
	}

	got := map[string]string{}
	for _, f := range ClusterExtraFields(e) {
		got[f.Key] = f.Value
	}

	want := map[string]string{
		"enabled features":  "SHADOW_CLONES_ENABLED, ACS_ENABLED",
		"redundancy factor": "2",
		"encryption":        "ENABLED",
		"ncc version":       "ncc-4.6.1",
		"ntp":               "10.0.0.1, 10.0.0.2",
		"smtp":              "10.0.0.9 (STARTTLS)",
		"dns":               "8.8.8.8",
		"timezone":          "Asia/Kolkata",
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %q, want %q", k, got[k], v)
		}
	}
	if _, ok := got["dhcp"]; ok {
		t.Error("ClusterExtraFields must not emit a dhcp row")
	}
}

// A sparse entity must yield no rows rather than blank ones, and the extractor
// must fall back to spec.resources when status.resources is empty.
func TestClusterExtraFieldsBlanksAndSpecFallback(t *testing.T) {
	if got := ClusterExtraFields(V3ClusterEntity{}); len(got) != 0 {
		t.Errorf("empty entity produced %d rows, want 0", len(got))
	}

	e := V3ClusterEntity{}
	e.Spec.Resources = map[string]interface{}{
		"config": map[string]interface{}{"timezone": "UTC"},
	}
	out := ClusterExtraFields(e)
	if len(out) != 1 || out[0].Key != "timezone" || out[0].Value != "UTC" {
		t.Errorf("spec fallback = %+v, want a single timezone=UTC row", out)
	}
}
