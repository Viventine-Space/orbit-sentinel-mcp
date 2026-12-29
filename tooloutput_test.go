package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// newTestSession connects an in-memory MCP client to a server whose REST API
// is api.
func newTestSession(t *testing.T, api http.Handler) *mcp.ClientSession {
	t.Helper()
	srv := httptest.NewServer(api)
	t.Cleanup(srv.Close)
	server := newServer(&APIClient{BaseURL: srv.URL, HTTPClient: srv.Client()})
	st, ct := mcp.NewInMemoryTransports()
	ctx := context.Background()
	ss, err := server.Connect(ctx, st, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ss.Close() })
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "0"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	return cs
}

func callText(t *testing.T, cs *mcp.ClientSession, tool string, args map[string]any) string {
	t.Helper()
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: tool, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", tool, err)
	}
	var b strings.Builder
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			b.WriteString(tc.Text)
		}
	}
	return b.String()
}

func jsonAPI(body any) http.Handler {
	b, _ := json.Marshal(body)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(b)
	})
}

// secRows is the shape of the 708 KB response: 500 8-Ks with 1,000-character
// excerpts (BUGLIST day-3 #21).
func secRows(n int) map[string]any {
	rows := make([]map[string]any, n)
	for i := range rows {
		rows[i] = map[string]any{
			"form_type": "8-K", "filed_date": "2025-03-01", "accession_number": fmt.Sprintf("0001-25-%06d", i),
			"filing_url": "https://www.sec.gov/Archives/edgar/data/1/000125" + strconv.Itoa(i) + ".htm",
			"items":      []string{"7.01", "9.01"}, "text_excerpt": strings.Repeat("Material event. ", 63),
			"company": "Example Space Corp", "ticker": "EXSP", "cik": "1234567",
		}
	}
	return map[string]any{"results": rows, "total": 1234}
}

func satRows(n int) map[string]any {
	rows := make([]map[string]any, n)
	for i := range rows {
		rows[i] = map[string]any{
			"name": fmt.Sprintf("STARLINK-%d", i), "norad_cat_id": 44000 + i, "cospar_id": "2019-029A",
			"operator_name": "SpaceX", "operator_country": "US", "orbit_class": "LEO", "object_type": "PAYLOAD",
			"orbital_status": "ON_ORBIT", "launch_date": "2019-05-24", "entity_id": "0b8f5d1e-6a0c-4f7e-9d3c-1a2b3c4d5e6f",
			"purpose": strings.Repeat("Communications ", 20),
		}
	}
	return map[string]any{"results": rows, "total": 9000}
}

// cellSep matches a column separator: a pipe not escaped by a backslash.
var cellSep = regexp.MustCompile(`(^|[^\\])\|`)

var omittedRe = regexp.MustCompile(`(\d+) rows omitted`)

// An oversize list keeps the total on its first line, stays under the cap and
// says how many rows it left out; shown plus omitted is every returned row.
func TestOversizeListIsCappedWithTotalFirst(t *testing.T) {
	for _, tc := range []struct {
		tool  string
		body  map[string]any
		total string
		idRe  string
	}{
		{"search_sec_filings", secRows(500), "1234", `0001-25-\d{6}`},
		{"search_satellites", satRows(500), "9000", `STARLINK-\d+`},
	} {
		text := callText(t, newTestSession(t, jsonAPI(tc.body)), tc.tool, map[string]any{"limit": 500})
		if len(text) > maxToolOutputBytes {
			t.Errorf("%s: %d bytes, want <= %d", tc.tool, len(text), maxToolOutputBytes)
		}
		first, _, _ := strings.Cut(text, "\n")
		if !strings.Contains(first, tc.total) {
			t.Errorf("%s: first line %q does not carry total %s", tc.tool, first, tc.total)
		}
		m := omittedRe.FindStringSubmatch(text)
		if m == nil {
			t.Fatalf("%s: no omitted-rows note in output ending %q", tc.tool, text[max(0, len(text)-200):])
		}
		omitted, _ := strconv.Atoi(m[1])
		shown := len(regexp.MustCompile(tc.idRe).FindAllString(text, -1))
		if shown+omitted != 500 || shown < 100 {
			t.Errorf("%s: shown %d + omitted %d, want 500 with at least 100 shown", tc.tool, shown, omitted)
		}
	}
}

