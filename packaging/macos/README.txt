Salvanza for Proxmox Backup Server: the background service and the command
line for macOS (x64 for Intel Macs, arm64 for Apple silicon). There is no
desktop app for macOS: the text window, salvanza-cli tui, sets the service up.

Install or update, in Terminal, in this folder:

    sudo sh install.sh

This puts salvanza-svc in /usr/local/libexec/salvanza and salvanza-cli in
/usr/local/bin, writes the launchd job
/Library/LaunchDaemons/net.salvanza.service.plist and starts the service. It
runs as root, and launchd starts it every time the Mac starts.

Then set up the servers and Backup Sets:

    sudo salvanza-cli tui

    Settings, Backup Sets, keys   /Library/Application Support/Salvanza
    Logs                          /Library/Logs/Salvanza

Stop and start it again (it starts again when the Mac starts):

    sudo /usr/local/libexec/salvanza/salvanza-svc -service stop
    sudo /usr/local/libexec/salvanza/salvanza-svc -service start

Remove the service (the settings, Backup Sets and keys are kept):

    sudo sh install.sh remove

The programs are not signed by a developer Apple knows. install.sh removes
the quarantine mark a web browser puts on a download, so macOS starts them.
To back up folders macOS protects (Mail, Messages, Desktop and Documents of
other users), give /usr/local/libexec/salvanza/salvanza-svc Full Disk Access
in System Settings > Privacy & Security.

While a backup runs the Mac is kept awake (caffeinate). A Backup Set that
wakes the computer has macOS wake a sleeping Mac (pmset schedule); a Mac that
is shut down is not started, and a laptop with its lid closed may go back to
sleep on battery.

The manuals: https://github.com/salvanza/salvanza_client/tree/master/docs/manual
