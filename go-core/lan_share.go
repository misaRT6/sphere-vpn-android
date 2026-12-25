package shermecore

import (
	"encoding/json"
	"fmt"
	"net"
	"strings"
)

// LAN Sharing: при AllowLAN локальный mixed-прокси слушает 0.0.0.0:10808,
// чтобы раздавать VPN-трафик устройствам в Wi-Fi-сети.

const (
	// LanSharePort — порт LAN-прокси (отдельный от внутреннего mixed 2080).
	LanSharePort = 10808
)

// LanShareInfo — данные для UI: адрес прокси в Wi-Fi-сети.
type LanShareInfo struct {
	Enabled   bool     `json:"enabled"`
	Port      int      `json:"port"`
	Addresses []string `json:"addresses"` // "192.168.1.5:10808"
	PrimaryIP string   `json:"primaryIp"` // первый Wi-Fi IPv4 телефона
	Warning   string   `json:"warning"`
}

// GetLanShareInfo возвращает IPv4-адреса телефона в локальной сети и порт
// LAN-прокси. Использует общий сканер интерфейсов (getLANAddressesLocked
// работает по MixedPort; здесь — фиксированный LanSharePort).
func GetLanShareInfo() string {
	globalApp.mu.Lock()
	enabled := globalApp.state.Settings.AllowLAN
	globalApp.mu.Unlock()

	addrs := lanShareAddresses(enabled)
	info := LanShareInfo{
		Enabled:   enabled,
		Port:      LanSharePort,
		Addresses: addrs,
		Warning:   lanShareWarning(),
	}
	if len(addrs) > 0 {
		info.PrimaryIP = strings.Split(addrs[0], ":")[0]
	}
	b, err := json.Marshal(info)
	if err != nil {
		return "{}"
	}
	return string(b)
}

// lanShareAddresses — IPv4:port всех незапущенных/не-tun интерфейсов.
// enabled=false возвращает пустой список — UI показывает только заглушку.
func lanShareAddresses(enabled bool) []string {
	if !enabled {
		return nil
	}
	return collectIPv4Addresses(LanSharePort)
}

// collectIPv4Addresses — чистая функция: IPv4-адреса всех поднятых
// физических интерфейсов (без loopback, tun и link-local 169.254.x.x).
func collectIPv4Addresses(port int) []string {
	out := []string{}
	ifaces, err := net.Interfaces()
	if err != nil {
		return out
	}
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		if strings.HasPrefix(iface.Name, "tun") || strings.HasPrefix(iface.Name, "rmnet") {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			var ip net.IP
			switch v := a.(type) {
			case *net.IPNet:
				ip = v.IP
			case *net.IPAddr:
				ip = v.IP
			}
			if ip == nil || ip.IsLoopback() || ip.To4() == nil {
				continue
			}
			if ip.To4()[0] == 169 && ip.To4()[1] == 254 {
				continue
			}
			out = append(out, fmt.Sprintf("%s:%d", ip.To4().String(), port))
		}
	}
	return out
}

// lanShareWarning — текст предупреждения о безопасности открытого прокси.
func lanShareWarning() string {
	return "Открытый прокси в локальной сети: любой пользователь вашего Wi-Fi сможет направлять трафик через этот VPN. Используйте только в доверенной сети."
}
