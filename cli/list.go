package main

// The listing commands of proxmox-backup-client: list (backup groups),
// snapshot list, snapshot files and catalog dump, with text, json and
// json-pretty output.

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/url"
	"os"
	"sort"
	"strconv"
	"time"

	"pbscommon"
)

const catalogFile = "catalog.pcat1.didx"

// rows decodes a JSON array of objects, numbers kept exact.
func rows(raw json.RawMessage) ([]map[string]any, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var out []map[string]any
	if err := dec.Decode(&out); err != nil {
		return nil, fmt.Errorf("unexpected answer from PBS: %w", err)
	}
	return out, nil
}

func str(m map[string]any, k string) string {
	switch v := m[k].(type) {
	case string:
		return v
	case json.Number:
		return v.String()
	case bool:
		return strconv.FormatBool(v)
	case nil:
		return ""
	}
	return fmt.Sprint(m[k])
}

func num(m map[string]any, k string) int64 {
	if n, ok := m[k].(json.Number); ok {
		i, _ := n.Int64()
		return i
	}
	return 0
}

// fileNames reads the "files" member: a list of names (groups) or of file
// objects with a "filename" (snapshots).
func fileNames(m map[string]any) []string {
	list, _ := m["files"].([]any)
	var out []string
	for _, f := range list {
		switch v := f.(type) {
		case string:
			out = append(out, v)
		case map[string]any:
			out = append(out, str(v, "filename"))
		}
	}
	return out
}

func sortRows(list []map[string]any, keys ...string) {
	sort.SliceStable(list, func(i, j int) bool {
		for _, k := range keys {
			a, b := list[i][k], list[j][k]
			if na, ok := a.(json.Number); ok {
				nb, _ := b.(json.Number)
				x, _ := na.Int64()
				y, _ := nb.Int64()
				if x != y {
					return x < y
				}
				continue
			}
			if sa, sb := str(list[i], k), str(list[j], k); sa != sb {
				return sa < sb
			}
		}
		return false
	})
}

func datastorePath(o *pbsOpts, what string) string {
	return "admin/datastore/" + url.PathEscape(o.datastore) + "/" + what
}

// nsParams is the namespace parameter, when not the root.
func nsParams(o *pbsOpts) url.Values {
	v := url.Values{}
	if o.namespace != "" {
		v.Set("ns", o.namespace)
	}
	return v
}

// snapshotParams names one snapshot (or group, when its time is zero).
func snapshotParams(o *pbsOpts, s snapshotRef) url.Values {
	v := nsParams(o)
	v.Set("backup-type", s.Type)
	v.Set("backup-id", s.ID)
	if !s.isGroup() {
		v.Set("backup-time", strconv.FormatInt(s.Time.Unix(), 10))
	}
	return v
}

func listGroupsMain() {
	spec := cmdSpec{name: "list", summary: "Lists the backup groups of the datastore (or namespace), as proxmox-backup-client list.", max: 0}
	fs := flag.NewFlagSet(spec.name, flag.ContinueOnError)
	var o pbsOpts
	o.register(fs, false, true)
	spec.parse(fs, os.Args[1:])
	if err := o.resolve(); err != nil {
		fail(spec.name, err)
	}
	if err := listGroups(&o, stdout); err != nil {
		fail(spec.name, err)
	}
}

func listGroups(o *pbsOpts, w io.Writer) error {
	c, err := o.client()
	if err != nil {
		return err
	}
	raw, err := c.APIRequest("GET", datastorePath(o, "groups"), nsParams(o))
	if err != nil {
		return err
	}
	list, err := rows(raw)
	if err != nil {
		return err
	}
	sortRows(list, "backup-type", "backup-id")
	if o.outputFormat != "text" {
		return printJSON(w, list, o.outputFormat)
	}
	t := table{headers: []string{"group", "last snapshot", "backup-count", "files"}}
	for _, g := range list {
		grp := str(g, "backup-type") + "/" + str(g, "backup-id")
		t.add(grp, grp+"/"+epochText(num(g, "last-backup")), str(g, "backup-count"), fileList(fileNames(g)))
	}
	t.write(w)
	return nil
}

func snapshotListMain(name string, args []string) {
	spec := cmdSpec{name: name, args: "[group]", summary: "Lists the snapshots of the datastore (or namespace), or of one backup group, as proxmox-backup-client snapshot list.", max: 1}
	fs := flag.NewFlagSet(spec.name, flag.ContinueOnError)
	var o pbsOpts
	o.register(fs, false, true)
	pos := spec.parse(fs, args)
	if err := o.resolve(); err != nil {
		fail(spec.name, err)
	}
	var group *snapshotRef
	if len(pos) == 1 {
		g, err := parseSnapshotRef(pos[0], false, true)
		if err != nil {
			fail(spec.name, err)
		}
		group = &g
	}
	if err := listSnapshots(&o, group, stdout); err != nil {
		fail(spec.name, err)
	}
}

