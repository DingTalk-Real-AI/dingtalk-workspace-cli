# Run from Windows PowerShell 5.1 or PowerShell 7 on Windows.
# The legacy and guarded trials use the CLI's regular telemetry destination.
[CmdletBinding()]
param(
    [Parameter(Mandatory=$true)][string]$Exe,
    [ValidateRange(1, 20)][int]$Rounds = 5,
    [string]$Csv = ".\telemetry-startup.csv"
)
$ErrorActionPreference = 'Stop'
if (-not [string]::IsNullOrWhiteSpace($env:DO_NOT_TRACK)) {
    throw 'DO_NOT_TRACK is set. No telemetry trials were started.'
}
$binary = (Get-Item -LiteralPath $Exe).FullName
$name = [IO.Path]::GetFileName($binary)
$hash = (Get-FileHash -LiteralPath $binary -Algorithm SHA256).Hash
$build = (Get-CimInstance Win32_OperatingSystem).BuildNumber
Write-Host "OS build=$build CLI SHA256=$hash"

function Measure-Invocation([string]$Arm, [int]$Round) {
    $start = [Diagnostics.ProcessStartInfo]::new($binary, '--version')
    $start.UseShellExecute = $false
    $start.EnvironmentVariables['DWS_TELEMETRY_STARTUP_EXPERIMENT'] = $Arm
    if ($Arm -eq 'optout') {
        $start.EnvironmentVariables['DWS_TELEMETRY_STARTUP_EXPERIMENT'] = 'guarded'
        $start.EnvironmentVariables['DO_NOT_TRACK'] = '1'
    }
    $since = Get-Date
    $parent = [Diagnostics.Process]::Start($start)
    $seen = @{}
    $unknown = @{}
    $late = @{}
    $hung = @{}
    $afterExit = $null
    try {
        do {
            if ($parent.HasExited -and $null -eq $afterExit) {
                $afterExit = [Diagnostics.Stopwatch]::StartNew()
            }
            if ($null -eq $afterExit -and ((Get-Date) - $since).TotalSeconds -gt 60) {
                throw "CLI did not exit in 60 seconds (PID $($parent.Id)); trial inconclusive."
            }
            # PPID and creation time exclude reaper activity on previous trials.
            $children = @(Get-CimInstance Win32_Process -Filter "ParentProcessId=$($parent.Id)")
            foreach ($child in $children) {
                if ($child.Name -ine $name -or $child.CreationDate -lt $since) { continue }
                $id = $child.ProcessId
                if (!$child.CommandLine -or !$child.ExecutablePath) { $unknown[$id] = 1; continue }
                if ($child.ExecutablePath -cne $binary) { $unknown[$id] = 1; continue }
                if ($child.CommandLine -notmatch '^(?:"[^"]+"|[^"\s]+)\s+--_dws-telemetry-worker=1\s*$') { continue }
                $seen[$id] = 1
                if ($null -eq $afterExit -or $afterExit.Elapsed.TotalSeconds -lt 7) { continue }
                $late[$id] = 1
                try {
                    $live = Get-Process -Id $id -ErrorAction Stop
                    try {
                        $threads = @($live.Threads)
                        $suspended = @($threads | Where-Object {
                            $_.ThreadState -eq 'Wait' -and $_.WaitReason -eq 'Suspended'
                        })
                        if ($threads.Count -gt 0 -and $threads.Count -eq $suspended.Count) {
                            $hung[$id] = 1
                        }
                    } finally { $live.Dispose() }
                } catch { $unknown[$id] = 1 }
            }
            Start-Sleep -Milliseconds 100
        } while ($null -eq $afterExit -or $afterExit.Elapsed.TotalSeconds -lt 9)
        [pscustomobject]@{
            Round=$Round; Arm=$Arm; ParentPID=$parent.Id; ExitCode=$parent.ExitCode
            Seen=$seen.Count; AliveAfter7s=$late.Count; SuspendedAfter7s=$hung.Count
            Unclassified=$unknown.Count; LatePIDs=($late.Keys -join ',')
            WindowsBuild=$build; SHA256=$hash
        }
    } finally { $parent.Dispose() }
}

if (Test-Path -LiteralPath $Csv) { throw "Choose a new output CSV path: $Csv" }
for ($i=1; $i -le $Rounds; $i++) {
    $arms = if ($i % 2 -eq 1) { 'legacy','guarded','optout' } else { 'guarded','legacy','optout' }
    foreach ($arm in $arms) {
        $row = Measure-Invocation $arm $i
        $row | Export-Csv -LiteralPath $Csv -Append -NoTypeInformation
        Write-Host ("round={0} arm={1} exit={2} seen={3} late={4} suspended={5} unknown={6}" -f
            $i,$arm,$row.ExitCode,$row.Seen,$row.AliveAfter7s,$row.SuspendedAfter7s,$row.Unclassified)
    }
}
