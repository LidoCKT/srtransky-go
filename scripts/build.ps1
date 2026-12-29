$ErrorActionPreference = "Stop"
Set-Location (Split-Path -Parent $PSScriptRoot)

$env:CGO_ENABLED = "0"
New-Item -ItemType Directory -Force -Path dist | Out-Null

$version = if ($env:VERSION) { $env:VERSION } else { (git describe --tags --always --dirty 2>$null) }
if (-not $version) { $version = "dev" }

$targets = @(
  @{ GOOS = "windows"; GOARCH = "amd64"; Out = "dist/srtransky-win-x64.exe" },
  @{ GOOS = "linux";   GOARCH = "amd64"; Out = "dist/srtransky-linux-x64" },
  @{ GOOS = "linux";   GOARCH = "arm64"; Out = "dist/srtransky-linux-arm64" }
)

foreach ($t in $targets) {
  $env:GOOS = $t.GOOS
  $env:GOARCH = $t.GOARCH
  Write-Host "building $($t.Out) ($($t.GOOS)/$($t.GOARCH))"
  go build -trimpath -ldflags "-s -w -X main.version=$version" -o $t.Out ./cmd/srtransky
  if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
}

Remove-Item Env:GOOS -ErrorAction SilentlyContinue
Remove-Item Env:GOARCH -ErrorAction SilentlyContinue
Write-Host "done"
Get-ChildItem dist | Format-Table Name, Length
