# SPDX-FileCopyrightText: 2026 Rashik Adhikari
# SPDX-License-Identifier: Apache-2.0
#
# What Windows makes of the program: the name and icon it shows for the
# file, scripts/install.ps1 and the Microsoft Store's package, each put on
# this machine, opened and taken away again. For a machine that is thrown
# away after: it trusts a certificate made here.
#
#   powershell -File scripts/desktop/windows.ps1 QUILZO.EXE
param([Parameter(Mandatory)][string]$Exe)
$ErrorActionPreference = 'Stop'
$Exe = (Resolve-Path $Exe).Path
function Check([bool]$ok, [string]$what) { if (-not $ok) { throw "not so: $what" }; Write-Host "ok: $what" }
function Answers([int]$port) {
    foreach ($i in 1..60) {
        try { $r = Invoke-WebRequest -UseBasicParsing "http://localhost:$port/" } catch { $r = $_.Exception.Response }
        if ($r) { return $true }
        Start-Sleep -Milliseconds 500
    }
    return $false
}

$says = (Get-Item $Exe).VersionInfo
Check ($says.ProductName -eq 'Quilzo' -and $says.CompanyName -like '*Quilzo contributors') "the file says it is $($says.ProductName), by $($says.CompanyName)"
Check ($says.FileMajorPart + $says.FileMinorPart + $says.FileBuildPart -gt 0) "and which version: $($says.FileVersion)"
Add-Type -AssemblyName System.Drawing
$drawn = [System.Drawing.Icon]::ExtractAssociatedIcon($Exe).ToBitmap()
$blue = 0
foreach ($x in 0..($drawn.Width - 1)) { foreach ($y in 0..($drawn.Height - 1)) {
    $p = $drawn.GetPixel($x, $y)
    if ($p.A -gt 200 -and $p.R -lt 60 -and $p.B -gt 170) { $blue++ }
} }
Check ($blue -gt 100) "it has Quilzo's icon ($blue blue points of $($drawn.Width * $drawn.Height))"

# The installer, as somebody pastes it.
$there = Join-Path $env:LOCALAPPDATA 'Programs\Quilzo\quilzo.exe'
$link = Join-Path ([Environment]::GetFolderPath('Programs')) 'Quilzo.lnk'
$user = [Microsoft.Win32.Registry]::CurrentUser.OpenSubKey('Environment')
function Kept { [string]$user.GetValue('Path', '', 'DoNotExpandEnvironmentNames') }
$path = Kept
$script = Get-Content -Raw (Join-Path $PSScriptRoot '..\install.ps1')
$env:QUILZO_INSTALL = 'only'
Invoke-Expression $script
Check (Test-Path $there) 'the installer puts it under the account'
Check (-not (Get-Item $there -Stream 'Zone.Identifier' -ErrorAction SilentlyContinue)) 'Windows has no mark on it to warn about'
Check ((New-Object -ComObject WScript.Shell).CreateShortcut($link).TargetPath -eq $there) 'it is in the Start menu'
Check ([Environment]::GetEnvironmentVariable('Path', 'User') -like '*Programs\Quilzo*') 'a terminal finds it'
$home1 = Join-Path $env:RUNNER_TEMP 'first'
New-Item -ItemType Directory -Force $home1 | Out-Null
$open = Start-Process $there -ArgumentList 'start', '--open=false', '--addr', '127.0.0.1:18090', '--site-addr', '127.0.0.1:18091' -WorkingDirectory $home1 -PassThru
Check (Answers 18090) 'it opens'
Invoke-Expression $script
Check (Test-Path $there) 'a newer one goes in while the old one is open'
Stop-Process $open
$open.WaitForExit()
$env:QUILZO_INSTALL = 'remove'
Invoke-Expression $script
Check (-not (Test-Path $link) -and -not (Test-Path (Split-Path $there))) 'and it is gone when asked'
Check ((Kept) -ceq $path) "with the PATH as it was: $path, and now $(Kept)"

# The Store's package. The Store signs it with its own certificate; here one
# is made for the test.
$env:STORE_NAME = 'Quilzo.Test'; $env:STORE_PUBLISHER = 'CN=Quilzo test'; $env:STORE_PUBLISHER_NAME = 'Quilzo test'
$work = Join-Path $env:RUNNER_TEMP 'store'
go run ./scripts/desktop store v0.4.1 amd64 $Exe (Join-Path $work 'in')
Check ($LASTEXITCODE -eq 0) "the package's files are laid out"
$kit = Get-ChildItem 'C:\Program Files (x86)\Windows Kits\10\bin\*\x64\makeappx.exe' | Sort-Object { [version]$_.Directory.Parent.Name } | Select-Object -Last 1
$msix = Join-Path $work 'quilzo.msix'
& $kit.FullName pack /o /d (Join-Path $work 'in') /p $msix | Select-Object -Last 3
Check ($LASTEXITCODE -eq 0) 'makeappx takes the manifest and its pictures'
$cert = New-SelfSignedCertificate -Type Custom -Subject $env:STORE_PUBLISHER -KeyUsage DigitalSignature -CertStoreLocation 'Cert:\CurrentUser\My' `
    -TextExtension @('2.5.29.37={text}1.3.6.1.5.5.7.3.3', '2.5.29.19={text}')
Export-Certificate -Cert $cert -FilePath (Join-Path $work 'test.cer') | Out-Null
Import-Certificate -FilePath (Join-Path $work 'test.cer') -CertStoreLocation 'Cert:\LocalMachine\TrustedPeople' | Out-Null
& (Join-Path $kit.DirectoryName 'signtool.exe') sign /fd SHA256 /sha1 $cert.Thumbprint $msix
Check ($LASTEXITCODE -eq 0) 'it is signed'
Add-AppxPackage $msix
$in = Get-AppxPackage Quilzo.Test
Check ("$($in.Version)" -eq '1.4.1.0') "it installs, as $($in.PackageFullName)"
$alias = Join-Path $env:LOCALAPPDATA 'Microsoft\WindowsApps\quilzo.exe'
Check ("$(& $alias version)" -like 'quilzo *') 'a terminal finds the one from the Store'
$home2 = Join-Path $env:RUNNER_TEMP 'second'
New-Item -ItemType Directory -Force $home2 | Out-Null
$open = Start-Process $alias -ArgumentList 'start', '--open=false', '--addr', '127.0.0.1:18092', '--site-addr', '127.0.0.1:18093' -WorkingDirectory $home2 -PassThru
Check (Answers 18092) 'it opens'
Get-Process quilzo | Stop-Process
Start-Sleep 1
Remove-AppxPackage $in.PackageFullName
Check (-not (Get-AppxPackage Quilzo.Test)) 'and it is taken away'
Write-Host 'Windows knows it, installs it and opens it'
