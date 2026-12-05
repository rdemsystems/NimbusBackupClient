package pbscommon

import "testing"

func TestParseOwnerMap(t *testing.T) {
	if m, err := ParseOwnerMap("", nil, nil); m != nil || err != nil {
		t.Fatalf("empty: %v %v", m, err)
	}
	m, err := ParseOwnerMap("", []string{"1000:1512, 1001:1513", "33:0"}, []string{"100:2000"})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ uid, gid, wu, wg uint32 }{
		{1000, 100, 1512, 2000}, {1001, 1001, 1513, 1001}, {33, 33, 0, 33}, {0, 0, 0, 0},
	} {
		if u, g := m.Apply(c.uid, c.gid); u != c.wu || g != c.wg {
			t.Errorf("%d:%d became %d:%d, want %d:%d", c.uid, c.gid, u, g, c.wu, c.wg)
		}
	}
	m, err = ParseOwnerMap("1512", []string{"1000:7"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if u, g := m.Apply(1000, 1000); u != 1512 || g != 1000 {
		t.Errorf("owner 1512 only: %d:%d", u, g)
	}
	m, err = ParseOwnerMap(":50", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if u, g := m.Apply(1000, 1000); u != 1000 || g != 50 {
		t.Errorf("group 50 only: %d:%d", u, g)
	}
	for _, bad := range [][3]string{{":", "", ""}, {"", "1000", ""}, {"", "x:1", ""}, {"", "", "1:no-such-group-salvanza"}, {"no-such-user-salvanza", "", ""}} {
		var mu, mg []string
		if bad[1] != "" {
			mu = []string{bad[1]}
		}
		if bad[2] != "" {
			mg = []string{bad[2]}
		}
		if _, err := ParseOwnerMap(bad[0], mu, mg); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	var nilMap *OwnerMap
	if u, g := nilMap.Apply(5, 6); u != 5 || g != 6 {
		t.Error("a nil map changed the owner")
	}
}
