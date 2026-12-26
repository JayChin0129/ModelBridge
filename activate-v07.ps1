param([string]$Project)
$ErrorActionPreference = 'Stop'
$source = Join-Path $PSScriptRoot 'release\v0.7\modelbridge.exe'
$target = Join-Path $PSScriptRoot 'modelbridge.exe'
if ((& $source version) -ne '0.7.0') { throw 'Build v0.7 first.' }
if (Get-Process -Name modelbridge -ErrorAction SilentlyContinue | Where-Object { $_.Path -eq $target }) {
    throw 'Close Codex before switching. Running tasks have not been stopped.'
}
if ((Get-FileHash $source).Hash -ne (Get-FileHash $target).Hash) {
    $backup = Join-Path $PSScriptRoot ("release\modelbridge-before-" + [guid]::NewGuid().ToString('N') + '.exe')
    Copy-Item -LiteralPath $target -Destination $backup
    Write-Host "Backup $backup"
    try {
        Copy-Item -LiteralPath $source -Destination $target
        if ((Get-FileHash $source).Hash -ne (Get-FileHash $target).Hash) { throw 'Copy verification failed' }
    } catch {
        Copy-Item -LiteralPath $backup -Destination $target
        throw
    }
}
& $target version

if ($Project) { & $target init $Project; if ($LASTEXITCODE) { throw "Initialization not completed" } }
