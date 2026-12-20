package main

// MessageKey identifies a translatable backend-generated message shown in the
// Job History and Message Log tabs. Those two lists used to store only a
// pre-rendered English string (JobHistory.Message / MessageLogEntry.Message),
// so every other language in gui/frontend/src/i18n/translations.js covered
// the rest of the UI but not these — the backend was baking English text
// straight into persisted, displayed data instead of going through the
// frontend's own t(key, params) system every other user-facing string uses.
//
// Fix: every place that used to build one of these messages now ALSO records
// a MessageKey + MessageParams alongside the original plain-English text
// (kept as Message/Text — never removed). The frontend renders
// t(messageKey, messageParams) when a key is present, falling back to the
// plain text otherwise — which covers both an unrecognized/future key and
// every entry already persisted in job_history.json/message_log.json before
// this change (they simply have no key, exactly like a real user's existing
// data will after this ships).
//
// Params are always plain, already-formatted strings/numbers (duration
// strings, byte counts, error text) — the same values the old fmt.Sprintf
// calls used — never Go error values or other types translations.js's dumb
// string-replace t() can't stringify sensibly.
type MessageKey string

const (
	// Directory backup (gui/backup_inline.go, runBackupInlineInternal).
	MsgBackupDirNotExist         MessageKey = "logBackupDirNotExist"         // {dir}
	MsgBackupCancelled           MessageKey = "logBackupCancelled"           // (none)
	MsgCatalogCreateFailed       MessageKey = "logCatalogCreateFailed"       // {error}
	MsgSessionLost               MessageKey = "logSessionLost"               // {error}
	MsgCatalogFinalizeFailed     MessageKey = "logCatalogFinalizeFailed"     // {error}
	MsgCatalogCloseFailed        MessageKey = "logCatalogCloseFailed"        // {error}
	MsgAllDirsFailed             MessageKey = "logAllDirsFailed"             // {total}, {errors}
	MsgManifestUploadFailed      MessageKey = "logManifestUploadFailed"      // {error}
	MsgSessionFinalizeFailed     MessageKey = "logSessionFinalizeFailed"     // {error}
	MsgBackupPartial             MessageKey = "logBackupPartial"             // {duration}, {ok}, {total}, {mb}, {new}, {reused}, {errors}, {skippedNote}
	MsgBackupCompletedWithErrors MessageKey = "logBackupCompletedWithErrors" // {duration}, {mb}, {new}, {reused}, {failed}, {skippedNote}
	MsgBackupCompleted           MessageKey = "logBackupCompleted"           // {duration}, {mb}, {new}, {reused}, {skippedNote}
	// logSkippedFilesNote is not a message in its own right — it's a small
	// reusable clause the frontend renders first (via {count}) and splices
	// into the {skippedNote} placeholder of the three keys above, so the
	// "N files skipped" detail survives translation instead of being
	// silently dropped when a message_key is present. See App.jsx's
	// renderLocalizedMessage.
	MsgSkippedFilesNote MessageKey = "logSkippedFilesNote" // {count}

	// Machine (raw-disk) backup (gui/backup_inline.go, runMachineBackupInline).
	MsgMachineBackupFailed    MessageKey = "logMachineBackupFailed"    // {error}
	MsgMachineBackupCompleted MessageKey = "logMachineBackupCompleted" // {duration} (history rows before the counts)
	// {duration}, {read}, {new}, {reused}, {blank}, {uploaded}
	MsgMachineBackupCompletedStats MessageKey = "logMachineBackupCompletedStats"
	// {duration}, {bad}, {where}, {read}, {new}, {reused}, {uploaded}
	MsgMachineBackupUnreadable MessageKey = "logMachineBackupUnreadable"

	// Scheduler (gui/scheduler.go).
	MsgScheduledJobError      MessageKey = "logScheduledJobError"      // {error}
	MsgJobAbandoned           MessageKey = "logJobAbandoned"           // (none)
	MsgBackupCompletedGeneric MessageKey = "logBackupCompletedGeneric" // (none) — scheduler's own placeholder before the detailed OnComplete entry lands (standalone mode)

	// A Backup Set's "On battery" rule (gui/battery_rule.go). Reports entries:
	MsgBatterySkippedWoken        MessageKey = "logBatterySkippedWoken"        // {time}, {pct}, {min}
	MsgBatterySkippedWokenPlugged MessageKey = "logBatterySkippedWokenPlugged" // {time}
	MsgBatteryHeld                MessageKey = "logBatteryHeld"                // {time}, {pct}, {min}
	MsgBatteryHeldPlugged         MessageKey = "logBatteryHeldPlugged"         // {time}
	MsgBatteryCancelledWoken      MessageKey = "logBatteryCancelledWoken"      // {start}, {startPct}, {end}, {min}
	MsgBatteryCancelled           MessageKey = "logBatteryCancelled"           // {start}, {startPct}, {end}, {min}
	MsgBatteryCancelledMains      MessageKey = "logBatteryCancelledMains"      // {start}, {end}, {min}
	// Extra lines (JobHistory.Notes):
	NoteBatteryRanLate  MessageKey = "noteBatteryRanLate"  // {time}, {pct}, {start}
	NoteBatteryStartEnd MessageKey = "noteBatteryStartEnd" // {startPct}, {endPct}
	NoteBatteryTwice    MessageKey = "noteBatteryTwice"    // (none)
	// Message Log lines (after the set's name):
	MsgLogBatteryHeld           MessageKey = "msgBatteryHeld"           // {pct}, {min}
	MsgLogBatteryHeldPlugged    MessageKey = "msgBatteryHeldPlugged"    // (none)
	MsgLogBatteryPluggedIn      MessageKey = "msgBatteryPluggedIn"      // {pct}, {time}
	MsgLogBatteryWokenLow       MessageKey = "msgBatteryWokenLow"       // {pct}, {min}
	MsgLogBatteryWokenPlugged   MessageKey = "msgBatteryWokenPlugged"   // (none)
	MsgLogBatteryStartedWoken   MessageKey = "msgBatteryStartedWoken"   // {pct}, {time}
	MsgLogBatteryStarted        MessageKey = "msgBatteryStarted"        // {pct}
	MsgLogBatteryCancelled      MessageKey = "msgBatteryCancelled"      // {min}, {pct}
	MsgLogBatteryCancelledTwice MessageKey = "msgBatteryCancelledTwice" // {min}, {pct}

	// A Backup Set's triggers and its schedules' server and network choices
	// (gui/server_trigger.go). Reports entries:
	MsgServerWaiting        MessageKey = "logServerWaiting"        // {time}, {until}
	MsgServerWaitingNetwork MessageKey = "logServerWaitingNetwork" // {time}, {until}
	MsgServerGaveUp         MessageKey = "logServerGaveUp"         // {name}, {since}, {until}
	MsgNetworkSkipped       MessageKey = "logNetworkSkipped"       // {time}
	MsgNetworkSkippedWoken  MessageKey = "logNetworkSkippedWoken"  // {time}
	// Extra lines (JobHistory.Notes):
	NoteServerWaited MessageKey = "noteServerWaited" // {due}, {start}
	NoteWokeWaited   MessageKey = "noteWokeWaited"   // {secs}
	NoteRanLate      MessageKey = "noteRanLate"      // {due}, {start}
	// A Modern Standby computer's run waited for the screen (standby_defer.go).
	NoteStandbyWaited MessageKey = "noteStandbyWaited" // {time}
	// Message Log lines (after the set's name):
	MsgLogServerWaiting      MessageKey = "msgServerWaiting"      // {until}
	MsgLogServerGaveUp       MessageKey = "msgServerGaveUp"       // {since}
	MsgLogNetworkSkipped     MessageKey = "msgNetworkSkipped"     // (none)
	MsgLogServerTriggerStart MessageKey = "msgServerTriggerStart" // {hours}

	// A missed run its schedule skips (gui/missed_run.go). Reports entry, and
	// its Message Log line (after the set's name):
	MsgMissedSkipped    MessageKey = "logMissedSkipped" // {due}
	MsgLogMissedSkipped MessageKey = "msgMissedSkipped" // {due}

	// What the computer does after a Backup Set's run (gui/after_backup.go).
	// Message Log lines (after the set's name):
	MsgLogAfterBackupSleep     MessageKey = "msgAfterBackupSleep"     // (none)
	MsgLogAfterBackupHibernate MessageKey = "msgAfterBackupHibernate" // (none)
	MsgLogAfterBackupShutdown  MessageKey = "msgAfterBackupShutdown"  // (none)
	MsgLogAfterBackupCancelled MessageKey = "msgAfterBackupCancelled" // (none)
	MsgLogAfterBackupStopped   MessageKey = "msgAfterBackupStopped"   // (none)
	MsgLogAfterBackupInUse     MessageKey = "msgAfterBackupInUse"     // (none)
	MsgLogAfterBackupFailed    MessageKey = "msgAfterBackupFailed"    // {error}

	// Wake timers turned on in the power plan at the user's request
	// (gui/wake_plan.go).
	MsgWakeTimersEnabledBattery MessageKey = "logWakeTimersEnabledBattery" // {plan}
	MsgWakeTimersEnabled        MessageKey = "logWakeTimersEnabled"        // {plan}

	// Restore (gui/restore_app.go, startRestore's goroutine).
	MsgRestoreCompleted MessageKey = "logRestoreCompleted" // (none)
	MsgRestoreFailed    MessageKey = "logRestoreFailed"    // {error}
	MsgRestoreStopped   MessageKey = "logRestoreStopped"   // (none): Stop pressed

	// Settings deployed with the installer (gui/settings_deploy.go).
	MsgDeploySettingsApplied MessageKey = "logDeploySettingsApplied" // {servers}, {sets}
	MsgDeploySettingsFailed  MessageKey = "logDeploySettingsFailed"  // {error}
)

// msgParams is a small typed alias so call sites read as `msgParams{"dir": p}`
// instead of the more verbose `map[string]interface{}{...}` everywhere this
// is used — purely a readability convenience, same underlying type the JSON
// fields and the frontend's t(key, params) both expect.
type msgParams = map[string]interface{}
