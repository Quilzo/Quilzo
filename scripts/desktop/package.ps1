# SPDX-FileCopyrightText: 2026 Rashik Adhikari
# SPDX-License-Identifier: Apache-2.0
#
# The Microsoft Store's package on a Windows PC, from its first day to its
# last: made with made-up names, installed, opened, used, taken away, and
# looked at by Microsoft's own check. It stops at the first thing that is not
# as it should be.
#
# For a machine that is thrown away after. It trusts a certificate made here,
# uses the Downloads folder, and takes away what another Quilzo left there.
#
#   powershell -File scripts/desktop/package.ps1 -Bin bin -Version v0.5.0
#
# Bin holds the two zips that `make windows` left. Pictures is a folder for
# pictures of the screen.
param([Parameter(Mandatory)][string]$Bin, [Parameter(Mandatory)][string]$Version, [string]$Pictures)
$ErrorActionPreference = 'Stop'
$number = $Version.TrimStart('v')
Add-Type -AssemblyName UIAutomationClient, UIAutomationTypes, System.Windows.Forms, System.Drawing
Add-Type -ReferencedAssemblies System.Drawing @'
using System; using System.Drawing; using System.Runtime.InteropServices; using System.Text;
[ComImport, Guid("bcc18b79-ba16-442f-80c4-8a59c30c463b"), InterfaceType(ComInterfaceType.InterfaceIsIUnknown)]
public interface IPictures { void GetImage(Size size, int how, out IntPtr bitmap); }
[ComImport, Guid("886d8eeb-8cf2-4446-8d02-cdba1dbdcf99"), InterfaceType(ComInterfaceType.InterfaceIsIUnknown)]
public interface IKept { void Count(out uint n); void At(uint i, out Key key); void Get(ref Key key, out Held held); }
public struct Key { public Guid Set; public uint Id; }
public struct Held { public ushort Kind, A, B, C; public IntPtr Text, Other; }
public static class Entry {
  [DllImport("shell32.dll", PreserveSig = false)]
  static extern void SHGetPropertyStoreForWindow(IntPtr window, [MarshalAs(UnmanagedType.LPStruct)] Guid iid, out IKept kept);
  // Of is the entry of the Start menu that a window's place in the taskbar
  // belongs to.
  public static string Of(IntPtr window) {
    IKept kept; Held held;
    SHGetPropertyStoreForWindow(window, typeof(IKept).GUID, out kept);
    var key = new Key { Set = new Guid("9f4c2855-9f79-4b39-a8d0-e1d42de1d5f3"), Id = 5 };
    kept.Get(ref key, out held);
    return held.Kind == 31 ? Marshal.PtrToStringUni(held.Text) : "";
  }
  [DllImport("shell32.dll", CharSet = CharSet.Unicode, PreserveSig = false)]
  static extern void SHCreateItemFromParsingName(string name, IntPtr none, [MarshalAs(UnmanagedType.LPStruct)] Guid iid, out IPictures item);
  // Icon is what Windows draws for an entry of the Start menu, without a plate.
  public static Bitmap Icon(string id, int size) {
    IPictures p; IntPtr b;
    SHCreateItemFromParsingName("shell:AppsFolder\\" + id, IntPtr.Zero, typeof(IPictures).GUID, out p);
    p.GetImage(new Size(size, size), 4, out b);
    return Image.FromHbitmap(b);
  }
}
public static class Belongs {
  [DllImport("user32.dll", CharSet = CharSet.Unicode)] static extern IntPtr SendMessageTimeout(IntPtr to, uint what, IntPtr w, string l, uint how, uint wait, out IntPtr said);
  // Told tells every window that a colour of Windows changed.
  public static void Told() { IntPtr said; SendMessageTimeout((IntPtr)0xffff, 0x001A, IntPtr.Zero, "ImmersiveColorSet", 2, 2000, out said); }
  [DllImport("kernel32.dll")] static extern IntPtr OpenProcess(uint rights, bool inherit, int pid);
  [DllImport("kernel32.dll")] static extern bool CloseHandle(IntPtr h);
  [DllImport("kernel32.dll", CharSet = CharSet.Unicode)] static extern int GetPackageFullName(IntPtr h, ref uint n, StringBuilder name);
  public static string To(int pid) {
    var h = OpenProcess(0x1000, false, pid);
    if (h == IntPtr.Zero) return "";
    uint n = 1024; var name = new StringBuilder(1024);
    int r = GetPackageFullName(h, ref n, name);
    CloseHandle(h);
    return r == 0 ? name.ToString() : "";
  }
}
'@

