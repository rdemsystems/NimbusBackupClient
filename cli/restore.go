package main

// salvanza-cli restore: proxmox-backup-client restore on the command line.
// The archive is read and written by the same code as the app's and the text
// window's restores (pbscommon's PXARReader on a lazily fetched archive).

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"

	"clientcommon"
	"pbscommon"
)

// listFlag is a repeatable string option.
type listFlag []string

func (l *listFlag) String() string     { return strings.Join(*l, ",") }
func (l *listFlag) Set(v string) error { *l = append(*l, v); return nil }

type restoreOptions struct {
	patterns                                                  listFlag
	allowExistingDirs                                         bool
	ignoreACLs, ignoreXattrs, ignoreOwnership, ignorePerms    bool
	overwrite, overwriteFiles, overwriteSymlinks, overwriteHL bool
	ignoreDeviceErrors, ignoreMissingSignature                bool
	preludeTarget                                             string
	noTimes                                                   bool
	// Owner mapping (not in the official client): restore as a chosen owner,
	// or with some recorded uids and gids changed.
	owner          string
	mapUID, mapGID listFlag
	// debug (-debug): what -verbose shows, and DEBUG lines with the system
	// and each restored entry's details, on standard error.
	debug bool
}

// choices are the options as the shared restore code takes them.
func (r restoreOptions) choices() pbscommon.RestoreChoices {
	c := pbscommon.RestoreChoices{
		IgnoreACLs: r.ignoreACLs, IgnoreXattrs: r.ignoreXattrs,
		IgnoreOwnership: r.ignoreOwnership, IgnorePermissions: r.ignorePerms,
		NoTimes:   r.noTimes,
		Overwrite: pbscommon.OverwriteKinds{Files: r.overwriteFiles, Symlinks: r.overwriteSymlinks, Hardlinks: r.overwriteHL},
	}
	if r.overwrite {
		c.Overwrite = pbscommon.OverwriteAll()
	}
	return c
}

func restoreMain() {
	spec := cmdSpec{
		name: "restore", args: "<snapshot> <archive-name> <target>", min: 3, max: 3,
		summary: "Restores one archive of a snapshot, as proxmox-backup-client restore does.\n" +
			"<snapshot> is type/id/time (host/web1/2026-12-05T10:00:00Z), or a group (host/web1)\n" +
			"for its newest snapshot. <archive-name> is a name salvanza-cli snapshot files lists\n" +
			"(root.pxar or root.pxar.didx; a split archive by its .pxar or .mpxar name; disk.img;\n" +
			"index.json; a .blob). <target> is the folder a file archive is restored into, the\n" +
			"file a blob or disk image is written to, or - for standard output (not a split archive).",
	}
	fs := flag.NewFlagSet("restore", flag.ContinueOnError)
	var o pbsOpts
	o.register(fs, true, false)
	var r restoreOptions
	fs.Var(&r.patterns, "pattern", "Restore only what matches this path or pattern (gitignore style, as the official client: *.conf anywhere, etc/hosts from the root, var/log/**, cache/ folders only, !x to leave out again); repeat for several")
	fs.BoolVar(&r.allowExistingDirs, "allow-existing-dirs", false, "Restore into a target folder that already has something in it (folders already there are merged into)")
	fs.BoolVar(&r.ignoreACLs, "ignore-acls", false, "Do not put back ACLs (POSIX ACLs on Linux, NTFS permissions on Windows, ACLs on macOS)")
	fs.BoolVar(&r.ignoreXattrs, "ignore-xattrs", false, "Do not put back extended attributes (file capabilities are still put back; on Windows: alternate data streams and NTFS extended attributes)")
	fs.BoolVar(&r.ignoreOwnership, "ignore-ownership", false, "Do not put back owners and groups (no chown); owners are only put back by root on Linux, macOS and the BSDs")
	fs.BoolVar(&r.ignorePerms, "ignore-permissions", false, "Do not put back permission bits (no chmod): files get 0644 and folders the mode they are made with; on Windows the file attributes and on macOS the file flags are not put back either")
	fs.BoolVar(&r.overwrite, "overwrite", false, "Replace whatever is already there (files and links)")
	fs.BoolVar(&r.overwriteFiles, "overwrite-files", false, "Replace what is already there with the archive's files")
	fs.BoolVar(&r.overwriteSymlinks, "overwrite-symlinks", false, "Replace what is already there with the archive's symbolic links")
	fs.BoolVar(&r.overwriteHL, "overwrite-hardlinks", false, "Replace what is already there with the archive's hard links")
	fs.BoolVar(&r.ignoreDeviceErrors, "ignore-extract-device-errors", false, "Carry on when a device node cannot be made (accepted for scripts written for the official client)")
	fs.BoolVar(&r.ignoreMissingSignature, "ignore-missing-signature", false, "Accepted for scripts written for the official client")
	fs.StringVar(&r.preludeTarget, "prelude-target", "", "Write the archive's prelude (split archives made with exclude patterns) to this file")
	fs.BoolVar(&r.noTimes, "no-times", false, "Leave the restored files and folders with the time of the restore instead of the recorded one")
	fs.StringVar(&r.owner, "owner", "", "Give every restored file this owner: user, user:group or :group, names or numbers on this computer (root, Unix only; not in the official client)")
	fs.Var(&r.mapUID, "map-uid", "Restore files recorded as uid FROM as TO (a number or a user name here), as FROM:TO; repeat or separate with commas (root, Unix only; not in the official client)")
	fs.Var(&r.mapGID, "map-gid", "Restore files recorded as gid FROM as TO (a number or a group name here), as FROM:TO; repeat or separate with commas (root, Unix only; not in the official client)")
	fs.BoolVar(&r.debug, "debug", false, "Debug output for a problem report, on standard error: what -verbose shows, and lines marked DEBUG with the system (version, operating system, the target's file system, time zone, locale) and each restored file and folder (mode, owner, time, the names of its extended attributes, ACL, attributes, what was not put back). Secrets are never shown")
	pos := spec.parse(fs, os.Args[1:])
	if err := o.resolve(); err != nil {
		fail(spec.name, err)
	}
	if r.debug {
		o.verbose = true
		for _, l := range clientcommon.SystemReport("salvanza-cli restore", version, []string{pos[2]}) {
			fmt.Fprintln(os.Stderr, "DEBUG: "+l)
		}
	}
	if err := runRestore(&o, r, pos[0], pos[1], pos[2]); err != nil {
		fail(spec.name, err)
	}
}

