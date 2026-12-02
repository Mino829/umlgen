[CmdletBinding()]
param(
    [string]$Version = 'latest',

    [string]$InstallDir = (Join-Path $env:LOCALAPPDATA 'Programs\umlgen'),

    # Offline candidate directory containing the native ZIP and SHA256SUMS.txt.
    # Requires an explicit stable or prerelease -Version; never downloads.
    [string]$ArchiveDirectory,

    [switch]$InstallPlantUML,

    [switch]$SkipPathUpdate,

    [string]$GitHubToken = $env:GITHUB_TOKEN,

    # PlantUML release for -InstallPlantUML. Omitted, the pinned release below
    # is installed. Another release also needs -PlantUMLSha256: the SHA-256 of
    # its native-plantuml-windows-amd64-<version>.zip.
    [string]$PlantUMLVersion,

    [string]$PlantUMLSha256
)

# PlantUML native renderer installed by -InstallPlantUML, the release that the
# reusable PR workflow also pins. Change the version and digest together.
$pinnedPlantUMLVersion = '1.2026.6'
$pinnedPlantUMLSha256 = 'a27961a865880a1a91db77fd196f317128732d668e6e20c4c20dc6f633b32e9f'

Set-StrictMode -Version Latest
$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'
[Net.ServicePointManager]::SecurityProtocol = [Net.SecurityProtocolType]::Tls12

$downloadHeaders = @{
    Accept = 'application/vnd.github+json'
    'User-Agent' = 'umlgen-windows-installer'
}
$apiHeaders = $downloadHeaders.Clone()
if (-not [string]::IsNullOrWhiteSpace($GitHubToken)) {
    $apiHeaders.Authorization = "Bearer $GitHubToken"
}

function Get-GitHubRelease {
    param(
        [Parameter(Mandatory = $true)]
        [string]$Repository,

        [Parameter(Mandatory = $true)]
        [string]$RequestedVersion
    )

    if ($RequestedVersion -eq 'latest') {
        $releaseUrl = "https://api.github.com/repos/$Repository/releases/latest"
    }
    else {
        $tag = $RequestedVersion
        if (-not $tag.StartsWith('v')) {
            $tag = "v$tag"
        }
        $releaseUrl = "https://api.github.com/repos/$Repository/releases/tags/$tag"
    }

    return (Invoke-RestMethod -Uri $releaseUrl -Headers $apiHeaders)
}

function Get-ReleaseAsset {
    param(
        [Parameter(Mandatory = $true)]
        [object]$Release,

        [Parameter(Mandatory = $true)]
        [string]$NamePattern
    )

    $matchingAssets = @($Release.assets | Where-Object { $_.name -like $NamePattern })
    if ($matchingAssets.Count -ne 1) {
        throw "Expected one release asset matching '$NamePattern', found $($matchingAssets.Count)."
    }

    return $matchingAssets[0]
}

function Save-VerifiedDownload {
    param(
        [Parameter(Mandatory = $true)]
        [string]$Uri,

        [Parameter(Mandatory = $true)]
        [string]$ExpectedHash,

        [Parameter(Mandatory = $true)]
        [string]$Destination,

        [Parameter(Mandatory = $true)]
        [string]$Name
    )

    Invoke-WebRequest `
        -Uri $Uri `
        -Headers $downloadHeaders `
        -OutFile $Destination `
        -UseBasicParsing

    $actualHash = (Get-FileHash -LiteralPath $Destination -Algorithm SHA256).Hash
    if ($actualHash -ine $ExpectedHash) {
        throw "SHA-256 verification failed for '$Name'."
    }
}

function Save-VerifiedAsset {
    param(
        [Parameter(Mandatory = $true)]
        [object]$Asset,

        [Parameter(Mandatory = $true)]
        [string]$Destination
    )

    if (-not ($Asset.PSObject.Properties.Name -contains 'digest')) {
        throw "The release asset '$($Asset.name)' does not provide a digest."
    }

    $digest = [string]$Asset.digest
    if ($digest -notmatch '^sha256:([0-9a-fA-F]{64})$') {
        throw "The release asset '$($Asset.name)' does not provide a valid SHA-256 digest."
    }

    Save-VerifiedDownload `
        -Uri $Asset.browser_download_url `
        -ExpectedHash $Matches[1] `
        -Destination $Destination `
        -Name $Asset.name
}

