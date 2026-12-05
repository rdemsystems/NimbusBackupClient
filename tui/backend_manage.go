package tui

import (
	"errors"
	"time"

	"pbscommon"
)

// AdminAPI is what the Manage screen asks of a server's datastore: the calls
// of pbscommon.PBSClient (datastore_admin.go) that salvanza-cli and the app
// make as well, so all three do the same. The demo backend answers them
// from memory (demo_manage.go).
type AdminAPI interface {
	ListDatastoreGroups() ([]pbscommon.DatastoreGroup, error)
	ListDatastoreSnapshots(group *pbscommon.SnapshotRef) ([]pbscommon.DatastoreSnapshot, error)
	SnapshotFiles(r pbscommon.SnapshotRef) ([]pbscommon.SnapshotFile, error)
	SnapshotNotes(r pbscommon.SnapshotRef) (string, error)
	SetSnapshotNotes(r pbscommon.SnapshotRef, notes string) error
	SetSnapshotProtected(r pbscommon.SnapshotRef, on bool) error
	ForgetSnapshot(r pbscommon.SnapshotRef) error
	ForgetGroup(g pbscommon.SnapshotRef) error
	MoveGroup(g pbscommon.SnapshotRef, target string, merge bool) (string, error)
	ChangeGroupOwner(g pbscommon.SnapshotRef, owner string) error
	PruneGroup(g pbscommon.SnapshotRef, keep pbscommon.KeepRules, dryRun bool) ([]pbscommon.PruneItem, error)
	StartGarbageCollection() (string, error)
	DatastoreStatus() (pbscommon.DatastoreUsage, error)
	ListNamespaces(parent string, maxDepth int) ([]pbscommon.NamespaceInfo, error)
	CreateNamespace(ns string) error
	DeleteNamespace(ns string, deleteGroups bool) error
	MoveNamespace(ns, target string, maxDepth int, deleteSource, merge bool) (string, error)
	ListTasks(all bool, limit int, user string) ([]pbscommon.ServerTask, error)
	TaskStatus(upid string) (pbscommon.TaskState, error)
	TaskLog(upid string, start, limit int) ([]pbscommon.TaskLogLine, error)
	StopTask(upid string) error
	DatastoreRights(ns string) (pbscommon.DatastoreRights, error)
	DownloadSnapshotBlob(r pbscommon.SnapshotRef, name string, crypt *pbscommon.CryptConfig) ([]byte, error)
	UploadSnapshotLog(r pbscommon.SnapshotRef, data []byte, crypt *pbscommon.CryptConfig) error
}

// ManageSession is one server opened for management: its datastore, its own
// namespace, the login (as PBS names a group's owner), the calls in a
// namespace ("" the root), and the server's key for an encrypted blob or log
// (passphrase overrides the remembered one; ErrNeedPassphrase asks for it).
type ManageSession struct {
	Datastore, ServerNS, Login string
	In                         func(ns string) AdminAPI
	Crypt                      func(passphrase string) (*pbscommon.CryptConfig, error)
}

// Manager is the extra backend interface of the Manage screen (Backend
// itself is left as it is); both backends have it.
type Manager interface {
	ManageSession(serverID string) (*ManageSession, error)
}

// ManageSession hands out a login for this one use, as the restore does
// (POST /pbs/access): the window never keeps a stored login.
func (b *serviceBackend) ManageSession(serverID string) (*ManageSession, error) {
	acc, err := b.c.PBSAccess(serverID, true)
	if err != nil {
		return nil, err
	}
	a := accessFrom(acc)
	login := acc.AuthID
	if login == "" {
		login = acc.Username
	}
	return &ManageSession{
		Datastore: acc.Datastore, ServerNS: acc.Namespace, Login: login,
		In: func(ns string) AdminAPI {
			c := a.client("host", "", time.Time{})
			c.Namespace = ns
			return c
		},
		Crypt: a.crypt,
	}, nil
}

// managerOf is the backend's Manager, or an error for one without it.
func managerOf(be Backend) (Manager, error) {
	if m, ok := be.(Manager); ok {
		return m, nil
	}
	return nil, errors.New("this backend cannot manage a server")
}
