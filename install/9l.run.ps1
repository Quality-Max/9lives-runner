# Install a pinned 9lives Go runner from the official GitHub release.
[CmdletBinding()]
param(
    [string] $Version = $env:NINELIVES_VERSION,
    [string] $InstallDir = $env:NINELIVES_INSTALL_DIR
)

$ErrorActionPreference = 'Stop'
if ($env:OS -ne 'Windows_NT') { throw '9lives: this installer requires Windows' }
if ($Version -cnotmatch '\Av(?:0|[1-9][0-9]*)\.(?:0|[1-9][0-9]*)\.(?:0|[1-9][0-9]*)(?:-beta\.[1-9][0-9]*)?\z') {
    throw '9lives: set NINELIVES_VERSION or pass -Version with an exact tag such as v0.8.3'
}
$Arch = switch ([System.Runtime.InteropServices.RuntimeInformation]::OSArchitecture.ToString()) {
    'X64' { 'amd64' }
    'Arm64' { 'arm64' }
    default { throw '9lives: supported Windows architectures are amd64 and arm64' }
}
if (-not $InstallDir) { $InstallDir = Join-Path $env:LOCALAPPDATA '9lives-runner' }
if ($InstallDir -notmatch '^(?:[a-zA-Z]:[\\/]|\\\\[^\\]+\\[^\\]+)') {
    throw '9lives: NINELIVES_INSTALL_DIR must be an absolute directory path'
}

$Bundle = "9l-windows-$Arch"
$Archive = "$Bundle.zip"
$Release = "https://github.com/Quality-Max/9lives-runner/releases/download/$Version"
$Destination = Join-Path $InstallDir "$Version-$Bundle"
$Files = @('9l.exe', 'LICENSE', 'NOTICE', 'THIRD-PARTY-NOTICES.txt')
$Stage = Join-Path $InstallDir ('.download-' + [guid]::NewGuid().ToString('N'))
$Candidate = Join-Path $Stage 'verified'
Add-Type -AssemblyName System.IO.Compression.FileSystem

[Console]::Error.WriteLine("9lives: downloading and verifying $Version ($Archive)")
try {
    [IO.Directory]::CreateDirectory($Candidate) | Out-Null
    $Manifest = Join-Path $Stage 'SHA256SUMS'
    $ArchivePath = Join-Path $Stage $Archive
    $Curl = Join-Path $env:SystemRoot 'System32\curl.exe'
    foreach ($Download in @('SHA256SUMS', $Archive)) {
        $Limit = if ($Download -eq 'SHA256SUMS') { 64KB } else { 64MB }
        $Path = Join-Path $Stage $Download
        & $Curl -q --proto '=https' --proto-redir '=https' --tlsv1.2 --connect-timeout 15 --max-time 120 --max-filesize $Limit -fsSL "$Release/$Download" -o $Path
        if ($LASTEXITCODE -ne 0) { throw "9lives: could not download $Download for $Version" }
        if ((Get-Item -LiteralPath $Path).Length -gt $Limit) { throw "9lives: $Download exceeds size limit" }
    }

    $Pattern = '\A([0-9a-f]{64})  ' + [regex]::Escape($Archive) + '\z'
    $MatchesForArchive = @((Get-Content -Raw -LiteralPath $Manifest) -split "`n" |
        Where-Object { ($_ -split '\s+')[1] -ceq $Archive })
    if ($MatchesForArchive.Count -ne 1 -or $MatchesForArchive[0] -cnotmatch $Pattern) {
        throw "9lives: expected exactly one valid checksum for $Archive"
    }
    $Expected = $MatchesForArchive[0].Substring(0, 64)
    if ((Get-FileHash -LiteralPath $ArchivePath -Algorithm SHA256).Hash -ne $Expected) {
        throw "9lives: release checksum mismatch for $Archive"
    }

    $Zip = [IO.Compression.ZipFile]::OpenRead($ArchivePath)
    try {
        $Seen = [Collections.Generic.HashSet[string]]::new([StringComparer]::Ordinal)
        $Written = 0
        foreach ($Entry in $Zip.Entries) {
            $Type = ($Entry.ExternalAttributes -shr 16) -band 0xF000
            if (-not $Seen.Add($Entry.FullName)) { throw '9lives: duplicate archive member' }
            if ($Entry.FullName -ceq "$Bundle/" -and $Entry.Length -eq 0 -and $Type -in @(0, 0x4000)) { continue }
            if ($Entry.FullName -cnotin @($Files | ForEach-Object { "$Bundle/$_" }) -or
                $Entry.Length -le 0 -or $Entry.Length -gt 64MB -or $Type -notin @(0, 0x8000) -or
                ($Entry.ExternalAttributes -band 0x410)) {
                throw '9lives: unexpected or unsafe release archive member'
            }
            $Target = Join-Path $Candidate $Entry.Name
            [IO.Compression.ZipFileExtensions]::ExtractToFile($Entry, $Target, $false)
            $Written++
        }
        if ($Written -ne $Files.Count) { throw '9lives: release archive is incomplete' }
    } finally {
        $Zip.Dispose()
    }
    $Identity = @(& (Join-Path $Candidate '9l.exe') --version)
    if ($LASTEXITCODE -ne 0 -or $Identity.Count -ne 1 -or $Identity[0] -cne "9l $($Version.Substring(1)) (Go runner)") {
        throw "9lives: release binary version does not match $Version"
    }

    try {
        [IO.Directory]::Move($Candidate, $Destination)
    } catch [IO.IOException] {
        $Existing = Get-Item -LiteralPath $Destination -ErrorAction SilentlyContinue
        if (-not $Existing -or -not $Existing.PSIsContainer -or ($Existing.Attributes -band [IO.FileAttributes]::ReparsePoint)) {
            throw
        }
        foreach ($File in $Files) {
            $Installed = Get-Item -LiteralPath (Join-Path $Destination $File) -ErrorAction SilentlyContinue
            if (-not $Installed -or $Installed.PSIsContainer -or ($Installed.Attributes -band [IO.FileAttributes]::ReparsePoint) -or
                (Get-FileHash -LiteralPath $Installed.FullName).Hash -ne (Get-FileHash -LiteralPath (Join-Path $Candidate $File)).Hash) {
                throw "9lives: $Destination already exists with different contents; choose a different installation directory"
            }
        }
    }
} finally {
    if (Test-Path -LiteralPath $Stage) { Remove-Item -LiteralPath $Stage -Recurse -Force }
}

Write-Output "Installed: $Identity"
$QuotedDestination = $Destination.Replace("'", "''")
Write-Output "To select this install in your current shell:"
Write-Output ('  $env:PATH = ''{0}'' + '';'' + $env:PATH' -f $QuotedDestination)