// Every tool's output passes the same final guard, including the custom
// formatters (here a filing with a 1 MB summary).
func TestEveryToolOutputIsCapped(t *testing.T) {
	big := strings.Repeat("x", 1<<20)
	text := callText(t, newTestSession(t, jsonAPI(map[string]any{
		"id": "f1", "source_agency": "FCC", "source_id": "SAT-LOA-1", "filing_type": "OTHER",
		"status": "FILED", "extraction_status": "completed", "summary": big,
	})), "get_filing_detail", map[string]any{"id": "f1"})
	if len(text) > maxToolOutputBytes || !strings.Contains(text, "truncated") {
		t.Fatalf("filing detail: %d bytes, want <= %d with a truncation note", len(text), maxToolOutputBytes)
	}
}

func TestFilingDetailListsFCCDecisions(t *testing.T) {
	filing := map[string]any{"id": "f1", "source_agency": "FCC", "source_id": "SES-STA-1", "filing_type": "OTHER", "status": "GRANTED"}
	detail := func() string {
		return callText(t, newTestSession(t, jsonAPI(filing)), "get_filing_detail", map[string]any{"id": "f1"})
	}
	if text := detail(); strings.Contains(text, "FCC Decisions") {
		t.Errorf("a filing without decisions has the section:\n%s", text)
	}
	ds := []map[string]any{
		{"record_number": "PC1", "date": "2023-07-12", "filename": "Grant|1.pdf", "fcc_url": "https://fcc.example/d1", "attachment_id": "a1", "page_count": 2,
			"names_other_filing": "SES-STA-2"},
		{"record_number": "PC2"},
	}
	filing["fcc_decisions"] = ds
	text := detail()
	for _, want := range []string{
		`| 2023-07-12 | Grant\|1.pdf | 2 | https://fcc.example/d1 | names SES-STA-2, not this filing |`,
		"| not given by the FCC | none listed (record PC2) | - | - | - |",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in:\n%s", want, text)
		}
	}
	for range 23 {
		ds = append(ds, map[string]any{"record_number": "PC3"})
	}
	filing["fcc_decisions"] = ds
	if text := detail(); !strings.Contains(text, "... and 5 more decision documents") {
		t.Errorf("long list not cut:\n%s", text)
	}
}

// A joint filing lists every filer in its detail, and says in a list how many
// there are besides the one shown.
func TestJointFilers(t *testing.T) {
	filing := map[string]any{"id": "f1", "source_agency": "FCC", "source_id": "ECFS-1", "filing_type": "COMMENT", "status": "UNKNOWN",
		"applicant": map[string]any{"id": "e1", "canonical_name": "Acme Inc."}}
	detail := func() string {
		return callText(t, newTestSession(t, jsonAPI(filing)), "get_filing_detail", map[string]any{"id": "f1"})
	}
	if text := detail(); strings.Contains(text, "Filed Jointly") || !strings.Contains(text, "## Applicant\nAcme Inc.") {
		t.Errorf("a filing with one filer:\n%s", text)
	}
	fs := []map[string]any{{"name": "Acme|Inc.", "entity_id": "e1"}, {"name": "Jane Doe", "title": "General Counsel"}}
	filing["filers"] = fs
	text := detail()
	for _, want := range []string{"## Filed Jointly By (2)", `| Acme\|Inc. | - | e1 |`, "| Jane Doe | General Counsel | - |"} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in:\n%s", want, text)
		}
	}
	if strings.Contains(text, "## Applicant") {
		t.Errorf("a joint filing also names one applicant:\n%s", text)
	}
	for range 53 {
		fs = append(fs, map[string]any{"name": "Signatory"})
	}
	filing["filers"] = fs
	if text := detail(); !strings.Contains(text, "... and 5 more filers") {
		t.Errorf("long list not cut:\n%s", text)
	}

	row := func(n int) map[string]any {
		return map[string]any{"id": "f1", "source_id": "ECFS-1", "applicant_name": "Acme", "filer_count": n}
	}
	text = callText(t, newTestSession(t, jsonAPI(map[string]any{
		"data":       []any{row(0), row(2), row(9)},
		"pagination": map[string]any{"page": 1, "per_page": 20, "total": 3, "total_pages": 1},
	})), "search_filings", map[string]any{"q": "x"})
	for _, want := range []string{"| Acme |", "| Acme and 1 other |", "| Acme and 8 others |"} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in:\n%s", want, text)
		}
	}
}

