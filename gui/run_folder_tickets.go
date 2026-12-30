package main

// Tickets for folders chosen for one run, from an app that works through
// the background service (issue #188). Any holder of the service's token
// can call the service, so the token alone never lets anyone work on
// folders other than the set's: the service gives a ticket only for the
// password of an administrator (RunFolderTicket, checked as the web
// interface's sign-in checks it), for one Backup Set and the folders as the
// service checked them, for runFolderTicketLife, and asks for it on every
// call about those folders: whether the app may look, start, keep a roll
// back's folders, read them back or forget them. Tickets are kept in the
// service's memory only, by a hash; they are never written or logged.

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"sync"
	"time"
)

// runFolderTicketLife is how long a ticket is good for.
const runFolderTicketLife = 10 * time.Minute

// maxRunFolderTickets is how many tickets the service keeps at once: past
// it the one that ends first makes room.
const maxRunFolderTickets = 256

var errRunFolderTicket = errors.New("Type your password in step 1 again: the folders chosen for this run were not confirmed with it, or that was more than 10 minutes ago.") //nolint:staticcheck // ST1005: a sentence shown to the user as it is

// runFolderRecordLife is how long a ticket a run was started with still
// lets that run keep and forget its roll back's folders: a roll back that
// backs the set up first may take hours before it writes its record.
const runFolderRecordLife = 24 * time.Hour

// runFolderTicket is what a ticket is good for.
type runFolderTicket struct {
	jobID   string
	folders []string
	expires time.Time

	// keepUntil: a run was started with it (startRun); until then it still
	// keeps and forgets that roll back's folders, nothing else.
	keepUntil time.Time
}

// ends is when nothing more is done with t.
func (t runFolderTicket) ends() time.Time {
	if t.keepUntil.After(t.expires) {
		return t.keepUntil
	}
	return t.expires
}

// runFolderTicketStore holds the service's tickets, by ticketKey.
type runFolderTicketStore struct {
	mu  sync.Mutex
	m   map[string]runFolderTicket
	now func() time.Time
}

// runFolderTickets are the service's tickets.
var runFolderTickets = newRunFolderTicketStore(time.Now)

func newRunFolderTicketStore(now func() time.Time) *runFolderTicketStore {
	return &runFolderTicketStore{m: map[string]runFolderTicket{}, now: now}
}

// ticketKey is what a ticket is kept by: its hash, so the tickets
// themselves are nowhere in memory but with the app that holds them.
func ticketKey(ticket string) string {
	sum := sha256.Sum256([]byte(ticket))
	return hex.EncodeToString(sum[:])
}

// issue makes a ticket for the folders of set jobID, as checked.
func (s *runFolderTicketStore) issue(jobID string, folders []string) (string, error) {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	ticket := hex.EncodeToString(b[:])
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	for k, e := range s.m {
		if !now.Before(e.ends()) {
			delete(s.m, k)
		}
	}
	if len(s.m) >= maxRunFolderTickets {
		first := ""
		var at time.Time
		for k, e := range s.m {
			if first == "" || e.ends().Before(at) {
				first, at = k, e.ends()
			}
		}
		delete(s.m, first)
	}
	s.m[ticketKey(ticket)] = runFolderTicket{jobID: jobID, folders: append([]string(nil), folders...), expires: now.Add(runFolderTicketLife)}
	return ticket, nil
}

