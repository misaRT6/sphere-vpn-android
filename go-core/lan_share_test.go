package shermecore

import (
	"encoding/json"
	"net"
	"testing"
)

// Тесты LAN Sharing: получение IPv4 интерфейса и конфиг 0.0.0.0:10808 в config_builder.

func TestCollectIPv4AddressesIncludesLoopbackOnlyOnce(t *testing.T) {
	// На CI/песочнице есть как минимум loopback; функция обязана отфильтровать
	// loopback и вернуть только реальные IPv4 (может быть пусто — это валидно).
	addrs := collectIPv4Addresses(LanSharePort)
	for _, a := range addrs {
		ipStr := a
		if idx := lastIndexByte(a, ':'); idx >= 0 {
			ipStr = a[:idx]
		}
		ip := net.ParseIP(ipStr)
		if ip == nil {
			t.Fatalf("некорректный адрес в результате: %q", a)
		}
		if ip.IsLoopback() {
			t.Fatalf("loopback не должен попадать в LAN-адреса: %q", a)
		}
		if ip.To4() == nil {
			t.Fatalf("ожидался только IPv4: %q", a)
		}
		if !hasPortSuffix(a, LanSharePort) {
			t.Fatalf("адрес должен оканчиваться портом %d: %q", LanSharePort, a)
		}
	}
}

func TestLanShareAddressesDisabled(t *testing.T) {
	if got := lanShareAddresses(false); got != nil {
		t.Fatalf("при выключенном LAN Sharing ожидался пустой список, получен %v", got)
	}
}

func TestLanShareConfigBuilderAddsInbound(t *testing.T) {
	node := &ServerNode{
		ID:       "lan-node",
		Protocol: "vless",
		Server:   "1.2.3.4",
		Port:     443,
	}
	settings := AppSettings{
		Mode:      "tun",
		TunStack:  "gvisor",
		RouteMode: "all",
		MixedPort: 2080,
		AllowLAN:  true,
	}
	cfgBytes, err := BuildAndroidSingBoxConfig(node, settings, 0)
	if err != nil {
		t.Fatalf("BuildAndroidSingBoxConfig: %v", err)
	}
	var cfg struct {
		Inbounds []struct {
			Type       string `json:"type"`
			Tag        string `json:"tag"`
			Listen     string `json:"listen"`
			ListenPort int    `json:"listen_port"`
		} `json:"inbounds"`
	}
	if err := json.Unmarshal(cfgBytes, &cfg); err != nil {
		t.Fatalf("разбор конфига: %v", err)
	}

	found := false
	for _, in := range cfg.Inbounds {
		if in.Tag == "lan-share-in" {
			found = true
			if in.Listen != "0.0.0.0" {
				t.Fatalf("LAN inbound должен слушать 0.0.0.0, получен %q", in.Listen)
			}
			if in.ListenPort != LanSharePort {
				t.Fatalf("LAN inbound должен слушать порт %d, получен %d", LanSharePort, in.ListenPort)
			}
			if in.Type != "mixed" {
				t.Fatalf("LAN inbound должен быть mixed, получен %q", in.Type)
			}
		}
	}
	if !found {
		t.Fatalf("при AllowLAN=true конфиг должен содержать inbound lan-share-in на 0.0.0.0:%d", LanSharePort)
	}
}

func TestLanShareConfigBuilderOmitsInboundWhenDisabled(t *testing.T) {
	node := &ServerNode{
		ID:       "no-lan-node",
		Protocol: "vless",
		Server:   "1.2.3.4",
		Port:     443,
	}
	settings := AppSettings{
		Mode:      "tun",
		TunStack:  "gvisor",
		RouteMode: "all",
		MixedPort: 2080,
		AllowLAN:  false,
	}
	cfgBytes, err := BuildAndroidSingBoxConfig(node, settings, 0)
	if err != nil {
		t.Fatalf("BuildAndroidSingBoxConfig: %v", err)
	}
	if containsString(string(cfgBytes), "lan-share-in") {
		t.Fatalf("при AllowLAN=false inbound lan-share-in не должен создаваться")
	}
}

func TestGetLanShareInfoJSON(t *testing.T) {
	globalApp.mu.Lock()
	globalApp.stateFile = ""
	globalApp.state.Settings.AllowLAN = false
	globalApp.mu.Unlock()

	raw := GetLanShareInfo()
	var info LanShareInfo
	if err := json.Unmarshal([]byte(raw), &info); err != nil {
		t.Fatalf("GetLanShareInfo должен возвращать валидный JSON: %v", err)
	}
	if info.Enabled {
		t.Fatalf("ожидался enabled=false")
	}
	if info.Port != LanSharePort {
		t.Fatalf("ожидался порт %d, получен %d", LanSharePort, info.Port)
	}
	if info.Warning == "" {
		t.Fatalf("предупреждение о безопасности обязательно")
	}
}

// --- вспомогательные функции (без strings.Contains ради читаемости теста) ---

func lastIndexByte(s string, b byte) int {
	for i := len(s) - 1; i >= 0; i-- {
		if s[i] == b {
			return i
		}
	}
	return -1
}

func hasPortSuffix(addr string, port int) bool {
	idx := lastIndexByte(addr, ':')
	if idx < 0 {
		return false
	}
	p := 0
	for _, c := range addr[idx+1:] {
		if c < '0' || c > '9' {
			return false
		}
		p = p*10 + int(c-'0')
	}
	return p == port
}

func containsString(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