func TestFormatRowsSmallCountAndOtherShapes(t *testing.T) {
	small := formatRows(json.RawMessage(`{"results":[{"a":1},{"a":2}],"total":2}`), nil)
	if !strings.HasPrefix(small, "Total matches: 2. Showing 2 rows.\n") || strings.Contains(small, "omitted") ||
		!strings.Contains(small, `{"a":1}`+"\n"+`{"a":2}`) {
		t.Errorf("small list:\n%s", small)
	}
	count := formatRows(json.RawMessage(`{"results":[],"total":12345}`), satelliteTable)
	if count != "Total matches: 12345. No rows returned.\n" {
		t.Errorf("count_only: %q", count)
	}
	ms := formatRows(json.RawMessage(`{"count":1,"milestones":[{"call_sign":"S1"}],"total":40}`), nil)
	if !strings.HasPrefix(ms, "Total matches: 40. Showing 1 rows.\ncount: 1\n") || !strings.Contains(ms, `"call_sign":"S1"`) {
		t.Errorf("milestones:\n%s", ms)
	}
	gs := formatRows(json.RawMessage(`{"groups":[{"key":"HI","call_signs":62}],"group_by":"state","source":"fcc_ibfs","total":62}`), groundStationTable)
	if !strings.Contains(gs, `group_by: "state"`) || !strings.Contains(gs, `{"key":"HI","call_signs":62}`) {
		t.Errorf("groups:\n%s", gs)
	}
	if got := formatRows(json.RawMessage(`{"entity":{"id":"e1"}}`), nil); got != formatJSON(json.RawMessage(`{"entity":{"id":"e1"}}`)) {
		t.Errorf("non-list response must pretty-print as before: %q", got)
	}
}