function Get-NormalizedVersion {
    param([string]$RequestedVersion)

    $pattern = '\Av?(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(?:-([0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*))?(?:\+[0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*)?\z'
    if ($RequestedVersion -cnotmatch $pattern) {
        throw 'Invalid release version; expected a stable or prerelease SemVer version.'
    }
    $prerelease = $Matches[4]
    if ($prerelease) {
        foreach ($identifier in $prerelease.Split('.')) {
            if ($identifier -cmatch '\A0[0-9]+\z') {
                throw 'Invalid numeric prerelease identifier.'
            }
        }
    }
    return ($RequestedVersion -creplace '\Av', '')
}

function Save-LocalArchive {
    param([string]$Directory, [string]$ArchiveName, [string]$Destination)

    $archivePath = Join-Path $Directory $ArchiveName
    $checksumPath = Join-Path $Directory 'SHA256SUMS.txt'
    if (-not (Test-Path -LiteralPath $archivePath -PathType Leaf) -or
        -not (Test-Path -LiteralPath $checksumPath -PathType Leaf)) {
        throw "The archive directory must contain $ArchiveName and SHA256SUMS.txt."
    }
    # Snapshot both inputs so the checked ZIP is also the one we later read.
    Copy-Item -LiteralPath $archivePath -Destination $Destination
    $checksumSnapshot = Join-Path $tempDir 'SHA256SUMS.txt'
    Copy-Item -LiteralPath $checksumPath -Destination $checksumSnapshot
    $checksumCount = 0
    $expectedHash = ''
    foreach ($line in [IO.File]::ReadAllLines($checksumSnapshot)) {
        if ($line -cmatch '\A(\S+)[ \t]+\*?(\S+)\z') {
            $hash = $Matches[1]
            $name = $Matches[2]
            if ($name -ceq $ArchiveName) {
                $checksumCount++
                if ($hash -cnotmatch '\A[0-9a-fA-F]{64}\z') {
                    throw "Invalid SHA-256 checksum for $ArchiveName."
                }
                $expectedHash = $hash
            }
        }
        elseif ($line.Contains($ArchiveName)) {
            throw "Malformed SHA-256 checksum entry for $ArchiveName."
        }
    }
    if ($checksumCount -ne 1) {
        throw "Expected exactly one SHA-256 checksum for $ArchiveName."
    }
    $actualHash = (Get-FileHash -LiteralPath $Destination -Algorithm SHA256).Hash
    if ($actualHash -ine $expectedHash) {
        throw "SHA-256 verification failed for $ArchiveName."
    }
}

function Export-NativeZip {
    param(
        [string]$Archive,
        [string]$MemberName,
        [string]$DestinationDirectory,
        [switch]$IncludeDlls
    )

    Add-Type -AssemblyName System.IO.Compression.FileSystem
    $zip = [IO.Compression.ZipFile]::OpenRead($Archive)
    try {
        $executables = @($zip.Entries | Where-Object { $_.FullName -ieq $MemberName })
        if ($executables.Count -ne 1 -or $executables[0].FullName -cne $MemberName) {
            throw "Expected exactly one exact archive member '$MemberName'."
        }
        if (-not $IncludeDlls -and $zip.Entries.Count -ne 1) {
            throw 'The umlgen archive must contain only its native executable.'
        }
        $selected = @($executables[0])
        if ($IncludeDlls) {
            # Native PlantUML may ship sibling DLLs. Select only flat DLL
            # basenames, never archive paths or a second executable.
            $selected += @($zip.Entries | Where-Object {
                $_.FullName -cmatch '\A[A-Za-z0-9][A-Za-z0-9_.-]*\.[dD][lL][lL]\z'
            })
        }
        $names = [Collections.Generic.HashSet[string]]::new([StringComparer]::OrdinalIgnoreCase)
        foreach ($entry in $selected) {
            $unixType = ($entry.ExternalAttributes -shr 16) -band 0xF000
            if (-not $names.Add($entry.FullName) -or
                ($unixType -ne 0 -and $unixType -ne 0x8000) -or
                ($entry.ExternalAttributes -band 0x410) -ne 0 -or $entry.Length -eq 0) {
                throw 'The native archive contains a duplicate, link, directory, or empty file.'
            }
        }
        New-Item -ItemType Directory -Path $DestinationDirectory | Out-Null
        foreach ($entry in $selected) {
            $source = $entry.Open()
            try {
                $destination = [IO.File]::Open(
                    (Join-Path $DestinationDirectory $entry.FullName),
                    [IO.FileMode]::CreateNew, [IO.FileAccess]::Write, [IO.FileShare]::None)
                try { $source.CopyTo($destination) }
                finally { $destination.Dispose() }
            }
            finally { $source.Dispose() }
        }
    }
    finally { $zip.Dispose() }
}