func runRestore(o *pbsOpts, r restoreOptions, snapArg, archiveArg, target string) error {
	toStdout := target == "-"
	if toStdout && len(r.patterns) > 0 {
		return errors.New("patterns are not allowed when restoring to standard output")
	}
	ref, err := parseSnapshotRef(snapArg, false, false)
	if err != nil {
		return err
	}
	crypt, err := o.crypt()
	if err != nil {
		return err
	}
	c, err := o.client()
	if err != nil {
		return err
	}
	if ref.isGroup() {
		if ref, err = latestSnapshot(c, ref); err != nil {
			return err
		}
		fmt.Fprintf(os.Stderr, "Restoring from %s (the newest snapshot of the group)\n", ref)
	}
	rc, err := o.readerFor(ref, crypt)
	if err != nil {
		return err
	}
	defer rc.Close()
	rawManifest, err := rc.DownloadBlob(pbscommon.ManifestBlobName)
	if err != nil {
		return fmt.Errorf("reading the snapshot %s: %w", ref, err)
	}
	var m pbscommon.BackupManifest
	if err := json.Unmarshal(rawManifest, &m); err != nil {
		return fmt.Errorf("the manifest of %s cannot be read: %w", ref, err)
	}
	if err := checkManifestKey(&m, crypt); err != nil {
		return err
	}
	if err := pbscommon.VerifyManifestSignature(rawManifest, crypt); err != nil {
		return err
	}
	name, payloadName, err := serverArchiveName(archiveArg, &m)
	if err != nil {
		// A blob that is in the snapshot but not in its manifest: the
		// client log upload-log attaches (client.log.blob), which the
		// official client cannot restore. It comes through the REST API.
		if data, ok := blobOutsideManifest(o, c, ref, archiveArg, crypt); ok {
			return writeData(target, data, toStdout)
		}
		return err
	}
	if crypt != nil {
		fmt.Fprintf(os.Stderr, "Encryption key fingerprint: %s\n", crypt.Fingerprint())
	}

	switch {
	case name == pbscommon.ManifestBlobName:
		return writeData(target, rawManifest, toStdout)
	case strings.HasSuffix(name, ".blob"):
		data, err := rc.DownloadBlob(name)
		if err != nil {
			return fmt.Errorf("reading %s: %w", name, err)
		}
		return writeData(target, data, toStdout)
	case strings.HasSuffix(name, ".fidx"):
		ra, size, err := rc.NewFIDXReaderAt(name, 16, nil)
		if err != nil {
			return err
		}
		ra.LimitPrefetchToRanges([][2]int64{{0, size}})
		return copyArchive(target, io.NewSectionReader(ra, 0, size), toStdout)
	case !isPxarIndex(name):
		// A dynamic index that is not a file archive (the catalog, a stream
		// backed up with -backupstream): its bytes as they are.
		ra, size, err := rc.NewDIDXReaderAt(name, 64, nil)
		if err != nil {
			return err
		}
		return copyArchive(target, io.NewSectionReader(ra, 0, size), toStdout)
	case toStdout:
		if payloadName != "" {
			return errors.New("a split archive (.mpxar and .ppxar) cannot be written to standard output: restore it into a folder")
		}
		ra, size, err := rc.NewDIDXReaderAt(name, 64, nil)
		if err != nil {
			return err
		}
		_, err = io.Copy(stdout, io.NewSectionReader(ra, 0, size))
		return err
	}
	return extractPxar(o, rc, &m, r, name, payloadName, target)
}

