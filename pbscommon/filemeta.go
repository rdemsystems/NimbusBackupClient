package pbscommon

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"io"
)

const (
	// FileMetaBlobName is the PBS blob name of the per-snapshot metadata
	// side-car (NTFS ACLs on Windows, extended attributes incl. POSIX ACLs on
	// Linux). It must match the PBS file-name regex: bare basename, no leading
	// dot, ending in ".blob". The payload is gzipped JSON.
	FileMetaBlobName = "proxmox-client-acls.json.gz.blob"
	FileMetaVersion  = 1
)

// FileMetaEntry is the per-file/dir NTFS (Windows) or extended-attribute
// (Linux) metadata captured during the PXAR walk.
type FileMetaEntry struct {
	Path    string `json:"p"` // archive-relative path using forward slashes
	IsDir   bool   `json:"d,omitempty"`
	SDDLIdx int    `json:"s"`           // Windows: index into BackupFileMeta.SDDLs (dedup)
	Attrs   uint32 `json:"a"`           // Windows file attributes bitmask
	Reparse uint32 `json:"r,omitempty"` // reparse tag (0 if not a reparse point)
	// Created is the Windows creation time as a FILETIME (100 ns ticks since
	// 1601-01-01 UTC), 0 when not captured. pxar has no field for it (Linux
	// has no settable creation time), so it travels here. Added 2026-10-08;
	// older readers ignore it.
	Created int64 `json:"c,omitempty"`
	// Xattrs is Linux-only: every extended attribute on this file, name ->
	// raw value. POSIX ACLs travel here under their kernel names
	// (system.posix_acl_access / system.posix_acl_default), as raw bytes.
	Xattrs map[string][]byte `json:"x,omitempty"`
	// Streams are the file's (or folder's) alternate data streams on NTFS,
	// such as Zone.Identifier; EAs its NTFS extended attributes. Windows
	// only, added 2026-10-14; older readers ignore them.
	Streams []StreamEntry `json:"t,omitempty"`
	EAs     []EAEntry     `json:"e,omitempty"`
	// Link describes a Windows symbolic link or junction stored as a link
	// (the archive holds it as a symlink entry with the target text). SDDLIdx,
	// Attrs and Created are then the link's own, not its target's. Windows
	// only, added 2026-12-05; older readers ignore it.
	Link *LinkMeta `json:"l,omitempty"`
	// EFS marks a file encrypted with NTFS EFS whose archive content is the raw
	// EFS export (OpenEncryptedFileRaw / ReadEncryptedFileRaw), not the plain
	// content: only a restore on Windows onto NTFS can turn it back into the
	// encrypted file; elsewhere it is written as "<name>.efs". Windows only,
	// added 2026-12-05. A file with the encrypted attribute but no EFS mark was
	// backed up by an older version, as plain content.
	EFS bool `json:"efs,omitempty"`
	// More Windows details, added 2026-12-05; older readers ignore them.
	// Accessed is the last access time as a FILETIME (0 when not captured).
	// ShortName is the file's or folder's 8.3 name when it has one. CaseSensitive
	// marks a folder that is case sensitive (fsutil file setCaseSensitiveInfo).
	// ObjectID is the NTFS object ID (FSCTL_GET_OBJECT_ID), when the file has
	// one: 16 bytes, or 64 with the extended information (birth volume and
	// object ID, domain ID) when it has any. The recall bits of Attrs and Reparse (for a reparse point
	// that is not a link: OneDrive and other cloud placeholders, deduplicated
	// files) record how the file was stored; the pinned and unpinned bits are
	// put back on restore.
	Accessed      int64  `json:"at,omitempty"`
	ShortName     string `json:"sn,omitempty"`
	CaseSensitive bool   `json:"cs,omitempty"`
	ObjectID      []byte `json:"oid,omitempty"`
	// MacACL is macOS only, added 2026-12-05 (older readers ignore it): the
	// extended ACL in the text form of acl_to_text(3), each entry with its
	// user or group UUID and name.
	MacACL string `json:"ma,omitempty"`
	// macOS, added 2026-12-05; older readers ignore them. On macOS Created
	// holds the birth time (still a FILETIME, so a restore on Windows puts it
	// back as the creation time) and CreatedNs its nanoseconds below
	// Created's 100 ns unit. Flags are the BSD file flags (chflags(2)), all
	// of them; a restore puts back only those an owner, or root, may set
	// (MacRestorableFlags). FreeBSD and NetBSD record theirs here as well,
	// with FlagsOS set (BSDRestorableFlags).
	CreatedNs uint32 `json:"cn,omitempty"`
	Flags     uint32 `json:"fl,omitempty"`
	// MacXattrs are macOS extended attributes kept here rather than in the
	// archive: those too large for a pxar record (a big resource fork), name
	// -> value. MacXattrsLeft names attributes too large for the side-car as
	// well (see filemeta_mac_xattr_darwin.go). macOS only, added 2026-12-05.
	MacXattrs     map[string][]byte `json:"mx,omitempty"`
	MacXattrsLeft []string          `json:"mxl,omitempty"`
	// FreeBSD, NetBSD and Solaris, added 2026-12-05; older readers ignore
	// them. OSXattrs are extended attributes the archive's records cannot
	// carry, under the archive's naming ("user.<name>", "system.<name>"): the
	// system namespace of the BSDs, and attributes too large for a record.
	// NFS4ACL is an NFSv4 ACL (ZFS; UFS with nfsv4acls), for which pxar has no
	// record.
	OSXattrs map[string][]byte `json:"ox,omitempty"`
	NFS4ACL  *NFS4ACL          `json:"n4,omitempty"`
	// FlagsOS names the system whose flags the entry records: FlagsOSFreeBSD
	// or FlagsOSNetBSD (their chflags(2) flags in Flags), FlagsOSSolaris (the
	// system attributes in SolAttrs). Set, it also says they were read, so
	// none recorded means none were set. Empty is macOS, which recorded Flags
	// first. Added 2026-12-12; older readers ignore it.
	FlagsOS string `json:"fo,omitempty"`
	// SolAttrs are the Solaris and illumos system attributes set on the file
	// or folder, by their fgetattr(3C) names ("hidden", "immutable"), sorted.
	// On Solaris, Created and CreatedNs hold the creation time (crtime).
	// Added 2026-12-12; older readers ignore it.
	SolAttrs []string `json:"sa,omitempty"`
	// SynoBits are the Synology archive bits of a file or folder on a
	// Synology volume with ACLs (filemeta_syno.go): whether it was in ACL
	// mode, had its own ACL (the system.syno_acl_self attribute in Xattrs) and
	// inherited. Linux on x86_64 only, 0 when not read on that volume, and
	// SynoBitsUnread for an entry whose bits alone could not be read. Added
	// 2026-12-16; older readers ignore it.
	SynoBits uint32 `json:"sy,omitempty"`
}

