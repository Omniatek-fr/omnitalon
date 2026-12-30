<#
.SYNOPSIS
  Essai de Omnitalon vu de l'exterieur, sur un PC Windows, sans elevation.
.DESCRIPTION
  Copie le programme dans %TEMP%\Omnitalon essai é\, lance "omnitalon proof", puis verifie que le moteur et l'enfant du
  bac a sable disparaissent quand le programme est tue. Ecrit essai-windows.json, puis efface le dossier qu'il a cree.
  Usage : powershell -NoProfile -NonInteractive -File windows-trial.ps1 -Exe omnitalon.exe [-Ref dossier] [-Out fichier.json]
  Il ne touche qu'aux processus qu'il a lances (numero et chemin du programme) et a son propre dossier.
.PARAMETER Exe
  Chemin de omnitalon.exe a essayer.
.PARAMETER Ref
  Dossier du jeu de reference (prive). Sans lui, les controles de notation sont sautes.
.PARAMETER Out
  Fichier JSON ecrit. Par defaut : essai-windows.json dans le dossier courant.
#>
[CmdletBinding()]
param(
    [Parameter(Mandatory = $true)][string]$Exe,
    [string]$Ref = '',
    [string]$Out = ''
)

$ErrorActionPreference = 'Stop'
$scriptStart = Get-Date

# The console of Windows PowerShell 5.1 decodes the output of programs with the code page of the system: Omnitalon writes UTF-8.
try {
    [Console]::OutputEncoding = New-Object System.Text.UTF8Encoding($false)
    $OutputEncoding = New-Object System.Text.UTF8Encoding($false)
} catch {
    # no console (scheduled task): the files are read as UTF-8 anyway
}

# ---------------------------------------------------------------- helpers

function Resolve-Full([string]$Path) {
    return $ExecutionContext.SessionState.Path.GetUnresolvedProviderPathFromPSPath($Path)
}

