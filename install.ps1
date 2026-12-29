# Installs Spotify Life for the current Windows user. No administrator rights needed here.
$ErrorActionPreference = 'Stop'; $ProgressPreference = 'SilentlyContinue'
[Net.ServicePointManager]::SecurityProtocol = 'Tls12'
$url = if ($env:SPOTIFY_LIFE_URL) { $env:SPOTIFY_LIFE_URL } else { 'https://github.com/scp-oss/spotify-life/releases/latest/download' }
$arch = if ($env:PROCESSOR_ARCHITECTURE -eq 'ARM64') { 'arm64' } else { 'amd64' }
$f = "spotify-life-windows-$arch.exe"; $d = Join-Path $env:TEMP "sl-$([guid]::NewGuid())"
New-Item -ItemType Directory $d | Out-Null
try {
  Write-Host "Downloading $f"
  Invoke-WebRequest "$url/$f" -OutFile "$d\$f" -UseBasicParsing
  Invoke-WebRequest "$url/SHA256SUMS" -OutFile "$d\sums" -UseBasicParsing
  $want = (Get-Content "$d\sums" | Where-Object { $_ -match " \*?$([regex]::Escape($f))$" }) -split ' ' | Select-Object -First 1
  if (-not $want -or $want -ne (Get-FileHash "$d\$f" -Algorithm SHA256).Hash) { throw 'Checksum does not match, nothing installed' }
  (Start-Process "$d\$f" -PassThru).WaitForExit() # -Wait would also wait for the background part
  Write-Host 'Done: look for the round icon near the clock.'
} finally { Remove-Item $d -Recurse -Force -ErrorAction SilentlyContinue }
