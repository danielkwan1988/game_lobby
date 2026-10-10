param(
    [string]$Version = '',
    [string]$ImageName = 'upside-down-lobby',
    [string]$ContainerName = 'game-lobby',
    [ValidateRange(1,65535)][int]$Port = 8080,
    [string]$VolumeName = 'lobby-data',
    [string]$DataDirectory = '',
    [string]$EnvFile = '',
    [string]$AdminEmail = 'admin@lobby.local',
    [switch]$EnableGameDocker,
    [string]$GameNetwork = '',
    [int]$DockerSocketGroup = 0,
    [switch]$Recreate
)

$ErrorActionPreference = 'Stop'
Set-StrictMode -Version Latest
$root = (Resolve-Path -LiteralPath (Join-Path $PSScriptRoot '..')).Path
function Invoke-Checked([string]$Program, [string[]]$Arguments) {
    & $Program @Arguments
    if ($LASTEXITCODE -ne 0) { throw "$Program failed ($LASTEXITCODE): $Arguments" }
}
function New-Secret {
    $bytes = New-Object byte[] 32
    $random = [Security.Cryptography.RandomNumberGenerator]::Create()
    try { $random.GetBytes($bytes) } finally { $random.Dispose() }
    return [Convert]::ToBase64String($bytes)
}
if (-not (Get-Command docker -ErrorAction SilentlyContinue)) { throw 'Docker Desktop is required.' }
$os = & docker info --format '{{.OSType}}'
if ($LASTEXITCODE -ne 0 -or "$os".Trim() -ne 'linux') { throw 'Start Docker Desktop and select Linux containers.' }
if (-not $Version) { $Version = (Get-Content -LiteralPath (Join-Path $root 'VERSION') -Raw).Trim() }
$image = "${ImageName}:$Version"
& docker image inspect $image *> $null
if ($LASTEXITCODE -ne 0) { throw "Image not found: $image. Run build-docker-windows.ps1 or docker load first." }
if (-not $EnvFile) { $EnvFile = Join-Path $root 'deploy/docker/lobby.env' }
$EnvFile = $ExecutionContext.SessionState.Path.GetUnresolvedProviderPathFromPSPath($EnvFile)
if ($AdminEmail -match '[\r\n]') { throw 'Invalid administrator email.' }
if (-not (Test-Path -LiteralPath $EnvFile)) {
    New-Item -ItemType Directory -Force -Path (Split-Path -Parent $EnvFile) | Out-Null
    $lines = @('DATABASE_DRIVER=sqlite', 'DATABASE_DSN=/app/data/lobby.db', 'STORAGE_LOCAL_PATH=/app/data/storage', 'REDIS_DISABLED=true', "SERVER_PUBLIC_URL=http://127.0.0.1:$Port", "SECURITY_JWT_SECRET=$(New-Secret)", "SECURITY_SUPER_ADMIN_EMAIL=$AdminEmail", "SECURITY_SUPER_ADMIN_PASSWORD=$(New-Secret)")
    [IO.File]::WriteAllLines($EnvFile, $lines, (New-Object Text.UTF8Encoding($false)))
    Write-Host "Created configuration: $EnvFile"
    Write-Host 'The initial administrator password is in this file. Existing configuration is preserved on later runs.'
}
if ($DataDirectory) {
    $DataDirectory = (Resolve-Path -LiteralPath $DataDirectory).Path
    if (-not (Test-Path -LiteralPath $DataDirectory -PathType Container)) { throw 'DataDirectory must be a directory.' }
    $mount = "type=bind,source=$DataDirectory,target=/app/data"
} else { $mount = "type=volume,source=$VolumeName,target=/app/data" }
& docker container inspect $ContainerName *> $null
if ($LASTEXITCODE -eq 0) {
    if (-not $Recreate) { throw "Container $ContainerName already exists. Use -Recreate to replace it while retaining the same data mount." }
    if (-not $PSBoundParameters.ContainsKey('DataDirectory') -and -not $PSBoundParameters.ContainsKey('VolumeName')) {
        $json = & docker container inspect $ContainerName --format '{{json .Mounts}}'
        if ($LASTEXITCODE -ne 0) { throw 'Could not inspect the existing data mount.' }
        $allMounts = ConvertFrom-Json -InputObject "$json"
        $dataMount = @($allMounts | Where-Object { $_.Destination -eq '/app/data' })
        if ($dataMount.Count -ne 1) { throw 'Existing container has no unique /app/data mount. Specify -VolumeName or -DataDirectory explicitly.' }
        if ($dataMount[0].Type -eq 'volume') { $mount = "type=volume,source=$($dataMount[0].Name),target=/app/data" }
        elseif ($dataMount[0].Type -eq 'bind') { $mount = "type=bind,source=$($dataMount[0].Source),target=/app/data" }
        else { throw 'Unsupported existing data mount. Specify -VolumeName or -DataDirectory explicitly.' }
        Write-Host "Reusing data mount: $mount"
    }
    Invoke-Checked 'docker' @('stop', $ContainerName)
    Invoke-Checked 'docker' @('rm', $ContainerName)
}
$run = @('run', '-d', '--name', $ContainerName, '--platform', 'linux/amd64', '--restart', 'unless-stopped', '-p', "${Port}:8080", '--mount', $mount, '--env-file', $EnvFile, '-e', 'SERVER_HOST=0.0.0.0', '-e', 'SERVER_PORT=8080')
if ($EnableGameDocker) {
    if (-not $GameNetwork) { $GameNetwork = "$ContainerName-games" }
    & docker network inspect $GameNetwork *> $null
    if ($LASTEXITCODE -ne 0) { Invoke-Checked 'docker' @('network', 'create', $GameNetwork) }
    $run += @('--network', $GameNetwork, '--mount', 'type=bind,source=/var/run/docker.sock,target=/var/run/docker.sock', '--group-add', "$DockerSocketGroup", '-e', "GAME_RUNTIME_DOCKER_NETWORK=$GameNetwork")
}
$run += $image
Invoke-Checked 'docker' $run
$url = "http://127.0.0.1:$Port"
for ($attempt = 0; $attempt -lt 30; $attempt++) {
    try {
        $health = Invoke-RestMethod "$url/health" -TimeoutSec 2
        if ($health.status -eq 'ok') { Write-Host "Lobby ready: $url ($($health.version))"; Write-Host "Configuration: $EnvFile"; exit 0 }
    } catch { }
    Start-Sleep -Seconds 2
}
& docker logs --tail 80 $ContainerName
throw "Container did not become healthy. Inspect: docker logs $ContainerName"
