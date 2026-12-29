//go:build service

package main

// The background service's web interface (gui/webui): the app's own screens
// in a browser, served by the service over HTTPS when it is turned on
// (web_settings.go). The page's calls run on the service's App through the
// allow list below; its events come from emitEvent (events_service.go) and
// from watching the service's runs, as the app's window does
// (service_runs_watch.go).

import (
	"crypto/tls"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	stdruntime "runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/salvanza/salvanza_client/gui/api"
	"github.com/salvanza/salvanza_client/gui/webui"
	"pbscommon"
	"snapshot"
)

// The frontend the app's window shows, for the web interface. (The app
// embeds the same folder in main.go, which the service does not build.)
//
//go:embed all:frontend/dist
var webFrontend embed.FS

// webCallNames are the App methods the web page may call. Not on it, and so
// missing from the page (which hides what a missing method offers): what
// opens a window or a file dialog on the computer, opens a folder, quits,
// asks for elevation, prints, runs a command, and the service and settings
// switching of the app's window. SetWebInterface and SetWebPassword are
// never on it: the web page cannot change how it is served.
var webCallNames = []string{
	// The window's own state
	"GetSystemInfo", "IsServiceConnected", "GetConfigWithHostname", "GetVersion", "GetHostname", "GetBrand",
	"GetRegionalLocale", "GetTheme", "SaveTheme", "GetUISize", "SaveUISize", "GetManual", "GetNetworkInfo",
	"GetBatteryInfo", "GetPowerActionsInfo", "GetAfterBackupPending", "CancelAfterBackup", "GetWakeTimerInfo",
	"EnableWakeTimers", "GetLogsFolder", "GetServiceLogsStatus", "SnapshotSupport", "GetServerTriggerStatus",
	// Settings and servers (a server added, changed, removed, made the
	// default or its certificate pinned, and the key calls that make or show
	// a key: CallerFuncs with the password again, web_servers.go)
	"ListPBSServers", "GetPBSServer", "GetDefaultPBSID", "AddPBSServer", "UpdatePBSServer", "DeletePBSServer",
	"SetDefaultPBSServer", "GetServerFingerprint", "PinPBSServerFingerprint", "TestConnection", "TestConnectionNote",
	"TestPBSConnection", "TestPBSConnectionNote", "SetChunkTimeout", "SetCompressionLevel", "SetLogRetention",
	"SetMaxConcurrentRuns", "SetParallelBackupRead", "SetParallelRestore", "SetSpeedLimits", "SetUploadThreads",
	"SetSMTPSettings", "SendTestEmail", "SetRequireAdminForJobs", "GetJobPolicy", "ListShareLogins",
	// No SetRestoreOwnerMap: the page sends the owner fields inside its
	// RestoreRequest (restore_owner.go).
	"SetShareLogin", "DeleteShareLogin", "CheckShareAccess", "RestoreOwnerMapAvailable",
	"EncryptionKeyPathExample",
	// Debug logging for a problem report: only administrators sign in, as
	// they may turn it on with salvanza-cli debug too.
	"GetDebugLogging", "SetDebugLogging",
	// Encryption keys in the service's own folder (apiCalls' checked versions)
	"InspectEncryptionKeyFile", "GenerateEncryptionKeyFile", "RestrictEncryptionKeyFileAccess",
	"EncryptionPaperKey", "InspectMasterPublicKey",
	// A copy of a key in that folder, as the browser's download (Save a copy)
	"EncryptionKeyFileData",
	// Export Settings, as the browser's download (a CallerFunc, web_servers.go)
	"ExportSettingsForAPI",
	// One-off Backup, started in the background (CallerFuncs, web_backup.go)
	"StartBackup", "StartMachineBackup",
	// Imports from files picked in the folder browser (CallerFuncs,
	// web_import.go), and the key import dialog's reading of a key typed,
	// pasted or held to the browser's camera
	"ReadImportKeyFileAt", "ReadImportKeyPictureAt", "SaveImportedKey", "ImportMasterPublicKey", "ImportSettingsFile",
	"ReadImportKeyText", "VerifyImportedKey", "ReadImportKeyCameraFrame",
	// The master key and a key's passphrase (CallerFuncs, web_masterkey.go)
	"CreateMasterKeyForWeb", "RecoverKeyWithMasterKey", "ChangeEncryptionKeyPassphrase", "ListKeyCopySnapshots",
	// Backup Sets, runs, history and logs
	"GetScheduledJobs", "SaveScheduledJob", "UpdateScheduledJob", "DeleteScheduledJob", "SetScheduledJobEnabled",
	"RunScheduledJobNow", "RunScheduledJobNowRead", "GetJobHistory", "GetLastBackupDirs", "DryRunBackupSet",
	"CreateBackupSplitPlan", "ListDirectory", "ListPhysicalDisks", "GetBackupRuns", "GetBackupPauseState",
	"PauseBackupRun", "ResumeBackupRun", "CancelBackupRun", "PauseBackup", "ResumeBackup", "CancelBackup",
	"GetMessageLog", "ListLogFiles", "ReadLog", "FindRunLog",
	// Looking at what is on the server
	"ListSetSnapshots", "ListRollbacks", "PreviewRollback", "ScanUndelete", "CancelSetScan",
	"ListSnapshots", "OpenSnapshotTree", "ListSnapshotChildren", "SnapshotSelectionBytes", "GetSnapshotMeta",
	"CheckRestoreACLs", "SelectSnapshotByPatterns", "SearchFiles", "CancelSearch",
	"AdminOverview", "AdminStatus", "AdminRights", "AdminListGroups", "AdminListSnapshots", "AdminSnapshotFiles",
	"AdminGetNotes", "AdminListTasks", "AdminTaskLog", "AdminViewBlob",
	// Restore, Undelete and Roll back, and the folder browser's places and
	// New folder: CallerFuncs (web_restore.go), each for the account signed
	// in, logged, and with the password again where files can be replaced
	"RestoreSnapshotWith", "CancelRestore", "CancelRestoreRun", "StartUndelete", "StartRollback", "UndoRollback", "DeleteRollbackCopies",
	"ListFolderPlaces", "CreateFolder", "RenameFolder",
	// Undelete and Roll back in folders chosen for one run (run_folders.go):
	// an administrator's only, the looking as well as the starts
	"CheckRunFolders", "ScanUndeleteIn", "ListSetSnapshotsIn", "PreviewRollbackIn", "StartUndeleteIn", "StartRollbackIn",
	// The web interface's own setting, to see (never to change)
	"GetWebInterface",
}

