//go:build windows

package pbscommon

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// EFS (NTFS encryption). A file encrypted with EFS is backed up in its
// encrypted form with OpenEncryptedFileRaw / ReadEncryptedFileRaw, never
// decrypted: the archive holds the raw export, which only a Windows NTFS
// restore (OpenEncryptedFileRaw with CREATE_FOR_IMPORT, WriteEncryptedFileRaw)
// can turn back into the file. It opens only with the EFS certificate of the
// user who encrypted it. See docs/RESTORE_GUIDE.md.

var (
	modadvapi32EFS                        = windows.NewLazySystemDLL("advapi32.dll")
	procOpenEncryptedFileRaw              = modadvapi32EFS.NewProc("OpenEncryptedFileRawW")
	procReadEncryptedFileRaw              = modadvapi32EFS.NewProc("ReadEncryptedFileRaw")
	procWriteEncryptedFileRaw             = modadvapi32EFS.NewProc("WriteEncryptedFileRaw")
	procCloseEncryptedFileRaw             = modadvapi32EFS.NewProc("CloseEncryptedFileRaw")
	procQueryUsersOnEncryptedFile         = modadvapi32EFS.NewProc("QueryUsersOnEncryptedFile")
	procFreeEncryptionCertificateHashList = modadvapi32EFS.NewProc("FreeEncryptionCertificateHashList")
)

const (
	efsCreateForImport = 1 // CREATE_FOR_IMPORT
	efsOverwriteHidden = 4 // OVERWRITE_HIDDEN
)

// efsIO is what the export and import callbacks work on.
type efsIO struct {
	w   io.Writer
	r   io.Reader
	err error
}

var (
	efsIOMu     sync.Mutex
	efsIOs      = map[uintptr]*efsIO{}
	efsIONext   atomic.Uintptr
	efsExportCB = syscall.NewCallback(efsExportCallback)
	efsImportCB = syscall.NewCallback(efsImportCallback)
)

func efsRegister(c *efsIO) uintptr {
	id := efsIONext.Add(1)
	efsIOMu.Lock()
	efsIOs[id] = c
	efsIOMu.Unlock()
	return id
}

func efsUnregister(id uintptr) {
	efsIOMu.Lock()
	delete(efsIOs, id)
	efsIOMu.Unlock()
}

func efsLookup(id uintptr) *efsIO {
	efsIOMu.Lock()
	defer efsIOMu.Unlock()
	return efsIOs[id]
}

// ptr turns an address a callback was handed into a pointer.
func ptr(p uintptr) unsafe.Pointer { return *(*unsafe.Pointer)(unsafe.Pointer(&p)) }

// efsExportCallback is PFE_EXPORT_FUNC: DWORD (PBYTE pbData, PVOID ctx, ULONG ulLength).
func efsExportCallback(pbData, ctx, length uintptr) uintptr {
	c := efsLookup(ctx)
	if c == nil {
		return uintptr(windows.ERROR_INVALID_PARAMETER)
	}
	if length == 0 {
		return 0
	}
	if _, err := c.w.Write(unsafe.Slice((*byte)(ptr(pbData)), int(length))); err != nil {
		c.err = err
		return uintptr(windows.ERROR_WRITE_FAULT)
	}
	return 0
}

// efsImportCallback is PFE_IMPORT_FUNC: DWORD (PBYTE pbData, PVOID ctx, PULONG ulLength).
// It fills pbData with up to *ulLength bytes and sets *ulLength to how many;
// 0 ends the import.
func efsImportCallback(pbData, ctx, pLength uintptr) uintptr {
	c := efsLookup(ctx)
	if c == nil {
		return uintptr(windows.ERROR_INVALID_PARAMETER)
	}
	length := (*uint32)(ptr(pLength))
	buf := unsafe.Slice((*byte)(ptr(pbData)), int(*length))
	for {
		n, err := c.r.Read(buf)
		if n > 0 {
			*length = uint32(n)
			return 0
		}
		if err == io.EOF {
			*length = 0
			return 0
		}
		if err != nil {
			c.err = err
			*length = 0
			return uintptr(windows.ERROR_READ_FAULT)
		}
	}
}

// openEncryptedRaw opens path for raw export (flags 0) or import.
func openEncryptedRaw(path string, flags uintptr) (uintptr, error) {
	p, err := windows.UTF16PtrFromString(APIPath(path))
	if err != nil {
		return 0, err
	}
	var ctx uintptr
	r, _, _ := procOpenEncryptedFileRaw.Call(uintptr(unsafe.Pointer(p)), flags, uintptr(unsafe.Pointer(&ctx)))
	if r != 0 {
		return 0, syscall.Errno(r)
	}
	return ctx, nil
}

func closeEncryptedRaw(ctx uintptr) { _, _, _ = procCloseEncryptedFileRaw.Call(ctx) }

// exportEFSRaw writes the raw export of the encrypted file at path to w. It
// never decrypts: no certificate is needed, the backup privilege (or being the
// owner) is.
func exportEFSRaw(path string, w io.Writer) error {
	ctx, err := openEncryptedRaw(path, 0)
	if err != nil {
		return err
	}
	defer closeEncryptedRaw(ctx)
	c := &efsIO{w: w}
	id := efsRegister(c)
	defer efsUnregister(id)
	r, _, _ := procReadEncryptedFileRaw.Call(efsExportCB, id, ctx)
	if r != 0 {
		if c.err != nil {
			return c.err
		}
		return syscall.Errno(r)
	}
	return nil
}

