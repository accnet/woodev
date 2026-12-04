#requires -RunAsAdministrator
<#
.SYNOPSIS
  WooDev Windows hosts file helper for optional .test domains (WSL2).
  Only modifies the block bounded by "# woodev begin" and "# woodev end".
.EXAMPLE
  powershell -ExecutionPolicy Bypass -File .\windows-hosts-helper.ps1 -Domains @("shop.test","blog.test")
#>
param(
    [Parameter(Mandatory=$true)]
    [string[]]$Domains,
    [string]$IP = "127.0.0.1"
)

$ErrorActionPreference = "Stop"
$hostsPath = "$env:SystemRoot\System32\drivers\etc\hosts"
$beginMarker = "# woodev begin"
$endMarker = "# woodev end"

$content = Get-Content -Path $hostsPath -Raw -Encoding UTF8
$pattern = "(?ms)\r?\n?$([regex]::Escape($beginMarker)).*?$([regex]::Escape($endMarker))\r?\n?"
$cleaned = [regex]::Replace($content, $pattern, "").TrimEnd()

$lines = @($beginMarker)
foreach ($d in ($Domains | Sort-Object -Unique)) {
    if ($d -notmatch '^[a-z0-9][a-z0-9.-]{1,250}$') {
        throw "Invalid domain: $d"
    }
    $lines += "$IP`t$d"
}
$lines += $endMarker

$newContent = $cleaned + "`r`n`r`n" + ($lines -join "`r`n") + "`r`n"
$backupPath = "$hostsPath.woodev.bak"
Copy-Item -Path $hostsPath -Destination $backupPath -Force
Set-Content -Path $hostsPath -Value $newContent -Encoding UTF8 -NoNewline
Write-Host "[OK] Updated WooDev block in $hostsPath (backup: $backupPath)"