// webReadCalls are the calls of webCallNames that change nothing: any
// account signed in may make them. Every other call is an administrator's
// only (webCallGate); a call added to webCallNames is so too until it is
// put here.
var webReadCalls = map[string]bool{}

func init() {
	for _, n := range []string{
		"GetSystemInfo", "IsServiceConnected", "GetConfigWithHostname", "GetVersion", "GetHostname", "GetBrand",
		"GetRegionalLocale", "GetTheme", "GetUISize", "GetManual", "GetNetworkInfo", "GetBatteryInfo",
		"GetPowerActionsInfo", "GetAfterBackupPending", "GetWakeTimerInfo", "GetLogsFolder", "GetServiceLogsStatus",
		"SnapshotSupport", "GetServerTriggerStatus",
		"ListPBSServers", "GetPBSServer", "GetDefaultPBSID", "GetServerFingerprint", "TestConnection",
		"TestConnectionNote", "TestPBSConnection", "TestPBSConnectionNote", "GetJobPolicy", "ListShareLogins",
		"CheckShareAccess", "RestoreOwnerMapAvailable", "EncryptionKeyPathExample", "GetDebugLogging",
		"InspectEncryptionKeyFile", "InspectMasterPublicKey",
		"GetScheduledJobs", "GetJobHistory", "GetLastBackupDirs", "DryRunBackupSet", "CreateBackupSplitPlan",
		"ListDirectory", "ListPhysicalDisks", "GetBackupRuns", "GetBackupPauseState", "GetMessageLog",
		"ListLogFiles", "ReadLog", "FindRunLog",
		// CancelSetScan stops the caller's own scans and previews only, and
		// takes no scan id (cancelSetScans).
		"ListSetSnapshots", "ListRollbacks", "PreviewRollback", "ScanUndelete", "CancelSetScan", "ListSnapshots", "OpenSnapshotTree",
		"ListSnapshotChildren", "SnapshotSelectionBytes", "GetSnapshotMeta", "CheckRestoreACLs",
		"SelectSnapshotByPatterns", "SearchFiles", "CancelSearch",
		"AdminOverview", "AdminStatus", "AdminRights", "AdminListGroups", "AdminListSnapshots", "AdminSnapshotFiles",
		"AdminGetNotes", "AdminListTasks", "AdminTaskLog", "AdminViewBlob",
		"ListFolderPlaces", "GetWebInterface",
	} {
		webReadCalls[n] = true
	}
}

// webRestoreCalls change files on this computer: each refuses a caller that
// is not an administrator itself (webAdminOnly), in the restore wording.
var webRestoreCalls = map[string]bool{
	"RestoreSnapshotWith": true, "StartUndelete": true, "StartRollback": true, "UndoRollback": true,
	"DeleteRollbackCopies": true, "CreateFolder": true, "RenameFolder": true,
	"StartUndeleteIn": true, "StartRollbackIn": true,
}

// webCallGate refuses every call but webReadCalls to a caller that is not an
// administrator, before its arguments are read: "This needs an
// administrator sign-in.", or the restore wording for webRestoreCalls.
func webCallGate(c *webui.Caller, name string) error {
	if webReadCalls[name] {
		return nil
	}
	if webRestoreCalls[name] {
		return webAdminOnly(c)
	}
	return webAdminGeneral(c)
}

// webKeyCalls go through the service API's versions, which refuse a path
// outside the service's settings folder: the page cannot write a key over
// a file of the system.
var webKeyCalls = []string{
	"InspectEncryptionKeyFile", "GenerateEncryptionKeyFile", "RestrictEncryptionKeyFileAccess",
	"EncryptionPaperKey", "InspectMasterPublicKey", "EncryptionKeyFileData",
}

// webService runs the web interface in the service.
type webService struct {
	mu        sync.Mutex
	app       *App
	runs      func() api.RunsResponse
	srv       *webui.Server
	allow     *api.AllowMatcher
	running   api.WebSettings
	url       string
	fp        string
	lastErr   string
	envUsed   []string
	accessLog *webui.AccessLog
	logger    *RotatingLogger
	watchStop chan struct{}
	// fwErr is the last firewall rule change that failed (web_firewall.go).
	fwErr string
	// blocks are the addresses blocked after repeated incorrect passwords,
	// kept across restarts of the web interface and of the service.
	blocks *webui.BlockList
	// faillock is pam_faillock's state while the computer's own sign-in
	// runs on Linux (nil otherwise).
	faillock webui.FaillockSource
}