func listSnapshots(o *pbsOpts, group *snapshotRef, w io.Writer) error {
	c, err := o.client()
	if err != nil {
		return err
	}
	params := nsParams(o)
	if group != nil {
		params = snapshotParams(o, *group)
	}
	raw, err := c.APIRequest("GET", datastorePath(o, "snapshots"), params)
	if err != nil {
		return err
	}
	list, err := rows(raw)
	if err != nil {
		return err
	}
	sortRows(list, "backup-type", "backup-id", "backup-time")
	if o.outputFormat != "text" {
		return printJSON(w, list, o.outputFormat)
	}
	t := table{headers: []string{"snapshot", "size", "files"}}
	for _, s := range list {
		ref := snapshotRef{Type: str(s, "backup-type"), ID: str(s, "backup-id"), Time: time.Unix(num(s, "backup-time"), 0)}
		size := ""
		if _, ok := s["size"]; ok {
			size = humanBytes(num(s, "size"))
		}
		t.add(ref.String(), size, fileList(fileNames(s)))
	}
	t.write(w)
	return nil
}

func snapshotFilesMain(name string, args []string) {
	spec := cmdSpec{name: name, args: "<snapshot>", summary: "Lists the files (archives and blobs) of a snapshot, as proxmox-backup-client snapshot files.", min: 1, max: 1}
	fs := flag.NewFlagSet(spec.name, flag.ContinueOnError)
	var o pbsOpts
	o.register(fs, false, true)
	pos := spec.parse(fs, args)
	if err := o.resolve(); err != nil {
		fail(spec.name, err)
	}
	ref, err := parseSnapshotRef(pos[0], true, false)
	if err != nil {
		fail(spec.name, err)
	}
	c, err := o.client()
	if err != nil {
		fail(spec.name, err)
	}
	raw, err := c.APIRequest("GET", datastorePath(&o, "files"), snapshotParams(&o, ref))
	if err != nil {
		fail(spec.name, err)
	}
	list, err := rows(raw)
	if err != nil {
		fail(spec.name, err)
	}
	if o.outputFormat != "text" {
		if err := printJSON(stdout, list, o.outputFormat); err != nil {
			fail(spec.name, err)
		}
		return
	}
	t := table{headers: []string{"filename", "size", "crypt-mode"}}
	for _, f := range list {
		size := ""
		if _, ok := f["size"]; ok {
			size = str(f, "size")
		}
		t.add(str(f, "filename"), size, str(f, "crypt-mode"))
	}
	t.write(stdout)
}

// readCatalogEntries reads the catalog of the snapshot the reader session is
// open on.
func readCatalogEntries(rc *pbscommon.PBSClient) ([]pbscommon.CatalogEntry, error) {
	ra, size, err := rc.NewDIDXReaderAt(catalogFile, 64, nil)
	if err != nil {
		return nil, fmt.Errorf("reading the catalog: %w", err)
	}
	buf := make([]byte, size)
	if _, err := ra.ReadAt(buf, 0); err != nil && err != io.EOF {
		return nil, fmt.Errorf("reading the catalog: %w", err)
	}
	return pbscommon.ParseCatalog(buf)
}

func catalogDumpMain(args []string) {
	spec := cmdSpec{name: "catalog dump", args: "<snapshot>", summary: "Prints the catalog of a snapshot: every folder, file and link of its archives, as proxmox-backup-client catalog dump.\nA group (type/id) dumps its newest snapshot.", min: 1, max: 1}
	fs := flag.NewFlagSet(spec.name, flag.ContinueOnError)
	var o pbsOpts
	o.register(fs, true, true)
	pos := spec.parse(fs, args)
	if err := o.resolve(); err != nil {
		fail(spec.name, err)
	}
	if err := catalogDump(&o, pos[0], stdout); err != nil {
		fail(spec.name, err)
	}
}

func catalogDump(o *pbsOpts, arg string, w io.Writer) error {
	ref, err := parseSnapshotRef(arg, false, false)
	if err != nil {
		return err
	}
	crypt, err := o.crypt()
	if err != nil {
		return err
	}
	if ref.isGroup() {
		c, err := o.client()
		if err != nil {
			return err
		}
		if ref, err = latestSnapshot(c, ref); err != nil {
			return err
		}
	}
	rc, err := o.readerFor(ref, crypt)
	if err != nil {
		return err
	}
	defer rc.Close()
	entries, err := readCatalogEntries(rc)
	if err != nil {
		return err
	}
	if o.outputFormat != "text" {
		type item struct {
			Type  string `json:"type"`
			Path  string `json:"path"`
			Size  uint64 `json:"size,omitempty"`
			MTime int64  `json:"mtime,omitempty"`
		}
		out := make([]item, 0, len(entries))
		for _, e := range entries {
			out = append(out, item{Type: catalogType(e), Path: "/" + e.Path, Size: e.Size, MTime: e.ModTime})
		}
		return printJSON(w, out, o.outputFormat)
	}
	for _, e := range entries {
		switch catalogType(e) {
		case "f":
			fmt.Fprintf(w, "f %q %d %s\n", "./"+e.Path, e.Size, time.Unix(e.ModTime, 0).Local().Format("2006-01-02T15:04:05Z"))
		default:
			fmt.Fprintf(w, "%s %q\n", catalogType(e), "./"+e.Path)
		}
	}
	return nil
}

func catalogType(e pbscommon.CatalogEntry) string {
	switch {
	case e.IsDir:
		return "d"
	case e.IsSymlink:
		return "l"
	}
	return "f"
}
