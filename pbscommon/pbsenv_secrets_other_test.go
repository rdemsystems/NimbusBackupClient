//go:build !unix

package pbscommon

import "testing"

// pipeFD: the descriptor tests are skipped where there are no descriptors.
func pipeFD(t *testing.T, _ string) int {
	t.Skip("file descriptors are Unix")
	return -1
}