// Kinds of NFSv4 ACL (NFS4ACL.Kind): the entry layout of the system that
// recorded it, which only the same kind of system puts back.
const (
	NFS4KindBSD     = "bsd"     // FreeBSD and NetBSD struct acl entries
	NFS4KindSolaris = "solaris" // Solaris and illumos ace_t entries
)

// NFS4ACL is an NFSv4 ACL as the system lists it.
type NFS4ACL struct {
	Kind    string    `json:"k"`
	Entries []NFS4ACE `json:"e"`
}

// NFS4ACE is one entry: on the BSDs ae_tag, ae_id, ae_perm, ae_entry_type and
// ae_flags; on Solaris a_who, a_access_mask, a_type and a_flags (Tag unused).
type NFS4ACE struct {
	Tag   uint32 `json:"t,omitempty"`
	ID    uint32 `json:"i"`
	Perm  uint32 `json:"p"`
	Type  uint16 `json:"y,omitempty"`
	Flags uint16 `json:"f,omitempty"`
}

// Kinds of Windows link (LinkMeta.Kind).
const (
	LinkKindFile     = "file"     // symbolic link to a file (mklink)
	LinkKindDir      = "dir"      // symbolic link to a folder (mklink /D)
	LinkKindJunction = "junction" // junction, a mount point (mklink /J)
)

// LinkMeta is what a restore needs to make a Windows link again exactly as it
// was: its kind, and the reparse point's substitute and print names (Sub is
// the name Windows follows, such as \??\C:\Users\Public; Print the one shown,
// such as C:\Users\Public). Relative marks a symbolic link whose target is
// relative to the folder that holds it.
type LinkMeta struct {
	Kind     string `json:"k"`
	Relative bool   `json:"rel,omitempty"`
	Sub      string `json:"sub,omitempty"`
	Print    string `json:"pr,omitempty"`
}

// StreamEntry is one alternate data stream. Its content is in Data (a small
// stream), or in the snapshot's stream store (Ref names the store archive, Off
// is where the content starts in it and Size how long it is: larger streams,
// without any size limit), or it is empty. Skipped is set when the content
// could not be recorded (unreadable, or not stored).
type StreamEntry struct {
	Name    string `json:"n"`
	Size    int64  `json:"z"`
	Data    []byte `json:"d,omitempty"`
	Skipped string `json:"k,omitempty"`
	Ref     string `json:"r,omitempty"`
	Off     int64  `json:"o,omitempty"`

	// pending marks a stream a backup is going to store (StoreStreams).
	pending bool
}

// EAEntry is one NTFS extended attribute (FILE_FULL_EA_INFORMATION).
type EAEntry struct {
	Name  string `json:"n"`
	Flags uint8  `json:"f,omitempty"`
	Value []byte `json:"v,omitempty"`
}

