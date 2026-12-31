# SPDX-FileCopyrightText: 2026 Rashik Adhikari
# SPDX-License-Identifier: Apache-2.0
#
# Makes the one file that is handed to the Microsoft Store out of a release's
# two zips: a bundle with a package for each kind of processor, of which
# Windows takes the one it can use. It is not signed. The Store does that.
#
#   powershell -File scripts/desktop/store.ps1 -Zips got -Version v0.5.0 -Out out
#
# STORE_NAME, STORE_PUBLISHER and STORE_PUBLISHER_NAME are what Partner Center
# gives; it says so where one is missing. It needs Go and the Windows SDK, and
# leaves in Out the bundle, a folder for each package, and what is in each
# package's index of pictures, as text.
param([Parameter(Mandatory)][string]$Zips, [Parameter(Mandatory)][string]$Version, [Parameter(Mandatory)][string]$Out)
$ErrorActionPreference = 'Stop'

go run ./scripts/desktop names
if ($LASTEXITCODE) { throw 'so no package was made' }

$kit = Get-ChildItem 'C:\Program Files (x86)\Windows Kits\10\bin\*\x64\makeappx.exe' -ErrorAction SilentlyContinue |
    Sort-Object { [version]$_.Directory.Parent.Name } | Select-Object -Last 1 -ExpandProperty DirectoryName
if (-not $kit) { throw 'the Windows SDK is not on this machine' }
function Tool([string]$name) {
    $said = & (Join-Path $kit $name) $args 2>&1 | Out-String
    if ($LASTEXITCODE) { throw "$name $args ended with ${LASTEXITCODE}:`n$said" }
}

New-Item -ItemType Directory -Force $Out | Out-Null
$Out = (Resolve-Path $Out).Path
$packed = Join-Path $Out 'packed'
New-Item -ItemType Directory $packed | Out-Null
foreach ($arch in 'amd64', 'arm64') {
    $is = Join-Path $Out "is-$arch"
    $in = Join-Path $Out $arch
    Expand-Archive (Join-Path $Zips "quilzo-windows-$arch.zip") $is
    $as = go run ./scripts/desktop store $Version $arch $is $in
    if ($LASTEXITCODE) { throw "the files for $arch were not laid out" }
    # The index of the pictures, by which Windows finds the one for the screen
    # and for the taskbar.
    $index = Join-Path $in 'resources.pri'
    Tool makepri.exe new /pr $in /cf (Join-Path $PSScriptRoot 'priconfig.xml') /mn (Join-Path $in 'AppxManifest.xml') /of $index /o
    Tool makepri.exe dump /if $index /of (Join-Path $Out "$arch.pri.xml") /dt detailed /o
    Tool makeappx.exe pack /o /d $in /p (Join-Path $packed "quilzo-$arch.msix")
}
$bundle = Join-Path $Out "Quilzo-$($Version.TrimStart('v')).msixbundle"
Tool makeappx.exe bundle /o /bv $as /d $packed /p $bundle
Write-Host "$bundle is Quilzo $($Version.TrimStart('v')) for both kinds of processor, and $as to the Store"