func TestRowTablesKeepIDs(t *testing.T) {
	cases := []struct {
		name string
		t    *rowTable
		row  string
		want []string
	}{
		{"sec", secTable, `{"form_type":"8-K","filed_date":"2025-03-01","accession_number":"0001-25-000001","filing_url":"https://sec.gov/x","items":["7.01"],"text_excerpt":"Line one|two","company":"AST SpaceMobile","ticker":"ASTS","cik":"1780312","entity_id":"e-1"}`,
			[]string{"| 2025-03-01 | - | 8-K | AST SpaceMobile | ASTS | 1780312 | 7.01 | 0001-25-000001 | https://sec.gov/x | e-1 | Line one\\|two |"}},
		{"satellite", satelliteTable, `{"name":"STARLINK-1007","norad_cat_id":44713,"cospar_id":"2019-074A","operator_name":"SpaceX","operator_country":"US","orbit_class":"LEO","perigee_km":540.4,"apogee_km":551,"inclination_deg":53.05,"object_type":"PAYLOAD","orbital_status":"ON_ORBIT","launch_date":"2019-11-11","alternate_names":["Starlink 1007"]}`,
			[]string{"| STARLINK-1007 | 44713 | 2019-074A | SpaceX | US | LEO | 540 | 551 | 53.05 | PAYLOAD | ON_ORBIT | 2019-11-11 | - | - | Starlink 1007 |"}},
		{"spectrum", spectrumTable, `{"frequency_low_mhz":11700,"frequency_high_mhz":12200,"direction":"downlink","filing_id":"f-1","source_agency":"FCC","source_id":"SAT-LOA-1","filed_date":"2020-05-26","applicant":"Space Exploration Holdings"}`,
			[]string{"| 11700 | 12200 | downlink | - | - | FCC | SAT-LOA-1 | - | 2020-05-26 | Space Exploration Holdings | f-1 | - | - |"}},
		{"spectrum with passage", spectrumTable, `{"frequency_low_mhz":2075.6504,"frequency_high_mhz":2075.6504,"direction":"uplink","filing_id":"f-2","source_agency":"FCC","source_id":"SES-STA-1","source":"FCC ICFS Schedule B","source_passage":{"source_object_id":"2b5cf109-c7d8","source_system":"fcc_icfs_api","locator":"result.records[4].schedule_b[0].site[0].esaf[0].ofb[2]"}}`,
			[]string{"| 2075.6504 | 2075.6504 | uplink | - | - | FCC | SES-STA-1 | - | - | - | f-2 | FCC ICFS Schedule B | fcc_icfs_api 2b5cf109 @ result.records[4].schedule_b[0].site[0].esaf[0].ofb[2] |"}},
		{"ground station", groundStationTable, `{"source":"fcc_ibfs","station_name":"E190123","operator":"SpaceX","state":"HI","latitude":21.3069,"longitude":-157.8583,"frequency_bands":["Ka","Ku"],"distance_km":12.34}`,
			[]string{"| fcc_ibfs | E190123 | SpaceX | HI | 21.3069 | -157.8583 | 12.3 | Ka,Ku | - | - | - |"}},
		{"space station", spaceStationTable, `{"call_sign":"S2357","system_name":"Lightspeed","operator_name":"Telesat","licensing_admin":"Canada","is_ngso":true,"frequencies":"17.8-20.2 GHz|27.5-30 GHz","granted":true,"foreign":true,"us_market_access":true,"entity_id":"e-1"}`,
			[]string{"| S2357 | Lightspeed | Telesat | Canada | NGSO | - | 17.8-20.2 GHz\\|27.5-30 GHz | - | yes | yes | yes | e-1 |"}},
	}
	for _, c := range cases {
		got := c.t.row(0, json.RawMessage(c.row))
		for _, w := range c.want {
			if got != w {
				t.Errorf("%s row:\n got %s\nwant %s", c.name, got, w)
			}
		}
		if strings.Count(c.t.header, "\n") != 2 || len(cellSep.FindAllString(got, -1)) != strings.Count(strings.SplitN(c.t.header, "\n", 2)[0], "|") {
			t.Errorf("%s: row and header column counts differ", c.name)
		}
	}
	if secTable.row(10, json.RawMessage(`{"text_excerpt":"late"}`)) != "| - | - | - | - | - | - | - | - | - | - |  |" {
		t.Error("sec excerpt must be shown for the first 10 rows only")
	}
	long := `{"text_excerpt":"` + strings.Repeat("x", 3000) + `"}`
	if got := secTableFor(true).row(10, json.RawMessage(long)); !strings.Contains(got, strings.Repeat("x", 3000)) {
		t.Error("full_excerpt must show every row's whole excerpt")
	}
}

func TestTextResultGuard(t *testing.T) {
	r := textResult(strings.Repeat("é", 1<<19))
	text := r.Content[0].(*mcp.TextContent).Text
	if len(text) > maxToolOutputBytes || !strings.HasSuffix(text, "narrow the query._\n") || !utf8.ValidString(text) {
		t.Fatalf("guarded text: %d bytes, valid UTF-8 %v", len(text), utf8.ValidString(text))
	}
	if textResult("short").Content[0].(*mcp.TextContent).Text != "short" {
		t.Fatal("short text must pass unchanged")
	}
}

