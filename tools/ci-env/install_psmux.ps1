# Installs psmux into ~\psmux and packs it into $env:LAYERS\mux.
$ErrorActionPreference = 'Stop'
$PSNativeCommandUseErrorActionPreference = $true
$arch, $sha256 = if ($env:PROCESSOR_ARCHITECTURE -eq 'ARM64') {
  'arm64', 'b123398e3b37408032bc268b4da6e7a6eab5b56461e0c3414914513a57a7a5cf'
} else {
  'x64', 'a66b6be7c13c6fa0dc3660a267b9e34eaa91a4eb7f07fbd55a0468018bd0f721'
}
$zip = "$env:RUNNER_TEMP\psmux.zip"
Invoke-WebRequest "https://github.com/psmux/psmux/releases/download/v3.4.0/psmux-v3.4.0-windows-$arch.zip" -OutFile $zip
if ((Get-FileHash $zip -Algorithm SHA256).Hash -ne $sha256) {
  throw 'psmux download does not match its release checksum'
}
Expand-Archive $zip "$HOME\psmux"
python tools/ci-env/layer.py pack --out "$env:LAYERS\mux" --path "$HOME\psmux" --search-path "$HOME\psmux"
"$HOME\psmux" >> $env:GITHUB_PATH
