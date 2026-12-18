# Dot-source from an extracted distribution to use its reviewed executable.
function Enable-RatelShortcut {
    param([string]$Executable = (Join-Path (Split-Path $PSScriptRoot -Parent) 'ratel.exe'))
    if (Get-Command ra -All -ErrorAction SilentlyContinue) { throw 'ra is already in use.' }
    $binary = (Resolve-Path -LiteralPath $Executable -ErrorAction Stop).ProviderPath
    if ((Get-Item -LiteralPath $binary).Name -ine 'ratel.exe') { throw 'Select the extracted ratel.exe.' }
    $release = & $binary --version
    if ($LASTEXITCODE -ne 0 -or $release -cne '0.1.0') { throw 'Unexpected Ratel version.' }
    $owner = 'Ratel ' + [guid]::NewGuid()
    Set-Alias -Name ra -Value $binary -Description $owner -Scope Global -ErrorAction Stop
    $global:RatelShortcutOwner = @($owner,$binary)
}
function Disable-RatelShortcut {
    $alias = Get-Alias ra -ErrorAction SilentlyContinue
    if ($alias -and $global:RatelShortcutOwner -and $alias.Description -ceq $global:RatelShortcutOwner[0] -and $alias.Definition -ceq $global:RatelShortcutOwner[1]) {
        Remove-Item -LiteralPath Alias:ra -Force
    }
    Remove-Variable RatelShortcutOwner -Scope Global -ErrorAction SilentlyContinue
}
