#Requires -Version 7.0
param(
    [string]$OutDir,
    [switch]$SkipInstaller,
    [ValidateRange(1, 20)]
    [int]$KeepReleases = 1
)
$ErrorActionPreference = 'Stop'
$repo = Split-Path $PSScriptRoot
$revision = git -C $repo rev-parse HEAD
if ($LASTEXITCODE -ne 0) { throw 'Run from a Git checkout.' }
if (git -C $repo status --porcelain) { throw 'Commit the source before building a snapshot.' }
$managedOut = -not $OutDir
if ($managedOut) { $OutDir = Join-Path $repo "build.noindex/release-$($revision.Substring(0,12))" }
$OutDir = [IO.Path]::GetFullPath($OutDir)
$outExisted = Test-Path $OutDir
$succeeded = $false
$tempRoot = Join-Path $env:TEMP "jvideo-build"
$work = Join-Path $tempRoot "jvideo-build-$([Guid]::NewGuid().ToString('N'))"
New-Item -ItemType Directory -Path $work -Force | Out-Null
try {
    git -C $repo archive --format=zip -o (Join-Path $work 'source.zip') $revision
    if ($LASTEXITCODE -ne 0) { throw 'Cannot archive the source commit.' }
    $source = Join-Path $work 'source'
    Expand-Archive (Join-Path $work 'source.zip') $source
    Push-Location $source
    try {
        $mygoCfg = Get-Content mygo.json -Raw -Encoding utf8 | ConvertFrom-Json
        $version = if ($mygoCfg.version) { $mygoCfg.version } else { '0.1.0' }
        $buildArgs = @('tool','mygo','build','-platform','windows/amd64','-skip-installer','-o',$OutDir)
        & go @buildArgs
        if ($LASTEXITCODE -ne 0) { throw 'Windows build failed.' }
        if (-not $SkipInstaller) {
            $stageDir = Join-Path $OutDir 'windows-amd64'
            $setupExe = Join-Path $stageDir "jvideo-setup-$version-amd64.exe"
            & go run ./cmd/pack-installer -stage $stageDir -version $version -arch amd64 -out $setupExe
            if ($LASTEXITCODE -ne 0) { throw 'Windows installer packaging failed.' }
        }
    } finally { Pop-Location }
    $succeeded = $true
    if ($managedOut) {
        $buildRoot = Join-Path $repo 'build.noindex'
        $oldReleases = Get-ChildItem -Path $buildRoot -Directory -Filter 'release-*' -ErrorAction SilentlyContinue |
            Where-Object { $_.FullName -ne $OutDir } |
            Sort-Object LastWriteTimeUtc -Descending |
            Select-Object -Skip ([Math]::Max(0, $KeepReleases - 1))
        foreach ($old in $oldReleases) {
            Remove-Item $old.FullName -Recurse -Force
        }
    }
    Write-Host "Source commit: $revision"
    Write-Host "Artifacts: $OutDir/windows-amd64"
} finally {
    Remove-Item $work -Recurse -Force
    if (-not $succeeded -and $managedOut -and -not $outExisted -and (Test-Path $OutDir)) {
        Remove-Item $OutDir -Recurse -Force
    }
}
