# Verify this script against a trusted copy of the release README.
& {
    $ErrorActionPreference = 'Stop'
    $ProgressPreference = 'SilentlyContinue'
    $version = 'v0.5.0'
    $url = "https://parley.cobanov.dev/dl/$version"
    $cpu = $env:PROCESSOR_ARCHITEW6432
    if (!$cpu) { $cpu = $env:PROCESSOR_ARCHITECTURE }
    switch ($cpu) {
        'AMD64' { $arch = 'amd64' }
        'ARM64' { $arch = 'arm64' }
        default { throw 'parley requires Windows x64 or ARM64.' }
    }
    $file = "parley-windows-$arch.exe"
    $dir = $env:INSTALL_DIR
    if (!$dir) { $dir = Join-Path $env:LOCALAPPDATA 'Programs\parley' }
    if ($dir -notmatch '^[A-Za-z]:[\\/]' -or $dir.Contains(';')) { throw 'INSTALL_DIR must be absolute.' }
    $dir = [IO.Path]::GetFullPath($dir)
    $installDir = [IO.Directory]::CreateDirectory($dir)
    if ($installDir.Attributes -band [IO.FileAttributes]::ReparsePoint) { throw 'Choose a local directory without links.' }
    $dest = Join-Path $dir 'parley.exe'
    $stamp = Join-Path $dir '.parley.sha256'
    foreach ($target in @($dest,$stamp)) {
        if (Test-Path -LiteralPath $target) {
            $item = Get-Item -Force -LiteralPath $target
            if ($item.PSIsContainer -or ($item.Attributes -band [IO.FileAttributes]::ReparsePoint)) {
                throw "Keeping existing link or directory $target."
            }
        }
    }
    if ((Test-Path -LiteralPath $dest) -or (Test-Path -LiteralPath $stamp)) {
        if (!(Test-Path -LiteralPath $dest) -or !(Test-Path -LiteralPath $stamp) -or
            (Get-Item -Force -LiteralPath $stamp).Length -gt 65 -or
            (Get-FileHash -LiteralPath $dest -Algorithm SHA256).Hash -ne [IO.File]::ReadAllText($stamp).Trim()) {
            throw "Keeping existing $dest. Rename it or choose another INSTALL_DIR."
        }
    }
    $tmp = Join-Path $dir ("parley-" + [guid]::NewGuid().ToString('N') + '.exe')
    $pub = New-Object System.Security.Cryptography.RSAParameters
    $pub.Modulus = [Convert]::FromBase64String('snIi3FbQhoB0d2sIELFPROVBXm0hAUZOw7v8zIjOIALa9sttpdwaOpAGAwbryeFSwwV4TTZ5ta3pRbrt/luA4yFPgAFliCxShicl3mJN2uzlypb9CLWKRFZlTyo7G2WS2srEuewFZ8Cx9BNAqbchukHgTiKRyYUcJ7EzhJQyieXKXBEw+/2eQWG21b9+4v03aWBW6ved9eAreejUlEUk08Tz48Dn2b/nzNKymw//8izNJCuXxG4xWY9+924q9GkJRqQTD42nuDJnXvClQN2sYW0kL0jgCCkJZIqnDnEC/7K0tO+xUuw2oZLI9VlVm8Wk4vqgGqhUC7JVO1ZIUmWVZBI2cFv4tOiN3g1Zf0T08JsJTwoo8MhemNXFzlob7QqRklp2LBOWysqYoVc+ugnZPLzZ5ri+TnuIo1iww12OVFsTAL72X7/CUWXV9nzAkWU8YDaDGIcb5V7ya0S9f6zY5cl4NI94w1u+SPkELl36cB1+bLZ7VkJVGT8mHeu13uA5')
    $pub.Exponent = [Convert]::FromBase64String('AQAB')
    $rsa = [Security.Cryptography.RSA]::Create()
    $rsa.ImportParameters($pub)
    function Get-ParleyFile($name, $path, $limit) {
        Invoke-WebRequest -UseBasicParsing -MaximumRedirection 0 -TimeoutSec 120 "$url/$name" -OutFile $path
        if ((Get-Item -LiteralPath $path).Length -gt $limit) { throw 'Oversized release file.' }
    }
    function Verify-ParleyFile($name, $path) {
        Get-ParleyFile "$name.sig" "$tmp.sig" 512
        $ok = $rsa.VerifyData([IO.File]::ReadAllBytes($path),[IO.File]::ReadAllBytes("$tmp.sig"),
            [Security.Cryptography.HashAlgorithmName]::SHA256,[Security.Cryptography.RSASignaturePadding]::Pkcs1)
        if (!$ok) { throw "Invalid signature for $name" }
    }
    try {
        Write-Host "Installing parley $version (windows/$arch)"
        Get-ParleyFile 'SHA256SUMS' "$tmp.sums" 16384
        Verify-ParleyFile 'SHA256SUMS' "$tmp.sums"
        $sums = [IO.File]::ReadAllText("$tmp.sums")
        if (($sums -split "`n")[0] -cne "# parley $version") { throw 'Wrong release.' }
        $pattern = '(?m)^([a-f0-9]{64})  ' + [regex]::Escape($file) + '\r?$'
        $hits = [regex]::Matches([string]$sums,$pattern)
        if ($hits.Count -ne 1) { throw 'Missing or ambiguous checksum.' }
        $expected = $hits[0].Groups[1].Value
        Get-ParleyFile $file $tmp 33554432
        if ((Get-FileHash -LiteralPath $tmp -Algorithm SHA256).Hash -ne $expected) { throw 'SHA-256 mismatch.' }
        Verify-ParleyFile $file $tmp
        if ((& $tmp --version) -ne "parley $version") { throw 'Version mismatch.' }
        if ([IO.File]::Exists($dest)) { [IO.File]::Replace($tmp,$dest,"$tmp.old"); [IO.File]::Delete("$tmp.old") }
        else { [IO.File]::Move($tmp,$dest) }
        [IO.File]::WriteAllText("$tmp.stamp",$expected)
        if ([IO.File]::Exists($stamp)) { [IO.File]::Replace("$tmp.stamp",$stamp,"$tmp.previous"); [IO.File]::Delete("$tmp.previous") }
        else { [IO.File]::Move("$tmp.stamp",$stamp) }
    } finally {
        $rsa.Dispose()
        [IO.File]::Delete("$tmp.stamp")
        [IO.File]::Delete("$tmp.sig")
        [IO.File]::Delete("$tmp.sums")
        if ([IO.File]::Exists($tmp)) { [IO.File]::Delete($tmp) }
    }
    if (!$env:INSTALL_DIR) {
        $userPath = [Environment]::GetEnvironmentVariable('Path','User')
        if (($userPath -split ';') -notcontains $dir) {
            [Environment]::SetEnvironmentVariable('Path',("$dir;" + $userPath),'User')
        }
        if (($env:Path -split ';') -notcontains $dir) { $env:Path = "$dir;" + $env:Path }
    }
    Write-Host "Installed $dest - Signature and SHA-256 verified"
    Write-Host 'parley        Create a room'
    Write-Host 'parley j      Join privately'
    Write-Host 'parley --help All commands'
}
