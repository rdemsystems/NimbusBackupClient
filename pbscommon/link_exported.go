package pbscommon

// LinkTargetRemote reports, on Windows, whether the link target t may be on
// another computer, so that looking at it (os.Stat, or os.Symlink, which
// looks to choose a file or folder link) would reach that computer: a share
// or device path, a drive-relative path or a network drive letter. Always
// false elsewhere.
func LinkTargetRemote(t string) bool { return linkTargetRemote(t) }
