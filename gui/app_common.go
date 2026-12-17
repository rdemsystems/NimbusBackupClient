package main

// Methods the window binds that the background service needs as well: its
// web interface (web_service.go) serves the same screens to a browser. Moved
// here from main.go, which only the app compiles.

import (
	"fmt"
	"os"

	"github.com/salvanza/salvanza_client/gui/api"
	"pbscommon"
	"security"
)

// GetHostname returns the system hostname
func (a *App) GetHostname() string {
	hostname, err := os.Hostname()
	if err != nil {
		writeDebugLog(fmt.Sprintf("GetHostname() error: %v", err))
		return "unknown"
	}
	return hostname
}

// GetVersion returns the program's version.
func (a *App) GetVersion() string {
	return appVersion
}

// frontendConfig is the settings as the window's Preferences read them, with
// the hostname filled in and no secret: only whether one is stored.
func (a *App) frontendConfig() map[string]interface{} {
	hostname := a.GetHostname()
	cfg := a.config

	result := map[string]interface{}{
		"baseurl":         cfg.BaseURL,
		"certfingerprint": cfg.CertFingerprint,
		"authid":          cfg.AuthID,
		// M-04: never hand the PBS token to the webview/frontend. Expose only
		// whether one is stored; SaveConfig keeps the existing secret when the
		// frontend submits an empty value, and TestConnection falls back to it.
		"secret":     "",
		"secret_set": cfg.Secret != "",
		"datastore":  cfg.Datastore,
		"namespace":  cfg.Namespace,
		// Unlike Secret, the encryption key path is not a secret (only the path
		// is stored; the unlocked key never leaves the backend), so it is handed
		// to the frontend as is. SaveConfig replaces the whole Config, so the
		// frontend MUST round-trip this field or every config save would silently
		// drop the key and restart encrypting with no way to read it back.
		"encryption_key_file": cfg.EncryptionKeyFile,
		// Same pattern as secret/secret_set: only whether a passphrase is stored.
		"encryption_key_passphrase_set": cfg.EncryptionKeyPassphrase != "",
		"backupdir":                     cfg.BackupDir,
		"backup-id":                     cfg.BackupID,
		"usevss":                        cfg.UseVSS,
		"parallel_restore":              cfg.ParallelRestore,
		"parallel_backup_read":          cfg.ParallelBackupRead,
		"backup_read_workers":           cfg.BackupReadWorkers,
		"max_concurrent_runs":           clampRunLimit(cfg.MaxConcurrentRuns),
		"upload_limit_mbps":             cfg.UploadLimitMBps,
		"download_limit_mbps":           cfg.DownloadLimitMBps,
		"disk_read_limit_mbps":          cfg.DiskReadLimitMBps,
		"upload_threads":                cfg.UploadThreads,
		"chunk_timeout_seconds":         cfg.ChunkTimeoutSeconds,
		"log_retention_weeks":           logRetentionSetting(cfg),
		"compression_level":             compressionSetting(cfg),
		"hostname":                      hostname,
		// Global SMTP account (Preferences > Advanced). Same M-04 pattern as
		// the PBS secret above: never hand the real password to the webview,
		// only whether one is stored. SetSMTPSettings keeps the existing
		// password when the frontend submits an empty value.
		"smtp_host":         cfg.SMTPHost,
		"smtp_port":         cfg.SMTPPort,
		"smtp_username":     cfg.SMTPUsername,
		"smtp_password_set": cfg.SMTPPassword != "",
		"smtp_insecure":     cfg.SMTPInsecure,
		"email_from":        cfg.EmailFrom,
	}

	// Pre-fill backup-id with hostname if empty
	if cfg.BackupID == "" {
		result["backup-id"] = hostname
	}

	return result
}

// GetLastBackupDirs returns the last used backup directories
func (a *App) GetLastBackupDirs() []string {
	return a.config.LastBackupDirs
}

// ListPBSServers returns all configured PBS servers, as sanitized copies:
// never a PBS token to the frontend (M-04).
func (a *App) ListPBSServers() []*PBSServer {
	servers := a.config.ListPBSServers()
	out := make([]*PBSServer, 0, len(servers))
	for _, s := range servers {
		out = append(out, s.sanitized())
	}
	return out
}

// GetPBSServer returns a single PBS server by ID, its secret stripped (M-04).
func (a *App) GetPBSServer(id string) (*PBSServer, error) {
	s, err := a.config.GetPBSServer(id)
	if err != nil {
		return nil, err
	}
	return s.sanitized(), nil
}

// GetDefaultPBSID returns the default PBS server ID
func (a *App) GetDefaultPBSID() string {
	return a.config.DefaultPBSID
}

// GetServerFingerprint connects to baseURL and returns the server certificate's
// SHA-256 fingerprint (AA:BB:... uppercase) so the UI can offer trust-on-first-use
// pinning when a self-signed PBS rejects CA validation (audit H-02). Discovery
// only: no token is sent.
func (a *App) GetServerFingerprint(baseURL string) (string, error) {
	writeDebugLog(fmt.Sprintf("GetServerFingerprint(%s) called", security.SanitizeURL(baseURL)))
	fp, err := pbscommon.FetchServerFingerprint(baseURL)
	if err != nil {
		writeDebugLog(fmt.Sprintf("GetServerFingerprint failed: %v", err))
		return "", err
	}
	writeDebugLog(fmt.Sprintf("GetServerFingerprint discovered: %s", fp))
	return fp, nil
}

// PinPBSServerFingerprint stores fingerprint on the PBS server identified by id,
// resolving the secret server-side so the frontend (which never holds the token,
// M-04) can pin a discovered fingerprint without round-tripping credentials.
func (a *App) PinPBSServerFingerprint(id, fingerprint string) error {
	writeDebugLog(fmt.Sprintf("PinPBSServerFingerprint(%s) called", id))
	if err := security.ValidateFingerprint(fingerprint); err != nil {
		return fmt.Errorf("invalid certificate fingerprint: %w", err)
	}
	// config.json lives under ProgramData and is owned by whichever process wrote it
	// first. When the privileged service is running it owns the file, so the
	// unprivileged GUI cannot overwrite it: its Save() rename fails and TOFU pinning
	// silently never persists (the connection test keeps reporting offline). Route the
	// write through the service in that case so a single privileged writer owns the
	// file; standalone GUIs (no service) write directly as before.
	if !a.isServiceProcess && a.mode == api.ModeService && a.apiClient != nil {
		writeDebugLog(fmt.Sprintf("PinPBSServerFingerprint(%s): delegating write to service", id))
		if err := a.apiClient.PinFingerprint(id, fingerprint); err != nil {
			writeDebugLog(fmt.Sprintf("PinPBSServerFingerprint: service-side pin failed: %v", err))
			return err
		}
		// Refresh our copy so the window shows the pinned fingerprint.
		a.ReloadConfig()
		return nil
	}
	return a.pinFingerprintLocal(id, fingerprint)
}
