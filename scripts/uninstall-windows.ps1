[CmdletBinding(SupportsShouldProcess = $true, ConfirmImpact = 'Medium')]
param(
    [string]$InstallDir = (Join-Path $env:LOCALAPPDATA 'Programs\umlgen'),

    [switch]$SkipPathUpdate
)

Set-StrictMode -Version Latest
$ErrorActionPreference = 'Stop'

# Written by install-windows.ps1: one flat file name per installed file, plus
# this record when the installer added -InstallDir to the user Path, and this
# record when it upgraded an install made by an older installer.
$manifestName = '.umlgen-files.txt'
$userPathRecord = ':user-path'
$legacyInstallRecord = ':legacy-install'

# Resolve like the installer: relative to the PowerShell location, which
# Set-Location changes without moving the process directory used by System.IO.
$fullInstallDir = [IO.Path]::GetFullPath(
    $ExecutionContext.SessionState.Path.GetUnresolvedProviderPathFromPSPath($InstallDir)).TrimEnd('\')
$driveRoot = [IO.Path]::GetPathRoot($fullInstallDir).TrimEnd('\')
$userProfile = [IO.Path]::GetFullPath($env:USERPROFILE).TrimEnd('\')

if ($fullInstallDir.Length -lt 8 -or
    $fullInstallDir -ieq $driveRoot -or
    $fullInstallDir -ieq $userProfile) {
    throw "Refusing to remove unsafe install directory '$fullInstallDir'."
}

# -InstallDir may be shared with other tools, so delete only the files the
# installer wrote. Installs from older installers have no manifest;
# umlgen.exe is the only file name known to be ours there, and those
# installers always added -InstallDir to the user Path.
$installedFiles = @('umlgen.exe')
$manifestPath = Join-Path $fullInstallDir $manifestName
$hasManifest = Test-Path -LiteralPath $manifestPath
$installerAddedPath = -not $hasManifest
$legacyInstall = -not $hasManifest
if ($hasManifest) {
    if (-not (Test-Path -LiteralPath $manifestPath -PathType Leaf)) {
        throw "The install manifest '$manifestPath' must be a regular file."
    }
    foreach ($line in [IO.File]::ReadAllLines($manifestPath)) {
        if ([string]::IsNullOrWhiteSpace($line)) {
            continue
        }
        if ($line -ceq $userPathRecord) {
            $installerAddedPath = $true
            continue
        }
        if ($line -ceq $legacyInstallRecord) {
            $legacyInstall = $true
            continue
        }
        if ($line -cnotmatch '\A[A-Za-z0-9](?:[A-Za-z0-9_.-]*[A-Za-z0-9_-])?\z') {
            throw "Refusing to use install manifest '$manifestPath': invalid file name."
        }
        $installedFiles += $line
    }
}

$keptInstallDir = $false
if (Test-Path -LiteralPath $fullInstallDir -PathType Container) {
    if ($PSCmdlet.ShouldProcess($fullInstallDir, 'Remove umlgen installation')) {
        foreach ($name in $installedFiles) {
            $path = Join-Path $fullInstallDir $name
            if (Test-Path -LiteralPath $path -PathType Leaf) {
                Remove-Item -LiteralPath $path -Force -Confirm:$false
            }
        }
        if ($hasManifest) {
            Remove-Item -LiteralPath $manifestPath -Force -Confirm:$false
        }
        if ($legacyInstall -and (Test-Path -LiteralPath (Join-Path $fullInstallDir 'plantuml.exe') -PathType Leaf)) {
            Write-Warning "An older installer did not record its PlantUML files, so they were kept. Delete them from '$fullInstallDir' manually if they are no longer needed."
        }

        if (@(Get-ChildItem -LiteralPath $fullInstallDir -Force).Count -eq 0) {
            Remove-Item -LiteralPath $fullInstallDir -Force -Confirm:$false
        }
        else {
            $keptInstallDir = $true
        }
    }
}

$pathUpdated = $false
$keptPathEntry = $false
if (-not $SkipPathUpdate) {
    # Read the raw value: [Environment]::GetEnvironmentVariable expands
    # %VAR% references, which would turn them into fixed paths on write.
    $environmentKey = Get-Item -LiteralPath 'HKCU:\Environment'
    $currentUserPath = [string]$environmentKey.GetValue('Path', '',
        [Microsoft.Win32.RegistryValueOptions]::DoNotExpandEnvironmentNames)
    $entries = @($currentUserPath.Split(';') | Where-Object { -not [string]::IsNullOrWhiteSpace($_) })
    $remainingEntries = @(
        $entries | Where-Object {
            [Environment]::ExpandEnvironmentVariables($_).TrimEnd('\') -ine $fullInstallDir
        }
    )
    if ($remainingEntries.Count -ne $entries.Count) {
        if (-not $installerAddedPath) {
            $keptPathEntry = $true
        }
        elseif ($PSCmdlet.ShouldProcess('user Path', "Remove '$fullInstallDir'")) {
            # REG_EXPAND_SZ keeps %VAR% entries dynamic, unlike SetEnvironmentVariable.
            Set-ItemProperty -LiteralPath 'HKCU:\Environment' -Name 'Path' `
                -Value ($remainingEntries -join ';') -Type ExpandString -Confirm:$false
            # Registry writes do not notify Explorer; broadcast like
            # SetEnvironmentVariable so newly opened windows see the change.
            if (-not ('UmlgenSetup.NativeMethods' -as [type])) {
                Add-Type -Namespace UmlgenSetup -Name NativeMethods -MemberDefinition @'
[DllImport("user32.dll", CharSet = CharSet.Unicode, SetLastError = true)]
public static extern IntPtr SendMessageTimeout(IntPtr hWnd, uint Msg, UIntPtr wParam, string lParam, uint fuFlags, uint uTimeout, out UIntPtr lpdwResult);
'@
            }
            $result = [UIntPtr]::Zero
            [void][UmlgenSetup.NativeMethods]::SendMessageTimeout([IntPtr]0xffff, 0x1a, [UIntPtr]::Zero, 'Environment', 2, 5000, [ref]$result)
            $pathUpdated = $true
        }
    }
}

Write-Host "Removed umlgen from: $fullInstallDir"
if ($keptInstallDir) {
    Write-Host 'Kept the directory because it contains files not installed by umlgen.'
}
if ($keptPathEntry) {
    Write-Host 'Kept the directory in the user Path because the installer did not add it.'
}
if ($pathUpdated) {
    Write-Host 'Open a new PowerShell window to refresh PATH.'
}
