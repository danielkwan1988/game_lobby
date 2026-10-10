param(
    [string]$Version = '',
    [string]$ImageName = 'upside-down-lobby',
    [string]$ExportTar = '',
    [switch]$SkipInstall
)

$ErrorActionPreference = 'Stop'
Set-StrictMode -Version Latest
$root = (Resolve-Path -LiteralPath (Join-Path $PSScriptRoot '..')).Path
$npm = if ([Environment]::OSVersion.Platform -eq [PlatformID]::Win32NT) { 'npm.cmd' } else { 'npm' }
foreach ($tool in @('docker', 'go', $npm)) { if (-not (Get-Command $tool -ErrorAction SilentlyContinue)) { throw "Missing command: $tool" } }
function Invoke-Checked([string]$Program, [string[]]$Arguments) {
    & $Program @Arguments
    if ($LASTEXITCODE -ne 0) { throw "$Program failed ($LASTEXITCODE): $Arguments" }
}
if ($ExportTar) { $ExportTar = $ExecutionContext.SessionState.Path.GetUnresolvedProviderPathFromPSPath($ExportTar) }
$os = & docker info --format '{{.OSType}}'
if ($LASTEXITCODE -ne 0 -or "$os".Trim() -ne 'linux') { throw 'Start Docker Desktop and select Linux containers.' }
Push-Location -LiteralPath $root
try {
    if (-not $Version) { $Version = (Get-Content -LiteralPath 'VERSION' -Raw).Trim() }
    if (-not $SkipInstall) { Invoke-Checked $npm @('ci', '--prefix', 'web', '--no-audit', '--no-fund') }
    Invoke-Checked $npm @('run', 'typecheck', '--prefix', 'web')
    Invoke-Checked $npm @('run', 'build', '--prefix', 'web')
    New-Item -ItemType Directory -Force -Path 'release' | Out-Null
    $oldGOOS = $env:GOOS; $oldGOARCH = $env:GOARCH; $oldCGO = $env:CGO_ENABLED
    try {
        $env:GOOS = 'linux'; $env:GOARCH = 'amd64'; $env:CGO_ENABLED = '0'
        Invoke-Checked 'go' @('build', '-trimpath', '-ldflags', "-s -w -X main.version=$Version", '-o', 'release/lobby-server-linux-amd64', './cmd/server')
    } finally { $env:GOOS = $oldGOOS; $env:GOARCH = $oldGOARCH; $env:CGO_ENABLED = $oldCGO }
    $image = "${ImageName}:$Version"
    Invoke-Checked 'docker' @('build', '--platform', 'linux/amd64', '-t', $image, '.')
    if ($ExportTar) {
        New-Item -ItemType Directory -Force -Path (Split-Path -Parent $ExportTar) | Out-Null
        Invoke-Checked 'docker' @('save', '-o', $ExportTar, $image)
        Write-Host "Exported image: $ExportTar"
    }
    Write-Host "Image ready: $image"
} finally { Pop-Location }
