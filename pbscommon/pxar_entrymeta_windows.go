//go:build windows

package pbscommon

import (
	"fmt"
	"os"
	"syscall"

	"golang.org/x/sys/windows"
)

// The FAT attributes of the archive's ENTRY flags on Windows: hidden, system
// and archive are written as the official client writes the FAT attributes of
// a file on a FAT volume (pbs-client flags.rs, FAT_ATTR_MAP), so the official
// client and Linux see them; the full attribute mask stays in the details
// file. Windows' FILE_ATTRIBUTE_HIDDEN (0x2), SYSTEM (0x4) and ARCHIVE (0x20)
// are the same bits as the FAT ones.

func init() {
	collectEntryMetaOS = windowsCollectEntryMeta
	applyFlagsOS = windowsApplyFlags
	// Only the FAT attributes can be put back on Windows; the Linux ones
	// (immutable, append-only and the others) have no counterpart there.
	applyFlagsSupported = FlagHidden | FlagSystem | FlagArchive
}

// windowsCollectEntryMeta reads the hidden, system and archive attributes
// from the Lstat result.
func windowsCollectEntryMeta(path string, info os.FileInfo, parentDir string) (*EntryMeta, error) {
	d, ok := info.Sys().(*syscall.Win32FileAttributeData)
	if !ok {
		return nil, nil
	}
	flags := FlagsFromFatAttr(uint64(d.FileAttributes))
	if flags == 0 {
		return nil, nil
	}
	return &EntryMeta{Flags: flags}, nil
}

// windowsApplyFlags puts back the hidden, system and archive attributes the
// entry recorded, as the official client sets a file's FAT attributes: the
// three are set to exactly what was recorded (an entry with none of them, one
// from a file system without FAT attributes, is left as Windows made it). The
// file's other attributes stay as they are (read-only comes from the file's
// mode, the rest from the details file).
func windowsApplyFlags(path string, flags uint64) error {
	bits := uint32(FatAttrFromFlags(flags))
	if bits == 0 {
		return nil
	}
	const fat = windows.FILE_ATTRIBUTE_HIDDEN | windows.FILE_ATTRIBUTE_SYSTEM | windows.FILE_ATTRIBUTE_ARCHIVE
	p, err := windows.UTF16PtrFromString(APIPath(path))
	if err != nil {
		return err
	}
	cur, err := windows.GetFileAttributes(p)
	if err != nil {
		return fmt.Errorf("read attributes: %w", err)
	}
	want := cur&^fat | bits
	if want == cur {
		return nil
	}
	if err := windows.SetFileAttributes(p, settableAttrs(want)); err != nil {
		return fmt.Errorf("set attributes: %w", err)
	}
	return nil
}
