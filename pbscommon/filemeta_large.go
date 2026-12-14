package pbscommon

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"sort"
	"strconv"
)

// The details of a snapshot that do not fit one PBS blob.
//
// The details file (FileMetaBlobName) is one PBS blob, and PBS refuses a blob
// over 16 MiB (about 4 million files with permissions, attributes and streams
// of an NTFS volume). A backup of a large volume, 12.9 million entries in issue
// #180, passed it by a factor of ten, so the details were not stored at all
// (permissions, attributes and streams lost for every file) while the backup
// went on and reported success.
//
// A backup whose details are over the limit stores them as FileMetaStoreName
// instead: the same JSON, not compressed by us, as one dynamic index of the
// snapshot, which the server cuts into chunks, compresses and, with a key,
// encrypts like any archive. It has no size limit, and a day's changes to it
// are local, so the next snapshot shares most of its chunks. The official
// client lists it and ignores it, as it ignores the stream stores
// (streamstore.go). A reader takes the blob when the snapshot has one and the
// store otherwise (DownloadFileMeta), so every older snapshot reads as before
// and older versions of this client read every snapshot whose details fit a
// blob.

// FileMetaStoreName is the archive that holds the details of a snapshot too
// large for FileMetaBlobName. It is never present together with the blob,
// except that a blob written because the store could not be (the fallback of
// UploadFileMeta) is the one a reader takes.
const FileMetaStoreName = "proxmox-client-acls.json.didx"

// FileMetaBlobLimitEnv names the environment variable that sets the size, in
// bytes, over which the details go to the store: for tests, to exercise the
// large form with a small volume. Unset, MaxFileMetaBlobBytes applies.
const FileMetaBlobLimitEnv = "SALVANZA_FILE_META_BLOB_LIMIT"

// FileMetaBlobLimit is the size the details blob may have: MaxFileMetaBlobBytes,
// or what FileMetaBlobLimitEnv sets.
func FileMetaBlobLimit() int {
	if v := os.Getenv(FileMetaBlobLimitEnv); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			return n
		}
	}
	return MaxFileMetaBlobBytes
}

// WriteFileMetaJSON writes m as the JSON a reader decodes into a
// CombinedBackupFileMeta, one entry at a time, so that the whole text is never
// in memory (for 12.9 million entries it is several GB). Archives are in name
// order, so the same details always make the same bytes.
func WriteFileMetaJSON(w io.Writer, m *CombinedBackupFileMeta) error {
	_, err := writeFileMetaJSON(w, m, false)
	return err
}

// writeFileMetaJSON is WriteFileMetaJSON; with dropInline the content of the
// streams kept inside the details is left out (SerializeCapped), and dropped
// says of how many.
func writeFileMetaJSON(w io.Writer, m *CombinedBackupFileMeta, dropInline bool) (dropped int, err error) {
	bw := bufio.NewWriterSize(w, 1<<20)
	head := *m
	head.Archives = nil
	hb, err := json.Marshal(&head)
	if err != nil {
		return 0, err
	}
	// head ends with `"archives":null}`.
	const tail = `"archives":null}`
	if !bytes.HasSuffix(hb, []byte(tail)) {
		return 0, errors.New("unexpected layout of the file details")
	}
	bw.Write(hb[:len(hb)-len(tail)])
	bw.WriteString(`"archives":{`)
	names := make([]string, 0, len(m.Archives))
	for n := range m.Archives {
		names = append(names, n)
	}
	sort.Strings(names)
	for i, n := range names {
		if i > 0 {
			bw.WriteByte(',')
		}
		nb, _ := json.Marshal(n)
		bw.Write(nb)
		bw.WriteByte(':')
		a := m.Archives[n]
		if a == nil {
			bw.WriteString("null")
			continue
		}
		d, err := writeArchiveMetaJSON(bw, a, dropInline)
		dropped += d
		if err != nil {
			return dropped, err
		}
	}
	bw.WriteString("}}")
	return dropped, bw.Flush()
}

func writeArchiveMetaJSON(bw *bufio.Writer, a *BackupFileMeta, dropInline bool) (dropped int, err error) {
	if a.Entries == nil && a.store == nil {
		hb, err := json.Marshal(a) // `"entries":null`, as encoding/json writes it
		if err != nil {
			return 0, err
		}
		_, err = bw.Write(hb)
		return 0, err
	}
	c := *a
	c.Entries = []FileMetaEntry{}
	c.store = nil
	hb, err := json.Marshal(&c)
	if err != nil {
		return 0, err
	}
	// c ends with `"entries":[]}` (entries is the last field).
	const tail = `"entries":[]}`
	if !bytes.HasSuffix(hb, []byte(tail)) {
		return 0, errors.New("unexpected layout of the archive file details")
	}
	bw.Write(hb[:len(hb)-2]) // keep `"entries":[`
	first := true
	put := func(eb []byte) error {
		if !first {
			bw.WriteByte(',')
		}
		first = false
		_, err := bw.Write(eb)
		return err
	}
	// Entries a backup's collector moved to disk (addCollected), as they
	// were written; decoded again only to leave out the content of their
	// streams (SerializeCapped).
	if a.store != nil {
		err := a.store.eachRaw(func(raw []byte) error {
			if !dropInline || !bytes.Contains(raw, []byte(`"t":[`)) {
				return put(raw)
			}
			var e FileMetaEntry
			if err := json.Unmarshal(raw, &e); err != nil {
				return err
			}
			dropped += dropInlineStreams(&e)
			eb, err := json.Marshal(&e)
			if err != nil {
				return err
			}
			return put(eb)
		})
		if err != nil {
			return dropped, err
		}
	}
	for i := range a.Entries {
		eb, err := json.Marshal(&a.Entries[i])
		if err != nil {
			return dropped, err
		}
		if err := put(eb); err != nil {
			return dropped, err
		}
	}
	bw.WriteString("]}")
	return dropped, nil
}