function Check([bool]$ok, [string]$what) { if (-not $ok) { throw "not so: $what" }; Write-Host "ok: $what" }
# What it is given to try sees the names in here before those of the script,
# so they are names nothing else has.
function Await([string]$awaited, [int]$seconds, [scriptblock]$try) {
    $awaitedUntil = (Get-Date).AddSeconds($seconds)
    while ($true) {
        $awaitedWhy = ''
        $awaitedIs = try { & $try } catch { $awaitedWhy = " ($_)" }
        if ($awaitedIs) { Write-Host "ok: $awaited"; return $awaitedIs }
        if ((Get-Date) -gt $awaitedUntil) { throw "not within $seconds seconds: $awaited$awaitedWhy" }
        Start-Sleep -Milliseconds 300
    }
}
function Picture([string]$name) {
    if (-not $Pictures) { return }
    try {
        New-Item -ItemType Directory -Force $Pictures | Out-Null
        $all = [Windows.Forms.Screen]::PrimaryScreen.Bounds
        $image = New-Object Drawing.Bitmap $all.Width, $all.Height
        [Drawing.Graphics]::FromImage($image).CopyFromScreen(0, 0, 0, 0, $image.Size)
        $image.Save((Join-Path (Resolve-Path $Pictures).Path "package-$name.png"))
    } catch { Write-Host "no picture of ${name}: $_" }
}

# Somebody at the screen, by the names a screen reader hears.
$UI = [Windows.Automation.AutomationElement]
function Runs { @(Get-Process Quilzo -ErrorAction SilentlyContinue | Where-Object { $_.Path -like "$($got.InstallLocation)\*" }) }
function Shown([string]$title) {
    foreach ($p in Runs) {
        $of = New-Object Windows.Automation.PropertyCondition($UI::ProcessIdProperty, $p.Id)
        foreach ($w in $UI::RootElement.FindAll('Children', $of)) {
            if ($w.Current.ClassName -like 'Quilzo*' -and $w.Current.Name -like $title) { return $w }
        }
    }
}
function Reads($window, [string]$words) {
    $null = Await "it reads '$words'" 40 {
        $window.FindAll('Descendants', [Windows.Automation.Condition]::TrueCondition) | Where-Object { $_.Current.Name -like "*$words*" } | Select-Object -First 1
    }
}
function Press($window, [string]$name) {
    $null = Await "somebody presses '$name'" 40 {
        foreach ($e in $window.FindAll('Descendants', [Windows.Automation.Condition]::TrueCondition)) {
            if ($e.Current.Name -notlike $name) { continue }
            $how = $null
            if ($e.TryGetCurrentPattern([Windows.Automation.InvokePattern]::Pattern, [ref]$how)) { $how.Invoke(); return $true }
            if ($e.TryGetCurrentPattern([Windows.Automation.TogglePattern]::Pattern, [ref]$how)) { $how.Toggle(); return $true }
        }
    }
}
function Fill($window, [string]$name, [string]$text) {
    $null = Await "somebody writes '$text'" 40 {
        foreach ($e in $window.FindAll('Descendants', [Windows.Automation.Condition]::TrueCondition)) {
            $how = $null
            if ($e.Current.Name -like $name -and $e.TryGetCurrentPattern([Windows.Automation.ValuePattern]::Pattern, [ref]$how)) { $how.SetValue($text); return $true }
        }
    }
}
function Shut {
    foreach ($i in 1..5) {
        $w = Shown '*'
        if (-not $w) { break }
        $w.GetCurrentPattern([Windows.Automation.WindowPattern]::Pattern).Close()
        Start-Sleep 1
    }
    $null = Await 'with its last window everything of it ends' 40 { -not (Runs) -and -not (Get-Process quilzo-studio -ErrorAction SilentlyContinue) }
}