// efsRawSum returns the size and SHA-256 of the raw export of the encrypted
// file at path, which is what a backup stores and a restore compares with. It
// never decrypts, so it needs no certificate; it fails when this account may
// not open the file for export.
func efsRawSum(path string) (int64, []byte, error) {
	h := sha256.New()
	cw := &countWriter{w: h}
	if err := exportEFSRaw(OSPath(path), cw); err != nil {
		return 0, nil, err
	}
	return cw.n, h.Sum(nil), nil
}

type countWriter struct {
	w io.Writer
	n int64
}

func (c *countWriter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.n += int64(n)
	return n, err
}

// importEFSRaw creates the file at path, which must not exist, from a raw
// export, encrypted as it was.
func importEFSRaw(path string, r io.Reader) error {
	restorePrivileges() // SeRestorePrivilege: the owner is not always the restoring account
	ctx, err := openEncryptedRaw(path, efsCreateForImport|efsOverwriteHidden)
	if err != nil {
		return err
	}
	c := &efsIO{r: r}
	id := efsRegister(c)
	rc, _, _ := procWriteEncryptedFileRaw.Call(efsImportCB, id, ctx)
	efsUnregister(id)
	closeEncryptedRaw(ctx)
	if rc != 0 {
		_ = os.Remove(path)
		if c.err != nil {
			return c.err
		}
		return syscall.Errno(rc)
	}
	return nil
}

// importEFSFile makes dst (which must not exist) an encrypted file from the
// raw export saved in rawPath.
func importEFSFile(rawPath, dst string) error {
	f, err := os.Open(rawPath)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := importEFSRaw(dst, f); err != nil {
		return fmt.Errorf("recreating the encrypted file: %w", err)
	}
	return nil
}

// isEFSInfo reports whether a directory listing's entry is an encrypted file
// (not a folder).
func isEFSInfo(info os.FileInfo) bool {
	if info == nil || info.IsDir() {
		return false
	}
	if d, ok := info.Sys().(*syscall.Win32FileAttributeData); ok && d != nil {
		return d.FileAttributes&attrEncrypted != 0 && d.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT == 0
	}
	return false
}

// efsSpool is a raw export held in a temporary file, so its size is known
// before it is written to the archive.
type efsSpool struct {
	f    *os.File
	Size int64
}

// exportEFSSpool exports the encrypted file at path to a temporary file.
func exportEFSSpool(path string) (*efsSpool, error) {
	f, err := os.CreateTemp("", "salvanza-efs-*.tmp")
	if err != nil {
		return nil, err
	}
	s := &efsSpool{f: f}
	if err := exportEFSRaw(path, f); err != nil {
		s.Close()
		return nil, err
	}
	size, err := f.Seek(0, io.SeekEnd)
	if err == nil {
		_, err = f.Seek(0, io.SeekStart)
	}
	if err != nil {
		s.Close()
		return nil, err
	}
	s.Size = size
	return s, nil
}

func (s *efsSpool) Read(p []byte) (int, error) { return s.f.Read(p) }

// Close removes the temporary file.
func (s *efsSpool) Close() error {
	name := s.f.Name()
	err := s.f.Close()
	_ = os.Remove(name)
	return err
}

// ENCRYPTION_CERTIFICATE_HASH_LIST and what it points to.
type efsHashList struct {
	N     uint32
	Users **efsHash
}
type efsHash struct {
	Total   uint32
	Sid     uintptr
	Hash    *efsBlob
	Display *uint16
}
type efsBlob struct {
	Cb uint32
	Pb *byte
}

// efsCertWarning checks the encrypted file at path against the certificates
// of the account running this restore (the personal store) and says which of
// the file's certificates it does not have, or "" when it has one. The file
// opens only with such a certificate and its private key.
func efsCertWarning(path string) string {
	p, err := windows.UTF16PtrFromString(APIPath(path))
	if err != nil {
		return ""
	}
	var list *efsHashList
	r, _, _ := procQueryUsersOnEncryptedFile.Call(uintptr(unsafe.Pointer(p)), uintptr(unsafe.Pointer(&list)))
	if r != 0 || list == nil {
		return ""
	}
	defer procFreeEncryptionCertificateHashList.Call(uintptr(unsafe.Pointer(list)))
	if list.N == 0 || list.Users == nil {
		return ""
	}
	store, err := windows.CertOpenSystemStore(0, windows.StringToUTF16Ptr("MY"))
	if err != nil {
		return ""
	}
	defer windows.CertCloseStore(store, 0)
	var missing []string
	for _, u := range unsafe.Slice(list.Users, int(list.N)) {
		if u == nil || u.Hash == nil || u.Hash.Pb == nil || u.Hash.Cb == 0 {
			continue
		}
		blob := efsBlob{Cb: u.Hash.Cb, Pb: u.Hash.Pb} // CRYPT_HASH_BLOB has the same layout
		cert, err := windows.CertFindCertificateInStore(store, windows.X509_ASN_ENCODING|windows.PKCS_7_ASN_ENCODING, 0, windows.CERT_FIND_HASH, unsafe.Pointer(&blob), nil)
		if err == nil && cert != nil {
			_ = windows.CertFreeCertificateContext(cert)
			return "" // the account holds a certificate the file lists
		}
		missing = append(missing, strings.ToUpper(hex.EncodeToString(unsafe.Slice(u.Hash.Pb, int(u.Hash.Cb)))))
	}
	if len(missing) == 0 {
		return ""
	}
	return fmt.Sprintf("the account doing this restore does not hold the EFS certificate the file needs (thumbprint %s): the file will not open until that certificate and its private key are imported", strings.Join(missing, ", "))
}
