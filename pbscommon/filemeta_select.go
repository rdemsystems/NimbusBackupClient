package pbscommon

// Keeping only the details a partial restore uses.
//
// A restore of a few folders from the backup of a large volume needs the
// details of those folders only, but the details file holds every file of
// the snapshot: about 300 bytes a file once decoded, so 2 GB or more for the
// 8 million files of issue #180. With a FileMetaSelection the decoder keeps
// just the entries the extraction will write; the rest is read and dropped.
//
// Everything the restore looks details up by (links, encrypted and sparse
// files, case sensitive folders, the pass that puts the details back) goes by
// the archive path of an entry it writes, and the extraction writes exactly
// the entries pathSelection lets through, plus the archive's top folder. The
// selection keeps the same ones, so nothing a restore needs is left out.

// FileMetaSelection is, for each archive a restore takes files from (the bare
// name, without ".pxar.didx", as CombinedBackupFileMeta.Archives keys it), the
// include paths given to its extraction (ExtractWithRewriter): none, or only
// empty ones, means the whole archive. The entries of an archive that is not
// in the selection are all dropped; its other fields (the SDDL dictionary,
// which the same-system check reads) are kept. A nil selection keeps
// everything.
type FileMetaSelection map[string][]string

// DownloadFileMetaFor is DownloadFileMeta keeping only the entries sel
// selects. A nil sel keeps everything.
func (pbs *PBSClient) DownloadFileMetaFor(sel FileMetaSelection) (*CombinedBackupFileMeta, error) {
	raw, err := pbs.DownloadBlob(FileMetaBlobName)
	if err != nil {
		// No blob: the details of a snapshot too large for one are in the
		// store (filemeta_large.go).
		meta, ok, derr := decodeFileMetaStore(pbs, sel)
		if !ok {
			return nil, nil
		}
		if derr != nil {
			return nil, derr
		}
		AttachStreamStores(pbs, meta)
		return meta, nil
	}
	meta, err := decodeFileMetaBlob(raw, sel)
	if err != nil {
		return nil, err
	}
	AttachStreamStores(pbs, meta)
	return meta, nil
}

// keepFor returns the test for the entries of archive name: nil when every
// entry is kept.
func (sel FileMetaSelection) keepFor(name string) func(path string) bool {
	if sel == nil {
		return nil
	}
	incs, ok := sel[name]
	if !ok {
		return func(string) bool { return false }
	}
	return selectionKeep(NormalizeIncludes(incs))
}

// selectionKeep is the test of an extraction of includes (pathSelection): an
// entry is kept when it is an include, below one, or above one (a folder the
// extraction makes to reach it), and always the archive's top folder. nil when
// there are no includes: everything is kept.
func selectionKeep(includes []string) func(path string) bool {
	if len(includes) == 0 {
		return nil
	}
	s := newPathSelection(includes)
	return func(path string) bool { return path == ArchiveTopPath || s.matches(path) }
}
