param(
    [string]$ProjectsRoot = [IO.Path]::GetFullPath((Join-Path $PSScriptRoot '..\..')),
    [string]$OutputDirectory = '',
    [string]$Version = '',
    [switch]$IncludeDesktop,
    [switch]$SkipInstall
)

$ErrorActionPreference = 'Stop'
Set-StrictMode -Version Latest
$ProjectsRoot = (Resolve-Path -LiteralPath $ProjectsRoot).Path
$lobby = (Resolve-Path -LiteralPath (Join-Path $PSScriptRoot '..')).Path
if (-not $OutputDirectory) { $OutputDirectory = Join-Path $ProjectsRoot 'windows-release' }
$OutputDirectory = [IO.Path]::GetFullPath($OutputDirectory)
if (-not $Version) { $Version = (Get-Content -LiteralPath (Join-Path $lobby 'VERSION') -Raw).Trim() }
if (-not (Get-Command go -ErrorAction SilentlyContinue)) { throw 'Go 1.27+ is required.' }
if (-not (Get-Command npm.cmd -ErrorAction SilentlyContinue)) { throw 'Node.js 22.12+ and npm are required.' }
$python = if (Get-Command py -ErrorAction SilentlyContinue) { 'py' } else { 'python' }
$pythonPrefix = if ($python -eq 'py') { @('-3') } else { @() }
if (-not (Get-Command $python -ErrorAction SilentlyContinue)) { throw 'Python 3 is required.' }

function Invoke-Checked([string]$Program, [string[]]$Arguments) {
    & $Program @Arguments
    if ($LASTEXITCODE -ne 0) { throw "$Program failed ($LASTEXITCODE): $Arguments" }
}

$runtime = Join-Path $OutputDirectory 'lobby'
$packages = Join-Path $runtime 'packages'
New-Item -ItemType Directory -Force -Path $packages | Out-Null
foreach ($game in @('upside-down-world', 'entropy-war', 'cheese-thief')) {
    $project = Join-Path $ProjectsRoot $game
    if (-not (Test-Path -LiteralPath (Join-Path $project 'package.json'))) { throw "Missing project: $project" }
    Push-Location -LiteralPath $project
    try {
        if (-not $SkipInstall) { Invoke-Checked 'npm.cmd' @('ci', '--no-audit', '--no-fund') }
        Invoke-Checked $python ($pythonPrefix + @('scripts/pack-lobby.py'))
        Copy-Item -LiteralPath 'lobby-package.zip' -Destination (Join-Path $packages "$game.zip") -Force
        if ($IncludeDesktop) {
            Invoke-Checked 'npm.cmd' @('run', 'dist:win')
            $package = Get-Content -LiteralPath 'package.json' -Raw | ConvertFrom-Json
            $archives = @(Get-ChildItem -LiteralPath 'release' -Filter "*Windows*-$($package.version).zip")
            if ($archives.Count -eq 0) { throw "No Windows desktop archive generated for $game" }
            $desktop = Join-Path (Join-Path $OutputDirectory 'desktop') $game
            New-Item -ItemType Directory -Force -Path $desktop | Out-Null
            foreach ($archive in $archives) { Copy-Item -LiteralPath $archive.FullName -Destination $desktop -Force }
        }
    } finally { Pop-Location }
}

Push-Location -LiteralPath $lobby
try {
    $installFlag = if ($SkipInstall) { '--skip-install' } else { '' }
    Invoke-Checked (Join-Path $lobby 'scripts\build-windows.bat') @($Version, $installFlag)
} finally { Pop-Location }

$files = @('lobby-server-windows-amd64.exe', 'lobby-import-windows-amd64.exe', 'config.example.yaml', 'run.bat', 'import-games.ps1', 'install-service.md', 'README.md', 'SYNC-CHECK.md')
foreach ($file in $files) {
    Copy-Item -LiteralPath (Join-Path (Join-Path $lobby 'release') $file) -Destination (Join-Path $runtime $file) -Force
}
$zipInputs = @($files | ForEach-Object { Join-Path $runtime $_ }) + @($packages)
$archivePath = Join-Path $OutputDirectory "lobby-windows-x64-$Version.zip"
Compress-Archive -LiteralPath $zipInputs -DestinationPath $archivePath -Force
Write-Host "Lobby package: $archivePath"
Write-Host "Runtime folder: $runtime"
if ($IncludeDesktop) { Write-Host "Desktop packages: $(Join-Path $OutputDirectory 'desktop')" }
