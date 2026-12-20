# Sherme VPN v2.0 — Android Edition (Linux & Windows)

Полноценный Android-клиент **Sherme VPN v2.0** с аппаратно-ускоренным **3D WebGL глобусом (Three.js)**, 2D-картой, всеми темами оформления (`Monolith`, `Cyberpunk`, `Blueprint`, `2D Flat`), плавающим HUD-спидометром, кастомными пресетами маршрутизации, раздачей прокси по LAN (`0.0.0.0:2080`), встроенным спидтестом, офлайн-базой **MaxMind GeoLite2-City (49 МБ)** и полным набором протоколов:

- **VSM (Video Segment Masking):** встроенный SDK (`X25519 + ChaCha20-Poly1305 AEAD + Yamux + uTLS Chrome 133 + умная SNI-разрезка TLS Fragment + EcoCache`) — импорт `vsm://` (и алиасов `rpn://`, `rutwis://`) и прямого `client.json`.
- **sing-box `libbox` v1.14.3 (`gvisor` / `system` TUN):** `VLESS` (Reality/TLS/WS/gRPC/HTTPUpgrade), `VMess`, `Hysteria2`, `TUIC v5`, `WireGuard / AmneziaWG (.conf)`, `Trojan`, `Shadowsocks`, `SOCKS5`.
- **Xray-core (`libxray.so` arm64):** нативная поддержка транспорта **XHTTP / SplitHTTP**.
- **ISP IPv4 с Telegram-спойлером**, генератор QR-кодов, бэкап/восстановление JSON и перехват ссылок `sherme://`.

---

## Сборка на Linux (`/home/misa/sphere-vpn-android`)

Все инструменты (`JDK 17`, `Android SDK 35`, `NDK 27.2`, `Gradle 8.11.1`, `gomobile`) настроены автоматически.

### Быстрая пересборка `.aar` + `.apk`:
```bash
cd /home/misa/sphere-vpn-android
./build-apk.sh
```
Если Go-код в `go-core/` не менялся и нужно пересобрать только Android-оболочку и фронтенд за несколько секунд:
```bash
SKIP_AAR=1 ./build-apk.sh
```

Готовый подписанный файл сохраняется в:
`/home/misa/sphere-vpn-android/ShermeVPN-v2.0-Android.apk`

### Установка на телефон по USB (`adb`):
```bash
adb install -r /home/misa/sphere-vpn-android/ShermeVPN-v2.0-Android.apk
```

---

## Сборка на Windows

```powershell
powershell -ExecutionPolicy Bypass -File .\build-apk.ps1
```