// webBlocksFile is the automatic blocks' file in the service's settings
// folder (readable by the service's account only).
const webBlocksFile = "web-blocks.json"

// webKnownKeyFile is the key known browser cookies are signed with, in the
// same folder (readable by the service's account only).
const webKnownKeyFile = "web-known.key"

// serviceWeb is the service's web interface (nil until the service starts).
var serviceWeb *webService

// startServiceWeb sets the web interface up as the service starts, and
// starts it when it is on.
func startServiceWeb(app *App, apiServer *api.Server) {
	w := &webService{app: app, runs: apiServer.Runs}
	if l, err := NewRotatingLogger(filepath.Join(logDir, "web-access.log"), MaxLogSize, MaxLogFiles); err == nil {
		w.logger = l
		w.accessLog = webui.NewAccessLog(func(line string) { _ = l.Write(line) })
	} else {
		writeDebugLog(fmt.Sprintf("Web interface: access log: %v", err))
		w.accessLog = webui.NewAccessLog(func(line string) { writeDebugLog("[web access] " + strings.TrimSpace(line)) })
	}
	// A command from the page is logged without the passwords the service
	// knows (and the one typed again for the change, see webui.Caller). The
	// list is the one published as the settings were loaded or saved
	// (knownConfigSecrets): the log never reads the settings' maps itself.
	w.accessLog.SetSecrets(knownConfigSecrets)
	w.accessLog.Log(webui.EventServiceStart, "", "", "", "service version "+appVersion)
	blocksPath, keyPath := "", ""
	if dir, err := getConfigDir(); err == nil {
		blocksPath = filepath.Join(dir, webBlocksFile)
		keyPath = filepath.Join(dir, webKnownKeyFile)
	}
	webui.LoadKnownKey(keyPath, writeDebugLog)
	blocks, err := webui.LoadBlockList(blocksPath, time.Now, w.accessLog, writeDebugLog)
	if err != nil {
		writeDebugLog("Web interface: the blocked addresses cannot be read, so none are blocked now: " + err.Error())
	}
	w.blocks = blocks
	serviceWeb = w
	// Before webControl is set, so setting it only saves it.
	w.firstPassword()
	webControl = w
	serviceEventSink.Store(&eventSink{fn: w.emit})
	webSettingsMu.Lock()
	st := w.Apply(app.config)
	webSettingsMu.Unlock()
	if st.Error != "" {
		writeDebugLog("Web interface: " + st.Error)
	}
}

// stopServiceWeb stops it as the service stops.
func stopServiceWeb() {
	w := serviceWeb
	if w == nil {
		return
	}
	w.mu.Lock()
	w.stopLocked()
	w.mu.Unlock()
	w.accessLog.Log(webui.EventServiceStop, "", "", "", "")
	if w.logger != nil {
		_ = w.logger.Close()
	}
}

// firstPassword sets the web password a container was given
// (SALVANZA_WEBUI_PASSWORD or SALVANZA_WEBUI_PASSWORD_FILE) when none is set
// yet. A password already set is never replaced from the environment.
func (w *webService) firstPassword() {
	// Read once, then gone from the service's environment, so programs it
	// starts (a Backup Set's commands) do not inherit it.
	defer func() { _ = os.Unsetenv(envWebPassword) }()
	cfg := w.app.config
	if cfg != nil && cfg.WebInterface != nil && cfg.WebInterface.PasswordHash != "" {
		return
	}
	pw, err := webPasswordFromEnv(os.Getenv)
	if err != nil {
		writeDebugLog("Web interface: " + err.Error())
		return
	}
	if pw == "" {
		return
	}
	if err := w.app.SetWebPassword(pw); err != nil {
		writeDebugLog("Web interface: the web password from the environment was not set: " + err.Error())
		return
	}
	writeDebugLog("Web interface: web password set from the environment")
}

// Status reports the setting and what runs. The caller holds webSettingsMu.
func (w *webService) Status(cfg *Config) api.WebStatus {
	var stored api.WebSettings
	if cfg != nil && cfg.WebInterface != nil {
		stored = *cfg.WebInterface
	}
	eff, used, _ := effectiveWebSettings(&stored, os.Getenv)
	w.mu.Lock()
	defer w.mu.Unlock()
	st := api.WebStatus{Stored: stored.Public(), Effective: eff.Public(), EnvOverrides: used,
		Running: w.srv != nil, Error: w.lastErr}
	var cards []api.NetworkCard
	if w.srv != nil {
		st.URL, st.Fingerprint = w.url, w.fp
		st.NATWarning = w.srv.NATWarning()
		cards = w.allow.Cards()
		if eff.Network && api.ApplicationContainer(webContainer()) {
			st.ContainerNote = api.ContainerAllowNote(w.allow.Gateways())
		}
	} else {
		cards = webCards()
	}
	st.Allow = api.DescribeAllow(eff.Allow, cards)
	st.Firewall = w.firewallStatusLocked(eff)
	if eff.AuthMode() == api.WebAuthSystem {
		st.SignInNote = webui.SystemSignInNote()
	}
	for _, b := range w.blocks.List() {
		st.Blocks = append(st.Blocks, api.WebBlock{Addr: b.Addr, Since: b.Since, Until: b.Until, Reason: b.Reason})
	}
	fl := w.faillock
	if fl == nil && eff.AuthMode() == api.WebAuthSystem {
		fl = webui.SystemFaillock(nil)
	}
	var unlock time.Duration
	if fl != nil {
		if c, on := fl.Stack(); on {
			st.Faillock = &api.WebFaillock{Deny: c.Deny, FailIntervalSeconds: int(c.FailInterval / time.Second),
				UnlockSeconds: int(c.UnlockTime / time.Second), EvenDenyRoot: c.EvenDenyRoot}
			unlock = c.UnlockTime
		}
	}
	st.BlockMinutes = webBlockMinutes(eff.BlockMinutes, unlock)
	return st
}

