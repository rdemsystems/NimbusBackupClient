package main

import (
	"errors"
	"strings"
	"testing"
)

// fpOf is a certificate fingerprint of 32 pairs b.
func fpOf(b string) string { return strings.TrimSuffix(strings.Repeat(b+":", 32), ":") }

// A server change that leaves the secret or password empty (keep the stored
// one) keeps it only for the same host, port and pinned certificate: with
// any of them changed it is refused, so the stored secret never goes to
// another server. Both kinds of login, both ways (changed and unchanged).
func TestStoredSecretStaysWithItsServer(t *testing.T) {
	useTempConfigDir(t)
	a := &App{config: &Config{}}
	if err := a.config.AddPBSServer(&PBSServer{ID: "tok", Name: "T", BaseURL: "https://pbs.example:8007", AuthID: "backup@pbs!t",
		Secret: "fake-token-secret", Datastore: "ds", CertFingerprint: fpOf("AA")}); err != nil {
		t.Fatal(err)
	}
	if err := a.config.AddPBSServer(&PBSServer{ID: "pw", Name: "P", BaseURL: "https://pbs.example:8007", Username: "backup@pbs",
		Password: "fake-login-pw", Datastore: "ds"}); err != nil {
		t.Fatal(err)
	}
	type change struct {
		pbs  PBSServer
		keep bool
	}
	for name, c := range map[string]change{
		"token, renamed":               {PBSServer{ID: "tok", Name: "T2", BaseURL: "https://PBS.example:8007/", AuthID: "backup@pbs!t", Datastore: "ds", CertFingerprint: fpOf("aa")}, true},
		"token, default port":          {PBSServer{ID: "tok", Name: "T", BaseURL: "https://pbs.example", AuthID: "backup@pbs!t", Datastore: "ds", CertFingerprint: fpOf("AA")}, true},
		"token, other host":            {PBSServer{ID: "tok", Name: "T", BaseURL: "https://evil.example:8007", AuthID: "backup@pbs!t", Datastore: "ds", CertFingerprint: fpOf("AA")}, false},
		"token, other port":            {PBSServer{ID: "tok", Name: "T", BaseURL: "https://pbs.example:9007", AuthID: "backup@pbs!t", Datastore: "ds", CertFingerprint: fpOf("AA")}, false},
		"token, other fingerprint":     {PBSServer{ID: "tok", Name: "T", BaseURL: "https://pbs.example:8007", AuthID: "backup@pbs!t", Datastore: "ds", CertFingerprint: fpOf("CC")}, false},
		"password, same":               {PBSServer{ID: "pw", Name: "P", BaseURL: "https://pbs.example:8007", Username: "backup@pbs", Datastore: "ds"}, true},
		"password, other host":         {PBSServer{ID: "pw", Name: "P", BaseURL: "https://evil.example:8007", Username: "backup@pbs", Datastore: "ds"}, false},
		"password, fingerprint pinned": {PBSServer{ID: "pw", Name: "P", BaseURL: "https://pbs.example:8007", Username: "backup@pbs", Datastore: "ds", CertFingerprint: fpOf("EE")}, false},
		"password, other port":         {PBSServer{ID: "pw", Name: "P", BaseURL: "https://pbs.example:18007", Username: "backup@pbs", Datastore: "ds"}, false},
	} {
		in := c.pbs
		err := a.UpdatePBSServer(&in)
		got, _ := a.config.GetPBSServer(in.ID)
		if c.keep {
			if err != nil {
				t.Errorf("%s: %v", name, err)
			} else if got.Secret == "" && got.Password == "" {
				t.Errorf("%s: the stored secret was lost", name)
			}
			continue
		}
		if !errors.Is(err, errStoredSecretElsewhere) {
			t.Errorf("%s: %v", name, err)
		}
		if serverEndpoint(got.BaseURL) != "pbs.example:8007" {
			t.Errorf("%s: the server moved to %s", name, got.BaseURL)
		}
	}
	// A secret typed again may go to the new address.
	in := PBSServer{ID: "tok", Name: "T", BaseURL: "https://new.example:8007", AuthID: "backup@pbs!t", Secret: "fake-typed", Datastore: "ds", CertFingerprint: fpOf("CC")}
	if err := a.UpdatePBSServer(&in); err != nil {
		t.Errorf("typed secret: %v", err)
	}
}
