param(
    [switch]$OnlyIfUpdated,
    [switch]$Install,
    [switch]$Release,
    [switch]$ForceGoCore,
    [switch]$RegisterScheduledTask,
    [switch]$UnregisterScheduledTask,
    [string]$VsmSourceDir = "D:\проект\vpn-core\pkg"
)

$ErrorActionPreference = "Stop"
$utf8NoBom = [System.Text.UTF8Encoding]::new($false)
$RootDir = Split-Path -Parent $MyInvocation.MyCommand.Path
$GoCoreDir = Join-Path $RootDir "go-core"
$TmpDir = "D:\Android\tmp"
$GoCacheDir = "D:\Android\go-cache"
$GoPathDir = "D:\Android\gopath"
$GoModCacheDir = "D:\Android\gopath\pkg\mod"
New-Item -ItemType Directory -Force -Path $TmpDir, $GoCacheDir, $GoPathDir, $GoModCacheDir | Out-Null
$env:TMP = $TmpDir
$env:TEMP = $TmpDir
$env:GOPATH = $GoPathDir
$env:GOCACHE = $GoCacheDir
$env:GOMODCACHE = $GoModCacheDir

# Управление задачей в Планировщике Windows (раз в день проверка обновлений ядер и автопересборка на D:)
$TaskName = "ShermeVPN-Android-AutoUpdateBuild"
if ($UnregisterScheduledTask) {
    Unregister-ScheduledTask -TaskName $TaskName -Confirm:$false -ErrorAction SilentlyContinue
    Write-Host "[OK] Автозадача '$TaskName' удалена из Планировщика Windows." -ForegroundColor Green
    exit 0
}
if ($RegisterScheduledTask) {
    $action = New-ScheduledTaskAction -Execute "powershell.exe" -Argument "-NoProfile -ExecutionPolicy Bypass -File `"$PSCommandPath`" -OnlyIfUpdated"
    $trigger = New-ScheduledTaskTrigger -Daily -At 04:00
    $settings = New-ScheduledTaskSettingsSet -AllowStartIfOnBatteries -DontStopIfGoingOnBatteries -StartWhenAvailable
    Register-ScheduledTask -TaskName $TaskName -Action $action -Trigger $trigger -Settings $settings -Description "Автопроверка обновлений sing-box / Xray-core / VSM и пересборка ShermeVPN Android APK на диске D:" -Force | Out-Null
    Write-Host "[OK] Автозадача '$TaskName' зарегистрирована (ежедневно в 04:00, пересборка только при новых ядрах)." -ForegroundColor Green
    exit 0
}

function Get-LatestGitHubRelease {
    param([string]$Repo)
    $headers = @{
        "User-Agent" = "ShermeAutoBuilder/2.0"
        "Accept"     = "application/vnd.github.v3+json"
    }
    return Invoke-RestMethod -Uri "https://api.github.com/repos/$Repo/releases/latest" -Headers $headers -TimeoutSec 20
}

function Compare-SemVer {
    param([string]$v1, [string]$v2)
    $a = ($v1 -replace '^v', '') -split '\.'
    $b = ($v2 -replace '^v', '') -split '\.'
    $len = [Math]::Max($a.Length, $b.Length)
    for ($i = 0; $i -lt $len; $i++) {
        $n1 = if ($i -lt $a.Length -and $a[$i] -match '^\d+') { [int]$Matches[0] } else { 0 }
        $n2 = if ($i -lt $b.Length -and $b[$i] -match '^\d+') { [int]$Matches[0] } else { 0 }
        if ($n1 -ne $n2) { return $n1.CompareTo($n2) }
    }
    return 0
}

Write-Host "=== Sherme VPN Android Auto-Updater & Builder (D: only) ===" -ForegroundColor Cyan

$anyCoreUpdated = $false
$goCoreChanged = $false

# 1. Синхронизация VSM Core (если папка D:\проект\vpn-core\pkg существует)
if (Test-Path $VsmSourceDir) {
    Write-Host "[1/4] Проверка обновлений локального VSM Core..." -ForegroundColor Yellow
    $vsmFiles = @(
        @{ Src = "proto\crypto.go";       Dst = "proto\crypto.go";       RenamePkg = $false },
        @{ Src = "proto\stream.go";       Dst = "proto\stream.go";       RenamePkg = $false },
        @{ Src = "camouflage\browser.go"; Dst = "camouflage\browser.go"; RenamePkg = $false },
        @{ Src = "camouflage\probe.go";   Dst = "camouflage\probe.go";   RenamePkg = $false },
        @{ Src = "vsm\client.go";         Dst = "rutwisvpn\client.go";   RenamePkg = $true  },
        @{ Src = "vsm\server.go";         Dst = "rutwisvpn\server.go";   RenamePkg = $true  }
    )
    foreach ($f in $vsmFiles) {
        $srcPath = Join-Path $VsmSourceDir $f.Src
        if (-not (Test-Path $srcPath)) { continue }
        $dstPath = Join-Path (Join-Path $GoCoreDir "pkg") $f.Dst
        $newText = [System.IO.File]::ReadAllText($srcPath, $utf8NoBom)
        $newText = $newText.Replace('"vsm-core/pkg/vsm"', '"sherme-core/pkg/rutwisvpn"')
        $newText = $newText.Replace('"vsm-core/pkg/', '"sherme-core/pkg/')
        if ($f.RenamePkg) {
            $newText = [regex]::Replace($newText, '(?m)^package vsm\b', 'package rutwisvpn')
        }
        $oldText = if (Test-Path $dstPath) { [System.IO.File]::ReadAllText($dstPath, $utf8NoBom) } else { "" }
        if ($newText -ne $oldText) {
            [System.IO.Directory]::CreateDirectory([System.IO.Path]::GetDirectoryName($dstPath)) | Out-Null
            [System.IO.File]::WriteAllText($dstPath, $newText, $utf8NoBom)
            $anyCoreUpdated = $true
            $goCoreChanged = $true
            Write-Host "  [+] Обновлён VSM файл: $($f.Dst)" -ForegroundColor Green
        }
    }
}

# 2. Проверка и обновление sing-box (libbox) в go-core/go.mod
Write-Host "[2/4] Проверка нового релиза SagerNet/sing-box..." -ForegroundColor Yellow
$goModPath = Join-Path $GoCoreDir "go.mod"
$goModText = [System.IO.File]::ReadAllText($goModPath, $utf8NoBom)
$currentSb = "1.14.3"
if ($goModText -match 'github\.com/sagernet/sing-box\s+v([^\s]+)') {
    $currentSb = $Matches[1]
}
try {
    $sbRel = Get-LatestGitHubRelease -Repo "SagerNet/sing-box"
    $latestSb = ($sbRel.tag_name -replace '^v', '').Trim()
    Write-Host "  sing-box: текущая v$currentSb, последняя на GitHub v$latestSb"
    if ($latestSb -and (Compare-SemVer $currentSb $latestSb) -lt 0) {
        Write-Host "  [*] Обновляем sing-box -> v$latestSb..." -ForegroundColor Cyan
        $bakMod = Join-Path $TmpDir "go.mod.bak"
        $bakSum = Join-Path $TmpDir "go.sum.bak"
        Copy-Item $goModPath $bakMod -Force
        Copy-Item (Join-Path $GoCoreDir "go.sum") $bakSum -Force -ErrorAction SilentlyContinue
        Push-Location $GoCoreDir
        try {
            go get "github.com/sagernet/sing-box@v$latestSb"
            $ok = ($LASTEXITCODE -eq 0)
            if ($ok) {
                go mod tidy
                $ok = ($LASTEXITCODE -eq 0)
            }
            if ($ok) {
                go vet ./...
                $ok = ($LASTEXITCODE -eq 0)
            }
            if ($ok) {
                $currentSb = $latestSb
                $anyCoreUpdated = $true
                $goCoreChanged = $true
                Write-Host "  [OK] sing-box обновлён до v$latestSb и прошёл go vet" -ForegroundColor Green
            } else {
                Write-Host "  [!] sing-box v$latestSb несовместим с текущим libbox_adapter — откат на v$currentSb" -ForegroundColor Yellow
                Copy-Item $bakMod $goModPath -Force
                if (Test-Path $bakSum) { Copy-Item $bakSum (Join-Path $GoCoreDir "go.sum") -Force }
            }
        } finally {
            Pop-Location
            Remove-Item $bakMod, $bakSum -Force -ErrorAction SilentlyContinue
        }
    }
} catch {
    Write-Host "  [!] Ошибка проверки sing-box на GitHub: $_" -ForegroundColor Yellow
}

# 3. Проверка и обновление Xray-core (libxray.so для arm64-v8a)
Write-Host "[3/4] Проверка нового релиза XTLS/Xray-core..." -ForegroundColor Yellow
$updCheckerPath = Join-Path $RootDir "app\src\main\java\com\sherme\vpn\UpdateChecker.kt"
$updText = [System.IO.File]::ReadAllText($updCheckerPath, $utf8NoBom)
$currentXr = "26.11.9"
if ($updText -match 'CURRENT_XRAY_VERSION\s*=\s*"([^"]+)"') {
    $currentXr = $Matches[1]
}
try {
    $xrRel = Get-LatestGitHubRelease -Repo "XTLS/Xray-core"
    $latestXr = ($xrRel.tag_name -replace '^v', '').Trim()
    Write-Host "  Xray-core: текущая v$currentXr, последняя на GitHub v$latestXr"
    if ($latestXr -and (Compare-SemVer $currentXr $latestXr) -lt 0) {
        $asset = $xrRel.assets | Where-Object { $_.name -eq "Xray-android-arm64-v8a.zip" } | Select-Object -First 1
        $dgstAsset = $xrRel.assets | Where-Object { $_.name -eq "Xray-android-arm64-v8a.zip.dgst" } | Select-Object -First 1
        if ($asset) {
            $zipPath = Join-Path $TmpDir "xray-$latestXr.zip"
            $extractDir = Join-Path $TmpDir "xray-$latestXr"
            Write-Host "  [*] Скачивание $($asset.name) на D:\Android\tmp..." -ForegroundColor Cyan
            curl.exe -L --fail --retry 3 -o $zipPath $asset.browser_download_url
            if ($LASTEXITCODE -ne 0) { throw "Не удалось скачать Xray-core" }

            # Проверка SHA256 если есть .dgst
            if ($dgstAsset) {
                $dgstText = (Invoke-WebRequest -Uri $dgstAsset.browser_download_url -TimeoutSec 20).Content
                if ($dgstText -match 'SHA2-256=\s*([0-9a-fA-F]{64})') {
                    $expectedSha = $Matches[1].ToLower()
                    $actualSha = (Get-FileHash -Path $zipPath -Algorithm SHA256).Hash.ToLower()
                    if ($actualSha -ne $expectedSha) {
                        Remove-Item -Force $zipPath -ErrorAction SilentlyContinue
                        throw "SHA256 mismatch для Xray-android-arm64-v8a.zip"
                    }
                    Write-Host "  [OK] SHA256 Xray-core проверен" -ForegroundColor Green
                }
            }

            if (Test-Path $extractDir) { Remove-Item -Recurse -Force $extractDir }
            New-Item -ItemType Directory -Force -Path $extractDir | Out-Null
            tar.exe -xf $zipPath -C $extractDir
            $xrayBin = Join-Path $extractDir "xray"
            if (Test-Path $xrayBin) {
                $targetSo = Join-Path $RootDir "app\src\main\jniLibs\arm64-v8a\libxray.so"
                Copy-Item -Path $xrayBin -Destination $targetSo -Force
                $currentXr = $latestXr
                $anyCoreUpdated = $true
                Write-Host "  [OK] libxray.so обновлён до v$latestXr" -ForegroundColor Green
            }
            Remove-Item -Force $zipPath -ErrorAction SilentlyContinue
            Remove-Item -Recurse -Force $extractDir -ErrorAction SilentlyContinue
        }
    }
} catch {
    Write-Host "  [!] Ошибка обновления Xray-core: $_" -ForegroundColor Yellow
}

if ($OnlyIfUpdated -and -not $anyCoreUpdated) {
    Write-Host "=== Все ядра актуальны (sing-box v$currentSb, Xray v$currentXr). Пересборка не требуется. ===" -ForegroundColor Green
    exit 0
}

# 4. Обновление версий в build.gradle.kts, UpdateChecker.kt и index.html
Write-Host "[4/4] Обновление метаданных версий и пересборка APK..." -ForegroundColor Yellow
$gradlePath = Join-Path $RootDir "app\build.gradle.kts"
$gradleText = [System.IO.File]::ReadAllText($gradlePath, $utf8NoBom)
$newVerCode = 202
$newVerName = "2.0.2"
if ($anyCoreUpdated -and $gradleText -match 'versionCode\s*=\s*(\d+)') {
    $newVerCode = [int]$Matches[1] + 1
    $patch = $newVerCode - 200
    $newVerName = "2.0.$patch"
    $gradleText = [regex]::Replace($gradleText, 'versionCode\s*=\s*\d+', "versionCode = $newVerCode")
    $gradleText = [regex]::Replace($gradleText, 'versionName\s*=\s*"[^"]+"', "versionName = `"$newVerName`"")
    [System.IO.File]::WriteAllText($gradlePath, $gradleText, $utf8NoBom)
    Write-Host "  [+] Версия APK поднята до $newVerName (versionCode=$newVerCode)" -ForegroundColor Green
} elseif ($gradleText -match 'versionName\s*=\s*"([^"]+)"') {
    $newVerName = $Matches[1]
}

