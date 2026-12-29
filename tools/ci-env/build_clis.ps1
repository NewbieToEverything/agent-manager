# Installs every agent CLI, packs what that added into $env:LAYERS/clis, and drives each one where it was installed, so a
# machine whose fresh installation does not work is never stored. PowerShell on every system: Git Bash puts a tar first
# that some Windows installers cannot use.
$ErrorActionPreference = 'Stop'
$PSNativeCommandUseErrorActionPreference = $true
if ($IsWindows -and -not (Get-Command winget -ErrorAction Ignore)) {
    # Copilot is installed with winget, which the arm64 runner image lacks.
    Install-Module Microsoft.WinGet.Client -RequiredVersion 1.29.380 -Repository PSGallery -Force
    Repair-WinGetPackageManager -Latest
    $env:PATH += ";$env:LOCALAPPDATA\Microsoft\WindowsApps"
    winget --version
}
go build -o bin/am-real.exe .
$roots = @($HOME, (npm prefix --global))
if ($IsMacOS) { $roots += '/Applications' }
python tools/ci-env/layer.py snapshot --out "$env:RUNNER_TEMP/before-clis.json" @roots
python tools/e2e/install_clis.py --path-file "$env:RUNNER_TEMP/clis-path"
python tools/ci-env/layer.py pack --out "$env:LAYERS/clis" --since "$env:RUNNER_TEMP/before-clis.json" --search-path-file "$env:RUNNER_TEMP/clis-path"
$env:PATH = (@(Get-Content "$env:RUNNER_TEMP/clis-path") + $env:PATH) -join [IO.Path]::PathSeparator
python tools/e2e/real_clis.py --own-home --binary bin/am-real.exe --evidence "$env:RUNNER_TEMP/evidence"