// blobOutsideManifest fetches a blob of the snapshot that its manifest does
// not list (client.log.blob), decrypted with crypt when it is encrypted.
func blobOutsideManifest(o *pbsOpts, c *pbscommon.PBSClient, ref snapshotRef, arg string, crypt *pbscommon.CryptConfig) ([]byte, bool) {
	name := arg
	if !strings.HasSuffix(name, ".blob") {
		if strings.Contains(name, ".didx") || strings.Contains(name, ".fidx") {
			return nil, false
		}
		name += ".blob"
	}
	p := snapshotParams(o, ref)
	p.Set("file-name", name)
	raw, err := c.APIDownload(datastorePath(o, "download"), p)
	if err != nil {
		return nil, false
	}
	data, err := pbscommon.DecodeEncryptedBlob(raw, crypt, nil)
	if err != nil {
		return nil, false
	}
	return data, true
}

// checkManifestKey refuses a key that is not the one the snapshot was
// signed or encrypted with, as the official client's check_fingerprint.
var checkManifestKey = pbscommon.CheckManifestKey

func isPxarIndex(name string) bool {
	return strings.HasSuffix(name, ".pxar.didx") || strings.HasSuffix(name, ".mpxar.didx")
}

// serverArchiveName turns an archive name as the official client takes it
// into the snapshot's file name, and for a split archive also the payload's.
func serverArchiveName(arg string, m *pbscommon.BackupManifest) (name, payload string, err error) {
	has := map[string]bool{pbscommon.ManifestBlobName: true}
	var names []string
	for _, f := range m.Files {
		has[f.Filename] = true
		names = append(names, f.Filename)
	}
	sort.Strings(names)
	base := arg
	switch {
	case arg == "index.json" || arg == pbscommon.ManifestBlobName:
		return pbscommon.ManifestBlobName, "", nil
	case strings.HasSuffix(arg, ".pxar.didx"), strings.HasSuffix(arg, ".mpxar.didx"), strings.HasSuffix(arg, ".ppxar.didx"):
		base = strings.TrimSuffix(arg, ".didx")
	case strings.HasSuffix(arg, ".didx"), strings.HasSuffix(arg, ".fidx"), strings.HasSuffix(arg, ".blob"):
		if !has[arg] {
			return "", "", fmt.Errorf("the snapshot has no archive %s; it has %s", arg, strings.Join(names, ", "))
		}
		return arg, "", nil
	}
	var cands []string
	switch {
	case strings.HasSuffix(base, ".pxar"):
		b := strings.TrimSuffix(base, ".pxar")
		cands = []string{b + ".pxar.didx", b + ".mpxar.didx"}
	case strings.HasSuffix(base, ".mpxar"), strings.HasSuffix(base, ".ppxar"):
		b := strings.TrimSuffix(strings.TrimSuffix(base, ".mpxar"), ".ppxar")
		cands = []string{b + ".mpxar.didx"}
	case strings.HasSuffix(base, ".img"):
		cands = []string{base + ".fidx"}
	case strings.HasSuffix(base, ".pcat1"):
		cands = []string{base + ".didx"}
	default:
		cands = []string{base + ".blob", base + ".pxar.didx", base + ".mpxar.didx", base + ".img.fidx"}
	}
	for _, cnd := range cands {
		if has[cnd] {
			if strings.HasSuffix(cnd, ".mpxar.didx") {
				p := strings.TrimSuffix(cnd, ".mpxar.didx") + ".ppxar.didx"
				if !has[p] {
					return "", "", fmt.Errorf("the split archive %s has no payload %s in the snapshot", cnd, p)
				}
				return cnd, p, nil
			}
			return cnd, "", nil
		}
	}
	return "", "", fmt.Errorf("the snapshot has no archive %s; it has %s", arg, strings.Join(names, ", "))
}

