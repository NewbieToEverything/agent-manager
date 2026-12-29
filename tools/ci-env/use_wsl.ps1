# Starts the WSL machine of a downloaded layer under the name agent-manager-ci.
param([Parameter(Mandatory)] [string] $Folder)
$ErrorActionPreference = 'Stop'
$PSNativeCommandUseErrorActionPreference = $true
$env:WSL_UTF8 = '1'
$packed = (Get-ChildItem $Folder -Filter 'machine.*.zst').FullName
$machine = $packed -replace '\.zst$', ''
zstd -q -d $packed -o $machine
if ($machine.EndsWith('.vhdx')) {
  wsl --import-in-place agent-manager-ci $machine
} else {
  wsl --import agent-manager-ci "$Folder\wsl1" $machine --version 1
}
# The first start hangs now and then on GitHub's machines.
foreach ($try in 1..3) {
  $start = Start-Process wsl -ArgumentList '--distribution agent-manager-ci --user root --exec uname -r' -NoNewWindow -PassThru
  $null = $start.Handle
  if ($start.WaitForExit(120000)) {
    if ($start.ExitCode) { throw "WSL did not start: exit code $($start.ExitCode)" }
    return
  }
  Write-Output "WSL did not start within two minutes, try $try"
  $start.Kill()
  wsl --shutdown
}
throw 'WSL never started'