// webBlockMinutes is the blocked address time in force: the one set, or
// twice pam_faillock's unlock time where it is in the rules (unlock), or
// api.DefaultBlockMinutes.
func webBlockMinutes(set int, unlock time.Duration) int {
	switch {
	case set > 0:
		return set
	case unlock > 0:
		return min(int((2*unlock+time.Minute-1)/time.Minute), api.MaxBlockMinutes)
	}
	return api.DefaultBlockMinutes
}

// Unblock lifts the automatic blocks covering addr. The caller holds
// webSettingsMu.
func (w *webService) Unblock(addr string) error {
	if w.blocks == nil {
		return errors.New("no address is blocked")
	}
	lifted, err := w.blocks.Remove(addr, "an administrator (the app, the text window or salvanza-cli)")
	if err != nil {
		return err
	}
	for _, b := range lifted {
		writeDebugLog("Web interface: block of " + b.Addr + " lifted by an administrator")
	}
	return nil
}

// Apply starts, stops or restarts the web interface for cfg. The caller
// holds webSettingsMu.
func (w *webService) Apply(cfg *Config) api.WebStatus {
	var stored api.WebSettings
	if cfg != nil && cfg.WebInterface != nil {
		stored = *cfg.WebInterface
	}
	// The installer's copy (Windows registry) follows config.json at every
	// start and every change; a mirror someone changed is written back.
	if err := api.MirrorWebSettings(folderName(), stored); err != nil {
		writeDebugLog("Web interface: " + err.Error())
	}
	eff, used, envErr := effectiveWebSettings(&stored, os.Getenv)
	w.mu.Lock()
	w.envUsed = used
	w.stopLocked()
	w.lastErr = ""
	if envErr != nil {
		w.lastErr = envErr.Error()
	} else if eff.Enabled {
		if err := w.startLocked(eff); err != nil {
			w.lastErr = err.Error()
			writeDebugLog("Web interface: " + w.lastErr)
		}
	}
	// Windows Firewall lets the port in while it runs on the network.
	w.syncFirewall(eff)
	w.mu.Unlock()
	return w.Status(cfg)
}

func (w *webService) stopLocked() {
	if w.srv == nil {
		return
	}
	if w.watchStop != nil {
		close(w.watchStop)
		w.watchStop = nil
	}
	w.srv.Close()
	w.srv = nil
	w.allow = nil
	w.accessLog.Log(webui.EventWebStop, "", "", "", "")
	writeDebugLog("Web interface stopped")
}