$updText = [System.IO.File]::ReadAllText($updCheckerPath, $utf8NoBom)
$updText = [regex]::Replace($updText, 'CURRENT_APP_VERSION\s*=\s*"[^"]+"', "CURRENT_APP_VERSION = `"$newVerName`"")
$updText = [regex]::Replace($updText, 'CURRENT_SINGBOX_VERSION\s*=\s*"[^"]+"', "CURRENT_SINGBOX_VERSION = `"$currentSb`"")
$updText = [regex]::Replace($updText, 'CURRENT_XRAY_VERSION\s*=\s*"[^"]+"', "CURRENT_XRAY_VERSION = `"$currentXr`"")
[System.IO.File]::WriteAllText($updCheckerPath, $updText, $utf8NoBom)

$indexPath = Join-Path $RootDir "app\src\main\assets\www\index.html"
$indexText = [System.IO.File]::ReadAllText($indexPath, $utf8NoBom)
$indexText = [regex]::Replace($indexText, '(<span id="lblSingBoxVer" class="muted">)[^<]+(</span>)', "`${1}$currentSb`${2}")
[System.IO.File]::WriteAllText($indexPath, $indexText, $utf8NoBom)

# Запуск сборки APK (пересобираем Go-ядро только если обновились VSM/sing-box, нет .aar или задан -ForceGoCore)
$buildArgs = @()
if ($Release) { $buildArgs += "-Release" }
if (-not $ForceGoCore -and -not $goCoreChanged -and (Test-Path (Join-Path $RootDir "app\libs\sherme-core.aar"))) {
    Write-Host "[i] Go-ядро (sing-box + VSM) не изменилось — используем актуальный sherme-core.aar." -ForegroundColor Cyan
    $buildArgs += "-SkipGoCore"
}

& (Join-Path $RootDir "build-apk.ps1") @buildArgs
if ($LASTEXITCODE -ne 0) { throw "Сборка APK завершилась с ошибкой" }

$FinalApk = Join-Path $RootDir "ShermeVPN-v2.0-Android.apk"
if ($Install) {
    Write-Host "[*] Установка $FinalApk на телефон (adb -d)..." -ForegroundColor Cyan
    adb -d install -r $FinalApk
}

Write-Host "=== ГОТОВО! APK v$newVerName (sing-box $currentSb, Xray $currentXr): $FinalApk ===" -ForegroundColor Green