// folders are the folders ticket is good for in set jobID; a ticket that is
// not one, has ended, or is for another set is refused. keeping: for
// keeping or forgetting a roll back's folders, which a run started with the
// ticket may do for longer (keepUntil).
func (s *runFolderTicketStore) folders(ticket, jobID string, keeping bool) ([]string, error) {
	if ticket == "" {
		return nil, errRunFolderTicket
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	e, ok := s.m[ticketKey(ticket)]
	if !ok || e.jobID != jobID {
		return nil, errRunFolderTicket
	}
	now := s.now()
	good := now.Before(e.expires) || (keeping && now.Before(e.keepUntil))
	if !good {
		return nil, errRunFolderTicket
	}
	return append([]string(nil), e.folders...), nil
}

// check refuses ticket unless it is good for set jobID and exactly folders
// (keeping: as folders has it).
func (s *runFolderTicketStore) check(ticket, jobID string, folders []string, keeping bool) error {
	got, err := s.folders(ticket, jobID, keeping)
	if err != nil {
		return err
	}
	if !sameFolderList(got, folders) {
		return errRunFolderTicket
	}
	return nil
}

// startRun is check for the start of a run: from then on the ticket keeps
// and forgets that run's roll back folders for runFolderRecordLife.
func (s *runFolderTicketStore) startRun(ticket, jobID string, folders []string) error {
	if err := s.check(ticket, jobID, folders, false); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	k := ticketKey(ticket)
	if e, ok := s.m[k]; ok {
		e.keepUntil = s.now().Add(runFolderRecordLife)
		s.m[k] = e
	}
	return nil
}

// sameFolderList reports whether a and b are the same folders, in the same
// order, each exactly (both are as checkRunFolders gave them).
func sameFolderList(a, b []string) bool {
	if len(a) != len(b) || len(a) == 0 {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// ticketPasswordCheck is checkAdminPassword for issueRunFolderTicket; tests
// replace it, as they have no system sign-in to check a password with.
var ticketPasswordCheck = checkAdminPassword

// issueRunFolderTicket is the service's answer to RunFolderTicket: the
// password of account checked as the web interface's sign-in checks it
// (checkAdminPassword), the folders checked for the set as given, then a
// ticket for them.
func (a *App) issueRunFolderTicket(account, password, jobID string, folders []string) (string, error) {
	if err := ticketPasswordCheck(a, account, password); err != nil {
		writeDebugLog("Run folders: the password of " + account + " typed again in the app was refused: " + err.Error())
		return "", adminPasswordRefusal(err)
	}
	job, err := a.findSetJob(jobID)
	if err != nil {
		return "", err
	}
	infos, err := checkRunFolders(job, folders, runFolderPlacesFor(cliActor))
	if err != nil {
		return "", err
	}
	if !sameFolderList(runFolderPaths(infos), folders) {
		return "", errors.New("the folders of a ticket are given as checked")
	}
	return runFolderTickets.issue(jobID, folders)
}

// ---- the app's side -----------------------------------------------------------

// appRunTicket is a ticket this app holds for one set.
type appRunTicket struct {
	ticket  string
	folders []string
	expires time.Time
}

// appTicketNow is the app's clock for its tickets; tests replace it.
var appTicketNow = time.Now

// keepRunTicket keeps ticket, just given for folders of set jobID.
func (a *App) keepRunTicket(jobID string, folders []string, ticket string) {
	a.runTickets.Store(jobID, appRunTicket{ticket: ticket, folders: append([]string(nil), folders...), expires: appTicketNow().Add(runFolderTicketLife)})
}

// runTicketFor is the ticket this app holds for set jobID, while it is good.
func (a *App) runTicketFor(jobID string) (appRunTicket, bool) {
	v, ok := a.runTickets.Load(jobID)
	if !ok {
		return appRunTicket{}, false
	}
	t := v.(appRunTicket)
	if !appTicketNow().Before(t.expires) {
		a.runTickets.Delete(jobID)
		return appRunTicket{}, false
	}
	return t, true
}

// runTicketNeeded reports whether a run of who on the run copy job goes
// through the service with a ticket: in the app, when it works through the
// service.
func (a *App) runTicketNeeded(who actor, job ScheduledJob) bool {
	return job.runFolders && !who.Web && !who.CLI && a.delegated()
}

// requireRunFolderTicket refuses a look of who at the run copy job without
// a ticket for exactly its folders, as the service says (nothing to
// require elsewhere: runTicketNeeded).
func (a *App) requireRunFolderTicket(who actor, job ScheduledJob) error {
	_, err := a.checkRunTicket(who, job, false)
	return err
}

// checkRunTicket is requireRunFolderTicket giving the ticket ("" where none
// is needed); starting: for the start of the run, which the service then
// lets keep and forget its roll back's folders (startRun).
func (a *App) checkRunTicket(who actor, job ScheduledJob, starting bool) (string, error) {
	if !a.runTicketNeeded(who, job) {
		return "", nil
	}
	t, ok := a.runTicketFor(job.ID)
	if !ok || !sameFolderList(t.folders, job.ImageFolders) {
		return "", errRunFolderTicket
	}
	if err := a.apiClient.Call("CheckRunFolderTicket", nil, t.ticket, job.ID, job.ImageFolders, starting); err != nil {
		return "", err
	}
	return t.ticket, nil
}

// heldRunTicket is the ticket this app holds for set jobID ("" when none):
// for reading back and forgetting the set's roll back folders, which the
// service gives only for its folders.
func (a *App) heldRunTicket(jobID string) string {
	if !a.delegated() {
		return ""
	}
	t, _ := a.runTicketFor(jobID)
	return t.ticket
}

// askRunFolderTicket checks the password of account with the service and
// keeps the ticket it gives for folders of set jobID.
func (a *App) askRunFolderTicket(account, password, jobID string, folders []string) error {
	var ticket string
	if err := a.apiClient.Call("RunFolderTicket", &ticket, account, password, jobID, folders); err != nil {
		return &passwordRefusal{msg: err.Error()}
	}
	a.keepRunTicket(jobID, folders, ticket)
	return nil
}

// UnlockRunFolders is step 1's password for folders chosen for a run, in an
// app that works through the service: checked by the service, which gives
// a ticket for those folders for the run (runFolderTickets). Elsewhere
// there is nothing to unlock.
func (a *App) UnlockRunFolders(jobID string, folders []string, password string) error {
	if !a.delegated() {
		return nil
	}
	job, _, err := a.setJobForRunAs(appActor, jobID, folders, false)
	if err != nil {
		return err
	}
	if password == "" {
		return errRunFoldersPasswordNeeded
	}
	account := signedInAccount()
	if err := appPasswordCheck(a, account, password, job.ID, job.ImageFolders); err != nil {
		return adminPasswordRefusal(err)
	}
	return nil
}
