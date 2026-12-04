$ErrorActionPreference = "Stop"

$Root = Split-Path -Parent (Split-Path -Parent $MyInvocation.MyCommand.Path)
$Dist = Join-Path $Root "dist"
New-Item -ItemType Directory -Force -Path $Dist | Out-Null

$Version = if ($env:QUICTT_VERSION) { $env:QUICTT_VERSION } else {
    try { (git -C $Root describe --tags --always --dirty 2>$null).Trim() } catch { "dev" }
}
if (-not $Version) { $Version = "dev" }

$WebUIDir = Join-Path $Root "webui"
if ($env:QUICTT_SKIP_WEBUI -ne "1" -and (Test-Path (Join-Path $WebUIDir "package.json"))) {
    $npmCmd = Get-Command npm.cmd -ErrorAction SilentlyContinue
    if ($npmCmd) {
        Write-Host "Building embedded WebUI..."
        Push-Location $WebUIDir
        try {
            if (-not (Test-Path (Join-Path $WebUIDir "node_modules"))) {
                npm.cmd install
                if ($LASTEXITCODE -ne 0) { throw "npm install failed" }
            }
            npm.cmd run build
            if ($LASTEXITCODE -ne 0) { throw "npm run build failed" }
        } finally {
            Pop-Location
        }
    }
}

$Targets = @(
    @{ Name = "quictt-server-linux-arm64";            GOOS = "linux"; GOARCH = "arm64";  GOARM = "";  GOMIPS = "" },
    @{ Name = "quictt-server-linux-armv7";            GOOS = "linux"; GOARCH = "arm";    GOARM = "7"; GOMIPS = "" },
    @{ Name = "quictt-server-linux-mipsel-softfloat"; GOOS = "linux"; GOARCH = "mipsle"; GOARM = "";  GOMIPS = "softfloat" },
    @{ Name = "quictt-server-linux-amd64";            GOOS = "linux"; GOARCH = "amd64";  GOARM = "";  GOMIPS = "" }
)

$SumLines = @()
Push-Location $Root
try {
    foreach ($t in $Targets) {
        $out = Join-Path $Dist $t.Name
        Write-Host "Building $($t.Name) (version=$Version)..."
        $env:CGO_ENABLED = "0"
        $env:GOOS = $t.GOOS
        $env:GOARCH = $t.GOARCH
        if ($t.GOARM) { $env:GOARM = $t.GOARM } else { Remove-Item Env:GOARM -ErrorAction SilentlyContinue }
        if ($t.GOMIPS) { $env:GOMIPS = $t.GOMIPS } else { Remove-Item Env:GOMIPS -ErrorAction SilentlyContinue }

        go build -trimpath -ldflags "-s -w -X main.Version=$Version" -o $out ./cmd/quictt-server
        if ($LASTEXITCODE -ne 0) { throw "go build failed for $($t.Name)" }

        $hash = (Get-FileHash -Algorithm SHA256 -Path $out).Hash.ToLower()
        $SumLines += "$hash  $($t.Name)"
    }
} finally {
    Remove-Item Env:GOOS, Env:GOARCH, Env:GOARM, Env:GOMIPS, Env:CGO_ENABLED -ErrorAction SilentlyContinue
    Pop-Location
}

Copy-Item (Join-Path $Root "scripts\entware\install.sh") (Join-Path $Dist "install.sh") -Force
$installHash = (Get-FileHash -Algorithm SHA256 -Path (Join-Path $Dist "install.sh")).Hash.ToLower()
$SumLines += "$installHash  install.sh"

$SumLines | Set-Content -Encoding Ascii (Join-Path $Dist "SHA256SUMS.txt")
Write-Host "Done! Artifacts in $Dist"
Get-Content (Join-Path $Dist "SHA256SUMS.txt")
