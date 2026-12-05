module salvanza-cli

go 1.25.0

require (
	clientcommon v0.0.0
	directorybackup v0.0.0
	golang.org/x/crypto v0.51.0
	machinebackup v0.0.0
	pbscommon v0.0.0
	pbsnbd v0.0.0
	salvanza-tui v0.0.0
	snapshot v0.0.0
)

require (
	github.com/Velocidex/json v0.0.0-20220224052537-92f3c0326e5a // indirect
	github.com/Velocidex/ordereddict v0.0.0-20230909174157-2aa49cc5d11d // indirect
	github.com/Velocidex/yaml/v2 v2.2.8 // indirect
	github.com/alessio/shellescape v1.4.2 // indirect
	github.com/alphadose/haxmap v1.4.1 // indirect
	github.com/davecgh/go-spew v1.1.2-0.20180830191138-d8f796af33cc // indirect
	github.com/dchest/siphash v1.2.3 // indirect
	github.com/gdamore/encoding v1.0.1 // indirect
	github.com/gdamore/tcell/v2 v2.8.1 // indirect
	github.com/go-ole/go-ole v1.3.0 // indirect
	github.com/google/uuid v1.6.0 // indirect
	github.com/klauspost/compress v1.17.9 // indirect
	github.com/lucasb-eyer/go-colorful v1.2.0 // indirect
	github.com/masahiro331/go-xfs-filesystem v0.0.0-20260422061116-d21e5e4481bb // indirect
	github.com/mattn/go-runewidth v0.0.16 // indirect
	github.com/pilebones/go-udev v0.9.0 // indirect
	github.com/pojntfx/go-nbd v0.3.2 // indirect
	github.com/rivo/tview v0.42.0 // indirect
	github.com/rivo/uniseg v0.4.7 // indirect
	github.com/rodolfoag/gow32 v0.0.0-20230512144032-1e896a3c51aa // indirect
	github.com/salvanza/salvanza_client/gui/api v0.0.0 // indirect
	github.com/salvanza/salvanza_client/gui/imagefs v0.0.0 // indirect
	github.com/st-matskevich/go-vss v0.4.3 // indirect
	github.com/tawesoft/golib/v2 v2.16.0 // indirect
	go.uber.org/atomic v1.7.0 // indirect
	go.uber.org/multierr v1.6.0 // indirect
	go.uber.org/zap v1.23.0 // indirect
	golang.org/x/exp v0.0.0-20260410095643-746e56fc9e2f // indirect
	golang.org/x/net v0.54.0 // indirect
	golang.org/x/sys v0.44.0 // indirect
	golang.org/x/term v0.43.0 // indirect
	golang.org/x/text v0.37.0 // indirect
	golang.org/x/xerrors v0.0.0-20220907171357-04be3eba64a2 // indirect
	machinebackuplib v0.0.0 // indirect
	retry v0.0.0 // indirect
	www.velocidex.com/golang/go-ntfs v0.2.1 // indirect
)

// The project's own modules, beside this one.
replace (
	clientcommon => ../clientcommon
	directorybackup => ../directorybackup
	github.com/salvanza/salvanza_client/gui/api => ../gui/api
	github.com/salvanza/salvanza_client/gui/imagefs => ../gui/imagefs
	machinebackup => ../machinebackup
	machinebackuplib => ../machinebackuplib
	pbscommon => ../pbscommon
	pbsnbd => ../nbd
	retry => ../pkg/retry
	salvanza-tui => ../tui
	security => ../pkg/security
	snapshot => ../snapshot
)
