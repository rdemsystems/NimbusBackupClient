package main

import "testing"

// A web restore takes its owner map from its own request only, never the one
// left pending by SetRestoreOwnerMap (one value for the whole service, which
// another person's call could have set); the app's older way still works.
func TestRestoreOwnersFor(t *testing.T) {
	t.Cleanup(func() { takeRestoreOwnerMap() })
	a := &App{}
	if err := a.SetRestoreOwnerMap("", "1000:1512", ""); err != nil {
		t.Fatal(err)
	}

	// Web, no owners: as recorded, and the pending map is left alone.
	src, err := restoreOwnersFor(webActor("admin"), RestoreRequest{})
	if err != nil || !src.own || src.ownerMap() != nil {
		t.Fatalf("web without owners: %+v, %v", src, err)
	}

	// Web, own owners: those.
	src, err = restoreOwnersFor(webActor("admin"), RestoreRequest{Owners: &RestoreOwners{MapGIDs: "100:200"}})
	if err != nil || !src.own {
		t.Fatalf("web with owners: %+v, %v", src, err)
	}
	if m := src.ownerMap(); m == nil || m.GID[100] != 200 || len(m.UID) != 0 {
		t.Fatalf("web with owners: map %+v", m)
	}

	// Web, owners not understood: refused before the restore starts.
	if _, err := restoreOwnersFor(webActor("admin"), RestoreRequest{Owners: &RestoreOwners{MapUIDs: "x"}}); err == nil {
		t.Fatal("a map that is not FROM:TO was accepted")
	}

	// App, no owners: the pending map, once.
	src, err = restoreOwnersFor(appActor, RestoreRequest{})
	if err != nil || src.own {
		t.Fatalf("app without owners: %+v, %v", src, err)
	}
	if m := src.ownerMap(); m == nil || m.UID[1000] != 1512 {
		t.Fatalf("app: pending map %+v", m)
	}
	if m := (restoreOwnerSource{}).ownerMap(); m != nil {
		t.Fatalf("pending map used twice: %+v", m)
	}

	// App, own owners: those, the pending map left for nobody else.
	src, err = restoreOwnersFor(appActor, RestoreRequest{Owners: &RestoreOwners{}})
	if err != nil || !src.own || src.ownerMap() != nil {
		t.Fatalf("app with empty owners: %+v, %v", src, err)
	}
}
