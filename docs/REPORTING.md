# Reporting — swagger findings and what shipped

Source: [../swaggers/swagger.json](../swaggers/swagger.json), the Nutanix Intentful API
(`"title": "Nutanix Intentful API"`, `"version": "3.1.0"`, `basePath: /api/nutanix/v3`,
HTTPS with Basic Auth). Everything below is from the `reports` tag in that file.

## Why this is Prism Central only

`report_configs` and `report_instances` are Prism Central entities. A standalone Prism
Element is reached over v2 in this tool and has no reporting endpoints at all. So the
Reports overlay opens on **PC and AZ rows only**; pressing `R` on a Prism Element row
refuses with an explanation rather than opening something that could only fail.

An AZ is a Prism Central too, so it qualifies. It just has to be logged in first
(`enter` on the row), because discovered addresses are untrusted — see finding 1 in
[SECURITY_REVIEW.md](SECURITY_REVIEW.md).

## The endpoints

| Endpoint | Method | What it does | In the MVP |
|---|---|---|---|
| `/report_configs/list` | POST | List report definitions. Each carries `out_of_box_report`, so Prism's predefined reports are usable immediately | yes |
| `/report_configs/{uuid}` | GET | One definition's detail | not needed yet |
| `/report_configs` | POST | Create a definition | no, needs template authoring |
| `/report_configs/{uuid}` | PUT / DELETE | Edit or remove a definition | no |
| `/report_instances` | POST | **Generate** a report from a definition. Returns `202` plus a task and/or the new instance UUID | yes |
| `/report_instances/list` | POST | List generated reports | yes |
| `/report_instances/{uuid}` | GET | One generated report, including `generation_status` | yes, for polling |
| `/report_instances/{uuid}` | DELETE | Remove a generated report | yes |
| `/reports/download/{type}/{uuid}` | GET | Download bytes. `type` is `report_instance`, `report_instance_pdf`, `report_instance_csv` or `logo` | yes |
| `/reports/notify` | POST | Email generated reports to recipients | no |
| `/reports/upload/{type}` | POST | Upload a logo | no |
| `/tasks/{uuid}` | GET | Poll the generation task | yes |
| `/common_report_configs` | CRUD | Shared/common definitions | no |
| `/capacity_planning/reports` | POST/GET | Scenario summary PDF, keyed by `scenario_uuid` | no |

## Schema notes that mattered

- **`generation_format`** is an array with enum `PDF` and `CSV`. The overlay lets the user pick
  PDF, CSV, or both (the `f` key cycles the three choices); each selected format is downloaded.
- The known-good request body also carries **`spec.name`**, **`spec.resources.timezone`** (the
  caller's local IANA zone, falling back to UTC) and **`spec.resources.runtime_key_values: {}`**;
  the data window is sent as millisecond RFC 3339 UTC (`2006-01-02T15:04:05.000Z`).
- **`data_start_time` / `data_end_time`**: the swagger is self-contradictory here. The
  human-readable description says UTC `%Y-%m-%d %H:%M:%S` (space-separated), but the machine
  schema declares `"format": "date-time"` (RFC 3339). A **live Prism Central rejects the
  space-separated form with HTTP 400 `"End time parse error"`**, so the authoritative format
  is **millisecond RFC 3339 UTC** (`2006-01-02T15:04:05.000Z`). `instanceTimeLayout` is pinned
  to that, and a test asserts the window format. Each outbound generation request is recorded
  in `logs/report-requests.log` with its HTTP method, API path and exact JSON payload so a
  rejection can be diagnosed against what Prism received. This dedicated log is owner-only
  and contains no credentials.
- **`report_config_reference`** is a standard `{kind, uuid}` reference and is the only
  required field in a `report_instance` spec.
- **`task.status`** enum is `QUEUED`, `RUNNING`, `SUCCEEDED`, `ABORTED`, `SUSPENDED`,
  `FAILED`. Only the last four are terminal.
- **`task.entity_reference_list`** names what the task produced; a finished generation names
  the `report_instance`.
- **`task_uuid`** comes back as a bare string on some versions and an array on others, the
  same looseness `internal/api/prism` already handles for registrations. `firstUUID` accepts
  both.
- **`report_template`** (`template_rows`, `sections`, `report_customization`) is the reason
  creating a definition is out of scope: it is a deeply nested layout description, which is a
  feature of its own rather than part of a first version.

## What shipped

Press `R` on a Prism Central or AZ row:

- **Definitions tab** — every report config on that PC, with Prism's own marked `built-in`.
  Pick a format (`f` toggles PDF/CSV) and a data window (`←`/`→` for last 24 hours, 7 days or
  30 days), then `enter` to generate.
- **Generated tab** (`tab`) — reports already generated there. `enter` downloads one, `x`
  deletes one, `r` reloads.
- Generation runs in the background: the footer shows `working on the report` in blue with
  Prism's own progress message, then `report saved · <path>` in green, or the reason in red.
  The dashboard stays usable throughout.
- Downloads land in `reports/` next to the working directory, named
  `<report-name>-<date>-<time>.pdf|csv`.

### Generation is the one write this tool makes

Every other call is a GET or a `/list` POST. `POST /report_instances` creates something, so
it needs a Prism account with report permissions — a read-only account will be refused by
Prism. The overlay says so above the generate action, `main.go` records it in the log at
startup, and [SECURITY_REVIEW.md](SECURITY_REVIEW.md) carries it as a finding.

## Deferred, in rough order of usefulness

1. **Create a definition** by cloning an existing one and changing name, format and schedule.
   Much cheaper than authoring `report_template` from nothing, and probably covers most of
   what people want.
2. **Scheduling** (`schedule`, plus `retention_policy` and `notification_policy` on the
   config) so reports generate themselves.
3. **Email** via `/reports/notify` with a recipient list.
4. **Full template authoring** — rows, sections and customization.
5. **Capacity planning** PDFs via `/capacity_planning/reports`.
6. **Logo upload** via `/reports/upload/logo`.