// writeData writes a blob to target, which must not exist yet (as the
// official client), or to standard output.
func writeData(target string, data []byte, toStdout bool) error {
	if toStdout {
		_, err := stdout.Write(data)
		return err
	}
	f, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return fmt.Errorf("unable to create the target file: %w", err)
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "Wrote %s (%s)\n", target, humanBytes(int64(len(data))))
	return nil
}

// copyArchive writes an archive's bytes (a disk image, the catalog, a
// stream) to a new file or to standard output.
func copyArchive(target string, src io.Reader, toStdout bool) error {
	if toStdout {
		_, err := io.CopyBuffer(stdout, src, make([]byte, 4<<20))
		return err
	}
	f, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return fmt.Errorf("unable to create the target file: %w", err)
	}
	n, err := io.CopyBuffer(f, src, make([]byte, 4<<20))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return fmt.Errorf("writing %s: %w", target, err)
	}
	fmt.Fprintf(os.Stderr, "Wrote %s (%s)\n", target, humanBytes(n))
	return nil
}

func extractPxar(o *pbsOpts, rc *pbscommon.PBSClient, m *pbscommon.BackupManifest, r restoreOptions, name, payloadName, target string) error {
	defer pbscommon.SmallerHeap()()
	if err := pbscommon.CheckRestoreTarget(target, r.allowExistingDirs); err != nil {
		if strings.Contains(err.Error(), "is not empty") {
			return fmt.Errorf("the target folder %s is not empty: add -allow-existing-dirs to restore into it (folders already there are merged into)", target)
		}
		return err
	}
	ch := r.choices()
	// The target itself is made by the extraction, so it gets the archive's
	// top folder's mode, owner and time, as with the official client.
	if err := os.MkdirAll(filepath.Dir(filepath.Clean(target)), 0o755); err != nil {
		return fmt.Errorf("creating the target folder: %w", err)
	}
	metaRA, metaSize, err := rc.NewDIDXReaderAt(name, 64, nil)
	if err != nil {
		return err
	}
	var reader *pbscommon.PXARReader
	var pra *pbscommon.DIDXReaderAt
	if payloadName != "" {
		var psize int64
		pra, psize, err = rc.NewDIDXReaderAt(payloadName, 64, nil)
		if err != nil {
			return fmt.Errorf("opening the payload %s: %w", payloadName, err)
		}
		pbscommon.ShareChunkCache(metaRA, pra)
		if reader, err = pbscommon.NewSplitPXARReaderAt(metaRA, metaSize, pra, psize); err != nil {
			return err
		}
	} else {
		reader = pbscommon.NewPXARReaderAt(metaRA, metaSize)
	}
	if r.preludeTarget != "" {
		if err := writePrelude(metaRA, metaSize, r.preludeTarget, r.overwrite || r.overwriteFiles); err != nil {
			return err
		}
	}

	ownerMap, err := pbscommon.ParseOwnerMap(r.owner, r.mapUID, r.mapGID)
	if err != nil {
		return err
	}
	// What is restored, worked out before the details are read, so that only
	// the details of those files are kept.
	includes, err := restoreSelection(rc, m, name, reader, r.patterns)
	if err != nil {
		return err
	}
	if len(r.patterns) > 0 && len(includes) == 0 {
		return fmt.Errorf("nothing in %s matches the patterns %s", name, strings.Join(r.patterns, ", "))
	}

	// The side-car: the details this client records beside the archive, of
	// the files restored.
	var archMeta *pbscommon.BackupFileMeta
	bare := strings.TrimSuffix(strings.TrimSuffix(name, ".mpxar.didx"), ".pxar.didx")
	fm, fmErr := rc.DownloadFileMetaFor(pbscommon.FileMetaSelection{bare: includes})
	if fmErr != nil {
		fmt.Fprintf(os.Stderr, "Warning: the file details of this snapshot could not be read (%v): restoring without NTFS permissions, attributes and alternate data streams.\n", fmErr)
	}
	if fmErr == nil && fm != nil {
		archMeta = fm.Archives[bare]
		// ACLs are put back unless -ignore-acls, as with the official
		// client; from another system, say what that means.
		if !r.ignoreACLs {
			if c := pbscommon.CheckACLAccounts(fm); c.Different {
				fmt.Fprintf(os.Stderr, "Warning: %s", c.Reason)
				if len(c.Unknown) > 0 {
					fmt.Fprintf(os.Stderr, " Not found here: %s", strings.Join(c.Unknown, ", "))
					if c.UnknownCount > len(c.Unknown) {
						fmt.Fprintf(os.Stderr, " and %d more", c.UnknownCount-len(c.Unknown))
					}
					fmt.Fprint(os.Stderr, ".")
				}
				fmt.Fprintln(os.Stderr, " Add -ignore-acls to give the files the permissions of the folder they go into instead.")
			}
		}
	}
	// Owners (root only), times, the details the archive records itself
	// (extended attributes, POSIX ACLs, file capabilities, file attributes
	// such as immutable, quota project id) as the official client restores
	// them with its options to leave some out, and Windows links made again
	// as the kind they were with their exact names.
	ch.PrepareReader(reader, nil, archMeta)
	if ownerMap != nil {
		if !ch.Owners() {
			fmt.Fprintln(os.Stderr, "Note: -owner, -map-uid and -map-gid only change anything in a restore run as root on Unix without -ignore-ownership")
		} else {
			fmt.Fprintf(os.Stderr, "Owners: %s\n", ownerMap)
		}
		reader.SetOwnerMap(ownerMap)
	}
	if o.verbose {
		reader.SetFileCallback(func(p string) { fmt.Fprintln(os.Stderr, p) })
	}

	// The file this program puts at the root of every archive it writes
	// (the folder's original path) is its own bookkeeping, not restored.
	asked := newPlainPaths(r.patterns)
	rewriter, err := ch.OverwriteRewriter(reader, includes, func(p string) string {
		asked.met(p)
		if p == pbscommon.BackupMetaFilename {
			return ""
		}
		return filepath.Join(target, filepath.FromSlash(p))
	})
	if err != nil {
		return err
	}

	// The list of what was restored, and the details, are kept in temporary
	// files once they are large (pbscommon.ExtractedList): freed at the end.
	defer func() { _ = fm.Close() }()
	files, err := reader.ExtractList(rewriter, includes, ch.Overwrite.Any())
	defer func() { _ = files.Close() }()
	if err != nil {
		if files != nil {
			_ = pbscommon.RelockDirsOf(files)
		}
		return fmt.Errorf("error extracting archive: %w", err)
	}
	// Every file is written: the chunks the archive's readers hold are not
	// needed by the passes that follow (streams kept in a store have their
	// own reader).
	metaRA.DropCache()
	if pra != nil {
		pra.DropCache()
	}
	if err := os.MkdirAll(target, 0o700); err != nil { // an archive with nothing selected
		return err
	}
	// Folder times and modes, the side-car's details (by the same code as
	// the app's restore: Linux extended attributes the archive does not hold
	// and, for older backups, the ACLs and attributes recorded there; Windows
	// permissions, attributes, creation times, streams and links' own; macOS
	// ACLs, flags, birth times and large attributes), file attributes last.
	fin, finErr := ch.FinishRestoreOf(files, archMeta)
	if finErr != nil && !errors.Is(finErr, pbscommon.ErrFileMetaCancelled) {
		fmt.Fprintf(os.Stderr, "Warning: %v\n", finErr)
	}
	metaNote := ""
	if n := fin.MetaNote(); n != "" {
		metaNote = "; " + n
	}
	// A Unix backup restored on Windows: its owners and modes, which Windows
	// cannot hold, kept in a script that puts them back on Unix.
	if runtime.GOOS == "windows" && !r.ignoreOwnership && !r.ignorePerms && reader.UnixPermsWanted(nil) {
		if p, err := pbscommon.WriteUnixPermsScriptOf(target, name, files); err != nil {
			fmt.Fprintln(os.Stderr, "Unix owners and permissions not kept: "+err.Error())
		} else if p != "" {
			fmt.Fprintf(os.Stderr, "Unix owners and permissions, which Windows cannot hold, are kept in %s (run it as root on a Unix copy of the folder)\n", p)
		}
	}
	for _, l := range fin.Meta.DetailLines() {
		fmt.Fprintln(os.Stderr, l)
	}
	for _, l := range fin.Relocked {
		fmt.Fprintln(os.Stderr, l)
	}
	if o.verbose {
		for _, n := range fin.Notes {
			fmt.Fprintln(os.Stderr, "Not applied: "+n)
		}
	}

	restored, dirs, kept, leftOut, failed := 0, 0, 0, 0, 0
	var bytes int64
	firstFail, firstLeft := "", ""
	if err := files.Each(func(_ int, f *pbscommon.PXARExtractedFile) bool {
		if r.debug {
			fmt.Fprintln(os.Stderr, "DEBUG: "+f.DebugLine())
		}
		switch {
		case f.Skipped && f.Expected && f.SkipReason() == "already exists":
			kept++
		case f.Skipped && f.Expected:
			// Left out on purpose here (a symbolic link on Windows).
			leftOut++
			if firstLeft == "" {
				firstLeft = f.Path + ": " + f.SkipReason()
			}
		case f.Skipped:
			failed++
			if firstFail == "" {
				firstFail = f.Path + ": " + f.SkipReason()
			}
		case f.IsDir:
			dirs++
		default:
			restored++
			bytes += int64(f.Size)
		}
		return true
	}); err != nil {
		return err
	}
	msg := fmt.Sprintf("Restored %d files and %d folders (%s) into %s", restored, dirs, humanBytes(bytes), target)
	if kept > 0 {
		msg += fmt.Sprintf("; %d already there and kept (add -overwrite to replace them)", kept)
	}
	if leftOut > 0 {
		msg += fmt.Sprintf("; %d not restored on this system, for example %s", leftOut, firstLeft)
	}
	fmt.Fprintln(os.Stderr, msg+metaNote)
	// Encrypted (EFS) files: recreated encrypted, or kept as <name>.efs, and
	// which certificate the restoring account lacks.
	for _, l := range fin.EFS.Lines {
		fmt.Fprintln(os.Stderr, l)
	}
	if failed > 0 {
		return fmt.Errorf("%d entries could not be restored, for example %s", failed, firstFail)
	}
	warning, err := asked.report(name)
	if warning != "" {
		fmt.Fprintln(os.Stderr, "Warning: "+warning)
	}
	return err
}

