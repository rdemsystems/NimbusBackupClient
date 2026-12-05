package pbscommon

// Windows file attribute bits that describe how NTFS stores a file. They are
// recorded in the metadata record (FileMetaEntry.Attrs) and put back by a
// restore with their own calls (FSCTL_SET_SPARSE, FSCTL_SET_COMPRESSION,
// OpenEncryptedFileRaw), not through SetFileAttributes.
const (
	attrSparse     = 0x200
	attrReparse    = 0x400
	attrCompressed = 0x800
	attrEncrypted  = 0x4000

	// attrStorageBits are the bits SetFileAttributes cannot set.
	attrStorageBits = attrSparse | attrReparse | attrCompressed | attrEncrypted
)
