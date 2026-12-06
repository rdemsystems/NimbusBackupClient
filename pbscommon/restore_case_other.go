//go:build !windows

package pbscommon

// dirCaseSensitive: folders here keep names that differ only in case apart
// (caseFolds is false, so this is not asked).
func dirCaseSensitive(string) bool { return true }
