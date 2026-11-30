[CmdletBinding(SupportsShouldProcess = $true, ConfirmImpact = 'Medium')]
param(
    [string]$InstallDir = (Join-Path $env:LOCALAPPDATA 'Programs\umlgen'),

    [switch]$SkipPathUpdate
)

Set-StrictMode -Version Latest
$ErrorActionPreference = 'Stop'

# Written by install-windows.ps1: one flat file name per installed file.
$manifestName = '.umlgen-files.txt'

$fullInstallDir = [IO.Path]::GetFullPath($InstallDir).TrimEnd('\')
$driveRoot = [IO.Path]::GetPathRoot($fullInstallDir).TrimEnd('\')
$userProfile = [IO.Path]::GetFullPath($env:USERPROFILE).TrimEnd('\')

if ($fullInstallDir.Length -lt 8 -or
    $fullInstallDir -ieq $driveRoot -or
    $fullInstallDir -ieq $userProfile) {
    throw "Refusing to remove unsafe install directory '$fullInstallDir'."
}

$keptInstallDir = $false
if (Test-Path -LiteralPath $fullInstallDir -PathType Container) {
    if ($PSCmdlet.ShouldProcess($fullInstallDir, 'Remove umlgen installation')) {
        # -InstallDir may be shared with other tools, so delete only the files
        # the installer wrote. Installs from older installers have no manifest;
        # umlgen.exe is the only file name known to be ours there.
        $installedFiles = @('umlgen.exe')
        $manifestPath = Join-Path $fullInstallDir $manifestName
        $hasManifest = Test-Path -LiteralPath $manifestPath
        if ($hasManifest) {
            if (-not (Test-Path -LiteralPath $manifestPath -PathType Leaf)) {
                throw "The install manifest '$manifestPath' must be a regular file."
            }
            foreach ($line in [IO.File]::ReadAllLines($manifestPath)) {
                if ([string]::IsNullOrWhiteSpace($line)) {
                    continue
                }
                if ($line -cnotmatch '\A[A-Za-z0-9](?:[A-Za-z0-9_.-]*[A-Za-z0-9_-])?\z') {
                    throw "Refusing to use install manifest '$manifestPath': invalid file name."
                }
                $installedFiles += $line
            }
        }

        foreach ($name in $installedFiles) {
            $path = Join-Path $fullInstallDir $name
            if (Test-Path -LiteralPath $path -PathType Leaf) {
                Remove-Item -LiteralPath $path -Force -Confirm:$false
            }
        }
        if ($hasManifest) {
            Remove-Item -LiteralPath $manifestPath -Force -Confirm:$false
        }
        elseif (Test-Path -LiteralPath (Join-Path $fullInstallDir 'plantuml.exe') -PathType Leaf) {
            Write-Warning "No install manifest was found, so only umlgen.exe was removed. Delete PlantUML files installed by an older installer from '$fullInstallDir' manually if they are no longer needed."
        }

        if (@(Get-ChildItem -LiteralPath $fullInstallDir -Force).Count -eq 0) {
            Remove-Item -LiteralPath $fullInstallDir -Force -Confirm:$false
        }
        else {
            $keptInstallDir = $true
        }
    }
}

if (-not $SkipPathUpdate) {
    $currentUserPath = [Environment]::GetEnvironmentVariable('Path', 'User')
    if (-not [string]::IsNullOrWhiteSpace($currentUserPath)) {
        $remainingEntries = @(
            $currentUserPath.Split(';') |
                Where-Object {
                    -not [string]::IsNullOrWhiteSpace($_) -and
                    $_.TrimEnd('\') -ine $fullInstallDir
                }
        )
        [Environment]::SetEnvironmentVariable('Path', ($remainingEntries -join ';'), 'User')
    }
}

Write-Host "Removed umlgen from: $fullInstallDir"
if ($keptInstallDir) {
    Write-Host 'Kept the directory because it contains files not installed by umlgen.'
}
if (-not $SkipPathUpdate) {
    Write-Host 'Open a new PowerShell window to refresh PATH.'
}
