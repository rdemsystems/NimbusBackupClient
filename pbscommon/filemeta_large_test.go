package pbscommon

import (
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// bigMeta makes details with n entries in two archives, with a stream that is
// kept inside (Data) and one in a store (Ref).
func bigMeta(n int) *CombinedBackupFileMeta {
	mk := func(prefix string, n int) *BackupFileMeta {
		m := &BackupFileMeta{Version: FileMetaVersion, Root: "C:\\" + prefix, Captured: "2026-12-10T10:00:00Z", Host: "h", SDDLs: []string{"D:(A;;FA;;;WD)", "D:(A;;FR;;;BA)"}}
		for i := 0; i < n; i++ {
			e := FileMetaEntry{Path: fmt.Sprintf("%s/dir%d/file%d.txt", prefix, i%7, i), SDDLIdx: i % 2, Attrs: uint32(32 + i%3), Created: int64(i) * 1000}
			if i%5 == 0 {
				e.Streams = []StreamEntry{{Name: ":Zone.Identifier:$DATA", Size: 12, Data: []byte(fmt.Sprintf("zone-%d-data", i%10))}}
			}
			if i%11 == 0 {
				e.Streams = append(e.Streams, StreamEntry{Name: ":big:$DATA", Size: 5 << 20, Ref: "backup.pstr1.didx", Off: int64(i)})
			}
			if i%13 == 0 {
				e.EAs = []EAEntry{{Name: "EA" + strconv.Itoa(i), Value: []byte{1, 2, 3}}}
			}
			m.Entries = append(m.Entries, e)
		}
		m.Collected = len(m.Entries)
		return m
	}
	return &CombinedBackupFileMeta{
		Version: FileMetaVersion, Captured: "2026-12-10T10:00:00Z", Host: "h", MachineID: "m1",
		Archives: map[string]*BackupFileMeta{"backup": mk("a", n), "other": mk("b", n/2), "empty": mk("c", 0), "nil": nil},
	}
}

func marshalled(t *testing.T, m *CombinedBackupFileMeta) string {
	t.Helper()
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestWriteFileMetaJSONMatchesEncodingJSON(t *testing.T) {
	m := bigMeta(300)
	var buf bytes.Buffer
	if err := WriteFileMetaJSON(&buf, m); err != nil {
		t.Fatal(err)
	}
	var got CombinedBackupFileMeta
	if err := json.Unmarshal(buf.Bytes(), &got); err != nil {
		t.Fatalf("not valid JSON: %v", err)
	}
	if marshalled(t, &got) != marshalled(t, m) {
		t.Error("decoded details differ from the original")
	}
	// The same details always make the same bytes (chunks are shared by days).
	var buf2 bytes.Buffer
	if err := WriteFileMetaJSON(&buf2, m); err != nil || !bytes.Equal(buf.Bytes(), buf2.Bytes()) {
		t.Error("second serialization differs")
	}
}

func TestSerializeWithinLimit(t *testing.T) {
	m := bigMeta(300)
	blob, ok, err := serializeWithin(m, 1<<30)
	if err != nil || !ok {
		t.Fatalf("large limit: ok=%v err=%v", ok, err)
	}
	zr, err := gzip.NewReader(bytes.NewReader(blob))
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(zr)
	var got CombinedBackupFileMeta
	if err := json.Unmarshal(raw, &got); err != nil || marshalled(t, &got) != marshalled(t, m) {
		t.Errorf("blob content differs: %v", err)
	}
	if _, ok, err := serializeWithin(m, 200); ok || err != nil {
		t.Errorf("small limit: ok=%v err=%v, want not ok and no error", ok, err)
	}
}

func TestFileMetaBlobLimitEnv(t *testing.T) {
	t.Setenv(FileMetaBlobLimitEnv, "")
	if FileMetaBlobLimit() != MaxFileMetaBlobBytes {
		t.Error("default limit")
	}
	t.Setenv(FileMetaBlobLimitEnv, "4096")
	if FileMetaBlobLimit() != 4096 {
		t.Error("override")
	}
	t.Setenv(FileMetaBlobLimitEnv, "junk")
	if FileMetaBlobLimit() != MaxFileMetaBlobBytes {
		t.Error("junk keeps the default")
	}
}

// fakeWriterPBS is a PBS that accepts blobs, dynamic indexes and their chunks,
// and serves them back like a reader session.
type fakeWriterPBS struct {
	mu          sync.Mutex
	nextWID     int
	names       map[int]string
	digests     map[int][]string
	offsets     map[int][]uint64
	files       map[string][]byte // name -> download body
	chunks      map[string][]byte // digest -> stored chunk (a DataBlob)
	refuseIndex bool
	refuseName  string // a dynamic index of this name is refused
	blobMax     int
}

func newFakeWriterPBS(t *testing.T) (*fakeWriterPBS, *PBSClient) {
	t.Helper()
	f := &fakeWriterPBS{names: map[int]string{}, digests: map[int][]string{}, offsets: map[int][]uint64{},
		files: map[string][]byte{}, chunks: map[string][]byte{}, blobMax: 16777260}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		body, _ := io.ReadAll(r.Body)
		q := r.URL.Query()
		switch {
		case r.URL.Path == "/dynamic_index" && r.Method == "POST":
			if f.refuseIndex {
				http.Error(w, "refused", http.StatusInternalServerError)
				return
			}
			var req map[string]string
			_ = json.Unmarshal(body, &req)
			if f.refuseName != "" && req["archive-name"] == f.refuseName {
				http.Error(w, "refused", http.StatusInternalServerError)
				return
			}
			f.nextWID++
			f.names[f.nextWID] = req["archive-name"]
			fmt.Fprintf(w, `{"data":%d}`, f.nextWID)
		case r.URL.Path == "/dynamic_chunk":
			f.chunks[q.Get("digest")] = body
		case r.URL.Path == "/dynamic_index" && r.Method == "PUT":
			var req IndexPutReq
			_ = json.Unmarshal(body, &req)
			wid := int(req.WriterID)
			f.digests[wid] = append(f.digests[wid], req.DigestList...)
			f.offsets[wid] = append(f.offsets[wid], req.OffsetList...)
		case r.URL.Path == "/dynamic_close":
			var req IndexCloseReq
			_ = json.Unmarshal(body, &req)
			wid := int(req.WriterID)
			idx := make([]byte, didxHeaderSize)
			copy(idx, didxMagic)
			for i, d := range f.digests[wid] {
				end := req.Size
				if i+1 < len(f.offsets[wid]) {
					end = f.offsets[wid][i+1]
				}
				var e [didxEntrySize]byte
				binary.LittleEndian.PutUint64(e[:8], end)
				raw, _ := hex.DecodeString(d)
				copy(e[8:], raw)
				idx = append(idx, e[:]...)
			}
			f.files[f.names[wid]] = idx
		case r.URL.Path == "/blob":
			if n, _ := strconv.Atoi(q.Get("encoded-size")); n > f.blobMax {
				http.Error(w, fmt.Sprintf("parameter verification failed - 'encoded-size': value must have a maximum value of %d (got %d)", f.blobMax, n), http.StatusBadRequest)
				return
			}
			f.files[q.Get("file-name")] = body
		case r.URL.Path == "/download":
			b, ok := f.files[q.Get("file-name")]
			if !ok {
				http.Error(w, "no such file", http.StatusNotFound)
				return
			}
			w.Write(b)
		case r.URL.Path == "/chunk":
			b, ok := f.chunks[q.Get("digest")]
			if !ok {
				http.Error(w, "no such chunk", http.StatusNotFound)
				return
			}
			w.Write(b)
		default:
			http.Error(w, "unexpected "+r.URL.Path, http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	c := &PBSClient{BaseURL: srv.URL, Datastore: "teststore", Client: readerTestClient(srv), WritersManifest: map[uint64]int{}}
	return f, c
}

func hasFile(c *PBSClient, name string) bool {
	for _, f := range c.Manifest.Files {
		if f.Filename == name {
			return true
		}
	}
	return false
}

func TestUploadFileMetaSmallGoesToBlob(t *testing.T) {
	f, c := newFakeWriterPBS(t)
	m := bigMeta(40)
	up, err := UploadFileMeta(c, m, 1<<30)
	if err != nil || up.InStore || up.Fallback {
		t.Fatalf("up=%+v err=%v", up, err)
	}
	if _, ok := f.files[FileMetaBlobName]; !ok || hasFile(c, FileMetaStoreName) {
		t.Error("small details must be the blob only")
	}
	got, err := c.DownloadFileMeta()
	if err != nil || got == nil || marshalled(t, got) != marshalled(t, m) {
		t.Errorf("read back: %v", err)
	}
}

func TestUploadFileMetaLargeGoesToStoreAndReadsBack(t *testing.T) {
	f, c := newFakeWriterPBS(t)
	m := bigMeta(5000)
	f.blobMax = 20000 // what the real PBS would say of this size, scaled down
	const limit = 20000
	up, err := UploadFileMeta(c, m, limit)
	if err != nil {
		t.Fatalf("err=%v", err)
	}
	if !up.InStore || up.Fallback || up.StoreBytes == 0 || up.Dropped != 0 || up.Spilled != 0 {
		t.Fatalf("up=%+v", up)
	}
	if _, ok := f.files[FileMetaBlobName]; ok {
		t.Error("no blob expected beside the store")
	}
	if !hasFile(c, FileMetaStoreName) {
		t.Error("store not in the manifest")
	}
	// Nothing left out: every inline stream and extended attribute is back.
	got, err := c.DownloadFileMeta()
	if err != nil || got == nil {
		t.Fatalf("read back: %v %v", got, err)
	}
	if marshalled(t, got) != marshalled(t, m) {
		t.Error("details read back differ from what was stored")
	}
	inline := 0
	for _, e := range got.Archives["backup"].Entries {
		for _, s := range e.Streams {
			if len(s.Data) > 0 {
				inline++
			}
		}
	}
	if inline != 1000 {
		t.Errorf("%d inline streams in the store, want 1000", inline)
	}
}

func TestUploadFileMetaStoreEncrypted(t *testing.T) {
	f, c := newFakeWriterPBS(t)
	c.Crypt = testCryptConfig(t)
	m := bigMeta(3000)
	up, err := UploadFileMeta(c, m, 20000)
	if err != nil || !up.InStore {
		t.Fatalf("up=%+v err=%v", up, err)
	}
	for _, ch := range f.chunks {
		if bytes.Contains(ch, []byte("Zone.Identifier")) || bytes.Contains(ch, []byte("file1.txt")) {
			t.Fatal("a stored chunk holds plain text of the details")
		}
	}
	got, err := c.DownloadFileMeta()
	if err != nil || got == nil || marshalled(t, got) != marshalled(t, m) {
		t.Fatalf("read back with the key: %v", err)
	}
}

func TestUploadFileMetaSecondDayReusesChunks(t *testing.T) {
	f, c := newFakeWriterPBS(t)
	m := bigMeta(5000)
	if _, err := UploadFileMeta(c, m, 20000); err != nil {
		t.Fatal(err)
	}
	first := len(f.chunks)
	// The same details again, with one file changed: nearly all chunks are found.
	m.Archives["backup"].Entries[2500].Attrs = 99
	c2 := &PBSClient{BaseURL: c.BaseURL, Datastore: c.Datastore, Client: c.Client, WritersManifest: map[uint64]int{}}
	if _, err := UploadFileMeta(c2, m, 20000); err != nil {
		t.Fatal(err)
	}
	if added := len(f.chunks) - first; added > 3 {
		t.Errorf("a one file change added %d chunks (of %d)", added, first)
	}
}

func TestUploadFileMetaStoreFailureFallsBackToCappedBlob(t *testing.T) {
	f, c := newFakeWriterPBS(t)
	f.refuseIndex = true
	m := bigMeta(5000)
	up, err := UploadFileMeta(c, m, 20000)
	if err == nil && !up.Fallback {
		t.Fatalf("expected the fallback: %+v", up)
	}
	if !up.Fallback || up.StoreErr == nil || up.Dropped == 0 {
		t.Errorf("up=%+v err=%v: want fallback, a reason and dropped streams", up, err)
	}
	if hasFile(c, FileMetaStoreName) {
		t.Error("a store that was not written must not be in the manifest")
	}
}

// TestUploadFileMetaFallbackSpillsStreamsOnDisk: when the details store cannot
// be written, the streams of entries a backup's collector keeps on disk go to
// the spill store as those in memory do, none dropped.
func TestUploadFileMetaFallbackSpillsStreamsOnDisk(t *testing.T) {
	f, c := newFakeWriterPBS(t)
	f.refuseName = FileMetaStoreName
	collectAt(t, 50)
	a := &BackupFileMeta{Version: FileMetaVersion, Root: "C:\\a", Captured: "2026-12-10T10:00:00Z", Host: "h", SDDLs: []string{"D:(A;;FA;;;WD)"}}
	rnd := rand.New(rand.NewSource(1))
	want := map[string][]byte{}
	for i := 0; i < 1000; i++ {
		e := FileMetaEntry{Path: fmt.Sprintf("d%d/f%d.txt", i%7, i)}
		if i%2 == 0 {
			d := make([]byte, 200) // random, so the details stay large compressed
			rnd.Read(d)
			e.Streams = []StreamEntry{{Name: ":Zone.Identifier:$DATA", Size: int64(len(d)), Data: d}}
			want[e.Path] = d
		}
		if err := a.addCollected(e, nil); err != nil {
			t.Fatal(err)
		}
	}
	a.Collected = a.EntryCount()
	if err := a.finishCollected(); err != nil || !a.EntriesOnDisk() {
		t.Fatalf("finish: %v, on disk %v", err, a.EntriesOnDisk())
	}
	m := &CombinedBackupFileMeta{Version: FileMetaVersion, Captured: a.Captured, Host: "h", Archives: map[string]*BackupFileMeta{"backup": a}}
	defer m.Close()
	up, err := UploadFileMeta(c, m, 60000)
	if err != nil || !up.Fallback || up.Spilled != len(want) || up.Dropped != 0 {
		t.Fatalf("up=%+v err=%v: want the fallback with %d streams spilled, none dropped", up, err, len(want))
	}
	if !a.EntriesOnDisk() || a.EntryCount() != 1000 {
		t.Fatalf("after the spill: on disk %v, %d entries", a.EntriesOnDisk(), a.EntryCount())
	}
	got, err := c.DownloadFileMeta()
	if err != nil || got == nil || got.Archives["backup"] == nil {
		t.Fatalf("read back: %v", err)
	}
	ga := got.Archives["backup"]
	if len(ga.Entries) != 1000 || ga.OpenStore == nil {
		t.Fatalf("read back %d entries, OpenStore set %v", len(ga.Entries), ga.OpenStore != nil)
	}
	ra, err := ga.OpenStore(SpillStoreName)
	if err != nil {
		t.Fatal(err)
	}
	seen := 0
	for _, e := range ga.Entries {
		d, ok := want[e.Path]
		if !ok {
			continue
		}
		if len(e.Streams) != 1 {
			t.Fatalf("%s: %d streams", e.Path, len(e.Streams))
		}
		s := e.Streams[0]
		if s.Ref != SpillStoreName || s.Skipped != "" || len(s.Data) != 0 {
			t.Fatalf("%s: stream %+v, want it in the spill store", e.Path, s)
		}
		buf := make([]byte, s.Size)
		if _, err := ra.ReadAt(buf, s.Off); err != nil && err != io.EOF {
			t.Fatal(err)
		}
		if !bytes.Equal(buf, d) {
			t.Fatalf("%s: content in the spill store differs", e.Path)
		}
		seen++
	}
	if seen != len(want) {
		t.Fatalf("%d streams read back, want %d", seen, len(want))
	}
}

// Cutting the details down leaves out only content kept inside them: a stream
// already in a stream store keeps its place there, or a restore skips it.
func TestSerializeCappedKeepsStoredStreams(t *testing.T) {
	for _, onDisk := range []bool{false, true} {
		const n = 300
		if onDisk {
			collectAt(t, 50)
		} else {
			collectAt(t, 2*n)
		}
		a := &BackupFileMeta{Version: FileMetaVersion, Root: "C:\\a", Host: "h"}
		for i := 0; i < n; i++ {
			e := FileMetaEntry{Path: fmt.Sprintf("f%d.txt", i), Streams: []StreamEntry{
				{Name: ":small:$DATA", Size: 3, Data: []byte("abc")},
				{Name: ":large:$DATA", Size: 5 << 20, Ref: SpillStoreName, Off: int64(i) << 20},
				{Name: ":empty:$DATA"},
			}}
			if err := a.addCollected(e, nil); err != nil {
				t.Fatal(err)
			}
		}
		if err := a.finishCollected(); err != nil || a.EntriesOnDisk() != onDisk {
			t.Fatalf("finish: %v, on disk %v, want %v", err, a.EntriesOnDisk(), onDisk)
		}
		a.Collected = a.EntryCount()
		m := &CombinedBackupFileMeta{Version: FileMetaVersion, Host: "h", Archives: map[string]*BackupFileMeta{"backup": a}}
		blob, dropped, err := m.SerializeCapped(10)
		if err != nil || dropped != n {
			t.Fatalf("on disk %v: dropped %d (%v), want the %d small ones", onDisk, dropped, err, n)
		}
		got := decodedEntries(t, blob, true)
		if len(got) != n {
			t.Fatalf("on disk %v: %d entries, want %d", onDisk, len(got), n)
		}
		for _, e := range got {
			s := e.Streams
			if len(s) != 3 || s[0].Skipped == "" || len(s[0].Data) != 0 {
				t.Fatalf("on disk %v: %s: %+v, want the small stream's content left out", onDisk, e.Path, s)
			}
			if s[1].Skipped != "" || s[1].Ref != SpillStoreName || s[2].Skipped != "" {
				t.Fatalf("on disk %v: %s: %+v, want the stored and the empty stream kept", onDisk, e.Path, s)
			}
		}
		m.Close()
	}
}

func TestUploadFileMetaTooLargeForAnyBlobIsAnError(t *testing.T) {
	f, c := newFakeWriterPBS(t)
	f.refuseIndex = true
	f.blobMax = 100
	_, err := UploadFileMeta(c, bigMeta(500), 50)
	if err == nil || !strings.Contains(err.Error(), "encoded-size") {
		t.Errorf("err=%v, want the server's refusal", err)
	}
}

func TestReadsOldSnapshotWithoutDetails(t *testing.T) {
	_, c := newFakeWriterPBS(t)
	got, err := c.DownloadFileMeta()
	if got != nil || err != nil {
		t.Errorf("got %v, %v: a snapshot without details reads as none, no error", got, err)
	}
}
