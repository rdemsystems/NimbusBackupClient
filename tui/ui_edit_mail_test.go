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

	e.mailOK.SetChecked(false)
	if doc, err = e.document(); err != nil || doc["emailOnSuccess"] != false || doc["emailOnFailure"] != true {
		t.Errorf("completion e-mail turned off: %v, %v", err, doc)
	}

	e.mailOK.SetChecked(true)
	e.mailOKTo.SetText("")
	if _, err := e.document(); err == nil || !strings.Contains(err.Error(), "completion message") {
		t.Errorf("completion e-mail without an address: %v", err)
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
