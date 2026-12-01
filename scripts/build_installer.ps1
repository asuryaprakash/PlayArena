$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'
$root = Split-Path -Parent $PSScriptRoot
Set-Location $root

Write-Host "1/5 Running automated test suite..." -ForegroundColor Cyan
go test -count=1 -timeout 30s ./internal/... ./cmd/server
if ($LASTEXITCODE -ne 0) { throw "Tests failed" }

Write-Host "2/5 Generating PlayArena application icon (.ico)..." -ForegroundColor Cyan
go run ./cmd/genicon installer/assets/playarena.ico
if ($LASTEXITCODE -ne 0) { throw "Icon generation failed" }

Write-Host "3/5 Building GUI & CLI binaries..." -ForegroundColor Cyan
New-Item -ItemType Directory -Force -Path "cmd/installer/payload", "dist/portable/PlayArena" | Out-Null

# Console server binary (keeps root playarena.exe up-to-date too)
go build -o playarena.exe ./cmd/server
if ($LASTEXITCODE -ne 0) { throw "CLI build failed" }

# Windowless GUI binary for installed Desktop shortcut
go build -ldflags="-H windowsgui" -o cmd/installer/payload/PlayArena.exe ./cmd/server
if ($LASTEXITCODE -ne 0) { throw "GUI build failed" }

Copy-Item -Force playarena.exe cmd/installer/payload/playarena-cli.exe
Copy-Item -Force installer/assets/playarena.ico cmd/installer/payload/playarena.ico
Copy-Item -Force README.md cmd/installer/payload/README.md

Write-Host "4/5 Building standalone Windows installer (dist/PlayArena-Setup.exe)..." -ForegroundColor Cyan
go build -ldflags="-H windowsgui" -o dist/PlayArena-Setup.exe ./cmd/installer
if ($LASTEXITCODE -ne 0) { throw "Installer build failed" }

Write-Host "5/5 Building Portable ZIP package (dist/PlayArena-Portable-Windows.zip)..." -ForegroundColor Cyan
Get-ChildItem "cmd/installer/payload" -Exclude ".gitkeep" | Copy-Item -Force -Destination "dist/portable/PlayArena/"
Copy-Item -Force PlayArena-Desktop.bat dist/portable/PlayArena/PlayArena-Desktop.bat
$zipPath = Join-Path $root "dist/PlayArena-Portable-Windows.zip"
if (Test-Path $zipPath) { Remove-Item -Force $zipPath }
Add-Type -AssemblyName System.IO.Compression.FileSystem
[System.IO.Compression.ZipFile]::CreateFromDirectory((Join-Path $root "dist/portable/PlayArena"), $zipPath)

Write-Host ""
Write-Host "Build completed successfully:" -ForegroundColor Green
Get-Item dist/PlayArena-Setup.exe, dist/PlayArena-Portable-Windows.zip | Select-Object Name, Length, FullName
