package pbscommon

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
)

func TestAPIRequestSendsParamsAndReturnsData(t *testing.T) {
	var gotMethod, gotQuery, gotBody, gotAuth, gotType string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod, gotQuery, gotAuth, gotType = r.Method, r.URL.RawQuery, r.Header.Get("Authorization"), r.Header.Get("Content-Type")
		b, _ := io.ReadAll(r.Body)
		gotBody = string(b)
		if r.URL.Path == "/api2/json/admin/datastore/s1/fail" {
			w.WriteHeader(400)
			_, _ = io.WriteString(w, `{"message":"parameter verification failed","errors":{"ns":"bad"}}`)
			return
		}
		_, _ = io.WriteString(w, `{"data":[{"backup-id":"a"}]}`)
	}))
	defer srv.Close()
	c := &PBSClient{BaseURL: srv.URL, AuthID: "u@pbs!t", Secret: "s3cret", Insecure: true}

	data, err := c.APIRequest("GET", "admin/datastore/s1/groups", url.Values{"ns": {"x/y"}})
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != `[{"backup-id":"a"}]` || gotMethod != "GET" || gotQuery != "ns=x%2Fy" || gotBody != "" {
		t.Fatalf("GET: data %s method %s query %s body %q", data, gotMethod, gotQuery, gotBody)
	}
	if gotAuth != "PBSAPIToken=u@pbs!t:s3cret" {
		t.Fatalf("auth header %q", gotAuth)
	}

	if _, err := c.APIRequest("PUT", "admin/datastore/s1/notes", url.Values{"notes": {"hi"}}); err != nil {
		t.Fatal(err)
	}
	if gotMethod != "PUT" || gotQuery != "" || gotBody != "notes=hi" || gotType != "application/x-www-form-urlencoded" {
		t.Fatalf("PUT: method %s query %s body %q type %s", gotMethod, gotQuery, gotBody, gotType)
	}

	if _, err := c.APIRequestBody("POST", "admin/datastore/s1/upload-backup-log", url.Values{"backup-id": {"a"}}, "application/octet-stream", []byte("LOG")); err != nil {
		t.Fatal(err)
	}
	if gotQuery != "backup-id=a" || gotBody != "LOG" || gotType != "application/octet-stream" {
		t.Fatalf("upload: query %s body %q type %s", gotQuery, gotBody, gotType)
	}

	_, err = c.APIRequest("GET", "admin/datastore/s1/fail", nil)
	var ae *APIError
	if !errors.As(err, &ae) || ae.Status != 400 || ae.Message != "parameter verification failed; ns: bad" {
		t.Fatalf("error %v", err)
	}
}
