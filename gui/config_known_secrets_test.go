package main

import (
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/salvanza/salvanza_client/gui/webui"
)

// The access log takes the settings' secrets out while servers and share
// logins are added and removed at the same time: the list it reads is
// published as the settings are saved, so it never reads their maps (run
// with -race; reading them would also crash the service). All secrets are
// made up for the test.
func TestKnownSecretsWhileSaving(t *testing.T) {
	deployTestDir(t)
	c := &Config{PBSServers: map[string]*PBSServer{}, ShareLogins: map[string]*ShareLogin{}, SMTPPassword: "fake-mail-pw-1"}
	if err := c.Save(); err != nil {
		t.Fatal(err)
	}
	var lines []string
	var mu sync.Mutex
	log := webui.NewAccessLog(func(l string) { mu.Lock(); lines = append(lines, l); mu.Unlock() })
	log.SetSecrets(knownConfigSecrets)

	var wg sync.WaitGroup
	stop := make(chan struct{})
	wg.Add(2)
	go func() { // the writer: servers and share logins come and go
		defer wg.Done()
		defer close(stop)
		for i := 0; i < 150; i++ {
			id := fmt.Sprintf("p%d", i%5)
			_ = c.DeletePBSServer(id)
			if err := c.AddPBSServer(&PBSServer{ID: id, Name: id, BaseURL: "https://pbs.example:8007", AuthID: "backup@pbs!t",
				Secret: fmt.Sprintf("fake-tok-%d", i), Datastore: "d"}); err != nil {
				t.Errorf("add: %v", err)
				return
			}
			c.ShareLogins[fmt.Sprintf("nas%d", i%3)] = &ShareLogin{Password: fmt.Sprintf("fake-share-%d", i)}
			if err := c.Save(); err != nil {
				t.Errorf("save: %v", err)
				return
			}
		}
	}()
	go func() { // the log: lines on requests nobody signed in for
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			default:
			}
			log.Log(webui.EventSignInFailed, "admin", "10.0.0.9", "test", "typed fake-mail-pw-1")
		}
	}()
	wg.Wait()

	// What was saved last is taken out.
	log.Log(webui.EventSignInFailed, "admin", "10.0.0.9", "test", "fake-tok-149 fake-share-149 fake-mail-pw-1")
	mu.Lock()
	last := lines[len(lines)-1]
	mu.Unlock()
	for _, s := range []string{"fake-tok-149", "fake-share-149", "fake-mail-pw-1"} {
		if strings.Contains(last, s) {
			t.Errorf("%s in %q", s, last)
		}
	}
}
