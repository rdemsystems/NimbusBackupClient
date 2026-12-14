package pbscommon

import "os"

// SALVANZA_SPILL_ALL=1 runs the package's tests with every list of restored
// files and every archive's details kept on disk (ExtractedList,
// filemeta_disk.go), the previous snapshot's files of every backup with
// metadata change detection (payload_reuse_files.go), and every catalog a
// selection by pattern reads (catalog_snapshot.go);
// SALVANZA_SPILL_ALL=records only the lists of restored
// files. It checks that the suite gives the same results that way; with the
// details on disk, the tests that look at the decoded Entries themselves
// find none there, as they should (filemeta_disk.go).
//
//	SALVANZA_SPILL_ALL=records go test .
func init() {
	switch os.Getenv("SALVANZA_SPILL_ALL") {
	case "":
	case "records":
		ExtractedSpillAt = 0
	default:
		ExtractedSpillAt, FileMetaSpillAt, PrevFilesSpillAt, CatalogSpillAt = 0, 0, 0, 0
	}
}