func (w *webService) startLocked(eff api.WebSettings) error {
	var auth webui.Authenticator
	// pam_faillock counts only the computer's own sign-in (Linux; nil
	// elsewhere). Made anew at each start, so a change is read at once.
	w.faillock = nil
	switch eff.AuthMode() {
	case api.WebAuthPassword:
		// Refused outside a container, whether the setting or the
		// environment (SALVANZA_WEBUI_AUTH) asks for it.
		if err := webPasswordHere(); err != nil {
			return err
		}
		if eff.PasswordHash == "" {
			return fmt.Errorf("sign-in is set to the web password, and none is set")
		}
		auth = webui.PasswordAuth{Hash: eff.PasswordHash}
	case api.WebAuthDirectory:
		d, err := webDirectoryAuth(eff.Directory)
		if err != nil {
			return err
		}
		auth = d
	default:
		auth = webui.SystemAuth(webui.SystemOptions{
			Policy: webui.AdminPolicy{Groups: eff.AdminGroups, Sudo: eff.SudoAdmins},
			Debug:  writeDebugLog,
		})
		w.faillock = webui.SystemFaillock(writeDebugLog)
		// The page still answers (its sign-in says why), but the log and the
		// status say it at once.
		if note := webui.SystemSignInNote(); note != "" {
			writeDebugLog("Web interface: " + note)
		}
	}
	dist, err := fs.Sub(webFrontend, "frontend/dist")
	if err != nil {
		return err
	}
	calls, err := w.dispatcher()
	if err != nil {
		return err
	}
	conf, fp, err := webTLSConfig(eff)
	if err != nil {
		return err
	}
	host := "127.0.0.1"
	if eff.Network {
		host = ""
	}
	addr := net.JoinHostPort(host, strconv.Itoa(eff.PortOrDefault()))
	// Every request's address is checked first: this computer always, the
	// rest as the allow list says (on the network only; with nothing chosen,
	// the same network).
	matcher := api.NewAllowMatcher(api.EffectiveAllow(eff), api.ApplicationContainer(webContainer()), eff.Network)
	matcher.SetLog(writeDebugLog)
	// The deny list wins over the allow list; this computer's own
	// addresses and the never block list are never blocked automatically.
	deny, never := api.NewAddrMatcher(eff.Deny), api.NewAddrMatcher(eff.NeverBlock)
	opts := webui.Options{
		Addr: addr, Network: eff.Network, ExtraHosts: eff.ExtraHosts, TLS: conf, Auth: auth, RefusalFloor: webui.RefusalFloor, Calls: calls, Assets: dist,
		Log: w.accessLog, Debug: writeDebugLog, Title: product().Title,
		Allow: matcher.Allowed, Gateway: matcher.BridgeGateway,
		Blocks: w.blocks, BlockTime: time.Duration(eff.BlockMinutes) * time.Minute,
		NeverBlock: func(ip netip.Addr) bool { return matcher.Own(ip) || never.Contains(ip) },
	}
	if len(deny) > 0 {
		opts.Deny = deny.Contains
	}
	if w.faillock != nil {
		opts.Faillock = w.faillock
	}
	srv, err := webui.New(opts)
	if err != nil {
		return err
	}
	if err := srv.Serve(); err != nil {
		return fmt.Errorf("cannot listen on %s: %w", addr, err)
	}
	w.srv = srv
	w.allow = matcher
	w.url = fmt.Sprintf("https://localhost:%d/", eff.PortOrDefault())
	w.fp = fp
	w.running = eff
	w.watchStop = make(chan struct{})
	go w.watchRuns(srv, w.watchStop)
	where := "this computer only (127.0.0.1)"
	if eff.Network {
		where = "the network, allowed: " + strings.Join(api.DescribeAllow(eff.Allow, matcher.Cards()).Lines, "; ")
	}
	if len(eff.ExtraHosts) > 0 {
		where += ", also as " + strings.Join(eff.ExtraHosts, ", ")
	}
	w.accessLog.Log(webui.EventWebStart, "", "", "", fmt.Sprintf("port %d, %s, sign-in %s", eff.PortOrDefault(), where, eff.AuthMode()))
	writeDebugLog(fmt.Sprintf("Web interface listening on port %d for %s, sign-in %s, certificate %s", eff.PortOrDefault(), where, eff.AuthMode(), fp))
	return nil
}

// webTLSConfig picks the certificate: the administrator's own, or one the
// service makes and keeps in its settings folder.
func webTLSConfig(eff api.WebSettings) (*tls.Config, string, error) {
	if eff.CertFile != "" {
		return webui.FileTLS(eff.CertFile, eff.KeyFile)
	}
	dir, err := getConfigDir()
	if err != nil {
		return nil, "", err
	}
	return webui.SelfSignedTLS(dir)
}

// dispatcher builds the page's calls: stand-ins first, then the checked
// API versions of the key calls, then the App's own methods.
func (w *webService) dispatcher() (*webui.Dispatcher, error) {
	a := w.app
	special := map[string]webui.CallFunc{
		"GetSystemInfo":         func([]json.RawMessage) (any, error) { return webSystemInfo(a), nil },
		"IsServiceConnected":    func([]json.RawMessage) (any, error) { return true, nil },
		"GetConfigWithHostname": func([]json.RawMessage) (any, error) { return a.frontendConfig(), nil },
		"GetBackupRuns":         func([]json.RawMessage) (any, error) { return w.backupRuns(), nil },
		"TestConnection": func(args []json.RawMessage) (any, error) {
			cfg, err := webTestConfigArg(a, args)
			if err != nil {
				return nil, err
			}
			return nil, a.TestConnection(cfg)
		},
		"TestConnectionNote": func(args []json.RawMessage) (any, error) {
			cfg, err := webTestConfigArg(a, args)
			if err != nil {
				return nil, err
			}
			return a.TestConnectionNote(cfg)
		},
		"UpdatePBSServer": func(args []json.RawMessage) (any, error) {
			pbs, err := webServerArg(a, args)
			if err != nil {
				return nil, err
			}
			return nil, a.UpdatePBSServer(pbs)
		},
		"SetSMTPSettings": func(args []json.RawMessage) (any, error) {
			return nil, webSMTPCall(a, args)
		},
	}
	for _, name := range append([]string{"ListPhysicalDisks"}, webKeyCalls...) {
		call, ok := apiCalls[name]
		if !ok {
			return nil, fmt.Errorf("web interface: %s has no service version", name)
		}
		special[name] = func(args []json.RawMessage) (any, error) { return call(a, args) }
	}
	for _, name := range webOnlyCalls {
		special[name] = func([]json.RawMessage) (any, error) { return nil, errWebOnlyCaller }
	}
	d, err := webui.NewDispatcher(a, webCallNames, special)
	if err != nil {
		return nil, err
	}
	// A dry run and a split plan walk folders the page gives: each is held
	// to the web page's path rule, and a share is read with its server's
	// saved login (web_restore.go).
	if err := d.SetCallerFunc("DryRunBackupSet", func(c *webui.Caller, args []json.RawMessage) (any, error) {
		return webDryRunCall(a, args)
	}); err != nil {
		return nil, err
	}
	if err := d.SetCallerFunc("CreateBackupSplitPlan", func(c *webui.Caller, args []json.RawMessage) (any, error) {
		return webSplitPlanCall(a, args)
	}); err != nil {
		return nil, err
	}
	for name, update := range map[string]bool{"SaveScheduledJob": false, "UpdateScheduledJob": true} {
		update := update
		if err := d.SetCallerFunc(name, func(c *webui.Caller, args []json.RawMessage) (any, error) {
			return nil, webJobCall(a, c, args, update)
		}); err != nil {
			return nil, err
		}
	}
	if err := webFileCalls(a, d); err != nil {
		return nil, err
	}
	// Backup servers and encryption keys: the password again, and logged
	// (web_servers.go).
	if err := webServerCalls(a, d); err != nil {
		return nil, err
	}
	if err := webBackupCalls(a, d); err != nil {
		return nil, err
	}
	// Key and settings imports from files picked in the folder browser
	// (web_import.go).
	if err := webImportCalls(a, d); err != nil {
		return nil, err
	}
	if err := webMasterKeyCalls(a, d); err != nil {
		return nil, err
	}
	d.Log = writeDebugLog
	d.Gate = webCallGate
	return d, nil
}

