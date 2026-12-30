package shermecore

// Тесты HWID device-binding: стабильность идентификатора, формат hex-64,
// сохранение/восстановление секрета, передача X-Device-ID и ?hwid= при
// загрузке подписок.

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestDeviceHWIDStablePerDir — идентификатор стабилен для одного каталога.
func TestDeviceHWIDStablePerDir(t *testing.T) {
	dir := t.TempDir()
	a := DeviceHWID(dir)
	b := DeviceHWID(dir)
	if a == "" {
		t.Fatal("DeviceHWID пуст")
	}
	if a != b {
		t.Fatalf("DeviceHWID нестабилен: %q vs %q", a, b)
	}
	if len(a) != 64 {
		t.Fatalf("DeviceHWID len = %d, want 64 (hex sha256)", len(a))
	}
	for _, c := range a {
		if !strings.ContainsRune("0123456789abcdef", c) {
			t.Fatalf("DeviceHWID не lowercase hex: %q", a)
		}
	}
}

// TestDeviceHWIDPersistedToKeyFile — секрет сохраняется в device_hwid.key
// и восстанавливается при следующем вызове (тот же идентификатор).
func TestDeviceHWIDPersistedToKeyFile(t *testing.T) {
	dir := t.TempDir()
	hwid := DeviceHWID(dir)
	raw, err := os.ReadFile(filepath.Join(dir, "device_hwid.key"))
	if err != nil {
		t.Fatalf("device_hwid.key не создан: %v", err)
	}
	if string(raw) != hwid {
		t.Fatalf("device_hwid.key = %q, want %q", raw, hwid)
	}
	// Новый вызов читает файл, а не генерирует заново.
	if again := DeviceHWID(dir); again != hwid {
		t.Fatalf("повторный DeviceHWID = %q, want %q", again, hwid)
	}
}

// TestDeviceHWIDCorruptKeyRegenerated — битый секрет заменяется валидным.
func TestDeviceHWIDCorruptKeyRegenerated(t *testing.T) {
	dir := t.TempDir()
	keyPath := filepath.Join(dir, "device_hwid.key")
	if err := os.WriteFile(keyPath, []byte("not-a-hex-key"), 0o600); err != nil {
		t.Fatalf("setup: %v", err)
	}
	hwid := DeviceHWID(dir)
	if len(hwid) != 64 {
		t.Fatalf("битый секрет не заменён: %q", hwid)
	}
	// Новый валидный секрет записан на место битого.
	raw, rerr := os.ReadFile(keyPath)
	if rerr != nil {
		t.Fatalf("чтение device_hwid.key: %v", rerr)
	}
	if string(raw) != hwid {
		t.Fatalf("device_hwid.key = %q, want %q", raw, hwid)
	}
}

// TestDeviceHWIDDistinctDirs — разные каталоги дают разные идентификаторы.
func TestDeviceHWIDDistinctDirs(t *testing.T) {
	a := DeviceHWID(t.TempDir())
	b := DeviceHWID(t.TempDir())
	if a == b {
		t.Fatalf("разные каталоги дали один hwid: %q", a)
	}
}

// TestFetchSubscriptionBodySendsHWIDHeader — заголовок X-Device-ID уходит
// на каждый запрос подписки.
func TestFetchSubscriptionBodySendsHWIDHeader(t *testing.T) {
	var gotHeader string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotHeader = r.Header.Get(DeviceHWIDHeader)
		_, _ = w.Write([]byte("vless://uuid@1.2.3.4:443#test"))
	}))
	defer srv.Close()

	hwid := DeviceHWID("") // ephemeral
	if _, err := fetchSubscriptionBodyWithHWID(srv.URL, hwid); err != nil {
		t.Fatalf("fetchSubscriptionBodyWithHWID: %v", err)
	}
	if gotHeader != hwid {
		t.Fatalf("X-Device-ID = %q, want %q", gotHeader, hwid)
	}
}

// TestFetchSubscriptionBodyVSMSubSendsHWIDHeadersOnly — для /sub/ подписок hwid
// передаётся только в заголовках (X-Device-ID и X-VSM-HWID), без утечки в query.
func TestFetchSubscriptionBodyVSMSubSendsHWIDHeadersOnly(t *testing.T) {
	var gotQuery, gotHeader, gotVsmHeader string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotQuery = r.URL.Query().Get("hwid")
		gotHeader = r.Header.Get(DeviceHWIDHeader)
		gotVsmHeader = r.Header.Get("X-VSM-HWID")
		_, _ = w.Write([]byte("vsm://psk@edge.example.com?pub=aa#node"))
	}))
	defer srv.Close()

	hwid := DeviceHWID("")
	if _, err := fetchSubscriptionBodyWithHWID(srv.URL+"/sub/abcdef123", hwid); err != nil {
		t.Fatalf("fetchSubscriptionBodyWithHWID: %v", err)
	}
	if gotQuery != "" {
		t.Fatalf("?hwid leaked in query = %q, want empty", gotQuery)
	}
	if gotHeader != hwid {
		t.Fatalf("X-Device-ID = %q, want %q", gotHeader, hwid)
	}
	if gotVsmHeader != hwid {
		t.Fatalf("X-VSM-HWID = %q, want %q", gotVsmHeader, hwid)
	}
}

// TestFetchSubscriptionBodyNonVSMNoHWIDQuery — не-VSM подписка не получает
// ?hwid= в query (заголовок уходит всегда).
func TestFetchSubscriptionBodyNonVSMNoHWIDQuery(t *testing.T) {
	var gotQuery, gotHeader string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotQuery = r.URL.Query().Get("hwid")
		gotHeader = r.Header.Get(DeviceHWIDHeader)
		_, _ = w.Write([]byte("vless://uuid@1.2.3.4:443#test"))
	}))
	defer srv.Close()

	hwid := DeviceHWID("")
	if _, err := fetchSubscriptionBodyWithHWID(srv.URL+"/api/v1/sub?token=x", hwid); err != nil {
		t.Fatalf("fetchSubscriptionBodyWithHWID: %v", err)
	}
	if gotQuery != "" {
		t.Fatalf("?hwid = %q, want пусто для не-/sub/ пути", gotQuery)
	}
	if gotHeader != hwid {
		t.Fatalf("X-Device-ID = %q, want %q", gotHeader, hwid)
	}
}

// TestIsVsmSubURL — распознавание VSM-подписок по пути.
func TestIsVsmSubURL(t *testing.T) {
	cases := []struct {
		url  string
		want bool
	}{
		{"https://panel.example.com/sub/token123", true},
		{"https://panel.example.com/SUB/token", true},
		{"https://panel.example.com/api/v1/sub?token=x", false},
		{"https://panel.example.com/", false},
	}
	for _, tc := range cases {
		u, err := url.Parse(tc.url)
		if err != nil {
			t.Fatalf("parse %q: %v", tc.url, err)
		}
		if got := isVsmSubURL(u); got != tc.want {
			t.Errorf("isVsmSubURL(%q) = %v, want %v", tc.url, got, tc.want)
		}
	}
}
