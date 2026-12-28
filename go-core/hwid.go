package shermecore

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// DeviceHWID — стабильный анонимный идентификатор устройства для подписок
// /sub/<token> (VSM v5 анти-слив: лимит устройств на сервере).
//
// Формат: SHA-256 случайного секрета (device_hwid.key рядом с state.json) —
// hex, 64 символа. Секрет генерируется один раз и живёт на устройстве; сам
// идентификатор не содержит ничего персонального (не IMEI/serial/SSID).
// Сервер панели видит только hex-хэш и считает по нему устройства.

const (
	// hwidSecretLen — длина случайного секрета (байт).
	hwidSecretLen = 32
	// DeviceHWIDHeader — HTTP-заголовок для передачи HWID при обновлении подписок.
	DeviceHWIDHeader = "X-Device-ID"
)

var (
	hwidMu    sync.Mutex
	hwidCache = map[string]string{}
)

// DeviceHWID возвращает стабильный анонимный идентификатор устройства.
// baseDir — каталог state.json; секрет хранится в device_hwid.key рядом.
// Пустой baseDir (тесты) — ephemeral-секрет из памяти процесса.
func DeviceHWID(baseDir string) string {
	hwidMu.Lock()
	defer hwidMu.Unlock()
	if hw, ok := hwidCache[baseDir]; ok {
		return hw
	}
	hw := generateDeviceHWID(baseDir)
	hwidCache[baseDir] = hw
	return hw
}

// generateDeviceHWID — чтение/создание секрета (вызывается под hwidMu).
func generateDeviceHWID(baseDir string) string {
	if baseDir == "" {
		// Тестовый путь: случайный ephemeral-идентификатор.
		return randomHWID()
	}
	keyPath := filepath.Join(baseDir, "device_hwid.key")
	if raw, err := os.ReadFile(keyPath); err == nil {
		if s := normalizeHWIDKey(string(raw)); s != "" {
			return s
		}
	}
	// Нет секрета (или битый) — генерируем новый и сохраняем 0600.
	secret := make([]byte, hwidSecretLen)
	if _, err := rand.Read(secret); err != nil {
		// Криптографический RNG недоступен — крайне аварийный путь; идентификатор
		// всё равно нужен (иначе сервер отвергнет подписку по лимиту устройств).
		return fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprint(os.Getpid(), time.Now().UnixNano()))))
	}
	hwid := fmt.Sprintf("%x", sha256.Sum256(secret))
	if err := os.WriteFile(keyPath, []byte(hwid), 0o600); err != nil {
		// Секрет не сохранился — идентификатор будет пересоздан на следующий
		// запуск (сервер посчитает это новым устройством; ошибка записи не
		// должна ломать подписку, поэтому возвращаем валидный hwid).
		return hwid
	}
	return hwid
}

// normalizeHWIDKey — валидация сохранённого секрета: hex 64 символа.
func normalizeHWIDKey(s string) string {
	s = trimSpaceASCII(s)
	if len(s) != 64 {
		return ""
	}
	if _, err := hex.DecodeString(s); err != nil {
		return ""
	}
	return s
}

// randomHWID — ephemeral-идентификатор для тестов (без диска).
func randomHWID() string {
	secret := make([]byte, hwidSecretLen)
	if _, err := rand.Read(secret); err != nil {
		return fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprint(os.Getpid(), time.Now().UnixNano()))))
	}
	return fmt.Sprintf("%x", sha256.Sum256(secret))
}

func trimSpaceASCII(s string) string {
	start, end := 0, len(s)
	for start < end && isASCIISpace(s[start]) {
		start++
	}
	for end > start && isASCIISpace(s[end-1]) {
		end--
	}
	return s[start:end]
}

func isASCIISpace(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\r' || b == '\v' || b == '\f'
}