$downloads = (New-Object -ComObject Shell.Application).NameSpace('shell:Downloads').Self.Path
function Bill([string]$name) { # as one that came three months ago
    $at = Join-Path $downloads "$name.txt"
    "Invoice for $name" | Set-Content $at
    $f = Get-Item $at
    $f.CreationTime = $f.LastWriteTime = (Get-Date).AddDays(-90)
}
function Sign([string]$file) {
    $null = & $signer sign /fd SHA256 /sha1 $cert.Thumbprint $file
    Check ($LASTEXITCODE -eq 0) 'it is signed, for this machine alone'
}
function Sorted([string]$name) { Get-ChildItem $downloads -Recurse -File -Filter "$name.txt" | Where-Object { $_.DirectoryName -ne $downloads } }
$evening = 'Quilzo, each evening'
function Planned { Get-ScheduledTask -TaskPath '\' -TaskName $evening -ErrorAction SilentlyContinue }
function Ends { [datetime](Planned).Triggers[0].EndBoundary }
function EndAt([datetime]$when) { # and a beginning the day before, as an end comes after it
    $paper = Export-ScheduledTask -TaskPath '\' -TaskName $evening
    foreach ($at in @('StartBoundary', $when.AddDays(-1)), @('EndBoundary', $when)) {
        $paper = $paper -replace "<$($at[0])>[^<]*<", "<$($at[0])>$($at[1].ToString('yyyy-MM-ddTHH:mm:ss'))<"
    }
    $null = Register-ScheduledTask -TaskPath '\' -TaskName $evening -Xml $paper -Force
}

# Gone says whether Windows took away all that is the package's: its own
# folder and what it kept there, its place in the Start menu, the name its
# evening is started by, and its links.
function Gone {
    Check (-not (Get-AppxPackage $env:STORE_NAME)) 'Windows takes it away'
    Check (-not (Get-Process quilzo* -ErrorAction SilentlyContinue)) 'nothing of it runs'
    Check (-not (Test-Path (Split-Path (Split-Path (Split-Path $private))))) 'what it kept for itself is gone: its talks, what it needs to put files back, the connection to Cloudflare'
    Check (-not (Test-Path $alias) -and -not (Get-StartApps | Where-Object Name -eq 'Quilzo')) 'its place in the Start menu and the name it is started by are gone'
    # Windows 10 keeps the word a link begins with, which then starts nothing.
    $still = @($kept, $other, 'HKCU:\Software\Classes\quilzo\shell', 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Uninstall\Quilzo' | Where-Object { Test-Path $_ })
    Check ($still.Count -eq 0) "nothing is where another Quilzo would be, nor in the registry: $($still -join ', ')"
}

try {
    $keys = 'STORE_NAME', 'STORE_PUBLISHER', 'STORE_PUBLISHER_NAME'
    foreach ($k in $keys) { [Environment]::SetEnvironmentVariable($k, $null) }
    $said = cmd /c 'go run ./scripts/desktop names 2>&1' | Out-String
    Check ($LASTEXITCODE -ne 0 -and -not ($keys | Where-Object { $said -notlike "*$_ is not set*" })) "without the names from Partner Center it says so:`n$said"

    $env:STORE_NAME = '12345Somebody.Quilzo'; $env:STORE_PUBLISHER = 'CN=0A1B2C3D-0000-4000-8000-000000000000'; $env:STORE_PUBLISHER_NAME = 'Some Body'
    $work = Join-Path ([IO.Path]::GetTempPath()) 'quilzo-package'
    Remove-Item -Recurse -Force $work -ErrorAction SilentlyContinue
    & (Join-Path $PSScriptRoot 'store.ps1') -Zips $Bin -Version $Version -Out $work
    $bundle = Join-Path $work "Quilzo-$number.msixbundle"
    Check (Test-Path $bundle) "there is one file to hand in, of $([int]((Get-Item $bundle).Length / 1MB)) MB"

    # Windows finds every picture under the name the manifest has for it, and
    # which screen or taskbar it is for.
    foreach ($arch in 'amd64', 'arm64') {
        $index = [xml](Get-Content -Raw (Join-Path $work "$arch.pri.xml"))
        $found = @{}
        foreach ($c in $index.SelectNodes('//*[local-name()="NamedResource"]/*[local-name()="Candidate"]')) {
            $name = $c.ParentNode.uri -replace '^ms-resource://[^/]*/Files/', ''
            $for = @($c.SelectNodes('.//*[local-name()="Qualifier"]') | ForEach-Object { "$($_.name)=$($_.value)" } | Sort-Object) -join ' '
            $found["$name $for"] = $c.SelectSingleNode('*[local-name()="Value"]').InnerText
        }
        $wanted = foreach ($logo in 'StoreLogo', 'Square150x150Logo', 'Square44x44Logo') {
            foreach ($scale in 100, 125, 150, 200) { "Assets/$logo.png Scale=$scale|Assets\$logo.scale-$scale.png" }
        }
        $wanted += foreach ($size in 16, 20, 24, 30, 32, 36, 40, 48, 60, 64, 72, 80, 96, 256) { # the taskbar's are 24, 30, 36 and 48
            "Assets/Square44x44Logo.png TargetSize=$size|Assets\Square44x44Logo.targetsize-$size.png"
            foreach ($form in 'UNPLATED', 'LIGHTUNPLATED') {
                "Assets/Square44x44Logo.png AlternateForm=$form TargetSize=$size|Assets\Square44x44Logo.targetsize-${size}_altform-$($form.ToLower()).png"
            }
        }
        foreach ($one in $wanted) {
            $name, $file = $one -split '\|'
            if ($found[$name] -ne $file) { throw "not so: for $name the $arch package has '$($found[$name])', and not $file" }
        }
        Write-Host "ok: the $arch package has an index of its pictures, $($wanted.Count) of them, for screens of 100 to 200 percent and for a light and a dark taskbar"
    }

    # The Store signs it with its own certificate; here one is made.
    $signer = Get-ChildItem 'C:\Program Files (x86)\Windows Kits\10\bin\*\x64\signtool.exe' | Sort-Object { [version]$_.Directory.Parent.Name } | Select-Object -Last 1 -ExpandProperty FullName
    $cert = New-SelfSignedCertificate -Type Custom -Subject $env:STORE_PUBLISHER -KeyUsage DigitalSignature -CertStoreLocation 'Cert:\CurrentUser\My' `
        -TextExtension @('2.5.29.37={text}1.3.6.1.5.5.7.3.3', '2.5.29.19={text}')
    $null = Export-Certificate -Cert $cert -FilePath (Join-Path $work 'test.cer')
    $null = Import-Certificate -FilePath (Join-Path $work 'test.cer') -CertStoreLocation 'Cert:\LocalMachine\TrustedPeople'
    Sign $bundle

    # As on a PC that never had Quilzo.
    $kept = Join-Path $env:LOCALAPPDATA 'Quilzo'          # its own folder, as it calls it
    $made = Join-Path $env:USERPROFILE 'Quilzo'           # what the person makes
    $other = Join-Path $env:LOCALAPPDATA 'Programs\Quilzo' # where the zip's puts itself
    Get-Process Quilzo, quilzo-studio -ErrorAction SilentlyContinue | Stop-Process -Force
    Start-Sleep 1
    Remove-Item -Recurse -Force $kept, $made, $other, 'HKCU:\Software\Classes\quilzo', 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Uninstall\Quilzo', `
        (Join-Path ([Environment]::GetFolderPath('Programs')) 'Quilzo.lnk') -ErrorAction SilentlyContinue
    Get-ChildItem $downloads -Recurse -File -Filter 'Invoice ?.txt' | Remove-Item # of a trial before this one
    Check (-not (Test-Path $kept) -and -not (Test-Path $made) -and -not (Test-Path $other) -and -not (Planned)) 'nothing of another Quilzo is here'

    Add-AppxPackage $bundle
    $got = Get-AppxPackage $env:STORE_NAME
    $n = $number.Split('.')
    Check ("$($got.Version)" -eq "$([int]$n[0] + 1).$($n[1]).$($n[2]).0") "Windows installs it, as $($got.PackageFullName)"
    $cpu = if ((Get-CimInstance Win32_OperatingSystem).OSArchitecture -like 'ARM*') { 'Arm64' } else { 'X64' }
    Check ("$($got.Architecture)" -eq $cpu) "the one for this processor: $($got.Architecture)"
    foreach ($exe in 'Quilzo.exe', 'quilzo-studio.exe') {
        $says = (Get-Item (Join-Path $got.InstallLocation $exe)).VersionInfo.ProductVersion
        Check ($says.TrimStart('v') -eq $number) "$exe still says it is $says"
    }
    $entries = @(Get-StartApps | Where-Object AppID -like "$($got.PackageFamilyName)!*")
    Check ($entries.Count -eq 1 -and $entries[0].Name -eq 'Quilzo') 'the Start menu has Quilzo, once'
    foreach ($size in 24, 32, 48) {
        $icon = [Entry]::Icon($entries[0].AppID, $size)
        $edge = $icon.GetPixel($size - 1, 0); $on = $icon.GetPixel([int]($size * 0.147), [int]($size * 0.45))
        $has = "at $size, its edge is $($edge.Name) and the mark $($on.Name)"
        if ($Pictures) { $null = New-Item -ItemType Directory -Force $Pictures; $icon.Save((Join-Path (Resolve-Path $Pictures).Path "package-icon-$size.png")) }
        # Windows 10 puts every picture of its Start menu on a plate.
        Check (($edge.ToArgb() -band 0xffffff) -eq 0 -or [Environment]::OSVersion.Version.Build -lt 22000) "Windows draws its icon with nothing behind it: $has"
        Check ($on.B -gt 150 -and $on.R -lt 100) 'and it is the mark'
    }
    $private = Join-Path $env:LOCALAPPDATA "Packages\$($got.PackageFamilyName)\LocalCache\Local\Quilzo"
    $alias = Join-Path $env:LOCALAPPDATA "Microsoft\WindowsApps\$($got.PackageFamilyName)\Quilzo.exe"

    Write-Host '--- somebody who looks, says no to everything and takes it away'
    Bill 'Invoice 0'
    Start-Process "shell:AppsFolder\$($entries[0].AppID)"
    $w = Await 'its window is open' 40 { Shown 'Quilzo' }
    Press $w 'Show me'
    Reads $w 'Nothing has moved yet'
    Press $w 'Not now'
    Press $w 'Downloads*'
    Press $w 'Take Quilzo off'
    Await "Windows' own list opens, where a program is taken off" 40 { Get-Process SystemSettings -ErrorAction SilentlyContinue } | Stop-Process -Force -ErrorAction SilentlyContinue
    Shut
    Check ((Test-Path (Join-Path $downloads 'Invoice 0.txt')) -and -not (Sorted 'Invoice 0')) 'no file moved'
    Check (-not (Planned) -and -not (Test-Path $made)) "Windows has nothing in its planner, and there is no $made"
    Remove-AppxPackage $got.PackageFullName
    Gone
    Check (-not (Planned) -and -not (Test-Path $made)) 'so nothing at all is left of it'
    Remove-Item (Join-Path $downloads 'Invoice 0.txt')
    Add-AppxPackage $bundle

    Write-Host '--- a link, as a notice has it'
    Start-Process 'quilzo:did'
    $w = Await 'it opens at what Quilzo did' 40 { Shown 'What I did*' }
    Reads $w 'when I put files away'
    Picture 'link'
    Shut

    Write-Host '--- from the Start menu'
    Start-Process "shell:AppsFolder\$($entries[0].AppID)"
    $w = Await 'its window is open' 40 { Shown 'Quilzo' }
    Check ([Belongs]::To($w.Current.ProcessId) -eq $got.PackageFullName) 'it runs as the package'
    Start-Process $alias
    Start-Sleep 3
    Check ((Runs).Count -eq 1) 'opened again, it is still one'
    Reads $w 'Make a web app'
    if ($Pictures) { # with a dark taskbar, and then with a light one
        foreach ($light in 0, 1) {
            Set-ItemProperty 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Themes\Personalize' SystemUsesLightTheme $light -Type DWord
            [Belongs]::Told()
            Start-Sleep 3
            Picture $(if ($light) { 'home' } else { 'home-dark' })
        }
    }

    Write-Host '--- the studio'
    Press $w 'Make a web app*'
    $studio = Await 'the studio runs' 60 { Get-Process quilzo-studio -ErrorAction SilentlyContinue }
    Check ($studio.Path -eq (Join-Path $got.InstallLocation 'quilzo-studio.exe')) 'from the package'
    Check ([Belongs]::To($studio.Id) -eq $got.PackageFullName) 'and as the package, so the two see the same folders'
    $web = Await 'its page is in a window' 60 { Shown '* ? Quilzo' }
    foreach ($one in $w, $web) {
        $of = [Entry]::Of($one.Current.NativeWindowHandle)
        Check ($of -eq $entries[0].AppID) "in the taskbar '$($one.Current.Name)' is the Quilzo of the Start menu: $of"
    }
    Reads $web 'What would you like to make?'
    $ports = @(Get-NetTCPConnection -OwningProcess $studio.Id -State Listen)
    # localhost is two addresses, 127.0.0.1 and ::1, and it takes both.
    Check (@($ports.LocalPort | Sort-Object -Unique).Count -eq 2 -and -not ($ports | Where-Object { $_.LocalAddress -notin '127.0.0.1', '::1' })) "it answers this PC alone, at $(($ports.LocalPort | Sort-Object -Unique) -join ' and ')"
    Check (-not (Get-NetTCPConnection -OwningProcess (Runs).Id -State Listen -ErrorAction SilentlyContinue)) 'and the window answers nobody'
    Fill $web 'Say it in your own words*' 'a bakery'
    Press $web 'Start'
    Reads $web 'What is it called?'
    Fill $web 'The name people will see*' 'Nima bakes'
    Press $web 'Make it'
    Reads $web 'Look at it and change it'
    Picture 'studio'
    Check (Test-Path (Join-Path $made '.quilzo\refs')) "the web app is in $made, where the zip's Quilzo has it too"
    Check (Test-Path $private) "what Quilzo keeps for itself is in the package's own folder"

    Write-Host '--- the evening'
    Bill 'Invoice 1'
    Start-Process $alias evening -Wait
    Start-Sleep 2
    Check (-not (Sorted 'Invoice 1')) 'as long as it has to ask, nothing moves by itself'
    Press $w 'Downloads*'
    $null = Await 'the page of the sorter is there' 20 { Shown 'Downloads ? Quilzo' }
    Reads $w 'my list for putting files back and the connection to Cloudflare are deleted with it'
    Press $w 'Ask me before files are moved'
    Reads $w 'It puts files away at once'
    Press $w 'Each evening at 7'
    $null = Await 'Windows has the evening in its planner' 20 { Planned }
    Reads $w 'and each evening at 7'
    Picture 'evening'
    $does = (Planned).Actions[0]
    Check ($does.Execute -eq $alias -and $does.Arguments -eq 'evening') "it starts $($does.Execute) $($does.Arguments)"
    $days = ((Ends) - (Get-Date)).TotalDays
    Check ($days -gt 59 -and $days -le 61 -and (Planned).Settings.DeleteExpiredTaskAfter -eq 'PT0S') "it ends by itself in $([int]$days) days"
    Start-ScheduledTask -TaskPath '\' -TaskName $evening
    $null = Await 'while Quilzo is open, it does the evening' 60 { Sorted 'Invoice 1' }
    Shut

    Bill 'Invoice 2'
    EndAt (Get-Date).AddDays(5)
    Start-ScheduledTask -TaskPath '\' -TaskName $evening
    $null = Await 'while it is closed, Windows starts it for the evening' 60 { Sorted 'Invoice 2' }
    $null = Await 'and it ends' 60 { (Planned).State -ne 'Running' }
    $how = Get-ScheduledTaskInfo -TaskPath '\' -TaskName $evening
    Check ($how.LastTaskResult -eq 0) 'Windows says it went well'
    Check (((Ends) - (Get-Date)).TotalDays -gt 59) "the run moved the end on, to $((Ends).ToString('d MMMM yyyy'))"

    Write-Host '--- links that somebody else made'
    # Any page on the web can have one, and the evening's word moves files.
    Bill 'Invoice 3'
    foreach ($link in 'quilzo:evening', 'quilzo:" evening "', 'quilzo:" "evening', 'quilzo:uninstall', "quilzo:did$('a' * 1900)") {
        Start-Process $link
        $w = Await "'$($link.Substring(0, [Math]::Min(24, $link.Length)))' opens its window" 40 { Shown 'Quilzo' }
        Shut
    }
    foreach ($i in 1..40) { Start-Process 'quilzo:did' }
    Start-Sleep 3
    $w = Await 'and after many at once' 60 { if ((Runs).Count -eq 1) { Shown 'What I did*' } }
    Press $w 'Downloads*'
    $null = Await 'it is one, and answers' 20 { Shown 'Downloads ? Quilzo' }
    Shut
    Check ((Test-Path (Join-Path $downloads 'Invoice 3.txt')) -and -not (Sorted 'Invoice 3')) 'no link moves a file'

    Write-Host '--- a newer version, as the Store brings it'
    $newer = "$($n[0]).$($n[1]).$([int]$n[2] + 1)"
    & (Join-Path $PSScriptRoot 'store.ps1') -Zips $Bin -Version "v$newer" -Out (Join-Path $work 'newer')
    Sign (Join-Path $work "newer\Quilzo-$newer.msixbundle")
    Add-AppxPackage (Join-Path $work "newer\Quilzo-$newer.msixbundle")
    $before, $got = $got, (Get-AppxPackage $env:STORE_NAME)
    Check ([version]$got.Version -gt [version]$before.Version -and $got.InstallLocation -ne $before.InstallLocation) "it takes the place of the other, as $($got.PackageFullName)"
    Start-ScheduledTask -TaskPath '\' -TaskName $evening
    $null = Await 'the evening and the settings of the one before go on' 60 { Sorted 'Invoice 3' }
    $null = Await 'and it ends' 60 { (Planned).State -ne 'Running' }

    Write-Host '--- it is taken away, while it is open'
    Start-Process "shell:AppsFolder\$($entries[0].AppID)"
    $w = Await 'its window is open' 40 { Shown 'Quilzo' }
    Press $w 'Open my web app'
    $null = Await 'and the studio runs' 60 { Get-Process quilzo-studio -ErrorAction SilentlyContinue }
    $web = Await 'in its window' 60 { Shown '* ? Quilzo' }
    Reads $web 'Look at it and change it'
    Remove-AppxPackage $got.PackageFullName
    Gone
    Check ((Test-Path (Join-Path $made '.quilzo\refs')) -and [bool](Sorted 'Invoice 2')) "what the person has stays: the web app in $made, and the files where they were put"
    Check ([bool](Planned)) "Windows' planner still has the evening"
    Start-ScheduledTask -TaskPath '\' -TaskName $evening
    Start-Sleep 3
    Check ((Get-ScheduledTaskInfo -TaskPath '\' -TaskName $evening).LastTaskResult -eq 2147942402) 'which finds nothing to start, and shows nothing'
    Picture 'gone'
    EndAt (Get-Date).AddSeconds(20)
    $null = Await 'and Windows deletes it when its end is past' 600 { -not (Planned) }

    # Microsoft's own check of what is handed in. It wants a processor of the
    # usual kind.
    $check = 'C:\Program Files (x86)\Windows Kits\10\App Certification Kit\appcert.exe'
    if (Test-Path $check) {
        Write-Host "--- Microsoft's App Certification Kit"
        $report = Join-Path $work 'report.xml'
        $null = & $check reset
        & $check test -appxpackagepath $bundle -reportoutputpath $report | Select-Object -Last 1
        $r = [xml](Get-Content -Raw $report)
        $bad = 0
        foreach ($t in $r.SelectNodes('//TEST')) {
            $is = $t.SelectSingleNode('RESULT').InnerText.Trim()
            Write-Host "  $is $($t.NAME)"
            if ($is -ne 'PASS') {
                $bad++
                foreach ($m in $t.SelectNodes('.//MESSAGE')) { Write-Host "    $($m.TEXT)" }
            }
        }
        # It says PASS of the whole even where a test that it calls optional is not.
        $of = $r.SelectNodes('//TEST').Count
        Check ($r.REPORT.OVERALL_RESULT -eq 'PASS' -and $bad -eq 0 -and $of -gt 20) "Microsoft's check says $($r.REPORT.OVERALL_RESULT), and $($of - $bad) of its $of tests do"
        if ($Pictures) { Copy-Item $report $Pictures }
    } else { Write-Host "Microsoft's App Certification Kit is not on this machine" }
} catch {
    Picture 'wrong'
    Write-Host "windows on the screen: $(($UI::RootElement.FindAll('Children', [Windows.Automation.Condition]::TrueCondition) | ForEach-Object { $_.Current.Name }) -join ' | ')"
    throw
}
