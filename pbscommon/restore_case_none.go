//go:build !windows && !darwin

package pbscommon

import "strings"

// The file systems of these systems keep names that differ only in case apart,
// so caseFolds is false and these are not asked. An exFAT or FAT disk, many
// network shares and an ext4 folder with the casefold flag do not: there such
// names are not looked for (RESTORE_GUIDE.md says so).

const pathSeps = "/"

func folderOnDisk(string) (id string, sensitive bool, fold func(string) string) {
	return "", true, foldName
}

func nameOnDisk(string) string { return "" }

func storedForm(name string) string { return name }

func foldName(name string) string { return strings.ToLower(name) }

func widestFold(name string) string { return foldName(name) }

func spelledFolder(dir, _ string) string { return dir }

func caseElse(string) string { return "" }
