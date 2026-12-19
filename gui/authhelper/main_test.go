package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/salvanza/salvanza_client/gui/authproto"
)

func TestRunAnswersOnce(t *testing.T) {
	for _, in := range []string{"", "not json", strings.Repeat("x", maxRequest+10)} {
		var out bytes.Buffer
		if code := run(strings.NewReader(in), &out); code != 0 {
			t.Errorf("%.20q: exit %d", in, code)
		}
		var r authproto.Response
		if err := json.Unmarshal(out.Bytes(), &r); err != nil || r.Result != authproto.ResultError {
			t.Errorf("%.20q: %q %v", in, out.String(), err)
		}
	}
	// A request is checked (here, as a normal user or on a build without
	// PAM, unavailable or refused; never ok without a password).
	var out bytes.Buffer
	run(strings.NewReader(`{"service":"salvanza","user":"nobody-here","password":""}`), &out)
	var r authproto.Response
	if err := json.Unmarshal(out.Bytes(), &r); err != nil || r.Result == authproto.ResultOK {
		t.Errorf("empty password: %q %v", out.String(), err)
	}
}
