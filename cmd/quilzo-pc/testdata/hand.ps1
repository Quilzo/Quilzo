# SPDX-FileCopyrightText: 2026 Rashik Adhikari
# SPDX-License-Identifier: Apache-2.0
#
# Somebody at a window, by the names a screen reader hears: presses what is
# called so, or writes into it, or says what the window reads.
param([long]$Window, [string]$Name, [string]$Text, [switch]$Read)
$ErrorActionPreference = 'Stop'
[Console]::OutputEncoding = [Text.Encoding]::UTF8
Add-Type -AssemblyName UIAutomationClient, UIAutomationTypes
$A = [Windows.Automation.AutomationElement]
$end = (Get-Date).AddSeconds(25)
$w = $A::FromHandle([IntPtr]$Window)
if ($Read) {
  $all = $w.FindAll('Descendants', [Windows.Automation.Condition]::TrueCondition)
  ($all | ForEach-Object { try { $_.Current.Name } catch {} } | Where-Object { $_ } | Select-Object -Unique) -join "`n"
  exit 0
}
$can = if ($Text) { $A::IsValuePatternAvailableProperty } else { $A::IsInvokePatternAvailableProperty }
$what = New-Object Windows.Automation.AndCondition(
  (New-Object Windows.Automation.PropertyCondition($A::NameProperty, $Name)),
  (New-Object Windows.Automation.PropertyCondition($can, $true)))
while ($true) {
  try {
    $e = $w.FindFirst('Descendants', $what)
    if ($e) {
      if ($Text) { $e.GetCurrentPattern([Windows.Automation.ValuePattern]::Pattern).SetValue($Text) }
      else { $e.GetCurrentPattern([Windows.Automation.InvokePattern]::Pattern).Invoke() }
      exit 0
    }
  } catch { if ((Get-Date) -gt $end) { throw } }
  if ((Get-Date) -gt $end) { Write-Output "nothing here is called '$Name'"; exit 1 }
  Start-Sleep -Milliseconds 100
}
