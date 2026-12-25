param(
    [switch]$Release,
    [switch]$SkipGoCore,
    [switch]$AllAbis
)

$ErrorActionPreference = "Stop"
$RootDir = Split-Path -Parent $MyInvocation.MyCommand.Path
$GoCoreDir = Join-Path $RootDir "go-core"
$LibsDir = Join-Path $RootDir "app\libs"

# Все кэши и временные файлы строго на D:\Android (не засоряем C:)
$WorkRoot = "D:\Android"
$TmpDir = Join-Path $WorkRoot "tmp"
$GoCacheDir = Join-Path $WorkRoot "go-cache"
$GoPathDir = Join-Path $WorkRoot "gopath"
$GoModCacheDir = Join-Path $GoPathDir "pkg\mod"
New-Item -ItemType Directory -Force -Path $TmpDir, $GoCacheDir, $GoPathDir, $GoModCacheDir | Out-Null
$env:TMP = $TmpDir
$env:TEMP = $TmpDir
$env:GOPATH = $GoPathDir
$env:GOCACHE = $GoCacheDir
$env:GOMODCACHE = $GoModCacheDir

Write-Host "=== Sherme VPN Android Builder ===" -ForegroundColor Cyan

# 1. Поиск Android SDK
$SdkDir = $env:ANDROID_HOME
if (-not $SdkDir) { $SdkDir = $env:ANDROID_SDK_ROOT }
if (-not $SdkDir) { $SdkDir = Join-Path $env:LOCALAPPDATA "Android\Sdk" }
if (-not (Test-Path $SdkDir)) {
    throw "Android SDK не найден ($SdkDir). Установите Android Studio или Android SDK."
}
$env:ANDROID_HOME = $SdkDir
$env:ANDROID_SDK_ROOT = $SdkDir
Write-Host "[OK] ANDROID_HOME = $SdkDir"

if (-not $SkipGoCore) {
    # 2. Проверка NDK (сначала ищем на D:\Android\ndk)
    $NdkDir = $env:ANDROID_NDK_HOME
    if ($NdkDir -and -not (Test-Path $NdkDir)) { $NdkDir = $null }
    foreach ($NdkRoot in @("D:\Android\ndk", (Join-Path $SdkDir "ndk"))) {
        if (-not $NdkDir -and (Test-Path $NdkRoot)) {
            $NdkDir = Get-ChildItem $NdkRoot -Directory | Sort-Object Name -Descending | Select-Object -First 1 -ExpandProperty FullName
        }
    }
    if (-not $NdkDir -or -not (Test-Path $NdkDir)) {
        throw "Android NDK не установлен в D:\Android\ndk (или $SdkDir\ndk). Укажите путь через ANDROID_NDK_HOME."
    }
    $env:ANDROID_NDK_HOME = $NdkDir
    Write-Host "[OK] ANDROID_NDK_HOME = $NdkDir"

    # 3. Проверка gomobile / gobind
    $GoBin = Join-Path (go env GOPATH) "bin"
    if ($env:PATH -notlike "*$GoBin*") { $env:PATH = "$GoBin;$env:PATH" }
    if (-not (Get-Command gomobile -ErrorAction SilentlyContinue)) {
        Write-Host "[*] Установка gomobile и gobind..." -ForegroundColor Yellow
        go install golang.org/x/mobile/cmd/gomobile@latest
        go install golang.org/x/mobile/cmd/gobind@latest
        gomobile init
    }

    # 4. Сборка sherme-core.aar (VSM + libbox sing-box + парсеры)
    New-Item -ItemType Directory -Force -Path $LibsDir | Out-Null
    $OutAar = Join-Path $LibsDir "sherme-core.aar"
    $Targets = if ($AllAbis) { "android/arm64,android/amd64" } else { "android/arm64" }
    Write-Host "[*] Сборка $OutAar ($Targets)..." -ForegroundColor Yellow
    Push-Location $GoCoreDir
    try {
        $env:JAVA_TOOL_OPTIONS = "-Dfile.encoding=UTF-8"
        gomobile bind -v -androidapi 26 -target="$Targets" `
            -tags "with_gvisor,with_quic,with_wireguard,with_utls,with_clash_api,badlinkname" `
            -ldflags="-checklinkname=0 -s -w" `
            -o $OutAar .
        if ($LASTEXITCODE -ne 0) { throw "gomobile bind завершился с ошибкой $LASTEXITCODE" }
    } finally {
        Pop-Location
    }
    Write-Host "[OK] Собрано ядро: $OutAar" -ForegroundColor Green
}

# 5. Сборка APK через Gradle (локальный Gradle 8.11.1 в папке проекта)
$GradleCmd = Get-Command gradle -ErrorAction SilentlyContinue | Select-Object -ExpandProperty Source
if (-not $GradleCmd) {
    $LocalGradle = Join-Path $RootDir ".gradle-bin\gradle-8.11.1\bin\gradle.bat"
    if (-not (Test-Path $LocalGradle)) {
        Write-Host "[*] Скачивание Gradle 8.11.1 на D:..." -ForegroundColor Yellow
        $ZipPath = Join-Path $TmpDir "gradle-8.11.1-bin.zip"
        try {
            Invoke-WebRequest -Uri "https://mirrors.cloud.tencent.com/gradle/gradle-8.11.1-bin.zip" -OutFile $ZipPath -TimeoutSec 180
        } catch {
            Invoke-WebRequest -Uri "https://github.com/gradle/gradle-distributions/releases/download/v8.11.1/gradle-8.11.1-bin.zip" -OutFile $ZipPath -TimeoutSec 180
        }
        New-Item -ItemType Directory -Force -Path (Join-Path $RootDir ".gradle-bin") | Out-Null
        Expand-Archive -Path $ZipPath -DestinationPath (Join-Path $RootDir ".gradle-bin") -Force
        Remove-Item $ZipPath -ErrorAction SilentlyContinue
    }
    $GradleCmd = $LocalGradle
}

Push-Location $RootDir
try {
    $Task = if ($Release) { "assembleRelease" } else { "assembleDebug" }
    Write-Host "[*] Запуск $GradleCmd $Task..." -ForegroundColor Yellow
    & $GradleCmd $Task --no-daemon
    if ($LASTEXITCODE -ne 0) { throw "Gradle сборка завершилась с ошибкой $LASTEXITCODE" }
} finally {
    Pop-Location
}

$ApkOut = if ($Release) {
    Join-Path $RootDir "app\build\outputs\apk\release\app-release.apk"
} else {
    Join-Path $RootDir "app\build\outputs\apk\debug\app-debug.apk"
}
$FinalApk = Join-Path $RootDir "ShermeVPN-v2.0-Android.apk"
if (Test-Path $ApkOut) {
    Copy-Item -Path $ApkOut -Destination $FinalApk -Force
    $hash = (Get-FileHash -Path $FinalApk -Algorithm SHA256).Hash.ToLower()
    $utf8NoBom = [System.Text.UTF8Encoding]::new($false)
    [System.IO.File]::WriteAllText("$FinalApk.sha256", "$hash  ShermeVPN-v2.0-Android.apk`n", $utf8NoBom)
}
Write-Host "=== ГОТОВО! APK: $FinalApk ===" -ForegroundColor Green
