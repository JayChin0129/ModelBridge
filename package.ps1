$ErrorActionPreference = 'Stop'
Set-Location $PSScriptRoot
if (Test-Path .tools/go/bin/go.exe) {
    $env:Path = "$PSScriptRoot\.tools\go\bin;$env:Path"
    $env:GOPATH = "$PSScriptRoot\.tools\gp"
    $env:GOCACHE = "$PSScriptRoot\.tools\cache"
}
$env:GOTOOLCHAIN = 'local'
$bin = 'release/v0.7/modelbridge.exe'
$version = & $bin version
if ($version -ne '0.7.0') { throw 'Rebuild v0.7 before packaging.' }
$docs = @('LICENSE','README.md','README.zh-CN.md','ARCHITECTURE.md','MCP.md','SECURITY.md','TEST_REPORT.md')
foreach ($doc in $docs) {
    if ($doc -ne 'LICENSE' -and !(Select-String -LiteralPath $doc -SimpleMatch $version -Quiet)) { throw "Version mismatch in $doc" }
}
$modules = go list -deps -f '{{if .Module}}{{if not .Module.Main}}{{.Module.Path}} {{.Module.Version}}|{{.Module.Dir}}{{end}}{{end}}' .
if ($LASTEXITCODE) { throw 'Cannot list dependencies' }
$nl = [Environment]::NewLine
$notices = "Go" + $nl + (Get-Content -Raw -LiteralPath (Join-Path (go env GOROOT) 'LICENSE'))
foreach ($module in ($modules | Sort-Object -Unique)) {
    $name,$dir = $module.Split('|')
    $notices += $nl + $nl + $name + $nl + (Get-Content -Raw -Encoding UTF8 -LiteralPath (Join-Path $dir 'LICENSE'))
}
$licenses = Join-Path $PSScriptRoot 'release/v0.7/THIRD_PARTY.txt'
[IO.File]::WriteAllText($licenses,$notices)
$zip = Join-Path $PSScriptRoot "release/ModelBridge-v$version-windows-x64.zip"
Compress-Archive -LiteralPath ($docs + @($bin,$licenses)) -DestinationPath $zip -Force
$extras = @('docs/modelbridge.svg','docs/measurement.md')
$update = [IO.Compression.ZipFile]::Open($zip,[IO.Compression.ZipArchiveMode]::Update)
try {
    foreach ($file in $extras) {
        [IO.Compression.ZipFileExtensions]::CreateEntryFromFile($update,(Join-Path $PSScriptRoot $file),$file) | Out-Null
    }
} finally { $update.Dispose() }
$archive = [IO.Compression.ZipFile]::OpenRead($zip)
try {
    if ($archive.Entries.Count -ne $docs.Count+$extras.Count+2) { throw 'Unexpected archive contents' }
    $stream = $archive.GetEntry('modelbridge.exe').Open()
    try {
        $hash = [BitConverter]::ToString([Security.Cryptography.SHA256]::Create().ComputeHash($stream)).Replace('-','')
        if ($hash -ne (Get-FileHash $bin).Hash) { throw 'Archive hash mismatch' }
    } finally { $stream.Dispose() }
} finally { $archive.Dispose() }
$lines = foreach ($item in @($bin,$zip)) {
    $r = Get-FileHash -LiteralPath $item
    "$($r.Hash)  $([IO.Path]::GetFileName($item))"
}
Set-Content -LiteralPath "$zip.sha256" -Value $lines -Encoding ASCII
$lines