// plainPaths are the -pattern values of a restore that has plain paths only.
// Those are restored as they are, without looking first whether the archive
// has them, so the restore itself notes which ones it came across.
type plainPaths struct {
	paths   []string
	missing map[string]bool
}

// newPlainPaths gives nil when a pattern has a wildcard: what is restored is
// then matched against the archive first, and nothing found is an error there.
func newPlainPaths(patterns []string) *plainPaths {
	for _, p := range patterns {
		if !pbscommon.IsLiteralRestorePattern(p) {
			return nil
		}
	}
	a := &plainPaths{paths: pbscommon.NormalizeIncludes(patterns), missing: map[string]bool{}}
	for _, p := range a.paths {
		a.missing[p] = true
	}
	return a
}

// met notes an entry of the archive the restore came across.
func (a *plainPaths) met(path string) {
	if a != nil {
		delete(a.missing, path)
	}
}

// report says which paths archive does not have: an error when it has none of
// them, as for a pattern that matches nothing, otherwise a warning.
func (a *plainPaths) report(archive string) (warning string, err error) {
	if a == nil || len(a.missing) == 0 {
		return "", nil
	}
	var names []string
	all, listed := true, map[string]bool{}
	for _, p := range a.paths {
		if !a.missing[p] {
			all = false
		} else if !listed[p] {
			listed[p] = true
			names = append(names, p)
		}
	}
	const most = 10
	list := strings.Join(names[:min(len(names), most)], ", ")
	if len(names) > most {
		list += fmt.Sprintf(" and %d more", len(names)-most)
	}
	hint := fmt.Sprintf("a plain path is looked for from the top of the backup; to find it in any folder use -pattern '**/%s'", names[0])
	if all {
		return "", fmt.Errorf("nothing in %s matches %s (%s)", archive, list, hint)
	}
	return fmt.Sprintf("not in %s, so not restored: %s (%s)", archive, list, hint), nil
}

