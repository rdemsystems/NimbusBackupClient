package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A stop reaches its owner's scans only; the web page runs at most two at
// once and a third is told so.
func TestSetScansPerOwner(t *testing.T) {
	alice, bob := webActor("alice"), webActor("bob")
	ca, da, err := startSetScan(alice)
	if err != nil {
		t.Fatal(err)
	}
	cb, db, err := startSetScan(bob)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := startSetScan(webActor("carol")); !errors.Is(err, errWebScansBusy) {
		t.Fatalf("third web scan: %v", err)
	}
	capp, dapp, err := startSetScan(appActor)
	if err != nil {
		t.Fatalf("the app's scan is not held to the web page's limit: %v", err)
	}
	cancelSetScans(bob)
	if ca() || !cb() || capp() {
		t.Fatalf("stop of bob's scan: alice %v bob %v app %v", ca(), cb(), capp())
	}
	(&App{}).CancelSetScan()
	if ca() || !capp() {
		t.Fatalf("the app's stop: alice %v app %v", ca(), capp())
	}
	da()
	db()
	dapp()
	c, d, err := startSetScan(webActor("carol"))
	if err != nil || c() {
		t.Fatalf("after the others ended: %v", err)
	}
	d()
}

// The web page gets at most webListCap entries of a folder and a note
// saying so; the app gets them all.
func TestListDirectoryCapForTheWeb(t *testing.T) {
	dir := t.TempDir()
	for i := 0; i < 12; i++ {
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("f%02d", i)), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	old := webListCap
	webListCap = 5
	t.Cleanup(func() { webListCap = old })
	a := &App{}
	web, err := a.listDirectoryFor(webActor("alice"), dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(web) != 6 || web[5].Path != "" || !strings.Contains(web[5].Note, "Showing the first 5 of 12 entries") {
		t.Fatalf("web listing: %+v", web)
	}
	all, err := a.listDirectoryFor(appActor, dir)
	if err != nil || len(all) != 12 {
		t.Fatalf("app listing: %d %v", len(all), err)
	}
	if groupThousands(20000) != "20,000" || groupThousands(1234567) != "1,234,567" || groupThousands(999) != "999" {
		t.Error("groupThousands")
	}
}