if ($PSBoundParameters.ContainsKey('ArchiveDirectory')) {
    if ([string]::IsNullOrWhiteSpace($ArchiveDirectory) -or
        -not (Test-Path -LiteralPath $ArchiveDirectory -PathType Container)) {
        throw 'The archive directory does not exist.'
    }
    if (-not $PSBoundParameters.ContainsKey('Version') -or $Version -eq 'latest') {
        throw '-ArchiveDirectory requires an explicit release -Version.'
    }
    if ($InstallPlantUML) {
        throw '-InstallPlantUML is not available in offline archive mode.'
    }
}
if ($InstallPlantUML) {
    if (-not $PSBoundParameters.ContainsKey('PlantUMLVersion')) {
        $PlantUMLVersion = $pinnedPlantUMLVersion
    }
    $PlantUMLVersion = $PlantUMLVersion -creplace '\Av', ''
    if ($PlantUMLVersion -cnotmatch '\A[0-9]+\.[0-9]+\.[0-9]+\z') {
        throw 'Invalid -PlantUMLVersion; expected a release such as 1.2026.6.'
    }
    if (-not $PSBoundParameters.ContainsKey('PlantUMLSha256')) {
        if ($PlantUMLVersion -cne $pinnedPlantUMLVersion) {
            throw "A -PlantUMLVersion other than $pinnedPlantUMLVersion requires -PlantUMLSha256."
        }
        $PlantUMLSha256 = $pinnedPlantUMLSha256
    }
    if ($PlantUMLSha256 -cnotmatch '\A[0-9a-fA-F]{64}\z') {
        throw 'Invalid -PlantUMLSha256; expected 64 hexadecimal characters.'
    }
}
elseif ($PSBoundParameters.ContainsKey('PlantUMLVersion') -or
    $PSBoundParameters.ContainsKey('PlantUMLSha256')) {
    throw '-PlantUMLVersion and -PlantUMLSha256 require -InstallPlantUML.'
}
if ($Version -cne 'latest') {
    $requestedNumericVersion = Get-NormalizedVersion -RequestedVersion $Version
}


# Recorded in the install manifest when this installer added -InstallDir to
# the user Path; the uninstaller removes the entry only then. The colon keeps
# it apart from file names.
$userPathRecord = ':user-path'
# Recorded when upgrading an install from an older installer without a
# manifest: its PlantUML files are unknown, so the uninstaller keeps them and
# warns as it does for such installs.
$legacyInstallRecord = ':legacy-install'

function Read-UserPath {
    # Read the raw value: [Environment]::GetEnvironmentVariable expands
    # %VAR% references, which would turn them into fixed paths on write.
    $environmentKey = Get-Item -LiteralPath 'HKCU:\Environment'
    $userPath = [string]$environmentKey.GetValue('Path', '',
        [Microsoft.Win32.RegistryValueOptions]::DoNotExpandEnvironmentNames)
    return @($userPath.Split(';') | Where-Object { -not [string]::IsNullOrWhiteSpace($_) })
}

function Write-UserPath {
    param([string[]]$Entries)

    # REG_EXPAND_SZ keeps %VAR% entries dynamic, unlike SetEnvironmentVariable.
    Set-ItemProperty -LiteralPath 'HKCU:\Environment' -Name 'Path' -Value ($Entries -join ';') -Type ExpandString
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
}