# Gives the long form of a path: %TEMP% of an account with a long name is often written in the 8.3 form, and the system
# reports the paths of processes in the long form.
function Get-LongPath([string]$Path) {
    $full = [System.IO.Path]::GetFullPath($Path)
    $root = [System.IO.Path]::GetPathRoot($full)
    $current = $root
    foreach ($part in $full.Substring($root.Length).Split('\')) {
        if ($part.Length -eq 0) { continue }
        $found = $null
        try {
            foreach ($entry in [System.IO.Directory]::EnumerateFileSystemEntries($current, $part)) { $found = $entry; break }
        } catch {
            $found = $null
        }
        if ($null -eq $found) { return $full }
        $current = $found
    }
    return $current
}

function Read-Shared([string]$Path) {
    if (-not (Test-Path -LiteralPath $Path)) { return '' }
    try {
        $stream = [System.IO.File]::Open($Path, 'Open', 'Read', 'ReadWrite')
        try {
            $reader = New-Object System.IO.StreamReader($stream, (New-Object System.Text.UTF8Encoding($false)))
            return $reader.ReadToEnd()
        } finally {
            $stream.Dispose()
        }
    } catch {
        return ''
    }
}

# The identity of a process is its number, the path of its program and its creation time: a number alone can be reused.
function Get-Identity([int]$ProcessId) {
    # A failed query is an error, not an empty answer: a process is gone only when the query worked and found nothing.
    $found = Get-CimInstance -ClassName Win32_Process -Filter ('ProcessId = {0}' -f $ProcessId) -ErrorAction Stop
    if ($null -eq $found) { return $null }
    return [pscustomobject]@{
        ProcessId = $ProcessId
        Path      = [string]$found.ExecutablePath
        Created   = $found.CreationDate
    }
}

function Test-Alive($Identity) {
    $now = Get-Identity $Identity.ProcessId
    if ($null -eq $now) { return $false }
    return ($now.Path -ieq $Identity.Path) -and ($now.Created -eq $Identity.Created)
}

function Test-UnderTrial([string]$Path) {
    return (-not [string]::IsNullOrEmpty($Path)) -and $Path.StartsWith($script:Trial + '\', [System.StringComparison]::OrdinalIgnoreCase)
}

# Kills a process of this trial only: it must still be the one that was identified, and its program must be inside the folder.
function Stop-Own($Identity) {
    if ($null -eq $Identity) { return 'inconnu' }
    if (-not (Test-Alive $Identity)) { return 'déjà arrêté' }
    if (-not (Test-UnderTrial $Identity.Path)) { return ('refusé : {0} n''est pas dans le dossier de l''essai' -f $Identity.Path) }
    try {
        Stop-Process -Id $Identity.ProcessId -Force -ErrorAction Stop
        return 'arrêté'
    } catch {
        if (-not (Test-Alive $Identity)) { return 'déjà arrêté' }
        return ('échec : {0}' -f $_.Exception.Message)
    }
}

# Waits until the process is gone; returns the seconds it took, or $null when it is still there at the end.
function Wait-Gone($Identity, [int]$Seconds) {
    $begin = Get-Date
    while (((Get-Date) - $begin).TotalSeconds -lt $Seconds) {
        if (-not (Test-Alive $Identity)) { return [math]::Round(((Get-Date) - $begin).TotalSeconds, 2) }
        Start-Sleep -Milliseconds 200
    }
    if (-not (Test-Alive $Identity)) { return [math]::Round(((Get-Date) - $begin).TotalSeconds, 2) }
    return $null
}

# Waits until the output file holds every pattern (one capture group each). Returns a hashtable of the captures, or $null
# when the program ended first or the time is up.
function Wait-ForLines([string]$File, [string[]]$Patterns, [int]$Seconds, $Process) {
    $deadline = (Get-Date).AddSeconds($Seconds)
    while ((Get-Date) -lt $deadline) {
        $text = Read-Shared $File
        $found = @{}
        foreach ($pattern in $Patterns) {
            $m = [regex]::Match($text, $pattern, [System.Text.RegularExpressions.RegexOptions]::Multiline)
            if ($m.Success) { $found[$pattern] = $m.Groups[1].Value }
        }
        if ($found.Count -eq $Patterns.Count) { return $found }
        if ($Process.HasExited) { return $null }
        Start-Sleep -Milliseconds 500
    }
    return $null
}

# Quotes one argument of a command line.
function Quote([string]$Text) {
    return '"' + $Text + '"'
}

function Start-Own([string]$Name, [string]$Arguments) {
    $stdout = Join-Path $script:Trial ($Name + '.out.txt')
    $stderr = Join-Path $script:Trial ($Name + '.err.txt')
    $process = Start-Process -FilePath $script:Copy -ArgumentList $Arguments -WorkingDirectory $script:Trial `
        -RedirectStandardOutput $stdout -RedirectStandardError $stderr -WindowStyle Hidden -PassThru
    # From here on the process is ours to stop: if it cannot be identified, it is stopped before the error goes on.
    try {
        $null = $process.Handle # without it, ExitCode can stay empty once the process has ended
        $identity = Get-Identity $process.Id
    } catch {
        try { $process.Kill() } catch { }
        throw
    }
    if ($null -ne $identity) { $script:Identities.Add($identity) } # null: it ended at once, the callers read its output
    return [pscustomobject]@{ Process = $process; Identity = $identity; Stdout = $stdout; Stderr = $stderr }
}

# $Status is $true (passed), $false (failed) or the text 'skipped': a step that could not run is never shown as passed.
function Add-Step([string]$Id, $Status, [string]$Detail) {
    $mark = 'ÉCHEC'
    if ($Status -is [bool]) {
        if ($Status) { $mark = 'RÉUSSI' }
    } elseif ($Status -eq 'skipped') {
        $mark = 'SAUTÉ'
    }
    $script:Result['steps'].Add([ordered]@{ id = $Id; status = $mark; ok = ($mark -eq 'RÉUSSI'); skipped = ($mark -eq 'SAUTÉ'); detail = $Detail })
    Write-Host ('{0,-7} {1}  {2}' -f $mark, $Id, (($Detail -split "`n")[0]))
    if ($mark -eq 'ÉCHEC') { $script:Failed = $true }
}

# Why a log could not be read.
function Get-ReadFailure($ErrorRecord) {
    if ($ErrorRecord.Exception -is [System.UnauthorizedAccessException] -or $ErrorRecord.Exception.Message -match 'denied|unauthori|refus|autoris') {
        return 'lecture refusée'
    }
    return ('erreur : {0}' -f $ErrorRecord.Exception.Message)
}

function Write-Result {
    $json = ConvertTo-Json -InputObject $script:Result -Depth 12
    [System.IO.File]::WriteAllText($script:OutFile, $json, (New-Object System.Text.UTF8Encoding($false)))
}

# Removes the folder of the trial, and nothing else: it must be the folder this script created, found again by its full path.
function Remove-Trial {
    if (-not $script:Created) { return 'rien à effacer : le dossier n''a pas été créé par cet essai' }
    $path = $script:Trial
    if ([string]::IsNullOrWhiteSpace($path)) { return 'refusé : chemin vide' }
    if ($path -ne (Join-Path $script:TempLong $script:TrialName)) { return 'refusé : chemin inattendu' }
    if (-not (Test-Path -LiteralPath (Join-Path $path $script:MarkerName))) { return 'refusé : le fichier repère manque' }
    $last = ''
    for ($try = 1; $try -le 20; $try++) {
        try {
            # The marker goes last: while it is there, a later run knows that this folder is ours.
            Get-ChildItem -LiteralPath $path -Force | Where-Object { $_.Name -ne $script:MarkerName } | Remove-Item -Recurse -Force -ErrorAction Stop
            $marker = Join-Path $path $script:MarkerName
            if (Test-Path -LiteralPath $marker) { Remove-Item -LiteralPath $marker -Force -ErrorAction Stop }
            [System.IO.Directory]::Delete($path) # empty by now; Remove-Item would ask a question on a folder that is not empty
            return 'dossier effacé'
        } catch {
            $last = $_.Exception.Message
            if (-not (Test-Path -LiteralPath $path)) { return 'dossier effacé' }
            Start-Sleep -Milliseconds 500
        }
    }
    return ('dossier non effacé : {0}' -f $last)
}

# ---------------------------------------------------------------- state

$script:Failed = $false
$script:Created = $false
$script:Trial = ''
$script:Copy = ''
$script:Identities = New-Object System.Collections.Generic.List[object]
$script:TrialName = 'Omnitalon essai é'
$script:MarkerName = '.omnitalon-essai'
$script:Result = [ordered]@{
    version_script = 1
    started        = $scriptStart.ToString('o')
    machine        = [ordered]@{}
    steps          = New-Object System.Collections.Generic.List[object]
    proof          = $null
    blocks         = $null
    cleanup        = ''
    error          = ''
}
$script:OutFile = ''
$exitCode = 1

try {
    $exePath = Resolve-Full $Exe
    if (-not (Test-Path -LiteralPath $exePath -PathType Leaf)) { throw ('Programme introuvable : {0}' -f $exePath) }
    $refPath = ''
    if ($Ref -ne '') {
        $refPath = Resolve-Full $Ref
        if ($refPath.Length -gt 3) { $refPath = $refPath.TrimEnd('\') } # a trailing backslash would escape the closing quote
        if (-not (Test-Path -LiteralPath $refPath -PathType Container)) { throw ('Dossier de référence introuvable : {0}' -f $refPath) }
    }
    if ($Out -eq '') { $Out = 'essai-windows.json' }
    $script:OutFile = Resolve-Full $Out

    # ------------------------------------------------------------ 1. the machine
    $machine = $script:Result['machine']
    try {
        $os = Get-CimInstance -ClassName Win32_OperatingSystem -ErrorAction Stop
        $machine['windows'] = ('{0} version {1} build {2} {3}' -f $os.Caption, $os.Version, $os.BuildNumber, $os.OSArchitecture)
    } catch {
        $machine['windows'] = ('illisible : {0}' -f $_.Exception.Message)
    }
    try {
        $state = (Get-ItemProperty -LiteralPath 'HKLM:\SYSTEM\CurrentControlSet\Control\CI\Policy' -Name 'VerifiedAndReputablePolicyState' -ErrorAction Stop).VerifiedAndReputablePolicyState
        $names = @{ 0 = 'désactivé'; 1 = 'actif'; 2 = 'évaluation' }
        $label = 'valeur inconnue'
        if ($names.ContainsKey([int]$state)) { $label = $names[[int]$state] }
        $machine['smart_app_control'] = ('{0} ({1})' -f $state, $label)
    } catch {
        $machine['smart_app_control'] = ('valeur absente ou illisible : {0}' -f $_.Exception.Message)
    }
    try {
        $products = @(Get-CimInstance -Namespace 'root/SecurityCenter2' -ClassName AntiVirusProduct -ErrorAction Stop)
        $list = New-Object System.Collections.Generic.List[object]
        foreach ($product in $products) {
            $active = (([int]$product.productState -band 0x1000) -ne 0)
            $list.Add([ordered]@{ name = [string]$product.displayName; state = ('0x{0:X6}' -f [int]$product.productState); active = $active })
        }
        $machine['antivirus'] = $list
    } catch {
        $machine['antivirus'] = ('illisible : {0}' -f $_.Exception.Message)
    }
    try {
        $mp = Get-MpComputerStatus -ErrorAction Stop
        $machine['defender'] = [ordered]@{ service = [bool]$mp.AMServiceEnabled; real_time = [bool]$mp.RealTimeProtectionEnabled; tamper = [bool]$mp.IsTamperProtected }
    } catch {
        $machine['defender'] = ('illisible : {0}' -f $_.Exception.Message)
    }
    $identity = [Security.Principal.WindowsIdentity]::GetCurrent()
    $elevated = ([Security.Principal.WindowsPrincipal]$identity).IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)
    $machine['elevated'] = $elevated
    $machine['user'] = $identity.Name
    $machine['powershell'] = $PSVersionTable.PSVersion.ToString()
    $machine['temp'] = $env:TEMP
    $machine['exe_sha256'] = (Get-FileHash -LiteralPath $exePath -Algorithm SHA256).Hash
    $machine['exe_size'] = (Get-Item -LiteralPath $exePath).Length
    try {
        $machine['exe_web_mark'] = [bool](Get-Item -LiteralPath $exePath -Stream 'Zone.Identifier' -ErrorAction SilentlyContinue)
    } catch {
        $machine['exe_web_mark'] = $false
    }
    if ($elevated) {
        Add-Step 'session' $false 'La session est élevée (administrateur) : l''essai doit se faire avec un compte sans élévation.'
        throw 'session élevée'
    }
    Add-Step 'session' $true ('Session non élevée ; {0}' -f $machine['windows'])

    # ------------------------------------------------------------ 2. the working folder and "proof"
    $script:TempLong = Get-LongPath $env:TEMP
    $script:Trial = Join-Path $script:TempLong $script:TrialName
    if (Test-Path -LiteralPath $script:Trial) {
        if (-not (Test-Path -LiteralPath (Join-Path $script:Trial $script:MarkerName))) {
            throw ('Le dossier {0} existe déjà et n''a pas été créé par un essai précédent : il n''est pas touché.' -f $script:Trial)
        }
        $script:Created = $true # left by an earlier trial of this script
        $old = Remove-Trial
        $script:Created = $false
        if ($old -ne 'dossier effacé') { throw ('Reste d''un essai précédent : {0}' -f $old) }
    }
    $null = New-Item -ItemType Directory -Path $script:Trial
    $script:Created = $true
    [System.IO.File]::WriteAllText((Join-Path $script:Trial $script:MarkerName), "Dossier créé par windows-trial.ps1. Il est effacé en fin d'essai.`r`n", (New-Object System.Text.UTF8Encoding($false)))
    $script:Copy = Join-Path $script:Trial 'omnitalon.exe'
    Copy-Item -LiteralPath $exePath -Destination $script:Copy
    $machine['trial_folder'] = $script:Trial

    $workDir = Join-Path $script:Trial 'work'
    $reportFile = Join-Path $script:Trial 'rapport.json'
    $arguments = 'proof --strict --work {0} --out {1}' -f (Quote $workDir), (Quote $reportFile)
    if ($refPath -ne '') { $arguments += ' --ref ' + (Quote $refPath) }
    $run = Start-Own 'proof' $arguments
    $finished = $run.Process.WaitForExit(30 * 60 * 1000)
    if (-not $finished) {
        # Keep what the program had printed: it shows where it stood.
        $script:Result['proof'] = [ordered]@{ exit_code = $null; timeout = $true; console = (Read-Shared $run.Stdout); stderr = (Read-Shared $run.Stderr) }
        $how = Stop-Own $run.Identity
        Add-Step 'proof' $false ('La commande proof dépasse 30 minutes ({0}).' -f $how)
    } else {
        $console = Read-Shared $run.Stdout
        $errors = Read-Shared $run.Stderr
        $code = $run.Process.ExitCode
        $report = $null
        $text = Read-Shared $reportFile
        if ($text -ne '') { $report = ConvertFrom-Json -InputObject $text }
        $markdown = Read-Shared (Join-Path $script:Trial 'rapport.md')
        $script:Result['proof'] = [ordered]@{ exit_code = $code; console = $console; stderr = $errors; report = $report; markdown = $markdown }
        $detail = ('code de sortie {0}' -f $code)
        if ($null -eq $report) { $detail += '; rapport absent : ' + $errors }
        Add-Step 'proof' (($code -eq 0) -and ($null -ne $report)) $detail
        # A check that failed or was skipped is shown here too, with its reason.
        if ($null -ne $report) {
            foreach ($check in @($report.checks)) {
                $status = [bool]$check.ok
                $what = [string]$check.detail
                if ([string]$check.skipped -ne '') {
                    $status = 'skipped'
                    $what = [string]$check.skipped
                }
                Add-Step ('proof/{0}' -f $check.id) $status $what
            }
        }
    }

    # ------------------------------------------------------------ 3. the engine dies with the program
    $engineDir = Join-Path $script:Trial 'hold-engine'
    $hold = Start-Own 'hold-engine' ('hold-engine --dir {0}' -f (Quote $engineDir))
    $lines = Wait-ForLines $hold.Stdout @('^PID\s+(\d+)\s*$') 600 $hold.Process
    if ($null -eq $lines) {
        $how = Stop-Own $hold.Identity
        Add-Step 'engine-tied' $false ('hold-engine n''a pas démarré le moteur ({0}) : {1} {2}' -f $how, (Read-Shared $hold.Stdout), (Read-Shared $hold.Stderr))
    } else {
        $server = Get-Identity ([int]$lines['^PID\s+(\d+)\s*$'])
        if ($null -eq $server -or -not (Test-UnderTrial $server.Path)) {
            $where = '(processus absent)'
            if ($null -ne $server) { $where = $server.Path }
            $null = Stop-Own $hold.Identity
            Add-Step 'engine-tied' $false ('Le processus annoncé n''est pas un llama-server du dossier de l''essai : {0}' -f $where)
        } else {
            $script:Identities.Add($server)
            $how = Stop-Own $hold.Identity
            $seconds = $null
            if ($how -eq 'arrêté') { $seconds = Wait-Gone $server 10 }
            if ($how -ne 'arrêté') {
                $null = Stop-Own $server
                Add-Step 'engine-tied' $false ('Le programme n''a pas été tué par cet essai ({0}) : rien n''est prouvé.' -f $how)
            } elseif ($null -eq $seconds) {
                $null = Stop-Own $server
                Add-Step 'engine-tied' $false ('llama-server (numéro {0}) est encore là 10 s après la mort du programme ({1}).' -f $server.ProcessId, $how)
            } else {
                Add-Step 'engine-tied' $true ('llama-server a disparu {0} s après la mort du programme ({1}).' -f $seconds, $how)
            }
        }
    }

    # ------------------------------------------------------------ 4. the child of the sandbox dies with the program
    $cacheDir = Join-Path $script:Trial 'hold-sandbox-cache'
    $hold = Start-Own 'hold-sandbox' ('hold-sandbox --dir {0}' -f (Quote $cacheDir))
    $parentPattern = '^PID\s+(\d+)\s*$'
    $childPattern = '^CHILD\s+(\d+)\s*$'
    $lines = Wait-ForLines $hold.Stdout @($parentPattern, $childPattern) 600 $hold.Process
    if ($null -eq $lines) {
        $how = Stop-Own $hold.Identity
        Add-Step 'child-tied' $false ('hold-sandbox n''a pas démarré l''enfant ({0}) : {1} {2}' -f $how, (Read-Shared $hold.Stdout), (Read-Shared $hold.Stderr))
    } else {
        $child = Get-Identity ([int]$lines[$childPattern])
        if ($null -eq $child -or ($child.Path -ine $script:Copy)) {
            $where = '(processus absent)'
            if ($null -ne $child) { $where = $child.Path }
            $null = Stop-Own $hold.Identity
            Add-Step 'child-tied' $false ('Le processus annoncé n''est pas l''enfant de la copie du programme : {0}' -f $where)
        } else {
            $script:Identities.Add($child)
            $how = Stop-Own $hold.Identity
            $seconds = $null
            if ($how -eq 'arrêté') { $seconds = Wait-Gone $child 10 }
            # No program may stay: any process whose program is our copy, whatever its number.
            $still = @(Get-CimInstance -ClassName Win32_Process -Filter 'Name = ''omnitalon.exe''' -ErrorAction Stop | Where-Object { [string]$_.ExecutablePath -ieq $script:Copy })
            if ($how -ne 'arrêté') {
                $null = Stop-Own $child
                Add-Step 'child-tied' $false ('Le parent n''a pas été tué par cet essai ({0}) : rien n''est prouvé.' -f $how)
            } elseif ($null -eq $seconds -or $still.Count -gt 0) {
                $null = Stop-Own $child
                $numbers = ($still | ForEach-Object { $_.ProcessId }) -join ', '
                Add-Step 'child-tied' $false ('L''enfant (numéro {0}) ou un autre omnitalon.exe reste après la mort du parent ({1}) : {2}' -f $child.ProcessId, $how, $numbers)
            } else {
                Add-Step 'child-tied' $true ('L''enfant a disparu {0} s après la mort du parent ({1}) ; aucun omnitalon.exe ne reste.' -f $seconds, $how)
            }
        }
    }

    # ------------------------------------------------------------ 5. what the system blocked meanwhile
    $since = $scriptStart.AddMinutes(-1)
    $blocks = [ordered]@{}
    $logs = @(
        @{ Name = 'Microsoft-Windows-CodeIntegrity/Operational'; Ids = @(3023, 3033, 3034, 3076, 3077, 3089) },
        @{ Name = 'Microsoft-Windows-Windows Defender/Operational'; Ids = @(1006, 1007, 1008, 1015, 1116, 1117, 1118, 1119, 1121, 1122, 1123, 1124) }
    )
    $unread = New-Object System.Collections.Generic.List[string]
    foreach ($log in $logs) {
        # Probe the log first: a refusal must not read as an empty log.
        try {
            $null = Get-WinEvent -LogName $log.Name -MaxEvents 1 -ErrorAction Stop
        } catch {
            if (-not ($_.FullyQualifiedErrorId -like 'NoMatchingEventsFound*')) {
                $blocks[$log.Name] = Get-ReadFailure $_
                $unread.Add($log.Name)
                continue
            }
        }
        try {
            $events = @(Get-WinEvent -FilterHashtable @{ LogName = $log.Name; StartTime = $since; Id = [int[]]$log.Ids } -MaxEvents 50 -ErrorAction Stop)
            $items = New-Object System.Collections.Generic.List[object]
            foreach ($entry in $events) {
                $message = [string]$entry.Message
                if ($message.Length -gt 400) { $message = $message.Substring(0, 400) + '…' }
                $items.Add([ordered]@{ time = $entry.TimeCreated.ToString('o'); id = $entry.Id; level = [string]$entry.LevelDisplayName; message = $message })
            }
            $blocks[$log.Name] = $items
        } catch {
            if ($_.FullyQualifiedErrorId -like 'NoMatchingEventsFound*') {
                $blocks[$log.Name] = @()
            } else {
                $blocks[$log.Name] = Get-ReadFailure $_
                $unread.Add($log.Name)
            }
        }
    }
    $script:Result['blocks'] = $blocks
    $count = 0
    foreach ($name in $blocks.Keys) { if ($blocks[$name] -is [System.Collections.Generic.List[object]]) { $count += $blocks[$name].Count } }
    # A block is information for the reader, not a failure of this script: the checks above say what did not work. Without
    # a readable log nothing is proved, and the step says so.
    if ($unread.Count -eq 0) {
        Add-Step 'blocks' $true ('{0} événements de blocage depuis le début de l''essai (détail dans le fichier JSON).' -f $count)
    } else {
        Add-Step 'blocks' 'skipped' ('Journaux non lus : {0} ; {1} événements dans les autres.' -f ($unread -join ', '), $count)
    }
} catch {
    $script:Result['error'] = $_.Exception.Message
    $script:Failed = $true
    Write-Host ('ÉCHEC   {0}' -f $_.Exception.Message)
} finally {
    # Only processes started by this script, found again by number and by the program they run.
    foreach ($tracked in $script:Identities) {
        try { $null = Stop-Own $tracked } catch { Write-Host ('Arrêt d''un processus impossible : {0}' -f $_.Exception.Message) }
    }
    try {
        $script:Result['finished'] = (Get-Date).ToString('o')
        $script:Result['failed'] = $script:Failed
        $script:Result['cleanup'] = 'en cours'
        if ($script:OutFile -ne '') { Write-Result }
    } catch {
        Write-Host ('Écriture du résultat impossible : {0}' -f $_.Exception.Message)
    }
    try {
        $script:Result['cleanup'] = Remove-Trial
    } catch {
        $script:Result['cleanup'] = ('erreur : {0}' -f $_.Exception.Message)
    }
    if ($script:Created -and $script:Result['cleanup'] -ne 'dossier effacé') {
        # A folder left behind fails the trial: the next run would not start from a clean machine.
        $script:Failed = $true
        $script:Result['failed'] = $true
    }
    Write-Host ('Nettoyage : {0}' -f $script:Result['cleanup'])
    try {
        if ($script:OutFile -ne '') { Write-Result; Write-Host ('Résultat : {0}' -f $script:OutFile) }
    } catch {
        Write-Host ('Écriture du résultat impossible : {0}' -f $_.Exception.Message)
    }
}

if ($script:Failed) { $exitCode = 1 } else { $exitCode = 0 }
exit $exitCode
