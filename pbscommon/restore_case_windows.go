//go:build windows

package pbscommon

import (
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"
	"unsafe"

	"golang.org/x/sys/windows"
)

// pathSeps are the characters that separate the names of a path.
const pathSeps = `\/`

// storedForm: names stored in different ways are different names to Windows.
func storedForm(name string) string { return name }

// spelledFolder returns dir with its names as they are stored; id is what
// folderOnDisk said of it.
func spelledFolder(dir, id string) string { return spelledAs(dir, id) }

// caseElse is what else can be done about two names that differ only in case.
func caseElse(dir string) string {
	return ", or make the folder case-sensitive first with fsutil file setCaseSensitiveInfo " + dir + " enable"
}

// folderOnDisk returns the path the system gives the folder at osp, the same
// one by whatever case, short name, junction or drive it was reached ("" when
// it cannot be asked), whether the folder is case sensitive (the Windows
// per-folder flag), and the rule of its disk for names that are one.
func folderOnDisk(osp string) (path string, sensitive bool, fold func(string) string) {
	fold = foldName
	p, err := windows.UTF16PtrFromString(LongPath(osp))
	if err != nil {
		return "", false, fold
	}
	h, err := windows.CreateFile(p, windows.FILE_READ_ATTRIBUTES|windows.SYNCHRONIZE,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING,
		windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return "", false, fold
	}
	defer windows.CloseHandle(h)
	sensitive = queryCaseSensitive(h)
	switch fsOf(h) {
	case "exFAT":
		fold = foldNameExFAT
	case "FAT", "FAT32":
		fold = foldNameFAT
	}
	const volumeNameNT = 2 // \Device\...: also for a volume without a drive letter
	buf := make([]uint16, 512)
	for {
		n, err := windows.GetFinalPathNameByHandle(h, &buf[0], uint32(len(buf)), volumeNameNT)
		if err != nil || n == 0 {
			return "", sensitive, fold
		}
		if int(n) < len(buf) {
			path = windows.UTF16ToString(buf[:n])
			if strings.HasPrefix(path, `\Device\Mup\`) {
				// A share says NTFS whatever is behind it (Samba takes σ and ς
				// as one): the widest rule.
				fold = widestFold
			}
			return path, sensitive, fold
		}
		buf = make([]uint16, n+1)
	}
}

// fsOf is the name of the file system the open file or folder h is on.
func fsOf(h windows.Handle) string {
	var name [32]uint16
	if windows.GetVolumeInformationByHandle(h, nil, 0, nil, nil, nil, &name[0], uint32(len(name))) != nil {
		return ""
	}
	return windows.UTF16ToString(name[:])
}

// nameOnDisk returns the name, as it is stored, of the file or folder osp
// leads to, "" when there is none.
func nameOnDisk(osp string) string {
	if strings.ContainsAny(osp[strings.LastIndexAny(osp, `\/`)+1:], "*?") {
		return ""
	}
	p, err := windows.UTF16PtrFromString(LongPath(osp))
	if err != nil {
		return ""
	}
	var fd windows.Win32finddata
	h, err := windows.FindFirstFile(p, &fd)
	if err != nil {
		return ""
	}
	_ = windows.FindClose(h)
	return windows.UTF16ToString(fd.FileName[:])
}

// upcaseTable is Windows' own upper case of every UTF-16 unit, by which NTFS
// takes two names as one. Go's letters differ from it: K and the Kelvin sign are
// two for Windows, and so are Σ and ς.
var upcaseTable = sync.OnceValue(func() *[1 << 16]uint16 {
	t := new([1 << 16]uint16)
	up := windows.NewLazySystemDLL("ntdll.dll").NewProc("RtlUpcaseUnicodeChar")
	known := up.Find() == nil
	for i := range t {
		t[i] = uint16(i)
		if known {
			r, _, _ := up.Call(uintptr(i))
			t[i] = uint16(r)
		} else if i >= 'a' && i <= 'z' {
			t[i] = uint16(i) - 'a' + 'A'
		}
	}
	return t
})

// foldName returns a text that is the same for all names that are one name in
// a folder that is not case sensitive. It is for comparing only.
func foldName(name string) string { return foldBy(upcaseTable(), name) }

func foldBy(t *[1 << 16]uint16, name string) string {
	u, err := windows.UTF16FromString(name)
	if err != nil {
		return name
	}
	out := make([]byte, 0, 2*len(u))
	for _, c := range u[:len(u)-1] {
		c = t[c]
		out = append(out, byte(c), byte(c>>8))
	}
	return string(out)
}

// foldNameExFAT is foldName for an exFAT disk, whose own table takes a few more
// letters as one (Σ and ς). All letters that are one in any way count as one
// here: a file too many is reported rather than lost.
func foldNameExFAT(name string) string { return foldBy(exfatTable(), name) }

// widestFold is the rule for a folder whose disk is not known: the one that
// takes the most letters as one.
func widestFold(name string) string { return foldNameFAT(name) }

// foldNameFAT is the same for a FAT disk. It finds a name that fits 8.3 also by
// its letters in the old code page, where several become one (ı and i, Ł and L).
func foldNameFAT(name string) string {
	if fits83(name) {
		return foldBy(fatTable(), name)
	}
	return foldNameExFAT(name)
}

func fits83(name string) bool {
	base, ext, _ := strings.Cut(name, ".")
	return base != "" && utf8.RuneCountInString(base) <= 8 && utf8.RuneCountInString(ext) <= 3 && !strings.ContainsAny(name, " +,;=[]") && !strings.Contains(ext, ".")
}

var (
	exfatTable = sync.OnceValue(func() *[1 << 16]uint16 { return sameLetters(false) })
	fatTable   = sync.OnceValue(func() *[1 << 16]uint16 { return sameLetters(true) })
)

// sameLetters gives all letters that are linked by any of the rules, also by way
// of others, the same one: by Windows' upper case, by Unicode's, and with oem by
// the old code page.
func sameLetters(oem bool) *[1 << 16]uint16 {
	t := new([1 << 16]uint16)
	for i := range t {
		t[i] = uint16(i)
	}
	first := func(c uint16) uint16 {
		for t[c] != c {
			t[c] = t[t[c]]
			c = t[c]
		}
		return c
	}
	link := func(a, b uint16) {
		a, b = first(a), first(b)
		t[max(a, b)] = min(a, b)
	}
	up := upcaseTable()
	for i := range t {
		c := uint16(i)
		link(c, up[i])
		if f := unicode.SimpleFold(rune(i)); f <= 0xffff {
			link(c, uint16(f))
		}
		if oem {
			link(c, oemLetter(c))
		}
	}
	for i := range t {
		t[i] = first(uint16(i))
	}
	return t
}

var wideCharToMultiByte = windows.NewLazySystemDLL("kernel32.dll").NewProc("WideCharToMultiByte")

// oemLetter returns the letter Windows takes for c in the old (OEM) code page,
// c itself when there is none.
func oemLetter(c uint16) uint16 {
	const oemCP = 1
	if c < 0x80 || wideCharToMultiByte.Find() != nil {
		return c
	}
	b, none := [4]byte{}, int32(0)
	n, _, _ := wideCharToMultiByte.Call(oemCP, 0, uintptr(unsafe.Pointer(&c)), 1, uintptr(unsafe.Pointer(&b[0])), uintptr(len(b)), 0, uintptr(unsafe.Pointer(&none)))
	if n == 0 || none != 0 {
		return c
	}
	var back [4]uint16
	if m, err := windows.MultiByteToWideChar(oemCP, 0, &b[0], int32(n), &back[0], int32(len(back))); err != nil || m != 1 {
		return c
	}
	return back[0]
}
