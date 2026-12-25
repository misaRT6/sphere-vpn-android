package shermecore

import (
	"encoding/json"
	"strings"
	"testing"
)

// Тесты диагностики: сборка отчёта без соединения (мок внешних проверок
// не нужен — при отсутствии подключения сетевые проверки пропускаются)
// и текстовое форматирование отчёта.

func TestRunDiagnosticsOffline(t *testing.T) {
	globalApp.mu.Lock()
	globalApp.stateFile = ""
	globalApp.activeID = ""
	globalApp.exitHop = nil
	globalApp.mu.Unlock()

	raw, err := RunDiagnostics()
	if err != nil {
		t.Fatalf("RunDiagnostics: %v", err)
	}
	var rep DiagnosticReport
	if err := json.Unmarshal([]byte(raw), &rep); err != nil {
		t.Fatalf("отчёт должен быть валидным JSON: %v", err)
	}
	if rep.Connected {
		t.Fatalf("без подключения connected должен быть false")
	}
	if rep.TunStatus == "" {
		t.Fatalf("статус TUN обязателен")
	}
	if !strings.Contains(rep.TunStatus, "не активен") {
		t.Fatalf("без подключения TUN должен быть «не активен», получен %q", rep.TunStatus)
	}
	if len(rep.Errors) == 0 {
		t.Fatalf("офлайн-отчёт должен содержать замечание о пропущенных проверках")
	}
	if rep.GeneratedAt == "" {
		t.Fatalf("метка времени обязательна")
	}
}

func TestRunDiagnosticsWithNodeMetadata(t *testing.T) {
	globalApp.mu.Lock()
	globalApp.stateFile = ""
	node := &ServerNode{
		ID:               "diag-node",
		Name:             "Диагностика",
		Protocol:         "vsm",
		Server:           "edge.example.com",
		Port:             443,
		Ping:             42,
		VsmPQPublicKey:   "test-pq-key",
		VsmShaperProfile: "streaming",
		VsmBaseURL:       "https://cdn.example.com",
		VsmFallbackCDNs:  "https://cdn2.example.com,https://cdn3.example.com",
	}
	globalApp.state.Servers = []*ServerNode{node}
	globalApp.activeID = "diag-node"
	globalApp.exitHop = nil
	// IsRunning() остаётся false — сетевые проверки пропускаются, но метаданные узла собираются.
	globalApp.mu.Unlock()

	raw, err := RunDiagnostics()
	if err != nil {
		t.Fatalf("RunDiagnostics: %v", err)
	}
	var rep DiagnosticReport
	if err := json.Unmarshal([]byte(raw), &rep); err != nil {
		t.Fatalf("разбор отчёта: %v", err)
	}

	globalApp.mu.Lock()
	globalApp.state.Servers = nil
	globalApp.activeID = ""
	globalApp.mu.Unlock()

	if rep.ActiveNode != "Диагностика" {
		t.Fatalf("ожидалось имя узла, получено %q", rep.ActiveNode)
	}
	if rep.PingMs != 42 {
		t.Fatalf("ожидался пинг 42, получен %d", rep.PingMs)
	}
	if rep.Transport != "VSM-xhttp" {
		t.Fatalf("ожидался транспорт VSM-xhttp, получен %q", rep.Transport)
	}
	if !strings.Contains(rep.PQ768, "включён") {
		t.Fatalf("PQ-768 должен быть «включён» при заданном ключе, получен %q", rep.PQ768)
	}
	if rep.Shaper != "streaming" {
		t.Fatalf("ожидался профиль шейпера streaming, получен %q", rep.Shaper)
	}
	if rep.CDN != "https://cdn.example.com" {
		t.Fatalf("ожидался базовый CDN, получен %q", rep.CDN)
	}
	if rep.CDNFallbacks != 2 {
		t.Fatalf("ожидалось 2 резервных CDN, получено %d", rep.CDNFallbacks)
	}
}

func TestFormatDiagnosticReportText(t *testing.T) {
	rep := DiagnosticReport{
		GeneratedAt: "01.01.2026 12:00:00",
		Connected:   false,
		ActiveNode:  "Тест",
		PingMs:      -1,
		Transport:   "VSM-xhttp",
		PQ768:       "включён",
		Shaper:      "streaming",
		CDN:         "https://cdn.example.com",
		TunStatus:   "не активен",
		DnsLeakRisk: "нет соединения",
		Errors:      []string{"VPN не подключён"},
	}
	b, _ := json.Marshal(rep)
	text := FormatDiagnosticReportText(string(b))

	for _, want := range []string{"ОТЧЁТ ДИАГНОСТИКИ", "Тест", "VSM-xhttp", "включён", "streaming", "VPN не подключён"} {
		if !strings.Contains(text, want) {
			t.Fatalf("текст отчёта должен содержать %q:\n%s", want, text)
		}
	}
}

func TestFormatDiagnosticReportTextInvalidJSON(t *testing.T) {
	in := "не json"
	if got := FormatDiagnosticReportText(in); got != in {
		t.Fatalf("при некорректном JSON должен возвращаться вход как есть, получено %q", got)
	}
}
