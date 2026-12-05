# Builds AntroSetup.exe on a Windows machine (the release workflow runs this).
#   build-installer.ps1 -Exe dist\antro.exe -Version v0.3.0 -Out installer
# Needs Inno Setup 6 (ISCC.exe).
param(
  [Parameter(Mandatory)][string]$Exe,
  [Parameter(Mandatory)][string]$Version,
  [string]$Out = "installer"
)
$ErrorActionPreference = "Stop"
New-Item -ItemType Directory -Force -Path $Out | Out-Null
$Out = (Resolve-Path $Out).Path
$Exe = (Resolve-Path $Exe).Path
$iscc = (Get-Command ISCC.exe -ErrorAction SilentlyContinue).Source
if (-not $iscc) { $iscc = "${env:ProgramFiles(x86)}\Inno Setup 6\ISCC.exe" }
$here = Split-Path -Parent $MyInvocation.MyCommand.Path
& $iscc "/DAppVersion=$($Version.TrimStart('v'))" "/DExe=$Exe" "/DOutDir=$Out" (Join-Path $here "antro.iss")
if ($LASTEXITCODE -ne 0) { throw "Inno Setup failed" }
$setup = Join-Path $Out "AntroSetup.exe"
"$((Get-FileHash -Algorithm SHA256 $setup).Hash.ToLower())  AntroSetup.exe" | Set-Content -NoNewline -Encoding ascii "$setup.sha256"
Write-Host ("Built {0} ({1:N1} MB)" -f $setup, ((Get-Item $setup).Length / 1MB))