// webJobChange is a Backup Set from the page and what it does to the
// commands run before and after a backup, which the service runs as SYSTEM
// or root.
type webJobChange struct {
	job ScheduledJob
	// commands: the set's commands are new or changed (a new set with any,
	// or a changed set whose commands differ from the stored ones).
	commands                  bool
	oldBefore, oldAfter, verb string
	// oldDirs are the stored set's folders, in lower case.
	oldDirs map[string]bool
	// oldDisks are the stored set's disks (canonicalDevicePath).
	oldDisks map[string]bool
}

// webPresentDisks lists the disks of this computer; tests put a stand-in
// here.
var webPresentDisks = physicalDisksWithPartitions

// webCheckSetDisks holds the disks of a machine set from the page that the
// set did not have to the disks of this computer: a run opens each as a
// device, and a path typed in their place (a file on a network share, say)
// would be opened by the service as the computer itself.
func webCheckSetDisks(ch webJobChange) error {
	var present map[string]bool
	for _, d := range ch.job.DriveLetters {
		dev := canonicalDevicePath(d)
		if ch.oldDisks[dev] {
			continue
		}
		if present == nil {
			disks, err := webPresentDisks()
			if err != nil {
				return fmt.Errorf("the disks of this computer cannot be listed: %w", err)
			}
			present = map[string]bool{}
			for _, p := range disks {
				present[canonicalDevicePath(p.DevicePath)] = true
			}
		}
		if !present[dev] {
			return fmt.Errorf("disk to back up: %s is not a disk of this computer", quotePath(d))
		}
	}
	return nil
}

// webJobArg reads a Backup Set from the page. A new set (update false) may
// not take the ID of a set that exists (two sets with one ID), and never
// gets another set's commands: it has the ones the page typed, if any. A
// changed set must exist; its commands are compared with the stored ones.
func webJobArg(a *App, args []json.RawMessage, update bool) (webJobChange, error) {
	var ch webJobChange
	if len(args) != 1 {
		return ch, fmt.Errorf("takes 1 argument, %d given", len(args))
	}
	if err := json.Unmarshal(args[0], &ch.job); err != nil {
		return ch, fmt.Errorf("argument 1: %w", err)
	}
	job := &ch.job
	jobs, err := a.GetScheduledJobs()
	if err != nil {
		return ch, fmt.Errorf("cannot read the Backup Sets: %w", err)
	}
	var stored *ScheduledJob
	for i := range jobs {
		if job.ID != "" && jobs[i].ID == job.ID {
			stored = &jobs[i]
		}
	}
	switch {
	case update && stored == nil:
		return ch, fmt.Errorf("the Backup Set %q is not known", job.ID)
	case update:
		ch.oldBefore, ch.oldAfter, ch.verb = stored.RunAppBefore, stored.RunAppAfter, "changed"
		ch.oldDirs = map[string]bool{}
		for _, d := range stored.BackupDirs {
			ch.oldDirs[strings.ToLower(d)] = true
		}
		ch.oldDisks = map[string]bool{}
		for _, d := range stored.DriveLetters {
			ch.oldDisks[canonicalDevicePath(d)] = true
		}
	case stored != nil:
		return ch, fmt.Errorf("a Backup Set with the ID %q exists already", job.ID)
	default:
		ch.verb = "new"
	}
	ch.commands = job.RunAppBefore != ch.oldBefore || job.RunAppAfter != ch.oldAfter
	return ch, nil
}