const (
	// MaxStreamBytes is the largest alternate data stream kept inside the
	// metadata blob. Nearly all are a few hundred bytes (Zone.Identifier).
	// Larger ones go to the snapshot's stream store (streamstore.go).
	MaxStreamBytes = 1 << 20
	// MaxStreamBytesTotal bounds the stream content one archive keeps inside
	// the metadata blob, so it stays well inside PBS's blob size limit; the
	// rest goes to the stream store.
	MaxStreamBytesTotal = 8 << 20
	// MaxFileMetaBlobBytes is the size the serialized metadata blob must stay
	// under (PBS refuses blobs over 16 MiB).
	MaxFileMetaBlobBytes = 15 << 20
)

// SerializeCapped is Serialize, but if the blob would be larger than limit
// the recorded stream contents are dropped (each marked Skipped) and it is
// serialized again, so permissions and attributes are never lost to a large
// stream. dropped counts the streams whose content was dropped.
func (m *CombinedBackupFileMeta) SerializeCapped(limit int) (blob []byte, dropped int, err error) {
	blob, err = m.Serialize()
	if err != nil || len(blob) <= limit || m == nil {
		return blob, 0, err
	}
	for _, a := range m.Archives {
		if a == nil {
			continue
		}
		for i := range a.Entries {
			dropped += dropInlineStreams(&a.Entries[i])
		}
	}
	if m.onDisk() {
		// The entries on disk lose their streams' content as they are written.
		var d int
		blob, err = gzipWith(func(w io.Writer) error {
			var werr error
			d, werr = writeFileMetaJSON(w, m, true)
			return werr
		})
		return blob, dropped + d, err
	}
	if dropped == 0 {
		return blob, 0, nil
	}
	blob, err = m.Serialize()
	return blob, dropped, err
}

// BackupFileMeta is the root of the metadata side-car for one archive.
type BackupFileMeta struct {
	Version   int             `json:"version"`
	Root      string          `json:"root"`     // filesystem root that was walked
	Captured  string          `json:"captured"` // RFC3339 timestamp
	Host      string          `json:"host"`
	Collected int             `json:"collected"` // count of entries
	Errors    int             `json:"errors"`    // count of files that failed lookup
	SDDLs     []string        `json:"sddl"`      // dedup dictionary
	Entries   []FileMetaEntry `json:"entries"`

	// OpenStore opens a stream store of the snapshot by archive name (set by
	// DownloadFileMeta when a stream refers to one); never serialized.
	OpenStore func(name string) (io.ReaderAt, error) `json:"-"`

	// store holds the entries instead of Entries when a restore decoded more
	// of them than it keeps in memory (filemeta_disk.go): read them through
	// EachEntry. For a backup's collector it holds the entries moved to disk,
	// and Entries the rest (addCollected).
	store *entryStore
	// held is how many of Entries a backup's collector keeps in memory at the
	// front (addCollected); spillOff stops moving entries to disk, after
	// spillErr if writing failed.
	held     int
	spillOff bool
	spillErr error
}

// CombinedBackupFileMeta aggregates one BackupFileMeta per archive into a
// single blob for the snapshot, keyed by the bare archive name (without the
// ".pxar.didx" suffix).
type CombinedBackupFileMeta struct {
	Version  int    `json:"version"`
	Captured string `json:"captured"` // RFC3339 timestamp
	Host     string `json:"host"`
	// MachineID is pbscommon.MachineID() of the computer backed up (from
	// 2.1): the restore's same-system check compares it with its own.
	MachineID string                     `json:"machine_id,omitempty"`
	Archives  map[string]*BackupFileMeta `json:"archives"`
}

// SerializeFileMeta gzips a single archive's metadata.
func SerializeFileMeta(meta *BackupFileMeta) ([]byte, error) {
	if meta == nil {
		return nil, nil
	}
	if meta.store != nil {
		return gzipWith(func(w io.Writer) error {
			bw := bufio.NewWriterSize(w, 1<<20)
			if _, err := writeArchiveMetaJSON(bw, meta, false); err != nil {
				return err
			}
			return bw.Flush()
		})
	}
	return gzipJSON(meta)
}

// Serialize gzips the combined metadata.
func (m *CombinedBackupFileMeta) Serialize() ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	if m.onDisk() {
		return gzipWith(func(w io.Writer) error { return WriteFileMetaJSON(w, m) })
	}
	return gzipJSON(m)
}

// onDisk reports whether some of m's entries are kept on disk (a large
// backup's, addCollected), so that only WriteFileMetaJSON writes all of them.
func (m *CombinedBackupFileMeta) onDisk() bool {
	for _, a := range m.Archives {
		if a != nil && a.store != nil {
			return true
		}
	}
	return false
}

func gzipJSON(v interface{}) ([]byte, error) {
	return gzipWith(func(w io.Writer) error { return json.NewEncoder(w).Encode(v) })
}

func gzipWith(write func(w io.Writer) error) ([]byte, error) {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	if err := write(gz); err != nil {
		_ = gz.Close()
		return nil, err
	}
	if err := gz.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
