# irm https://room.cobanov.dev/install.ps1 | iex
& {
    $ErrorActionPreference = 'Stop'
    $ProgressPreference = 'SilentlyContinue'
    $version = 'v0.2.0'
    $url = "https://room.cobanov.dev/dl/$version"
    $cpu = $env:PROCESSOR_ARCHITEW6432
    if (!$cpu) { $cpu = $env:PROCESSOR_ARCHITECTURE }
    switch ($cpu) {
        'AMD64' { $arch = 'amd64' }
        'ARM64' { $arch = 'arm64' }
        default { throw 'room requires Windows x64 or ARM64.' }
    }
    $file = "room-windows-$arch.exe"
    $dir = $env:INSTALL_DIR
    if (!$dir) { $dir = Join-Path $env:LOCALAPPDATA 'Programs\room' }
    if (![IO.Path]::IsPathRooted($dir)) { throw 'INSTALL_DIR must be absolute.' }
    [void][IO.Directory]::CreateDirectory($dir)
    $dest = Join-Path $dir 'room.exe'
    $stamp = Join-Path $dir '.room.sha256'
    foreach ($target in @($dest,$stamp)) {
        if (Test-Path -LiteralPath $target) {
            $item = Get-Item -Force -LiteralPath $target
            if ($item.PSIsContainer -or ($item.Attributes -band [IO.FileAttributes]::ReparsePoint)) {
                throw "Keeping existing link or directory $target."
            }
        }
    }
    if (Test-Path -LiteralPath $dest) {
        if (!(Test-Path -LiteralPath $stamp) -or
            (Get-FileHash -LiteralPath $dest -Algorithm SHA256).Hash -ne [IO.File]::ReadAllText($stamp).Trim()) {
            throw "Keeping existing $dest. Rename it or choose another INSTALL_DIR."
        }
    }
    $tmp = Join-Path $dir ("room-" + [guid]::NewGuid().ToString('N') + '.exe')
    try {
        Write-Host "Installing room $version (windows/$arch)"
        $sums = Invoke-RestMethod "$url/SHA256SUMS"
        $pattern = '(?m)^([a-f0-9]{64})  ' + [regex]::Escape($file) + '\r?$'
        $hits = [regex]::Matches([string]$sums,$pattern)
        if ($hits.Count -ne 1) { throw 'Missing or ambiguous checksum.' }
        $expected = $hits[0].Groups[1].Value
        Invoke-WebRequest -UseBasicParsing "$url/$file" -OutFile $tmp
        if ((Get-FileHash -LiteralPath $tmp -Algorithm SHA256).Hash -ne $expected) { throw 'SHA-256 mismatch.' }
        if ((& $tmp --version) -ne "room $version") { throw 'Version mismatch.' }
        if ([IO.File]::Exists($dest)) { [IO.File]::Replace($tmp,$dest,"$tmp.old"); [IO.File]::Delete("$tmp.old") }
        else { [IO.File]::Move($tmp,$dest) }
        [IO.File]::WriteAllText($stamp,$expected)
    } finally {
        if ([IO.File]::Exists($tmp)) { [IO.File]::Delete($tmp) }
    }
    if (!$env:INSTALL_DIR) {
        $userPath = [Environment]::GetEnvironmentVariable('Path','User')
        if (($userPath -split ';') -notcontains $dir) {
            [Environment]::SetEnvironmentVariable('Path',("$dir;" + $userPath),'User')
        }
        if (($env:Path -split ';') -notcontains $dir) { $env:Path = "$dir;" + $env:Path }
    }
    Write-Host "Installed $dest - SHA-256 verified"
    Write-Host 'room          Create a room'
    Write-Host 'room j        Join privately'
    Write-Host 'room --help   All commands'
}
