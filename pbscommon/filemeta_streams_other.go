//go:build !windows

package pbscommon

import (
	"io"
	"os"
)

// WriteStreamsAndEAs: alternate data streams and NTFS extended attributes
// exist only on Windows, so a restore elsewhere writes none and counts the
// streams as skipped.
func ReadStreamsAndEAs(path string) ([]StreamEntry, []EAEntry, error) { return nil, nil, nil }

func WriteStreamsAndEAs(path string, streams []StreamEntry, eas []EAEntry) (written, skipped int, err error) {
	return 0, len(streams), nil
}

// WriteStreamsAndEAsFrom is WriteStreamsAndEAs for streams that may be held in
// a stream store; there is nothing to write here.
func WriteStreamsAndEAsFrom(path string, streams []StreamEntry, eas []EAEntry, open func(string) (io.ReaderAt, error)) (written, skipped int, err error) {
	return 0, len(streams), nil
}

func openStreamSource(path string) (io.ReadCloser, error) { return os.Open(path) }