function Test-UserPathEntry {
    param([string]$Entry, [string]$Directory)

    return [Environment]::ExpandEnvironmentVariables($Entry).TrimEnd('\') -ieq $Directory.TrimEnd('\')
}

function Read-InstalledFileManifest {
    param(
        [Parameter(Mandatory = $true)]
        [string]$Path
    )

    if (-not (Test-Path -LiteralPath $Path)) {
        return @()
    }
    if (-not (Test-Path -LiteralPath $Path -PathType Leaf)) {
        throw "The install manifest '$Path' must be a regular file."
    }
    $names = @()
    foreach ($line in [IO.File]::ReadAllLines($Path)) {
        if ([string]::IsNullOrWhiteSpace($line)) {
            continue
        }
        if ($line -cnotin $userPathRecord, $legacyInstallRecord -and
            $line -cnotmatch '\A[A-Za-z0-9](?:[A-Za-z0-9_.-]*[A-Za-z0-9_-])?\z') {
            throw "The install manifest '$Path' contains an invalid file name."
        }
        $names += $line
    }
    return $names
}

# PowerShell's location can differ from the process working directory used by
# System.IO; resolve once so staging and atomic replacement use the same path.
$InstallDir = $ExecutionContext.SessionState.Path.GetUnresolvedProviderPathFromPSPath($InstallDir)
$tempRoot = [IO.Path]::GetTempPath()
$tempDir = Join-Path $tempRoot ("umlgen-install-" + [Guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory -Path $tempDir -Force | Out-Null
$stagedInstall = $null

try {
    $archiveName = 'umlgen-windows-amd64.zip'
    $umlgenArchive = Join-Path $tempDir $archiveName
    if ($PSBoundParameters.ContainsKey('ArchiveDirectory')) {
        Write-Host 'Installing local umlgen...'
        $numericVersion = $requestedNumericVersion
        Save-LocalArchive -Directory $ArchiveDirectory -ArchiveName $archiveName -Destination $umlgenArchive
    }
    else {
        Write-Host 'Downloading umlgen...'
        $umlgenRelease = Get-GitHubRelease -Repository 'Mino829/umlgen' -RequestedVersion $Version
        $numericVersion = Get-NormalizedVersion -RequestedVersion $umlgenRelease.tag_name
        if ($Version -cne 'latest' -and $numericVersion -cne $requestedNumericVersion) {
            throw 'The release version does not match the requested version.'
        }
        $umlgenAsset = Get-ReleaseAsset -Release $umlgenRelease -NamePattern $archiveName
        if ($umlgenAsset.name -cne $archiveName) {
            throw 'The release asset name does not exactly match the native archive name.'
        }
        Save-VerifiedAsset -Asset $umlgenAsset -Destination $umlgenArchive
    }

    $umlgenExtractDir = Join-Path $tempDir 'umlgen'
    Export-NativeZip -Archive $umlgenArchive -MemberName 'umlgen-windows-amd64.exe' `
        -DestinationDirectory $umlgenExtractDir
    $umlgenSource = Join-Path $umlgenExtractDir 'umlgen-windows-amd64.exe'
    $versionOutput = @(& $umlgenSource version)
    if ($LASTEXITCODE -ne 0 -or $versionOutput.Count -ne 1 -or
        $versionOutput[0] -cne "umlgen version $numericVersion") {
        throw 'The archive executable version does not match the requested release.'
    }

    if ($InstallPlantUML) {
        Write-Host "Downloading PlantUML $PlantUMLVersion native renderer..."
        $plantUMLArchiveName = "native-plantuml-windows-amd64-$PlantUMLVersion.zip"
        $plantUMLArchive = Join-Path $tempDir 'plantuml.zip'
        Save-VerifiedDownload `
            -Uri "https://github.com/plantuml/plantuml/releases/download/v$PlantUMLVersion/$plantUMLArchiveName" `
            -ExpectedHash $PlantUMLSha256 `
            -Destination $plantUMLArchive `
            -Name $plantUMLArchiveName

        $plantUMLExtractDir = Join-Path $tempDir 'plantuml'
        Export-NativeZip -Archive $plantUMLArchive -MemberName 'plantuml.exe' `
            -DestinationDirectory $plantUMLExtractDir -IncludeDlls
    }

    # The uninstaller deletes only files listed here (plus umlgen.exe), so a
    # shared -InstallDir keeps unrelated files. Keep earlier entries: a
    # reinstall without -InstallPlantUML leaves those files in place.
    $manifestPath = Join-Path $InstallDir '.umlgen-files.txt'
    $installedFiles = [Collections.Generic.SortedSet[string]]::new([StringComparer]::OrdinalIgnoreCase)
    foreach ($name in @(Read-InstalledFileManifest -Path $manifestPath)) {
        [void]$installedFiles.Add($name)
    }
    # Older installers wrote umlgen.exe without a manifest and always added
    # -InstallDir to the user Path.
    $legacyInstall = -not (Test-Path -LiteralPath $manifestPath) -and
        (Test-Path -LiteralPath (Join-Path $InstallDir 'umlgen.exe') -PathType Leaf)
    if ($legacyInstall) {
        [void]$installedFiles.Add($legacyInstallRecord)
    }
    [void]$installedFiles.Add('umlgen.exe')

    # Stage on the destination filesystem. Replace is atomic for an existing
    # executable, so validation/copy errors leave the previous install intact.
    New-Item -ItemType Directory -Path $InstallDir -Force | Out-Null
    $target = Join-Path $InstallDir 'umlgen.exe'
    if (Test-Path -LiteralPath $target) {
        $targetInfo = Get-Item -LiteralPath $target -Force
        if (($targetInfo.Attributes -band ([IO.FileAttributes]::Directory -bor [IO.FileAttributes]::ReparsePoint)) -ne 0) {
            throw 'The install target must be a regular file.'
        }
    }
    $stagedInstall = Join-Path $InstallDir ('.umlgen-install-' + [Guid]::NewGuid().ToString('N') + '.tmp')
    Copy-Item -LiteralPath $umlgenSource -Destination $stagedInstall
    if ([IO.File]::Exists($target)) {
        # PowerShell converts $null to '' for string arguments, which Replace
        # rejects; [NullString]::Value passes a real null (no backup file).
        [IO.File]::Replace($stagedInstall, $target, [NullString]::Value)
    }
    else {
        [IO.File]::Move($stagedInstall, $target)
    }
    $stagedInstall = $null

    # Overwrite only PlantUML files this installer recorded earlier. Files the
    # user placed there stay untouched; skip the whole set so new DLLs never
    # land next to another plantuml.exe.
    $installedPlantUML = $false
    if ($InstallPlantUML) {
        $plantUMLFiles = @(Get-ChildItem -LiteralPath $plantUMLExtractDir -File)
        $foreignFiles = @(
            $plantUMLFiles | Where-Object {
                -not $installedFiles.Contains($_.Name) -and
                    (Test-Path -LiteralPath (Join-Path $InstallDir $_.Name))
            } | ForEach-Object Name
        )
        if ($foreignFiles.Count -gt 0) {
            Write-Warning "Skipped PlantUML because '$InstallDir' already contains files not installed by umlgen: $($foreignFiles -join ', ')."
        }
        else {
            $plantUMLFiles | Copy-Item -Destination $InstallDir -Force
            foreach ($file in $plantUMLFiles) {
                [void]$installedFiles.Add($file.Name)
            }
            $installedPlantUML = $true
        }
    }

    # Record the Path entry before adding it: if the manifest write fails the
    # Path is untouched, and an entry that was already there stays the user's,
    # except for an older install, whose installer added it.
    $userPathEntries = @()
    $addPathEntry = $false
    if (-not $SkipPathUpdate -or $legacyInstall) {
        $userPathEntries = @(Read-UserPath)
        $onUserPath = @($userPathEntries | Where-Object { Test-UserPathEntry -Entry $_ -Directory $InstallDir }).Count -ne 0
        $addPathEntry = -not $SkipPathUpdate -and -not $onUserPath
        if ($addPathEntry -or ($legacyInstall -and $onUserPath)) {
            [void]$installedFiles.Add($userPathRecord)
        }
    }

    $stagedInstall = Join-Path $InstallDir ('.umlgen-install-' + [Guid]::NewGuid().ToString('N') + '.tmp')
    [IO.File]::WriteAllLines($stagedInstall, [string[]]@($installedFiles))
    if ([IO.File]::Exists($manifestPath)) {
        [IO.File]::Replace($stagedInstall, $manifestPath, [NullString]::Value)
    }
    else {
        [IO.File]::Move($stagedInstall, $manifestPath)
    }
    $stagedInstall = $null

    if ($addPathEntry) {
        Write-UserPath -Entries ($userPathEntries + $InstallDir)
    }

    if (-not $SkipPathUpdate) {
        $env:Path = "$InstallDir;$env:Path"
    }
    Write-Host ''
    Write-Host "Installed umlgen v$numericVersion in:"
    Write-Host "  $InstallDir"
    if ($installedPlantUML) {
        Write-Host 'PlantUML SVG rendering is also installed.'
    }
    if (-not $SkipPathUpdate) {
        Write-Host 'Open a new PowerShell window, then run: umlgen version'
    }
}
finally {
    if ($stagedInstall -and (Test-Path -LiteralPath $stagedInstall)) {
        Remove-Item -LiteralPath $stagedInstall -Force -ErrorAction SilentlyContinue
    }
    $fullTempDir = [IO.Path]::GetFullPath($tempDir)
    $fullTempRoot = [IO.Path]::GetFullPath($tempRoot)
    if ($fullTempDir.StartsWith($fullTempRoot, [StringComparison]::OrdinalIgnoreCase) -and
        (Split-Path $fullTempDir -Leaf) -like 'umlgen-install-*') {
        Remove-Item -LiteralPath $fullTempDir -Recurse -Force -ErrorAction SilentlyContinue
    }
}
