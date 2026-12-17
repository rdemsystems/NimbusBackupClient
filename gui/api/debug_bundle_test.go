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

func (h *infoLogs) LogBundleWithInfoForAPI(days int, withSettings bool) ([]byte, error) {
	return []byte(fmt.Sprintf("days=%d settings=%v", days, withSettings)), nil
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
	if got := askBundle(t, url, ""); got != "days=3 settings=false" {
		t.Errorf("without the token: %q", got)
	}
	if got := askBundle(t, url, "not-the-token"); got != "days=3 settings=false" {
		t.Errorf("with a wrong token: %q", got)
	}
	if got := askBundle(t, url, s.token); got != "days=3 settings=true" {
		t.Errorf("with the token: %q", got)
	}
}
