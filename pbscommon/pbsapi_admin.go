package pbscommon

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"hash/crc32"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// APIRequest sends one request to the PBS REST API, path being the part after
// /api2/json/ (for example "admin/datastore/store1/groups"), with the
// client's login (API token or ticket, renewed once when PBS refuses it). GET
// and DELETE carry params in the query, POST and PUT as a form. It returns the
// "data" member of PBS's answer, which is JSON null for calls that return
// nothing. An error carries PBS's own message.
//
// It is what the command line's listing and management commands are built on
// (salvanza-cli snapshot, prune, namespace and the like), the same calls the
// official proxmox-backup-client makes.
func (pbs *PBSClient) APIRequest(method, path string, params url.Values) (json.RawMessage, error) {
	return pbs.APIRequestBody(method, path, params, "", nil)
}

// APIRequestBody is APIRequest with a request body of its own (for example an
// upload of a log blob as application/octet-stream); params then always go in
// the query.
func (pbs *PBSClient) APIRequestBody(method, path string, params url.Values, contentType string, body []byte) (json.RawMessage, error) {
	client := &http.Client{
		Timeout:   10 * time.Minute,
		Transport: &http.Transport{TLSClientConfig: pbs.buildTLSConfig()},
	}
	full := strings.TrimRight(pbs.BaseURL, "/") + "/api2/json/" + strings.TrimLeft(path, "/")
	form := ""
	if params == nil {
		params = url.Values{}
	}
	if body != nil || method == http.MethodGet || method == http.MethodDelete {
		if q := params.Encode(); q != "" {
			full += "?" + q
		}
	} else {
		form = params.Encode()
	}
	resp, err := pbs.doREST(client, func() (*http.Request, error) {
		var rd io.Reader
		switch {
		case body != nil:
			rd = bytes.NewReader(body)
		case form != "":
			rd = strings.NewReader(form)
		}
		req, err := http.NewRequest(method, full, rd)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Accept", "application/json")
		switch {
		case body != nil:
			req.Header.Set("Content-Type", contentType)
		case form != "":
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
		return req, nil
	})
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, apiError(resp.StatusCode, raw)
	}
	var r struct {
		Data json.RawMessage `json:"data"`
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return json.RawMessage("null"), nil
	}
	if err := json.Unmarshal(raw, &r); err != nil {
		return nil, fmt.Errorf("PBS answered with something that is not JSON: %w", err)
	}
	if len(r.Data) == 0 {
		return json.RawMessage("null"), nil
	}
	return r.Data, nil
}

// APIDownload is a GET of the REST API that answers with a file rather than
// JSON (admin/datastore/{store}/download): its bytes as they are.
func (pbs *PBSClient) APIDownload(path string, params url.Values) ([]byte, error) {
	client := &http.Client{
		Timeout:   10 * time.Minute,
		Transport: &http.Transport{TLSClientConfig: pbs.buildTLSConfig()},
	}
	full := strings.TrimRight(pbs.BaseURL, "/") + "/api2/json/" + strings.TrimLeft(path, "/")
	if q := params.Encode(); q != "" {
		full += "?" + q
	}
	resp, err := pbs.doREST(client, func() (*http.Request, error) {
		return http.NewRequest(http.MethodGet, full, nil)
	})
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, MaxBlobSize+EncryptedDataBlobHeaderSize))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, apiError(resp.StatusCode, raw)
	}
	return raw, nil
}

// EncodeBlob frames data as a PBS DataBlob for an upload outside a backup
// session (a client log): encrypted with crypt when given, plain otherwise.
func EncodeBlob(data []byte, crypt *CryptConfig) ([]byte, error) {
	if crypt != nil {
		return crypt.EncodeEncrypted(data)
	}
	out := make([]byte, 0, DataBlobHeaderSize+len(data))
	out = append(out, blobUncompressedMagic...)
	out = binary.LittleEndian.AppendUint32(out, crc32.ChecksumIEEE(data))
	return append(out, data...), nil
}

// APIError is PBS refusing a REST call: the HTTP status and PBS's message.
type APIError struct {
	Status  int
	Message string
}

func (e *APIError) Error() string {
	if e.Message == "" {
		return fmt.Sprintf("HTTP %d", e.Status)
	}
	return fmt.Sprintf("HTTP %d: %s", e.Status, e.Message)
}

// apiError turns an error answer into an APIError: PBS sends its message
// as {"message": "..."} (sometimes with per parameter "errors"), or as plain
// text.
func apiError(status int, raw []byte) error {
	var r struct {
		Message string            `json:"message"`
		Errors  map[string]string `json:"errors"`
	}
	msg := strings.TrimSpace(string(raw))
	if json.Unmarshal(raw, &r) == nil {
		var parts []string
		if m := strings.TrimSpace(r.Message); m != "" {
			parts = append(parts, m)
		}
		for k, v := range r.Errors {
			parts = append(parts, k+": "+strings.TrimSpace(v))
		}
		if len(parts) > 0 {
			msg = strings.Join(parts, "; ")
		}
	}
	return &APIError{Status: status, Message: msg}
}
