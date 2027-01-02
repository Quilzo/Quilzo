# SPDX-FileCopyrightText: 2026 Rashik Adhikari
# SPDX-License-Identifier: Apache-2.0
#
# What Windows makes of a release: its scanner, the name and icon it shows
# for each file, the line people paste, and the Microsoft Store's package,
# each put on this machine, opened and taken away again. For a machine that
# is thrown away after: it trusts a certificate made here.
#
#   powershell -File scripts/desktop/windows.ps1 -Bin bin -Version v0.5.0
#
# Bin is what `make windows` left: the zip, and the folder windows-ARCH.
param([Parameter(Mandatory)][string]$Bin, [Parameter(Mandatory)][string]$Version)
$ErrorActionPreference = 'Stop'
$Bin = (Resolve-Path $Bin).Path
$arch = if ((Get-CimInstance Win32_OperatingSystem).OSArchitecture -like 'ARM*') { 'arm64' } else { 'amd64' }
$in = Join-Path $Bin "windows-$arch"
function Check([bool]$ok, [string]$what) { if (-not $ok) { throw "not so: $what" }; Write-Host "ok: $what" }

Add-Type -AssemblyName System.Drawing
$called = @{ 'Quilzo.exe' = 'Quilzo'; 'quilzo-studio.exe' = 'Quilzo studio' }
foreach ($name in 'Quilzo.exe', 'quilzo-studio.exe') {
    $exe = Join-Path $in $name
    $says = (Get-Item $exe).VersionInfo
    Check ($says.ProductName -eq 'Quilzo' -and $says.CompanyName -like '*Quilzo contributors') "$name says it is $($says.ProductName), by $($says.CompanyName)"
    Check ($says.OriginalFilename -ceq $name -and $says.InternalName -ceq [IO.Path]::GetFileNameWithoutExtension($name) -and $says.FileDescription -ceq $called[$name]) "and which of the two: $($says.FileDescription)"
    Check ("$($says.FileMajorPart).$($says.FileMinorPart).$($says.FileBuildPart)" -eq $Version.TrimStart('v')) "and which version: $($says.FileVersion)"
    $drawn = [System.Drawing.Icon]::ExtractAssociatedIcon($exe).ToBitmap()
    $blue = 0
    foreach ($x in 0..($drawn.Width - 1)) { foreach ($y in 0..($drawn.Height - 1)) {
        $p = $drawn.GetPixel($x, $y)
        if ($p.A -gt 200 -and $p.R -lt 60 -and $p.B -gt 170) { $blue++ }
    } }
    Check ($blue -gt 100) "it has Quilzo's icon ($blue blue points of $($drawn.Width * $drawn.Height))"
}

# Windows' own scanner, with the newest it knows. It is off on some machines,
# and then says so.
$scanner = Get-ChildItem "$env:ProgramData\Microsoft\Windows Defender\Platform\*\MpCmdRun.exe", "$env:ProgramFiles\Windows Defender\MpCmdRun.exe" -ErrorAction SilentlyContinue | Select-Object -First 1
if ($scanner) {
    & $scanner.FullName -SignatureUpdate | Select-Object -Last 2
    foreach ($f in $in, (Join-Path $Bin "quilzo-windows-$arch.zip")) {
        foreach ($i in 1..3) {
            $said = & $scanner.FullName -Scan -ScanType 3 -File $f -DisableRemediation | Out-String
            $code = $LASTEXITCODE
            # It ends with 2 as well when it could not look, and says so.
            $not = $code -eq 2 -and $said -match 'Failed with hr' -and $said -notmatch 'threat'
            if (-not $not) { break }
            Start-Service WinDefend -ErrorAction SilentlyContinue
            Start-Sleep 10
        }
        Write-Host $said.Trim()
        if ($code -eq 2 -and -not $not) { throw "Windows' scanner found something in $f" }
        Write-Host $(if ($code -eq 0) { "ok: Windows' scanner finds nothing in $(Split-Path -Leaf $f)" } else { "Windows' scanner did not look at $(Split-Path -Leaf $f): $code" })
    }
} else { Write-Host "Windows' scanner is not on this machine" }

# The line people paste, from files served here.
Copy-Item (Join-Path $PSScriptRoot '..\install.ps1') $Bin
$sums = foreach ($f in Get-ChildItem $Bin -File -Filter 'quilzo-windows-*.zip') { "$((Get-FileHash $f.FullName).Hash.ToLower())  $($f.Name)" }
[IO.File]::WriteAllText((Join-Path $Bin 'SHA256SUMS'), (($sums -join "`n") + "`n"))
$serve = Start-Process python -ArgumentList '-m', 'http.server', '18099', '--bind', '127.0.0.1', '--directory', "`"$Bin`"" -PassThru -WindowStyle Hidden
try {
    foreach ($i in 1..40) { try { Invoke-WebRequest -UseBasicParsing http://127.0.0.1:18099/SHA256SUMS | Out-Null; break } catch { Start-Sleep -Milliseconds 250 } }
    & (Join-Path $PSScriptRoot 'pasted.ps1') -Want $Version -From http://127.0.0.1:18099
    # A file that was changed on the way is not kept.
    [IO.File]::WriteAllText((Join-Path $Bin 'SHA256SUMS'), ("0" * 64 + "  quilzo-windows-$arch.zip`n"))
    $refused = $false
    $env:QUILZO_INSTALL = 'only'
    try { Invoke-RestMethod http://127.0.0.1:18099/install.ps1 | Invoke-Expression } catch { $refused = "$_" -like '*not the file that was released*' }
    Check $refused 'a file that is not the one released is refused'
    [IO.File]::WriteAllText((Join-Path $Bin 'SHA256SUMS'), (($sums -join "`n") + "`n"))
} finally { Stop-Process $serve }

& (Join-Path $PSScriptRoot 'package.ps1') -Bin $Bin -Version $Version
Write-Host 'Windows knows it, installs it and opens it'