// dropInlineStreams leaves out the content of e's streams kept inside the
// details (each marked Skipped), and returns how many it dropped. A stream
// whose content is in a stream store stays as it is: it takes next to no room
// here, and a restore does not put back a stream marked Skipped.
func dropInlineStreams(e *FileMetaEntry) int {
	n := 0
	for j := range e.Streams {
		s := &e.Streams[j]
		if spillable(s) {
			s.Data, s.Skipped = nil, "metadata record too large"
			n++
		}
	}
	return n
}

// errBlobTooLarge stops the serializing of details that already passed the
// blob limit.
var errBlobTooLarge = errors.New("file details too large for one blob")

type cappedBuffer struct {
	buf   bytes.Buffer
	limit int
}

func (c *cappedBuffer) Write(p []byte) (int, error) {
	if c.buf.Len()+len(p) > c.limit {
		return 0, errBlobTooLarge
	}
	return c.buf.Write(p)
}

// serializeWithin is Serialize (the gzipped details), but gives up as soon as
// the result passes limit instead of building all of it: ok is false then.
func serializeWithin(m *CombinedBackupFileMeta, limit int) (blob []byte, ok bool, err error) {
	cb := &cappedBuffer{limit: limit}
	gz := gzip.NewWriter(cb)
	werr := WriteFileMetaJSON(gz, m)
	if werr == nil {
		werr = gz.Close()
	}
	if errors.Is(werr, errBlobTooLarge) {
		return nil, false, nil
	}
	if werr != nil {
		return nil, false, werr
	}
	return cb.buf.Bytes(), true, nil
}

// FileMetaUpload says how UploadFileMeta stored the details.
type FileMetaUpload struct {
	// InStore is set when the details are in FileMetaStoreName (they passed the
	// blob limit); StoreBytes is the length of that archive.
	InStore    bool
	StoreBytes int64
	// Fallback is set when the store could not be written (StoreErr says why)
	// and the details went into the blob without the content of the streams
	// that did not fit: Spilled of them were moved to SpillStoreName, Dropped
	// were left out (their names and sizes are kept).
	Fallback bool
	StoreErr error
	Spilled  int
	Dropped  int
}

// UploadFileMeta stores the combined details in the snapshot: as the blob when
// it fits limit, else as the store, which has no limit. Only when the store
// cannot be written (the connection, the server) are the details cut down to
// fit the blob as before the store existed: small streams to the spill store,
// the content of the rest dropped (FileMetaUpload.Fallback). It returns an
// error only when no form of the details could be stored.
func UploadFileMeta(client *PBSClient, combined *CombinedBackupFileMeta, limit int) (FileMetaUpload, error) {
	var res FileMetaUpload
	blob, ok, err := serializeWithin(combined, limit)
	if err != nil {
		return res, err
	}
	if ok {
		return res, client.UploadBlob(FileMetaBlobName, blob)
	}
	n, serr := uploadFileMetaStore(client, combined)
	if serr == nil {
		res.InStore, res.StoreBytes = true, n
		return res, nil
	}
	res.Fallback, res.StoreErr = true, serr
	// A spill that failed leaves the streams where they were: what is still too
	// large is then dropped.
	res.Spilled, _ = SpillStreams(client, combined)
	blob, res.Dropped, err = combined.SerializeCapped(limit)
	if err != nil {
		return res, err
	}
	return res, client.UploadBlob(FileMetaBlobName, blob)
}

// uploadFileMetaStore writes the details to FileMetaStoreName. A store that
// could not be written to the end is taken out of the snapshot again, so a
// reader never meets half of it.
func uploadFileMetaStore(client *PBSClient, combined *CombinedBackupFileMeta) (int64, error) {
	w, err := NewStreamStoreWriter(client, FileMetaStoreName)
	if err != nil {
		return 0, err
	}
	pr, pw := io.Pipe()
	go func() { pw.CloseWithError(WriteFileMetaJSON(pw, combined)) }()
	_, n, rerr := w.AddReader(pr, true)
	_ = pr.CloseWithError(errors.New("closed"))
	stored, cerr := w.Close()
	if err := errors.Join(rerr, cerr); err != nil {
		client.DropManifestFile(w.wrid)
		return 0, err
	}
	if stored != n {
		client.DropManifestFile(w.wrid)
		return 0, fmt.Errorf("only %d of %d bytes of the file details were stored", stored, n)
	}
	return n, nil
}

// decodeFileMetaStore reads the details from FileMetaStoreName through the
// reader session pbs, keeping the entries sel selects. ok is false when the
// snapshot has no such archive.
func decodeFileMetaStore(pbs *PBSClient, sel FileMetaSelection) (meta *CombinedBackupFileMeta, ok bool, err error) {
	ra, size, oerr := pbs.NewDIDXReaderAt(FileMetaStoreName, 32, nil)
	if oerr != nil {
		var ke *SnapshotKeyError
		if errors.As(oerr, &ke) {
			return nil, true, oerr
		}
		return nil, false, nil
	}
	m, err := decodeFileMetaJSON(io.NewSectionReader(ra, 0, size), sel)
	if err != nil {
		return nil, true, fmt.Errorf("file details %s: %w", FileMetaStoreName, err)
	}
	return m, true, nil
}

// decodeFileMetaJSON decodes the details from r, the JSON as the store holds
// it, one entry at a time (filemeta_decode.go), keeping the entries sel
// selects.
func decodeFileMetaJSON(r io.Reader, sel FileMetaSelection) (*CombinedBackupFileMeta, error) {
	return decodeFileMetaStream(bufio.NewReaderSize(r, 1<<20), false, sel)
}
