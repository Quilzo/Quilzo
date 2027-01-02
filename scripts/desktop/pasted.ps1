# SPDX-FileCopyrightText: 2026 Rashik Adhikari
# SPDX-License-Identifier: Apache-2.0
#
# Pastes the line that quilzo.io shows, on a machine that is thrown away
# after, and looks at what is there then.
#
#   scripts\desktop\pasted.ps1 -Want v0.5.0 [-From http://127.0.0.1:8000]
param([Parameter(Mandatory)][string]$Want, [string]$From = 'https://github.com/Quilzo/Quilzo/releases/latest/download')
$ErrorActionPreference = 'Stop'
function Check([bool]$ok, [string]$what) { if (-not $ok) { throw "not so: $what" }; Write-Host "ok: $what" }
$env:QUILZO_FROM = $From
$dir = Join-Path $env:LOCALAPPDATA 'Programs\Quilzo'
$exe = Join-Path $dir 'Quilzo.exe'

$env:QUILZO_INSTALL = 'only'
Invoke-RestMethod "$From/install.ps1" | Invoke-Expression
Check (Test-Path $exe) 'the line puts it under the account'
Check (Test-Path (Join-Path $dir 'quilzo-studio.exe')) 'with the studio beside it'
$word = Join-Path $dir 'bin\quilzo.exe'
Check ((Get-Command quilzo).Source -eq $word) 'this window finds it under the word quilzo'
Check (@(([Environment]::GetEnvironmentVariable('Path', 'User') -split ';') -eq (Split-Path $word)).Count -eq 1) 'and the next one does, once'
Check ("$(quilzo version)" -like "*$Want*") 'which is the one that was put there'
$says = (Get-Item $exe).VersionInfo
Check ($says.ProductName -eq 'Quilzo' -and $says.ProductVersion -like "*$($Want.TrimStart('v'))*") "it is $($says.ProductName) $($says.ProductVersion)"
Check (-not (Get-Item $exe -Stream 'Zone.Identifier' -ErrorAction SilentlyContinue)) 'Windows has no mark on it to warn about'
$link = Join-Path ([Environment]::GetFolderPath('Programs')) 'Quilzo.lnk'
Check ((New-Object -ComObject WScript.Shell).CreateShortcut($link).TargetPath -eq $exe) 'it is in the Start menu'
$listed = Get-ItemProperty 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Uninstall\Quilzo'
Check ($listed.DisplayVersion -eq $Want.TrimStart('v')) "Windows lists it, version $($listed.DisplayVersion)"
$left = @(Get-ChildItem ([IO.Path]::GetTempPath()) -Filter 'quilzo-*' | Where-Object Name -Match '^quilzo-[0-9a-f]{32}$') # other trials have folders there as well
Check (-not $left) "nothing is left where it was unpacked $left"

# Pasted once more it opens, and stays the one that is there.
$env:QUILZO_INSTALL = ''
Invoke-RestMethod "$From/install.ps1" | Invoke-Expression
$open = $null
foreach ($i in 1..60) {
    $open = Get-Process Quilzo -ErrorAction SilentlyContinue | Where-Object { $_.Path -eq $exe -and $_.MainWindowTitle -eq 'Quilzo' }
    if ($open) { break }
    Start-Sleep -Milliseconds 500
}
Check ([bool]$open) 'and it opens its window'
Invoke-RestMethod "$From/install.ps1" | Invoke-Expression
Check (Test-Path $exe) 'and the line works while it is open'
Get-Process Quilzo, quilzo-studio -ErrorAction SilentlyContinue | Where-Object { $_.Path -like "$dir\*" } | Stop-Process -Force
