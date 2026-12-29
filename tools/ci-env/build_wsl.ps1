# Builds one layer of a WSL machine and exports the whole machine into $env:LAYERS\<layer>.
param([Parameter(Mandatory)] [string] $Layer, [Parameter(Mandatory)] [string] $Distribution)
$ErrorActionPreference = 'Stop'
$PSNativeCommandUseErrorActionPreference = $true
$out = "$env:LAYERS\$Layer"
New-Item -ItemType Directory $out | Out-Null
$machine = "$out\machine.vhdx"

# WSL lets go of the disk a moment after the machine stopped, and refuses the export until then.
function Export-Machine([string[]] $Format) {
  wsl --shutdown
  foreach ($attempt in 1..20) {
    $PSNativeCommandUseErrorActionPreference = $false
    wsl --export $Distribution $machine @Format
    if ($LASTEXITCODE -eq 0) { return }
    Start-Sleep -Seconds 3
  }
  throw "WSL did not export $Distribution"
}

switch ($Layer) {
  'base' {
    wsl --distribution $Distribution --user root --exec bash tools/ci-env/wsl_base.sh
    Export-Machine '--format', 'vhd'
  }
  'clis' {
    # The base machine under the name use_wsl.ps1 gives it.
    $Distribution = 'agent-manager-ci'
    wsl --distribution $Distribution --user root --exec copy-code code
    wsl --distribution $Distribution --user root --exec as-tester code 'python3 tools/e2e/install_clis.py --path-file ~/.agent-cli-path'
    Export-Machine '--format', 'vhd'
    wsl --distribution $Distribution --user root --exec as-tester code 'go build -o /tmp/am-real . && python3 tools/e2e/real_clis.py --binary /tmp/am-real'
  }
  'ssh' {
    $machine = "$out\machine.tar"
    wsl --distribution $Distribution --user root --exec bash tools/ci-env/wsl_ssh.sh
    Export-Machine
  }
}
zstd -q -T0 -3 --rm $machine
