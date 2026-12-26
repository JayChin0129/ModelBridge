$ErrorActionPreference = 'Stop'
Set-Location $PSScriptRoot
if (Test-Path .tools/go/bin/go.exe) {
  $env:Path = "$PSScriptRoot\.tools\go\bin;$env:Path"
  $env:GOPATH = "$PSScriptRoot\.tools\gp"
  $env:GOCACHE = "$PSScriptRoot\.tools\cache"
}
$env:GOTOOLCHAIN = 'local'
if (!(Test-Path example/node_modules/react-dom)) {
  npm.cmd ci --prefix example --ignore-scripts --no-fund --no-audit
  if ($LASTEXITCODE) { throw 'npm ci failed' }
}
if (!(Test-Path .tools/v02/node_modules/vitest/vitest.mjs)) {
  New-Item -ItemType Directory -Force .tools/v02 | Out-Null
  Copy-Item validation/package*.json .tools/v02
  npm.cmd ci --prefix .tools/v02 --ignore-scripts --no-fund --no-audit
  if ($LASTEXITCODE) { throw 'test dependencies failed' }
}
go mod verify
if ($LASTEXITCODE) { throw 'module verification failed' }
go vet ./...
if ($LASTEXITCODE) { throw 'vet failed' }
go test -count=1 ./...
if ($LASTEXITCODE) { throw 'tests failed' }
New-Item -ItemType Directory -Force release/v0.7 | Out-Null
go build -trimpath -ldflags '-s -w' -o release/v0.7/modelbridge.exe .
if ($LASTEXITCODE) { throw 'build failed' }