// restoreSelection turns -pattern into the archive paths to extract (nil:
// all). Plain paths are used as they are; patterns are matched against the
// snapshot's catalog when it has one (quick), or the archive's own listing.
// Either is read through once without keeping the entries, so the memory it
// takes goes by what is selected, not by the files in the archive (issue #180).
func restoreSelection(rc *pbscommon.PBSClient, m *pbscommon.BackupManifest, name string, reader *pbscommon.PXARReader, patterns []string) ([]string, error) {
	for _, f := range m.Files {
		if f.Filename != catalogFile {
			continue
		}
		includes, err := pbscommon.RestoreSelection(patterns, func(add func(string, bool)) error {
			return catalogEntries(rc, name, add)
		})
		if err == nil {
			return includes, nil
		}
		break // no use: the archive lists its files itself
	}
	return pbscommon.RestoreSelection(patterns, func(add func(string, bool)) error {
		if err := archiveEntries(reader, add); err != nil {
			return fmt.Errorf("listing %s: %w", name, err)
		}
		return nil
	})
}

// catalogEntries hands the entries of the archive name to add, from the
// snapshot's catalog. One that holds nothing of the archive is an error.
func catalogEntries(rc *pbscommon.PBSClient, name string, add func(path string, isDir bool)) error {
	found := false
	err := rc.WalkSnapshotCatalog(name, func(e pbscommon.CatalogEntry) error {
		if p, ok := strings.CutPrefix(e.Path, name+"/"); ok {
			found = true
			add(p, e.IsDir)
		}
		return nil
	})
	if err == nil && !found {
		return fmt.Errorf("the catalog holds nothing of %s", name)
	}
	return err
}

