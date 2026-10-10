param(
    [Parameter(Mandatory = $true)][string]$AdminEmail,
    [string]$Database = '.\data\lobby.db',
    [string]$Storage = '.\data\storage',
    [string]$Packages = '.\packages'
)

$ErrorActionPreference = 'Stop'
Set-StrictMode -Version Latest
Push-Location -LiteralPath $PSScriptRoot
try {
    if (-not (Test-Path -LiteralPath $Database)) { throw 'Start the lobby once to initialize its SQLite database and administrator, then stop it before importing.' }
    $archives = @(Get-ChildItem -LiteralPath $Packages -Filter '*.zip')
    if ($archives.Count -eq 0) { throw "No game packages found in $Packages" }
    foreach ($archive in $archives) {
        & '.\lobby-import-windows-amd64.exe' -db $Database -storage $Storage -package $archive.FullName -skip-demo -uploader-email $AdminEmail
        if ($LASTEXITCODE -ne 0) { throw "Import failed: $($archive.Name)" }
    }
    Write-Host 'Game packages imported. Start run.bat and open http://127.0.0.1:8080.'
} finally { Pop-Location }