// webJobCall saves (update false) or changes a Backup Set from the page.
// New or changed commands need the password typed again for this call, and
// go to the access log with the set, who and from where.
func webJobCall(a *App, c *webui.Caller, args []json.RawMessage, update bool) error {
	ch, err := webJobArg(a, args, update)
	if err != nil {
		return err
	}
	// A folder on a network share (or in a device or NT form that could lead
	// to one) that the set did not have: held to the web page's rule
	// (checkWebPath: a share only on a server with a saved login, no \\?\,
	// \\.\ or \??\ forms), as a backup would otherwise reach that server as
	// the computer's own account.
	// A new folder on this computer that leads to a share through a link
	// (Windows) is refused the same way (checkWebReach).
	for _, d := range ch.job.BackupDirs {
		if ch.oldDirs[strings.ToLower(d)] {
			continue
		}
		if looksRemote(d) {
			if err := checkWebPath(d); err != nil {
				return fmt.Errorf("folder to back up: %w", err)
			}
		}
		if err := checkWebReach(d); err != nil {
			return fmt.Errorf("folder to back up: %w", err)
		}
	}
	if err := webCheckSetDisks(ch); err != nil {
		return err
	}
	if ch.commands {
		if err := c.Confirm(); err != nil {
			return err
		}
	}
	if update {
		err = a.UpdateScheduledJob(ch.job)
	} else {
		err = a.SaveScheduledJob(ch.job)
	}
	if err != nil || !ch.commands {
		return err
	}
	c.Log(webui.EventCommands, fmt.Sprintf("Backup Set %s (%s, %s)", ch.job.Name, ch.job.ID, ch.verb),
		"before", ch.job.RunAppBefore, "after", ch.job.RunAppAfter,
		"was_before", ch.oldBefore, "was_after", ch.oldAfter)
	// The service log names the change only: it never holds the commands.
	writeDebugLog(fmt.Sprintf("Web interface: Backup Set %q (%s): commands to run before or after it changed by %s from %s (web-access.log has them)", ch.job.Name, ch.job.ID, c.Account, c.IP))
	return nil
}

// webTestConfigArg is the server form the page tests. An empty secret
// stands for the stored one only for the same server address, certificate
// and account: with another address, certificate or account the stored
// secret would go to a server it was not made for, so the page must give it.
func webTestConfigArg(a *App, args []json.RawMessage) (*Config, error) {
	if len(args) != 1 {
		return nil, fmt.Errorf("takes 1 argument, %d given", len(args))
	}
	var cfg Config
	if err := json.Unmarshal(args[0], &cfg); err != nil {
		return nil, fmt.Errorf("argument 1: %w", err)
	}
	cur := a.configNow()
	if cfg.Secret == "" && (cur == nil || !sameServerURL(cfg.BaseURL, cur.BaseURL) || cfg.AuthID != cur.AuthID) {
		return nil, errors.New("give the secret or password: the stored one is only used for the same server address and account")
	}
	if cfg.Secret == "" && !storedSecretMayFollow(
		&PBSServer{BaseURL: cur.BaseURL, CertFingerprint: cur.CertFingerprint},
		&PBSServer{BaseURL: cfg.BaseURL, CertFingerprint: cfg.CertFingerprint}) {
		return nil, errStoredSecretElsewhere
	}
	// The test checks the key files too (Config.Validate), as the service.
	if err := webCheckKeyFiles(a, cfg.EncryptionKeyFile, cfg.MasterPubkeyFile); err != nil {
		return nil, err
	}
	return &cfg, nil
}

// webServerArg is a changed PBS server from the page: an empty secret keeps
// the stored one only when the address and the account are unchanged.
func webServerArg(a *App, args []json.RawMessage) (*PBSServer, error) {
	if len(args) != 1 {
		return nil, fmt.Errorf("takes 1 argument, %d given", len(args))
	}
	var pbs PBSServer
	if err := json.Unmarshal(args[0], &pbs); err != nil {
		return nil, fmt.Errorf("argument 1: %w", err)
	}
	// The secret that will be used comes from storage when the one of the
	// kind the server uses (token or password) is empty: then the address,
	// the pinned certificate and the account must be unchanged
	// (App.UpdatePBSServer and Config.UpdatePBSServer hold the same rule).
	fromStore := (pbs.AuthID != "" && pbs.Secret == "") || (pbs.AuthID == "" && pbs.Password == "")
	if fromStore {
		existing, err := a.configNow().GetPBSServer(pbs.ID)
		if err != nil || existing == nil {
			return nil, fmt.Errorf("server %q is not known", pbs.ID)
		}
		if existing.AuthID != pbs.AuthID || existing.Username != pbs.Username {
			return nil, errors.New("give the secret or password: the stored one is only kept for the same account")
		}
		if !storedSecretMayFollow(existing, &pbs) {
			return nil, errStoredSecretElsewhere
		}
	}
	if err := webCheckKeyFiles(a, pbs.EncryptionKeyFile, pbs.MasterPubkeyFile); err != nil {
		return nil, err
	}
	return &pbs, nil
}

// webSMTPCall is SetSMTPSettings from the page: an empty password keeps
// the stored one only for the same mail server and user.
func webSMTPCall(a *App, args []json.RawMessage) error {
	if len(args) != 6 {
		return fmt.Errorf("takes 6 arguments, %d given", len(args))
	}
	var host, port, user, password, from string
	var insecure bool
	for i, p := range []any{&host, &port, &user, &password, &insecure, &from} {
		if err := json.Unmarshal(args[i], p); err != nil {
			return fmt.Errorf("argument %d: %w", i+1, err)
		}
	}
	// The stored password only for the same server, port, user and security
	// setting: a changed port or a connection without TLS checks could send
	// it to another listener or in the clear.
	if cur := a.configNow(); password == "" && cur != nil && cur.SMTPPassword != "" &&
		(!strings.EqualFold(strings.TrimSpace(host), strings.TrimSpace(cur.SMTPHost)) || strings.TrimSpace(port) != strings.TrimSpace(cur.SMTPPort) ||
			user != cur.SMTPUsername || insecure != cur.SMTPInsecure) {
		return errors.New("give the mail password: the stored one is only kept for the same mail server, port, user and security setting")
	}
	return a.SetSMTPSettings(host, port, user, password, insecure, from)
}