// archiveEntries hands the entries of the archive to add, from the archive
// itself. The reader is the extraction's own, so what the listing fetched and
// is still held is not fetched again.
func archiveEntries(reader *pbscommon.PXARReader, add func(path string, isDir bool)) error {
	return reader.EachEntryLazy(func(e pbscommon.PXARTreeEntry) error {
		add(e.Path, e.IsDir)
		return nil
	})
}

// writePrelude writes the PRELUDE record of a split archive's metadata
// stream (it follows the FORMAT_VERSION record) to path.
func writePrelude(ra io.ReaderAt, size int64, path string, overwrite bool) error {
	off := int64(0)
	for i := 0; i < 2 && off+16 <= size; i++ {
		var hdr [16]byte
		if _, err := ra.ReadAt(hdr[:], off); err != nil {
			return err
		}
		typ := binary.LittleEndian.Uint64(hdr[0:8])
		n := int64(binary.LittleEndian.Uint64(hdr[8:16]))
		if n < 16 || off+n > size {
			break
		}
		switch typ {
		case pbscommon.PXAR_FORMAT_VERSION:
			off += n
			continue
		case pbscommon.PXAR_PRELUDE:
			data := make([]byte, n-16)
			if _, err := ra.ReadAt(data, off+16); err != nil {
				return err
			}
			flags := os.O_WRONLY | os.O_CREATE | os.O_EXCL
			if overwrite {
				flags = os.O_WRONLY | os.O_CREATE | os.O_TRUNC
			}
			f, err := os.OpenFile(path, flags, 0o644)
			if err != nil {
				return fmt.Errorf("error creating prelude file %s: %w", path, err)
			}
			if _, err := f.Write(data); err != nil {
				_ = f.Close()
				return err
			}
			return f.Close()
		}
		break
	}
	fmt.Fprintln(os.Stderr, "No prelude entry found, skip prelude restore.")
	return nil
}
