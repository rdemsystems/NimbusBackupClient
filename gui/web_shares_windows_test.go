//go:build service && windows

package main

import (
	"io/fs"
	"os"
	"strings"
	"testing"
)

// A Backup Set saved from the page may not take a new folder on this
// computer that is a link to a share (saved server or not): the backup
// would reach the share as the computer, not with the saved login.
func TestWebJobLinkToShare(t *testing.T) {
	r := newWebRig(t)
	useFakeSharesService(t)
	r.a.config.ShareLogins = map[string]*ShareLogin{"nas": {Server: "nas", Username: "backup", Password: "p"}}
	oldLogin, oldL, oldR := webShareLogin, reachLstat, reachReadlink
	t.Cleanup(func() { webShareLogin, reachLstat, reachReadlink = oldLogin, oldL, oldR })
	webShareLogin = r.a.shareLoginUser
	reachLstat = func(p string) (os.FileInfo, error) {
		if strings.EqualFold(p, `C:\linktonas`) {
			return reachInfo{p, fs.ModeSymlink}, nil
		}
		return oldL(p)
	}
	reachReadlink = func(string) (string, error) { return `\\nas\share`, nil }
	job := r.job
	job.BackupDirs = append(append([]string{}, r.job.BackupDirs...), `C:\linktonas\x`)
	if err := webJobCall(r.a, r.none, args(t, job), true); err == nil || !strings.Contains(err.Error(), "leads through a link") {
		t.Errorf("link to a share saved: %v", err)
	}
	job.BackupDirs[len(job.BackupDirs)-1] = `\\nas\share\x`
	if err := webJobCall(r.a, r.none, args(t, job), true); err != nil {
		t.Errorf("the share's own path: %v", err)
	}
}