// sameServerURL compares two server addresses, ignoring case, spaces and a
// final slash.
func sameServerURL(x, y string) bool {
	norm := func(s string) string { return strings.TrimRight(strings.ToLower(strings.TrimSpace(s)), "/") }
	return norm(x) == norm(y)
}

// webSystemInfo is GetSystemInfo for the page: the service, connected and
// running, with an administrator signed in.
func webSystemInfo(a *App) map[string]interface{} {
	info := map[string]interface{}{
		"mode":                  api.ModeService.String(),
		"is_admin":              true,
		"needs_local_elevation": false,
		"hostname":              a.GetHostname(),
		"service_available":     true,
		"service_connected":     true,
		"service_running":       true,
		"own_settings":          false,
		"os":                    stdruntime.GOOS,
		"can_set_owners":        pbscommon.CanSetOwners(),
		"web":                   true,
	}
	if stdruntime.GOOS == "linux" {
		if control, ok := snapshot.DetectControl(); ok {
			info["snapshot_module"] = control.Name
		}
	}
	return info
}

// backupRuns is GetBackupRuns for the page: the service's runs under their
// API job IDs, the IDs of the page's events (watchRuns), which Pause, Resume
// and Stop also take (backupRunByID).
func (w *webService) backupRuns() []BackupRunInfo {
	out := []BackupRunInfo{}
	byAPI := map[string]*backupRun{}
	for _, r := range activeBackupRuns() {
		if r.apiID != "" {
			byAPI[r.apiID] = r
		}
	}
	for _, p := range w.runs().Runs {
		if !p.Running {
			continue
		}
		info := BackupRunInfo{ID: p.JobID, Name: p.Name, Queued: strings.HasPrefix(p.Message, "Queued: "),
			Paused: p.Paused, Since: p.PausedSince}
		if t, err := time.Parse(time.RFC3339, p.StartTime); err == nil {
			info.Started = t.UnixMilli()
		}
		if r := byAPI[p.JobID]; r != nil {
			info.Kind, info.BackupID = r.kind, r.backup
		}
		out = append(out, info)
	}
	return out
}

// emit passes the service's own events (restores, set scans) to the page.
func (w *webService) emit(name string, data ...interface{}) {
	switch {
	case strings.HasPrefix(name, "mode:"), strings.HasPrefix(name, "service:"):
		return // the app window's business
	}
	w.mu.Lock()
	srv := w.srv
	w.mu.Unlock()
	if srv != nil {
		srv.Emit(name, data...)
	}
}

// watchRuns sends the page the progress of the service's runs, as the app's
// window shows them (watchServiceRuns): progress, statistics, the current
// file, pause and the end of each run, under its API job ID.
func (w *webService) watchRuns(srv *webui.Server, stop chan struct{}) {
	t := time.NewTicker(500 * time.Millisecond)
	defer t.Stop()
	following := map[string]*followedRun{}
	// The runs the last look listed, and whether there was one: a run that
	// ended between two looks (a small backup, or one that stops at once)
	// was never seen running, but its end still goes to the page, or the
	// page's card waits on it for ever. Runs already over at the first look
	// are not news.
	var seen map[string]bool
	for {
		select {
		case <-stop:
			return
		case <-t.C:
		}
		if !srv.Listening() {
			following = map[string]*followedRun{}
			seen = nil
			continue
		}
		resp := w.runs()
		listed := map[string]bool{}
		for i := range resp.Runs {
			run := &resp.Runs[i]
			listed[run.JobID] = true
			f := following[run.JobID]
			if f == nil {
				endedUnseen := run.Complete && seen != nil && !seen[run.JobID]
				if !run.Running && !endedUnseen {
					continue
				}
				f = &followedRun{}
				following[run.JobID] = f
			}
			id := run.JobID
			if run.Complete {
				srv.Emit("backup:complete", map[string]interface{}{
					"runId": id, "name": run.Name, "backupId": run.BackupID, "success": run.Success, "message": run.Message,
					"message_key": run.MessageKey, "message_params": run.MessageParams,
				})
				if f.paused {
					srv.Emit("backup:paused", map[string]interface{}{"runId": id, "paused": false, "since": 0})
				}
				delete(following, run.JobID)
				continue
			}
			srv.Emit("backup:progress", map[string]interface{}{"runId": id, "percent": run.Progress, "message": run.Message, "name": run.Name})
			if run.Stats != nil {
				stats := make(map[string]interface{}, len(run.Stats)+1)
				for k, v := range run.Stats {
					stats[k] = v
				}
				stats["runId"] = id
				srv.Emit("backup:stats", stats)
			}
			if run.File != "" && run.File != f.file {
				f.file = run.File
				srv.Emit("backup:file", map[string]interface{}{"runId": id, "path": run.File})
			}
			if run.Paused != f.paused {
				f.paused = run.Paused
				srv.Emit("backup:paused", map[string]interface{}{"runId": id, "paused": run.Paused, "since": run.PausedSince})
			}
		}
		for jobID := range following {
			if !listed[jobID] {
				srv.Emit("backup:complete", map[string]interface{}{"runId": jobID, "success": false, "message": "The service no longer lists this backup"})
				delete(following, jobID)
			}
		}
		seen = listed
	}
}

type followedRun struct {
	paused bool
	file   string
}
