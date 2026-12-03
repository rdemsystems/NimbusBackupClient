package pbscommon

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
)

// The debug dump of a request must not show any credential. setAuth uses
// Header.Set, which stores the CSRF header as "Csrfpreventiontoken"; the
// redaction once compared against "CSRFPreventionToken" and let it through.
func TestRedactedHeadersHidesTicketCredentials(t *testing.T) {
	pbs := &PBSClient{Ticket: "PBS:u@pbs:SECRETTICKET", CSRFToken: "SECRETCSRF"}
	req, err := http.NewRequest("GET", "https://pbs.example/api2/json/version", nil)
	if err != nil {
		t.Fatal(err)
	}
	pbs.setAuth(req)
	req.Header.Set("Content-Type", "application/json")

	dump := fmt.Sprintf("%+v", redactedHeaders(req.Header))
	for _, secret := range []string{"SECRETTICKET", "SECRETCSRF"} {
		if strings.Contains(dump, secret) {
			t.Fatalf("debug headers show %q: %s", secret, dump)
		}
	}
	if !strings.Contains(dump, "application/json") {
		t.Fatalf("other headers must stay readable: %s", dump)
	}
}

func TestRedactedHeadersHidesAPISecret(t *testing.T) {
	pbs := &PBSClient{AuthID: "u@pbs!tok", Secret: "SECRETAPI"}
	req, err := http.NewRequest("GET", "https://pbs.example/api2/json/version", nil)
	if err != nil {
		t.Fatal(err)
	}
	pbs.setAuth(req)
	if dump := fmt.Sprintf("%+v", redactedHeaders(req.Header)); strings.Contains(dump, "SECRETAPI") {
		t.Fatalf("debug headers show the API secret: %s", dump)
	}
}

// Headers added by hand in any spelling are masked too.
func TestRedactedHeadersAnySpelling(t *testing.T) {
	h := http.Header{"CSRFPreventionToken": {"SECRETCSRF"}, "cookie": {"PBSAuthCookie=SECRETTICKET"}}
	dump := fmt.Sprintf("%+v", redactedHeaders(h))
	if strings.Contains(dump, "SECRETCSRF") || strings.Contains(dump, "SECRETTICKET") {
		t.Fatalf("debug headers show a credential: %s", dump)
	}
}

// The hand-written upgrade request is masked as well.
func TestRedactRequestHidesTicketCredentials(t *testing.T) {
	pbs := &PBSClient{Ticket: "PBS:u@pbs:SECRETTICKET", CSRFToken: "SECRETCSRF"}
	raw := "GET /api2/json/backup HTTP/1.1\r\n" + strings.Join(pbs.authHeaderLines(), "\r\n") + "\r\n\r\n"
	got := pbs.redactRequest(raw)
	if strings.Contains(got, "SECRETTICKET") || strings.Contains(got, "SECRETCSRF") {
		t.Fatalf("upgrade request dump shows a credential: %s", got)
	}
}
