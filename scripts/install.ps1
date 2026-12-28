# SPDX-FileCopyrightText: 2026 Rashik Adhikari
# SPDX-License-Identifier: Apache-2.0
#
# Gets Quilzo for Windows, checks it, puts it in the Start menu and opens it:
#
#   irm https://quilzo.io/install.ps1 | iex
#
# It is put under your own account and asks for no administrator. Run it
# again for a newer version. To take it away, run it with this set first:
#
#   $env:QUILZO_INSTALL = 'remove'
#
# What you made is in the Quilzo folder of your account and is left alone.
# With $env:QUILZO_INSTALL = 'only' it is put there and not opened.

& {
    $ErrorActionPreference = 'Stop'
    $ProgressPreference = 'SilentlyContinue' # drawing it is slower than the download
    $dir = Join-Path $env:LOCALAPPDATA 'Programs\Quilzo'
    $exe = Join-Path $dir 'quilzo.exe'
    $link = Join-Path ([Environment]::GetFolderPath('Programs')) 'Quilzo.lnk'

    # Your own PATH and no more: read as it is kept, so that a %NAME% in it stays one.
    function Set-OnPath([bool]$on) {
        $key = [Microsoft.Win32.Registry]::CurrentUser.OpenSubKey('Environment', $true)
        $kept = [string]$key.GetValue('Path', '', 'DoNotExpandEnvironmentNames')
        # The rest stays to the letter, with the ; it ends in when it has one.
        $list = @($kept -split ';')
        if (-not $on) { $next = @($list | Where-Object { $_ -ne $dir }) -join ';' }
        elseif ($list -contains $dir) { $next = $kept }
        elseif (-not $kept) { $next = $dir }
        elseif ($kept.EndsWith(';')) { $next = "$kept$dir;" }
        else { $next = "$kept;$dir" }
        if ($next -ne $kept) {
            $key.SetValue('Path', $next, 'ExpandString')
            # Said to Windows, so the next terminal knows it.
            [Environment]::SetEnvironmentVariable('QUILZO_INSTALLING', '1', 'User')
            [Environment]::SetEnvironmentVariable('QUILZO_INSTALLING', $null, 'User')
        }
        $key.Close()
    }

    if ($env:QUILZO_INSTALL -eq 'remove') {
        # One that was closed just now takes a moment to go.
        foreach ($i in 1..20) {
            $open = @(Get-Process 'quilzo*' -ErrorAction SilentlyContinue | Where-Object { $_.Path -like "$dir\*" })
            if (-not $open) { break }
            Start-Sleep -Milliseconds 500
        }
        if ($open) { throw 'Quilzo is open. Close its window, and run this again.' }
        if (Test-Path $link) { Remove-Item $link }
        foreach ($f in 'quilzo.exe', 'quilzo.old.exe', 'quilzo.new.exe') {
            $f = Join-Path $dir $f
            if (Test-Path $f) { Remove-Item $f }
        }
        if ((Test-Path $dir) -and -not (Get-ChildItem $dir -Force)) { Remove-Item $dir }
        Set-OnPath $false
        Write-Host 'Quilzo is gone. What you made is still in the Quilzo folder of your account.'
        return
    }

    $cpu = $env:PROCESSOR_ARCHITEW6432
    if (-not $cpu) { $cpu = $env:PROCESSOR_ARCHITECTURE }
    $arch = switch ($cpu) { 'AMD64' { 'amd64' } 'ARM64' { 'arm64' } default { throw "Quilzo needs a 64-bit Windows, and this one is $cpu." } }
    $name = "quilzo-windows-$arch.exe"
    $from = 'https://github.com/Quilzo/Quilzo/releases/latest/download'

    [Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12
    New-Item -ItemType Directory -Force $dir | Out-Null
    $new = Join-Path $dir 'quilzo.new.exe'
    Write-Host 'Getting Quilzo (43 MB)...'
    Invoke-WebRequest -UseBasicParsing "$from/$name" -OutFile $new
    $sums = (Invoke-WebRequest -UseBasicParsing "$from/SHA256SUMS").Content
    if ($sums -is [byte[]]) { $sums = [Text.Encoding]::ASCII.GetString($sums) }
    $want = ''
    foreach ($line in $sums -split "`n") {
        $part = $line.Trim() -split '\s+'
        if ($part.Count -eq 2 -and $part[1] -eq $name) { $want = $part[0] }
    }
    $got = (Get-FileHash -Algorithm SHA256 $new).Hash
    if (-not $want -or $got -ne $want) {
        Remove-Item $new
        throw 'What came is not the file that was released, so it was not kept. Run this again.'
    }

    # A program that is open can be renamed and not replaced.
    $old = Join-Path $dir 'quilzo.old.exe'
    if (Test-Path $old) { Remove-Item $old -ErrorAction SilentlyContinue }
    if (Test-Path $exe) { Move-Item -Force $exe $old }
    Move-Item $new $exe
    if (Test-Path $old) { Remove-Item $old -ErrorAction SilentlyContinue }

    $shortcut = (New-Object -ComObject WScript.Shell).CreateShortcut($link)
    $shortcut.TargetPath = $exe
    $shortcut.WorkingDirectory = $env:USERPROFILE
    $shortcut.Description = 'Make a website or a web app by talking to one assistant'
    $shortcut.Save()
    Set-OnPath $true

    Write-Host 'Quilzo is in your Start menu.'
    if ($env:QUILZO_INSTALL -ne 'only') { Start-Process $link }
}
