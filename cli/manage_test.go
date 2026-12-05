package main

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"pbscommon"
)

func TestParseBoolArg(t *testing.T) {
	for in, want := range map[string]bool{"true": true, "1": true, "YES": true, "on": true, "false": false, "0": false, "no": false} {
		if got, err := parseBoolArg(in); err != nil || got != want {
			t.Errorf("%s: %v %v", in, got, err)
		}
	}
	if _, err := parseBoolArg("maybe"); err == nil {
		t.Error("maybe was taken")
	}
}

func TestFollowTaskPrintsLogUntilStopped(t *testing.T) {
	var polls atomic.Int32
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/status"):
			if polls.Add(1) < 2 {
				_, _ = io.WriteString(w, `{"data":{"status":"running"}}`)
			} else {
				_, _ = io.WriteString(w, `{"data":{"status":"stopped","exitstatus":"`+r.URL.Query().Get("x")+`OK"}}`)
			}
		case strings.HasSuffix(r.URL.Path, "/log"):
			// As PBS: start includes the line numbered start (lines count
			// from 1; 0 and 1 both begin at the first).
			switch r.URL.Query().Get("start") {
			case "0":
				_, _ = io.WriteString(w, `{"data":[{"n":1,"t":"starting"},{"n":2,"t":"step"}]}`)
			case "2":
				// Asking again from the last line printed would print it twice.
				_, _ = io.WriteString(w, `{"data":[{"n":2,"t":"step"}]}`)
			case "3":
				if polls.Load() >= 2 {
					_, _ = io.WriteString(w, `{"data":[{"n":3,"t":"done"},{"n":4,"t":"TASK OK"}]}`)
					return
				}
				_, _ = io.WriteString(w, `{"data":[]}`)
			default:
				_, _ = io.WriteString(w, `{"data":[]}`)
			}
		}
	}))
	defer srv.Close()
	c := &pbscommon.PBSClient{BaseURL: srv.URL, AuthID: "a@pbs!t", Secret: "s", Insecure: true}
	var out bytes.Buffer
	if err := followTask(c, "UPID:pbs:1:2:3:gc:store:a@pbs:", &out); err != nil {
		t.Fatal(err)
	}
	if out.String() != "starting\nstep\ndone\n" {
		t.Fatalf("log %q", out.String())
	}
}
