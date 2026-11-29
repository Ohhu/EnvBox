# Only for an isolated GitHub-hosted Windows runner: EnvBox is a single-instance app.
$ErrorActionPreference = 'Stop'
if ($env:RUNNER_ENVIRONMENT -ne 'github-hosted' -or $env:RUNNER_OS -ne 'Windows') { throw 'This test requires a disposable Windows runner.' }
$exe = Join-Path $env:RUNNER_TEMP 'envbox-window-test.exe'
$version = "0.0.$PID"
& go build -tags production -ldflags "-H windowsgui -X github.com/Ohhu/EnvBox/internal/core/buildinfo.Version=$version" -o $exe ./cmd/windows/envbox
if ($LASTEXITCODE -ne 0) { throw 'Windows GUI build failed' }
Add-Type @'
using System;
using System.Runtime.InteropServices;
public static class EnvBoxWindowTest {
  [DllImport("user32", CharSet=CharSet.Unicode)] public static extern IntPtr FindWindow(IntPtr cls, string name);
  [DllImport("user32")] public static extern bool IsWindowVisible(IntPtr w);
  [DllImport("user32")] public static extern bool IsWindow(IntPtr w);
  [DllImport("user32")] public static extern IntPtr GetMenu(IntPtr w);
  [DllImport("user32")] public static extern IntPtr GetSubMenu(IntPtr m, int i);
  [DllImport("user32")] public static extern uint GetMenuState(IntPtr m, uint i, uint flags);
  [DllImport("user32")] public static extern int GetMenuItemID(IntPtr m, int i);
  [DllImport("user32")] public static extern bool PostMessage(IntPtr w, uint msg, IntPtr wp, IntPtr lp);
}
'@
function Wait-For([scriptblock]$condition, [string]$diagnostic) {
  $clock = [Diagnostics.Stopwatch]::StartNew()
  do { if (& $condition) { return }; if ($app.HasExited) { throw "GUI exited: $($app.ExitCode), $diagnostic" }; Start-Sleep -Milliseconds 150 } until ($clock.Elapsed.TotalSeconds -gt 45)
  throw $diagnostic
}
$app = Start-Process $exe -PassThru
try {
  $title = "EnvBox $version"
  Wait-For { [EnvBoxWindowTest]::FindWindow([IntPtr]::Zero,$title) -ne [IntPtr]::Zero } 'Window did not appear'
  $hwnd = [EnvBoxWindowTest]::FindWindow([IntPtr]::Zero,$title)
  $menu = [EnvBoxWindowTest]::GetSubMenu([EnvBoxWindowTest]::GetMenu($hwnd),0)
  if ($menu -eq [IntPtr]::Zero) { throw 'Native file menu missing' }
  Wait-For { ([EnvBoxWindowTest]::GetMenuState($menu,0,0x400) -band 3) -eq 0 } 'Native menu did not receive page readiness'
  # WM_CLOSE (caption X) and SC_CLOSE (system menu / Alt+F4) both hide the same HWND.
  foreach ($request in @(@(0x10,0),@(0x112,0xF060))) {
    if (-not [EnvBoxWindowTest]::PostMessage($hwnd,$request[0],[IntPtr]$request[1],[IntPtr]::Zero)) { throw 'Cannot post close' }
    Wait-For { -not [EnvBoxWindowTest]::IsWindowVisible($hwnd) } 'Close did not hide window'
    if (-not [EnvBoxWindowTest]::IsWindow($hwnd) -or $app.HasExited) { throw 'Close destroyed the window' }
    $second = Start-Process $exe -PassThru
    if (-not $second.WaitForExit(10000)) {throw 'Second launch did not yield to running app'}
    Wait-For { [EnvBoxWindowTest]::IsWindowVisible($hwnd) } 'Running instance could not restore the same window'
  }
  # Invoke an actual native menu ID and observe its round-trip through the WebView modal guard.
  $new = [EnvBoxWindowTest]::GetMenuItemID($menu,0)
  if ($new -lt 0 -or -not [EnvBoxWindowTest]::PostMessage($hwnd,0x111,[IntPtr]$new,[IntPtr]::Zero)) {throw 'Cannot invoke native New menu item'}
  Wait-For { ([EnvBoxWindowTest]::GetMenuState($menu,0,0x400) -band 3) -ne 0 } 'Native menu did not enter modal state'
  $quit = Start-Process $exe -ArgumentList '--quit' -PassThru
  if (-not $quit.WaitForExit(10000) -or -not $app.WaitForExit(15000)) {throw 'Explicit quit did not stop the app'}
  if ($app.ExitCode -ne 0) {throw "Explicit quit failed: $($app.ExitCode)"}
} finally {
  if (-not $app.HasExited) { $app.Kill() }
}
