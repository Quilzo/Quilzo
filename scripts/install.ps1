# SPDX-FileCopyrightText: 2026 Rashik Adhikari
# SPDX-License-Identifier: Apache-2.0
#
# Gets Quilzo for Windows, checks it, puts it in the Start menu and opens it:
#
#   irm https://quilzo.io/install.ps1 | iex
#
# It is put there for you alone and asks for no administrator. Run it again
# for a newer version, also while Quilzo is open. To take Quilzo away, open
# Settings, Apps, Installed apps. What you made stays.
#
# Two things can be set first. $env:QUILZO_INSTALL = 'only' puts it there and
# does not open it. $env:QUILZO_FROM is another place the files come from,
# for a trial of files that are not released yet.

& {
    $ErrorActionPreference = 'Stop'
    $ProgressPreference = 'SilentlyContinue' # drawing it is slower than the download
    if ($env:OS -ne 'Windows_NT') { throw 'Quilzo is a program for Windows 10 and 11.' }
    $cpu = $env:PROCESSOR_ARCHITEW6432
    if (-not $cpu) { $cpu = $env:PROCESSOR_ARCHITECTURE }
    # Started by a program for the other kind of processor, a window for
    # commands says that it has that kind.
    if ((Get-CimInstance Win32_OperatingSystem -ErrorAction SilentlyContinue).OSArchitecture -like 'ARM*') { $cpu = 'ARM64' }
    $arch = switch ($cpu) { 'AMD64' { 'amd64' } 'ARM64' { 'arm64' } default { throw "Quilzo needs a 64-bit Windows, and this one is $cpu." } }
    $name = "quilzo-windows-$arch.zip"
    $from = $env:QUILZO_FROM
    if (-not $from) { $from = 'https://github.com/Quilzo/Quilzo/releases/latest/download' }

    [Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12
    $work = Join-Path ([IO.Path]::GetTempPath()) ('quilzo-' + [Guid]::NewGuid().ToString('N'))
    New-Item -ItemType Directory $work | Out-Null
    try {
        $zip = Join-Path $work $name
        Write-Host 'Getting Quilzo...'
        Invoke-WebRequest -UseBasicParsing "$from/$name" -OutFile $zip
        $sums = (Invoke-WebRequest -UseBasicParsing "$from/SHA256SUMS").Content
        if ($sums -is [byte[]]) { $sums = [Text.Encoding]::ASCII.GetString($sums) }
        $want = ''
        foreach ($line in $sums -split "`n") {
            $part = $line.Trim() -split '\s+'
            if ($part.Count -eq 2 -and $part[1] -eq $name) { $want = $part[0] }
        }
        if (-not $want -or (Get-FileHash -Algorithm SHA256 $zip).Hash -ne $want) {
            throw 'What came is not the file that was released, so it was not kept. Run this again.'
        }
        Expand-Archive $zip (Join-Path $work 'in')

        # Quilzo puts itself in its place: it knows what is open, and what
        # has to be there.
        $said = Join-Path $work 'said.txt'
        $put = Start-Process (Join-Path $work 'in\Quilzo.exe') -ArgumentList 'install' -PassThru -RedirectStandardError $said
        $null = $put.Handle # or the older PowerShell forgets how it ended
        $put.WaitForExit()
        if ($put.ExitCode -ne 0) {
            throw "Quilzo could not be put in its place. $(Get-Content -Raw $said)"
        }
    } finally {
        # The scanner of the computer may hold a file for a moment.
        foreach ($i in 1..10) {
            Remove-Item -Recurse -Force $work -ErrorAction SilentlyContinue
            if (-not (Test-Path $work)) { break }
            Start-Sleep -Milliseconds 300
        }
    }
    # A window for commands that is opened from now on knows the word quilzo,
    # and this one learns it here.
    $bin = Join-Path $env:LOCALAPPDATA 'Programs\Quilzo\bin'
    if (($env:Path -split ';') -notcontains $bin) { $env:Path = $env:Path.TrimEnd(';') + ";$bin" }
    Write-Host 'Quilzo is in your Start menu. For commands, type: quilzo help'
    if ($env:QUILZO_INSTALL -ne 'only') {
        Start-Process (Join-Path $env:LOCALAPPDATA 'Programs\Quilzo\Quilzo.exe')
    }
}
