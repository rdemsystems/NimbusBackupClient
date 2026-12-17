package api

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
)

// infoLogs is a service whose logs bundle says whether it was asked for with
// the settings.
type infoLogs struct{ stateHandler }

func (h *infoLogs) DebugInfoForAPI(full bool) string { return fmt.Sprintf("info=%v", full) }

func (h *infoLogs) LogBundleWithInfoForAPI(days int, full bool, info string) ([]byte, error) {
	return []byte(fmt.Sprintf("days=%d settings=%v %s", days, full, info)), nil
}

func (h *infoLogs) ListLogsForAPIAs(full bool) (json.RawMessage, error) {
	return json.Marshal(fmt.Sprintf("list full=%v", full))
}

func (h *infoLogs) ReadLogForAPIAs(q json.RawMessage, full bool) (json.RawMessage, error) {
	return json.Marshal(fmt.Sprintf("read full=%v", full))
}

// askLogsAs asks url (GET for the list, POST for a read) with the token tok.
func askLogsAs(t *testing.T, method, url, tok string) string {
	t.Helper()
	var body io.Reader
	if method == http.MethodPost {
		body = strings.NewReader(`{"folder":0,"name":"x.log"}`)
	}
	req, err := http.NewRequest(method, url, body)
	if err != nil {
		t.Fatal(err)
	}
	if tok != "" {
		req.Header.Set(tokenHeader, tok)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	return string(b)
}

// The log list and reads know whether the caller holds the token (the debug
// log is only for one that does).
func TestLogRoutesKnowTheToken(t *testing.T) {
	s, url, _ := newPublicService(t, &infoLogs{})
	for _, c := range []struct{ tok, want string }{{"", "false"}, {"wrong", "false"}, {s.token, "true"}} {
		if got := askLogsAs(t, http.MethodGet, url+logsPath, c.tok); !strings.Contains(got, "list full="+c.want) {
			t.Errorf("list with %q: %s", c.tok, got)
		}
		if got := askLogsAs(t, http.MethodPost, url+logsReadPath, c.tok); !strings.Contains(got, "read full="+c.want) {
			t.Errorf("read with %q: %s", c.tok, got)
		}
	}
}

// askBundle asks for the logs bundle with the token tok ("" for none).
func askBundle(t *testing.T, url, tok string) string {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, url+logsBundlePath, strings.NewReader(`{"days":3}`))
	if err != nil {
		t.Fatal(err)
	}
	if tok != "" {
		req.Header.Set(tokenHeader, tok)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	var out LogBundleResponse
	if resp.StatusCode != http.StatusOK || json.Unmarshal(b, &out) != nil {
		t.Fatalf("the bundle: %d %s", resp.StatusCode, b)
	}
	return string(out.Data)
}

// The bundle's settings go only to a caller with the token: the logs are
// given to any user of the computer.
func TestLogBundleSettingsOnlyWithTheToken(t *testing.T) {
	s, url, _ := newPublicService(t, &infoLogs{})
	if got := askBundle(t, url, ""); got != "days=3 settings=false info=false" {
		t.Errorf("without the token: %q", got)
	}
	if got := askBundle(t, url, "not-the-token"); got != "days=3 settings=false info=false" {
		t.Errorf("with a wrong token: %q", got)
	}
	if got := askBundle(t, url, s.token); got != "days=3 settings=true info=true" {
		t.Errorf("with the token: %q", got)
	}
}
