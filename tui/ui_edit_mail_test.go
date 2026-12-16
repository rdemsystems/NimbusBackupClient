package tui

import (
	"strings"
	"testing"
)

// The Options page has the app's two e-mail choices, each with its address:
// a set made in the app shows and keeps both, and one ticked without an
// address is refused, as the failure one always was.
func TestEditorMailOnCompletionAndFailure(t *testing.T) {
	e := folderEditor(t, map[string]interface{}{
		"emailOnSuccess": true, "emailOnSuccessTo": "ok@example.com",
		"emailOnFailure": true, "emailOnFailureTo": "bad@example.com",
	})
	if !e.mailOK.IsChecked() || e.mailOKTo.GetText() != "ok@example.com" || !e.mailFail.IsChecked() || e.mailTo.GetText() != "bad@example.com" {
		t.Fatalf("the form did not show the set's e-mail choices")
	}
	doc, err := e.document()
	if err != nil {
		t.Fatal(err)
	}
	if doc["emailOnSuccess"] != true || doc["emailOnSuccessTo"] != "ok@example.com" ||
		doc["emailOnFailure"] != true || doc["emailOnFailureTo"] != "bad@example.com" {
		t.Errorf("saved %v", doc)
	}

	// Unticked, the address is kept for when it is ticked again.
	e.mailOK.SetChecked(false)
	if doc, err = e.document(); err != nil || doc["emailOnSuccess"] != false || doc["emailOnSuccessTo"] != "ok@example.com" || doc["emailOnFailure"] != true {
		t.Errorf("completion e-mail turned off: %v, %v", err, doc)
	}

	e.mailOK.SetChecked(true)
	e.mailOKTo.SetText("  new@example.com ")
	if doc, err = e.document(); err != nil || doc["emailOnSuccessTo"] != "new@example.com" {
		t.Errorf("address with spaces: %v, %v", err, doc)
	}

	for _, bad := range []string{"", " @ ", "nobody", "@example.com", "ok@", "o k@example.com"} {
		e.mailOKTo.SetText(bad)
		if _, err := e.document(); err == nil || !strings.Contains(err.Error(), "completion message") {
			t.Errorf("completion e-mail to %q: %v", bad, err)
		}
	}
}

// The app saves a ticked e-mail choice with no address (and sends nothing for
// it). Such a set still saves here when that is left as it is; ticking a
// choice anew without an address is refused.
func TestEditorMailTickedWithoutAddressInTheApp(t *testing.T) {
	e := folderEditor(t, map[string]interface{}{
		"emailOnSuccess": true, "emailOnSuccessTo": "",
		"emailOnFailure": true, "emailOnFailureTo": "",
	})
	e.name.SetText("Renamed")
	doc, err := e.document()
	if err != nil {
		t.Fatalf("a set saved so in the app cannot be saved: %v", err)
	}
	if doc["emailOnSuccess"] != true || doc["emailOnFailure"] != true || doc["name"] != "Renamed" {
		t.Errorf("saved %v", doc)
	}

	e = folderEditor(t, map[string]interface{}{"emailOnFailure": false})
	e.mailFail.SetChecked(true)
	if _, err := e.document(); err == nil || !strings.Contains(err.Error(), "failure message") {
		t.Errorf("failure e-mail newly ticked without an address: %v", err)
	}
}

// A set saved before the text window had the completion choice (the demo's
// sets have no e-mail fields) opens with it off and saves without it on.
func TestEditorMailOldSet(t *testing.T) {
	e := folderEditor(t, map[string]interface{}{"emailOnFailure": true, "emailOnFailureTo": "bad@example.com"})
	if e.mailOK.IsChecked() {
		t.Fatal("an old set shows the completion e-mail on")
	}
	doc, err := e.document()
	if err != nil {
		t.Fatal(err)
	}
	if doc["emailOnSuccess"] != false || doc["emailOnFailure"] != true || doc["emailOnFailureTo"] != "bad@example.com" {
		t.Errorf("old set saved as %v", doc)
	}
}
