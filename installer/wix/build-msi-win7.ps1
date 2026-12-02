<#
Builds the optional Windows 7 installers ON WINDOWS, with no Docker or Wine:
the same files as `make msi-win7` / `make msi-win7-x86` on Linux
(installer/wix/build_msi_linux.sh), for GitHub's Windows runners, where Wine
cannot start inside a docker build, and for a Windows build machine.

  .\build-msi-win7.ps1 [-Arch amd64|386] [-OutDir dist] [-WixDir C:\Dev\tools\wix314]

Output in -OutDir (default dist\ at the top of the repo):
  <Brand>-<version>-windows7-x64.msi (or -x86) for Salvanza, NimbusBackup and
  EtitechBackup, and salvanza-cli-<version>-windows7-x64.zip (or -x86).

The app, the service and the command line are built with go-legacy-win7, a
community build of the same Go release with the Windows 7 support Go dropped
in 1.21 put back. Its download is pinned and its SHA-256 checked; bump
GoWin7Version here together with GO_WIN7_VERSION in build_msi_linux.sh. The
version and the MSI ProductVersion are worked out as build_msi_linux.sh does
(a tag's version, or dev-<sha>; x.y.z.<number of commits> for a dev build), so
both scripts give the same file names. Needs Git, Node.js (npm) and WiX 3
(candle.exe and light.exe in -WixDir or on PATH); Go comes with the script.
#>
param(
    [ValidateSet('amd64', '386')]
    [string]$Arch = 'amd64',
    [string]$OutDir = '',
    [string]$WixDir = 'C:\Dev\tools\wix314'
)
$ErrorActionPreference = 'Stop'
$here = $PSScriptRoot
$root = (Resolve-Path (Join-Path $here '..\..')).Path
if (-not $OutDir) { $OutDir = Join-Path $root 'dist' }
New-Item -ItemType Directory -Force $OutDir | Out-Null
$OutDir = (Resolve-Path $OutDir).Path
$msiArch = if ($Arch -eq '386') { 'x86' } else { 'x64' }

# go-legacy-win7 for Windows x86-64 (it builds for both 386 and amd64), from
# https://github.com/thongtech/go-legacy-win7/releases, SHA-256 as published.
$GoWin7Version = '1.25.14-1'
$GoWin7Sha256 = '63d06d14dd496406bc2f3275053faeafd535e84b807b4f420cab3eab548ea73b'
# The Wails CLI, pinned as in build-and-release.yml's build-gui job.
$WailsVersion = 'v2.12.0'
$GoVersionInfoVersion = 'v1.4.0'

function Invoke-Checked([string]$what, [scriptblock]$cmd) {
    & $cmd
    if ($LASTEXITCODE) { throw "$what failed (exit $LASTEXITCODE)" }
}

# ---- Version, as build_msi_linux.sh: a tag on this commit, else dev-<sha> ----
$tag = $null
# No tag on HEAD makes git print an error: not one here (Windows PowerShell
# would stop on it with 'Stop').
$ErrorActionPreference = 'Continue'
try { $tag = (git -C $root describe --exact-match --tags HEAD 2>$null) } catch { $tag = $null }
$ErrorActionPreference = 'Stop'
if ($tag -and $LASTEXITCODE -eq 0) { $Version = "$tag".Trim() -replace '^v', '' }
else { $Version = 'dev-' + (git -C $root rev-parse --short=8 HEAD).Trim() }
$base = (Get-Content (Join-Path $root 'gui\wails.json') -Raw | ConvertFrom-Json).info.productVersion
if ($Version -match '^\d+(\.\d+){2,3}$') { $ProductVersion = $Version }
elseif ($Version -match '^(\d+\.\d+\.\d+)[-+]') { $ProductVersion = $Matches[1] }
else {
    $p = @(($base -split '[-+]')[0] -split '\.' | ForEach-Object { [math]::Min([int]($_ -replace '\D', '0'), 65534) })
    $count = [int](git -C $root rev-list --count HEAD) % 65534
    $ProductVersion = '{0}.{1}.{2}.{3}' -f $p[0], $p[1], $p[2], $count
}
"==> Windows 7 build ($Arch): $Version (MSI ProductVersion $ProductVersion)"

# ---- The Windows 7 toolchain, checked, first on PATH ----
$tools = Join-Path ([IO.Path]::GetTempPath()) "go-legacy-win7-$GoWin7Version"
$zip = "$tools.zip"
if (-not (Test-Path (Join-Path $tools 'go\bin\go.exe'))) {
    [Net.ServicePointManager]::SecurityProtocol = [Net.SecurityProtocolType]::Tls12
    $url = "https://github.com/thongtech/go-legacy-win7/releases/download/v$GoWin7Version/go-legacy-win7-$GoWin7Version.windows_amd64.zip"
    (New-Object Net.WebClient).DownloadFile($url, $zip)
    $sum = (Get-FileHash $zip -Algorithm SHA256).Hash.ToLowerInvariant()
    if ($sum -ne $GoWin7Sha256) { throw "go-legacy-win7 checksum mismatch ($sum)" }
    if (Test-Path $tools) { Remove-Item -Recurse -Force $tools }
    Expand-Archive $zip $tools
    Remove-Item $zip
}
$gobin = Split-Path (Get-ChildItem $tools -Recurse -Filter go.exe | Where-Object { $_.Directory.Name -eq 'bin' } | Select-Object -First 1).FullName
$env:PATH = "$gobin;$env:PATH"
$env:GOTOOLCHAIN = 'local'
Remove-Item Env:\GOROOT -ErrorAction SilentlyContinue
"==> $(go version) from $gobin"
# Tools built by this Go go to a folder of their own, so a wails or
# goversioninfo built by another Go is never picked up.
$env:GOBIN = Join-Path $tools 'gobin'
$env:PATH = "$env:GOBIN;$env:PATH"
Invoke-Checked 'installing wails' { go install "github.com/wailsapp/wails/v2/cmd/wails@$WailsVersion" }
Invoke-Checked 'installing goversioninfo' { go install "github.com/josephspurrier/goversioninfo/cmd/goversioninfo@$GoVersionInfoVersion" }

# ---- The app, the service and the command line ----
$bin = Join-Path $root 'gui\build\bin'
Push-Location (Join-Path $root 'gui\frontend')
try { Invoke-Checked 'npm install' { npm install --no-audit --no-fund } } finally { Pop-Location }
Push-Location (Join-Path $root 'gui')
try {
    $env:GOWORK = 'off'
    Invoke-Checked 'wails build' { wails build -clean -platform "windows/$Arch" -ldflags "-X main.appVersion=$Version" }
    # The service's own version resource, as the build-gui job makes it.
    Remove-Item *.syso -ErrorAction SilentlyContinue
    $p = $ProductVersion -split '\.'
    $vi = @{
        FixedFileInfo  = @{ FileVersion = @{ Major = [int]$p[0]; Minor = [int]$p[1]; Patch = [int]$p[2]; Build = 0 }; ProductVersion = @{ Major = [int]$p[0]; Minor = [int]$p[1]; Patch = [int]$p[2]; Build = 0 } }
        StringFileInfo = @{ CompanyName = 'Salvanza'; FileDescription = 'Salvanza for Proxmox Backup Server Service'; FileVersion = $Version; InternalName = 'salvanza-svc'; OriginalFilename = 'salvanza-svc.exe'; ProductName = 'Salvanza for Proxmox Backup Server'; ProductVersion = $Version }
        VarFileInfo    = @{ Translation = @{ LangID = '0409'; CharsetID = '04B0' } }
    }
    $vi | ConvertTo-Json -Depth 5 | Out-File -Encoding ascii versioninfo.json
    $gviArgs = @('-o', 'servicewinres.syso', 'versioninfo.json')
    if ($Arch -eq 'amd64') { $gviArgs = @('-64') + $gviArgs }
    Invoke-Checked 'goversioninfo' { goversioninfo @gviArgs }
    $env:GOOS = 'windows'; $env:GOARCH = $Arch; $env:CGO_ENABLED = '0'
    Invoke-Checked 'service build' { go build -tags service -trimpath -buildmode=pie -buildvcs=false -ldflags "-s -w -X main.appVersion=$Version" -o build\bin\salvanza-svc.exe . }
    Remove-Item servicewinres.syso, versioninfo.json -ErrorAction SilentlyContinue
    Push-Location (Join-Path $root 'cli')
    try { Invoke-Checked 'command line build' { go build -trimpath -buildvcs=false -ldflags "-s -w -X main.version=$Version" -o (Join-Path $bin 'salvanza-cli.exe') . } } finally { Pop-Location }
} finally {
    Remove-Item Env:\GOOS, Env:\GOARCH, Env:\CGO_ENABLED, Env:\GOWORK -ErrorAction SilentlyContinue
    Pop-Location
}
foreach ($exe in 'salvanza-gui.exe', 'salvanza-svc.exe', 'salvanza-cli.exe') {
    if (-not (Test-Path (Join-Path $bin $exe))) { throw "gui\build\bin\$exe was not built" }
}

# ---- One MSI per brand, with WiX ----
$candle = Join-Path $WixDir 'candle.exe'
$light = Join-Path $WixDir 'light.exe'
if (-not (Test-Path $candle)) { $candle = (Get-Command candle.exe).Source; $light = (Get-Command light.exe).Source }
$brands = [ordered]@{ 'Salvanza' = 'salvanza'; 'NimbusBackup' = 'nimbusbackup'; 'EtitechBackup' = 'etitechbackup' }
$obj = Join-Path ([IO.Path]::GetTempPath()) "win7-msi-$Arch"
New-Item -ItemType Directory -Force $obj | Out-Null
Push-Location $here
try {
    foreach ($brand in $brands.Keys) {
        $b = $brands[$brand]
        $wxs = if ($brand -eq 'Salvanza') { 'Product.wxs' } else { "$brand.wxs" }
        if ($b -ne 'salvanza') {
            Copy-Item (Join-Path $bin 'salvanza-gui.exe') (Join-Path $bin "$b-gui.exe") -Force
            Copy-Item (Join-Path $bin 'salvanza-svc.exe') (Join-Path $bin "$b-svc.exe") -Force
        }
        $msi = Join-Path $OutDir "$brand-$Version-windows7-$msiArch.msi"
        Invoke-Checked "candle ($brand)" { & $candle -nologo "-dProductVersion=$ProductVersion" "-dArch=$msiArch" -ext WixUIExtension -ext WixUtilExtension -out (Join-Path $obj "$brand.wixobj") $wxs }
        Invoke-Checked "light ($brand)" { & $light -nologo -ext WixUIExtension -ext WixUtilExtension -sval -out $msi (Join-Path $obj "$brand.wixobj") }
        Remove-Item ([IO.Path]::ChangeExtension($msi, '.wixpdb')) -ErrorAction SilentlyContinue
        "    built $msi"
    }
} finally {
    Pop-Location
    Remove-Item -Recurse -Force $obj -ErrorAction SilentlyContinue
}

# ---- The command line on its own ----
$cliZip = Join-Path $OutDir "salvanza-cli-$Version-windows7-$msiArch.zip"
Remove-Item $cliZip -ErrorAction SilentlyContinue
Compress-Archive -Path (Join-Path $bin 'salvanza-cli.exe') -DestinationPath $cliZip
"    built $cliZip"
Get-ChildItem $OutDir -Filter "*-windows7-$msiArch.*" | ForEach-Object { '{0}  {1}' -f $_.Name, $_.Length }
