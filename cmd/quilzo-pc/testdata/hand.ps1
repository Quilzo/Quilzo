# SPDX-FileCopyrightText: 2026 Rashik Adhikari
# SPDX-License-Identifier: Apache-2.0
#
# Somebody at a window, by the names a screen reader hears: presses what is
# called so, or writes into it, or says what the window reads. A name can end
# in a star for whatever follows. -Button leaves out links, for a menu often
# has one of the same name. -Tick is for a box to tick, which is not pressed.
param([long]$Window, [string]$Name, [string]$Text, [switch]$Read, [switch]$Button, [switch]$Tick)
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
$can = if ($Text) { $A::IsValuePatternAvailableProperty } elseif ($Tick) { $A::IsTogglePatternAvailableProperty } else { $A::IsInvokePatternAvailableProperty }
$able = New-Object Windows.Automation.PropertyCondition($can, $true)
if ($Button) {
  $able = New-Object Windows.Automation.AndCondition($able, (New-Object Windows.Automation.PropertyCondition(
    $A::ControlTypeProperty, [Windows.Automation.ControlType]::Button)))
}
while ($true) {
  try {
    $e = $w.FindAll('Descendants', $able) | Where-Object { $_.Current.Name -like $Name } | Select-Object -First 1
    if ($e) {
      if ($Text) { $e.GetCurrentPattern([Windows.Automation.ValuePattern]::Pattern).SetValue($Text) }
      elseif ($Tick) { $e.GetCurrentPattern([Windows.Automation.TogglePattern]::Pattern).Toggle() }
      else { $e.GetCurrentPattern([Windows.Automation.InvokePattern]::Pattern).Invoke() }
      exit 0
    }
  } catch { if ((Get-Date) -gt $end) { throw } }
  if ((Get-Date) -gt $end) { Write-Output "nothing here is called '$Name'"; exit 1 }
  Start-Sleep -Milliseconds 100
}