func TestToolCallLogsOutputBytes(t *testing.T) {
	var buf bytes.Buffer
	orig := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(orig) })

	text := callText(t, newTestSession(t, jsonAPI(map[string]any{"results": []any{}, "total": 3})), "search_satellites", nil)
	if want := fmt.Sprintf(`"bytes":%d`, len(text)); !strings.Contains(buf.String(), want) {
		t.Fatalf("log %q lacks %s", buf.String(), want)
	}
}

// The FAA financial-responsibility table comes from the operator name as well
// as entity_id (not every FAA order is linked to an entity), and carries the
// reentry and government-property figures (SpaceBench sweep 10-31 O1, O2).
func TestFinancialResponsibilityByOperator(t *testing.T) {
	var faaQuery string
	cs := newTestSession(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/financial-responsibility":
			faaQuery = r.URL.RawQuery
			_, _ = w.Write([]byte(`{"data":[{"operator":"Varda Space Industries","license_number":"RLO-23-001","license_type":"reentry","vehicle_type":"W-Series","launch_site":"UTTR","reentry_tpl_usd":5000000,"govt_property_usd":0,"effective_date":"2024-02-01"}],"pagination":{"page":1,"per_page":100,"total":1,"total_pages":1}}`))
		default:
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	out := callText(t, cs, "get_financial_responsibility", map[string]any{"operator": "Varda"})
	if !strings.Contains(faaQuery, "operator=Varda") {
		t.Fatalf("financial-responsibility query = %q, want operator=Varda", faaQuery)
	}
	for _, want := range []string{"| Reentry TPL | Govt property |", "| reentry |", "| $5000000 | $0 | 2024-02-01 |"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
}

// The filing detail shows the summary's label and the source of each spectrum
// and site row, and no longer talks about extraction or confidence.
func TestFormatFilingShowsSourceAndSummaryLabel(t *testing.T) {
	out := formatFiling(json.RawMessage(`{
		"id": "f1", "source_agency": "FCC", "source_id": "SES-REG-20180910-04288",
		"filing_type": "EARTH_STATION_PERMIT", "status": "GRANTED", "extraction_status": "completed",
		"summary": "A receive-only registration.",
		"summary_label": "Written by software; not checked against the source",
		"spectrum_data": [{"frequency_low_mhz": 3700, "frequency_high_mhz": 4200, "direction": "downlink",
			"polarization": "Z", "emission": "36M0G7W", "eirp_dbw": null, "confidence": null, "source": "FCC IBFS record"}],
		"ground_stations": [{"station_name": "Goochland, VA", "latitude": 37.676283, "longitude": -77.887939,
			"antenna_diameter_m": 3.7, "confidence": null, "source": "FCC IBFS record"}],
		"orbital_parameters": [], "signals": []
	}`))
	for _, want := range []string{
		"_Written by software; not checked against the source._",
		"| 3700 | 4200 | downlink | Z | 36M0G7W | FCC IBFS record | - |",
		"| Goochland, VA | 37.676283 | -77.887939 | 3.7 | FCC IBFS record | - |",
		"the FCC's own record of this filing",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	for _, bad := range []string{"Confidence", "Extraction", "extracted", "Orbital Parameters"} {
		if strings.Contains(out, bad) {
			t.Errorf("output contains %q:\n%s", bad, out)
		}
	}
}

// B18: a value read from the facts shows where it was read, and the licence
// and grant documents are listed with their frequencies and conditions.
func TestFormatFilingShowsPassagesAndAuthorizations(t *testing.T) {
	out := formatFiling(json.RawMessage(`{
		"id": "f1", "source_agency": "FCC", "source_id": "SES-STA-20250604-00869", "filing_type": "EARTH_STATION_PERMIT", "status": "GRANTED",
		"grant_status": {"label": "Granted, ended on 2025-08-31", "in_force": false, "valid_from": "2025-07-03"},
		"spectrum_data": [{"frequency_low_mhz": 2065.29, "frequency_high_mhz": 2065.411, "direction": "uplink", "polarization": "Right and Left Hand Circular",
			"emission": "120KG1D", "source": "FCC ICFS Schedule B",
			"source_passage": {"source_object_id": "2b5cf109-c7d8-4c54", "source_system": "fcc_icfs_api", "locator": "result.records[4].schedule_b[0].site[0].esaf[0].ofb[2]"}}],
		"ground_stations": [],
		"authorizations": [{"document_kind": "grant", "file_number": "SES-STA-20250604-00869", "licensee": "Kongsberg Satellite Services AS",
			"authorization_type": "STA", "disposition": "granted", "grant_date": "2025-07-03", "term_begin": "2025-07-03", "term_end": "2025-08-31",
			"source_passage": {"source_object_id": "95b03ba3-bea8", "source_system": "fcc_icfs_attachment", "locator": "text@09b77d36d5bd file_number=text[69:91]",
				"document_url": "/api/v1/attachments/a6780e49/download"},
			"frequencies": [{"frequency_low_mhz": 2061.5, "frequency_high_mhz": 2061.5, "direction": "uplink", "emission_bandwidth_mhz": [0.28],
				"source_passage": {"locator": "text@09b77d36d5bd text[797:807]"}}],
			"sites": [], "conditions": [{"number": 1, "text": "Operations must be on a non-interference basis."}]}],
		"orbital_parameters": [], "signals": []
	}`))
	for _, want := range []string{
		"**Status:** GRANTED\n**Authorization:** Granted, ended on 2025-08-31 | **Valid from:** 2025-07-03\n",
		"| 2065.29 | 2065.411 | uplink | Right and Left Hand Circular | 120KG1D | FCC ICFS Schedule B | fcc_icfs_api 2b5cf109 @ result.records[4].schedule_b[0].site[0].esaf[0].ofb[2] |",
		"## Authorizations (licence and grant documents)",
		"**grant SES-STA-20250604-00869** — licensee: Kongsberg Satellite Services AS; type: STA; disposition: granted; granted: 2025-07-03; term: 2025-07-03 to 2025-08-31",
		"Read from: fcc_icfs_attachment 95b03ba3 @ text@09b77d36d5bd file_number=text[69:91] (/api/v1/attachments/a6780e49/download)",
		"| 2061.5 | 2061.5 | uplink | 0.28 | text@09b77d36d5bd text[797:807] |",
		"1. Operations must be on a non-interference basis.",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
}

func TestGetFCCStation(t *testing.T) {
	var gotPath, gotDate string
	body := `{"call_sign": "E190825", "station_type": "earth_station", "as_of": "2020-01-01", "status": "in_force", "holder": "Example Teleport LLC",
		"authorizations": [{"file_number": "SES-LIC-20190702-00911", "filing_id": "f-lic", "kind": "authorization", "valid_from": "2019-10-02",
			"valid_to": "2024-03-01", "term_end": "2034-10-02", "end_reason": "replaced", "ended_by": "SES-MOD-20240105-00012",
			"source_passage": {"source_object_id": "2b5cf109-c7d8-4c54", "source_system": "fcc_icfs_api", "locator": "result.records[0]"},
			"sites": [{"station_name": "Fixed | Site 1", "latitude": 38.9, "longitude": -77.04, "antenna_diameter_m": 9.2, "source": "FCC ICFS Schedule B"}],
			"frequencies": [{"frequency_low_mhz": 5925, "frequency_high_mhz": 6425, "direction": "uplink", "polarization": "Linear", "emission": "36M0G7W"}]}],
		"special_temporary_authorities": [{"file_number": "SES-STA-20191201-01234", "filing_id": null, "kind": "sta", "valid_from": "2019-12-05", "term_end": "2020-06-02"}],
		"history": [{"file_number": "SES-LIC-20190702-00911", "filing_id": "f-lic", "kind": "authorization", "valid_from": "2019-10-02", "valid_to": "2024-03-01",
			"term_end": "2034-10-02", "end_reason": "replaced", "ended_by": "SES-MOD-20240105-00012"},
			{"file_number": "SES-MOD-20240105-00012", "filing_id": "f-mod", "kind": "authorization", "valid_from": "2024-03-01", "valid_to": null, "term_end": "2034-10-02"}],
		"holders": [{"name": "Example Teleport LLC", "valid_from": null, "valid_to": "2022-05-01", "ended_by": "SES-ASG-20220301-00100"},
			{"name": null, "valid_from": "2022-05-01", "valid_to": null, "ended_by": null}],
		"note": "Dates and holders are worked out from the FCC's records."}`
	cs := newTestSession(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotDate = r.URL.Path, r.URL.Query().Get("date")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}))
	out := callText(t, cs, "get_fcc_station", map[string]any{"call_sign": " E190825 ", "date": "2020-01-01"})
	if gotPath != "/api/v1/fcc-stations/E190825" || gotDate != "2020-01-01" {
		t.Errorf("request %s date=%q", gotPath, gotDate)
	}
	for _, want := range []string{
		"# FCC call sign E190825 (earth_station) as of 2020-01-01",
		"**Status:** in_force | **Holder:** Example Teleport LLC",
		"**SES-LIC-20190702-00911** (filing f-lic) — in force from 2019-10-02; term ends 2034-10-02",
		"Read from: fcc_icfs_api 2b5cf109 @ result.records[0]",
		`| Fixed \| Site 1 | 38.900000 | -77.040000 | 9.2 | - |`,
		"| 5925 | 6425 | uplink | Linear | 36M0G7W | - |",
		"| SES-STA-20191201-01234 | - | 2019-12-05 | 2020-06-02 |",
		"| SES-LIC-20190702-00911 | authorization | 2019-10-02 | 2024-03-01 | 2034-10-02 | replaced | SES-MOD-20240105-00012 | f-lic |",
		"| SES-MOD-20240105-00012 | authorization | 2024-03-01 | - | 2034-10-02 | - | - | f-mod |",
		"| Example Teleport LLC | - | 2022-05-01 | SES-ASG-20220301-00100 |",
		"| not in the record | 2022-05-01 | - | - |",
		"_Dates and holders are worked out from the FCC's records._",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
}

func TestFormatFCCStationCapsRows(t *testing.T) {
	var sites, freqs, hist []string
	for i := range 30 {
		sites = append(sites, fmt.Sprintf(`{"station_name": "S%d"}`, i))
		freqs = append(freqs, fmt.Sprintf(`{"frequency_low_mhz": %d}`, i))
	}
	for i := range 70 {
		hist = append(hist, fmt.Sprintf(`{"file_number": "SES-STA-%04d", "kind": "sta", "valid_from": "2020-01-01"}`, i))
	}
	out := formatFCCStation(json.RawMessage(fmt.Sprintf(`{"call_sign": "S2983", "station_type": "space_station", "as_of": "2026-12-09",
		"status": "not_in_force", "holder": "Ignored Corp",
		"authorizations": [{"file_number": "SAT-LOA-1", "valid_from": "2020-01-01", "sites": [%s], "frequencies": [%s]}], "history": [%s]}`,
		strings.Join(sites, ","), strings.Join(freqs, ","), strings.Join(hist, ","))))
	for _, want := range []string{
		"**Status:** not_in_force | **Holder:** -",
		"... and 5 more sites: get_filing_detail SAT-LOA-1",
		"... and 5 more frequencies: get_filing_detail SAT-LOA-1",
		"_The 10 earliest of 70 are left out._",
		"| SES-STA-0069 |",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "| SES-STA-0009 |") || strings.Contains(out, "Ignored Corp") {
		t.Errorf("output shows rows or a holder it should leave out:\n%s", out)
	}
}
