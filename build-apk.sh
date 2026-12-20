#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
GO_CORE_DIR="$ROOT_DIR/go-core"
LIBS_DIR="$ROOT_DIR/app/libs"

export JAVA_HOME="${JAVA_HOME:-/usr/lib/jvm/java-17-openjdk}"
export ANDROID_HOME="${ANDROID_HOME:-$HOME/Android/Sdk}"
export ANDROID_SDK_ROOT="$ANDROID_HOME"
export GOPATH="${GOPATH:-$HOME/go}"
export TMPDIR="${TMPDIR:-$HOME/.cache/sherme-build-tmp}"
mkdir -p "$TMPDIR"
export GRADLE_OPTS="-Djava.io.tmpdir=$TMPDIR"
export PATH="$JAVA_HOME/bin:$GOPATH/bin:$ANDROID_HOME/cmdline-tools/latest/bin:$ANDROID_HOME/platform-tools:$PATH"

NDK_DIR="$(ls -1d "$ANDROID_HOME/ndk/"* 2>/dev/null | sort -V | tail -n 1 || true)"
if [ -z "$NDK_DIR" ]; then
    echo "[ERROR] Android NDK не найден в $ANDROID_HOME/ndk"
    exit 1
fi
export ANDROID_NDK_HOME="$NDK_DIR"

echo "=== Sherme VPN v2.0 Android Builder (Linux) ==="
echo "[*] JAVA_HOME        = $JAVA_HOME"
echo "[*] ANDROID_HOME     = $ANDROID_HOME"
echo "[*] ANDROID_NDK_HOME = $ANDROID_NDK_HOME"

if [ "${SKIP_AAR:-0}" != "1" ]; then
    mkdir -p "$LIBS_DIR"
    echo "[1/2] Компиляция Go-ядра (sing-box libbox + VSM (Video Segment Masking) SDK + GeoIP2) -> app/libs/sherme-core.aar..."
    (
        cd "$GO_CORE_DIR"
        gomobile bind -v -androidapi 26 -target="${GOMOBILE_TARGETS:-android/arm64}" \
            -tags "with_gvisor,with_quic,with_wireguard,with_utls,with_clash_api,badlinkname" \
            -ldflags="-checklinkname=0 -s -w" \
            -o "$LIBS_DIR/sherme-core.aar" .
    )
    rm -rf "$TMPDIR"/gomobile-work-* "$TMPDIR"/go-build* 2>/dev/null || true
fi

GRADLE_BIN="$(command -v gradle || true)"
if [ -z "$GRADLE_BIN" ] && [ -x "$HOME/.gradle-bin/gradle-8.11.1/bin/gradle" ]; then
    GRADLE_BIN="$HOME/.gradle-bin/gradle-8.11.1/bin/gradle"
fi
if [ -z "$GRADLE_BIN" ] && [ -x "$ROOT_DIR/gradlew" ]; then
    GRADLE_BIN="$ROOT_DIR/gradlew"
fi
if [ -z "$GRADLE_BIN" ]; then
    echo "[ERROR] Gradle не найден."
    exit 1
fi

echo "[2/2] Сборка подписанного APK ($GRADLE_BIN assembleRelease)..."
(
    cd "$ROOT_DIR"
    if [ ! -f "$ROOT_DIR/gradlew" ]; then
        "$GRADLE_BIN" wrapper --gradle-version 8.11.1 --no-daemon || true
    fi
    "$GRADLE_BIN" assembleRelease --no-daemon
)

OUT_APK="$ROOT_DIR/ShermeVPN-v2.0-Android.apk"
cp -f "$ROOT_DIR/app/build/outputs/apk/release/app-release.apk" "$OUT_APK"
chmod 0644 "$OUT_APK"

echo "==========================================================="
echo " ГОТОВО! Собран APK: $OUT_APK"
ls -lh "$OUT_APK"
echo "==========================================================="
