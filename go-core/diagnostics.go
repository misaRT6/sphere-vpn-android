package shermecore

import (
	"crypto/tls"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Диагностика 1 кликом: сборка отчёта о состоянии VPN-соединения —
// внешний IP/страна через туннель, DNS/IPv6 leak, активный транспорт,
// статусы PQ-768 / Shaper / CDN, пинг, статус TUN.

// DiagnosticReport — полный отчёт диагностики для UI и буфера обмена.
type DiagnosticReport struct {
	GeneratedAt     string   `json:"generatedAt"`
	Connected       bool     `json:"connected"`
	ActiveNode      string   `json:"activeNode"`
	ExternalIP      string   `json:"externalIp"`
	Country         string   `json:"country"`
	CountryCode     string   `json:"countryCode"`
	PingMs          int      `json:"pingMs"`
	Transport       string   `json:"transport"`
	PQ768           string   `json:"pq768"`        // "включён" | "выключен"
	Shaper          string   `json:"shaper"`       // профиль или "выключен"
	CDN             string   `json:"cdn"`          // базовый CDN URL или "нет"
	CDNFallbacks    int      `json:"cdnFallbacks"` // число резервных CDN
	TunStatus       string   `json:"tunStatus"`    // "активен" | "не активен"
	DnsLeakRisk     string   `json:"dnsLeakRisk"`  // "защищено" | "риск"
	IPv6LeakRisk    string   `json:"ipv6LeakRisk"` // "защищено" | "риск"
	AllowLAN        bool     `json:"allowLan"`
	KillSwitch      bool     `json:"killSwitch"`
	FailoverEnabled bool     `json:"failoverEnabled"`
	Errors          []string `json:"errors,omitempty"`
}

// RunDiagnostics собирает отчёт. Проверки через туннель выполняются только
// при активном соединении; без соединения отчёт всё равно формируется.
func RunDiagnostics() (string, error) {
	globalApp.mu.Lock()
	st := globalApp.getStatusLocked()
	settings := globalApp.state.Settings
	var node *ServerNode
	for _, s := range globalApp.state.Servers {
		if s.ID == globalApp.activeID {
			node = s
			break
		}
	}
	globalApp.mu.Unlock()

	rep := DiagnosticReport{
		GeneratedAt:     time.Now().Format("02.01.2006 15:04:05"),
		Connected:       st.Connected,
		PingMs:          -1,
		AllowLAN:        settings.AllowLAN,
		KillSwitch:      settings.KillSwitch,
		FailoverEnabled: settings.FailoverEnabled,
	}

	if node != nil {
		rep.ActiveNode = node.Name
		rep.PingMs = node.Ping
		rep.Transport = formatDiagnosticTransport(node)
		if node.VsmPQPublicKey != "" {
			rep.PQ768 = "включён (ML-KEM-768 гибрид)"
		} else {
			rep.PQ768 = "выключен (классический X25519)"
		}
		if node.VsmShaperProfile != "" {
			rep.Shaper = node.VsmShaperProfile
		} else {
			rep.Shaper = "выключен"
		}
		if node.VsmBaseURL != "" {
			rep.CDN = node.VsmBaseURL
			rep.CDNFallbacks = len(splitNonEmpty(node.VsmFallbackCDNs))
		}
	}

	if st.Connected {
		globalApp.mu.Lock()
		exitHop := globalApp.exitHop
		globalApp.mu.Unlock()
		if exitHop != nil && exitHop.IP != "" {
			rep.ExternalIP = exitHop.IP
			rep.Country = exitHop.Country
			rep.CountryCode = exitHop.CountryCode
		} else if hop, err := probeExitIP(); err == nil && hop != nil {
			rep.ExternalIP = hop.IP
			rep.Country = hop.Country
			rep.CountryCode = hop.CountryCode
		} else {
			rep.Errors = append(rep.Errors, "внешний IP через туннель не определён")
		}
		rep.TunStatus = "активен (TUN + auto_route)"
		// DNS leak: при DnsLeakProtection весь UDP/53 и IPv6 режутся правилами маршрута.
		if settings.DnsLeakProtection {
			rep.DnsLeakRisk = "защищено (hijack-dns + reject IPv6)"
		} else {
			rep.DnsLeakRisk = "риск: защита DNS отключена в настройках"
		}
		if settings.DnsLeakProtection || settings.KillSwitch {
			rep.IPv6LeakRisk = "защищено (IPv6 отклоняется правилом маршрута)"
		} else {
			rep.IPv6LeakRisk = "риск: IPv6 не блокируется"
		}
	} else {
		rep.TunStatus = "не активен (нет подключения)"
		rep.DnsLeakRisk = "нет соединения"
		rep.IPv6LeakRisk = "нет соединения"
		rep.Errors = append(rep.Errors, "VPN не подключён — проверки через туннель пропущены")
	}

	b, err := json.MarshalIndent(rep, "", "  ")
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// formatDiagnosticTransport — человекочитаемый транспорт узла.
func formatDiagnosticTransport(node *ServerNode) string {
	if needsVsmBackend(node) {
		t := firstNonEmpty(node.VsmTransport, "xhttp")
		return "VSM-" + t
	}
	if needsXrayBackend(node) {
		return "Xray-" + firstNonEmpty(node.Network, "xhttp")
	}
	proto := firstNonEmpty(node.Protocol, "vless")
	net_ := firstNonEmpty(node.Network, "tcp")
	sec := firstNonEmpty(node.Security, "none")
	return fmt.Sprintf("%s-%s-%s", proto, net_, sec)
}

// probeExitIP — быстрый запрос внешнего IP через активный локальный прокси.
func probeExitIP() (*RouteHop, error) {
	globalApp.mu.Lock()
	port := globalApp.state.Settings.MixedPort
	globalApp.mu.Unlock()
	if port <= 0 {
		port = 2080
	}
	pURL, _ := url.Parse(fmt.Sprintf("http://127.0.0.1:%d", port))
	client := &http.Client{
		Timeout: 6 * time.Second,
		Transport: &http.Transport{
			Proxy:           http.ProxyURL(pURL),
			TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12},
		},
	}
	hop, err := globalApp.resolveHopGeo(client, "", "exit", "", 0)
	if err != nil {
		return nil, err
	}
	return hop, nil
}

// FormatDiagnosticReportText — текстовое представление отчёта для буфера обмена.
func FormatDiagnosticReportText(repJSON string) string {
	var rep DiagnosticReport
	if err := json.Unmarshal([]byte(repJSON), &rep); err != nil {
		return repJSON
	}
	var sb strings.Builder
	sb.WriteString("=== SHERME VPN — ОТЧЁТ ДИАГНОСТИКИ ===\n")
	fmt.Fprintf(&sb, "Сформирован:   %s\n", rep.GeneratedAt)
	fmt.Fprintf(&sb, "Соединение:    %v\n", rep.Connected)
	if rep.ActiveNode != "" {
		fmt.Fprintf(&sb, "Узел:          %s\n", rep.ActiveNode)
	}
	fmt.Fprintf(&sb, "Внешний IP:    %s", rep.ExternalIP)
	if rep.CountryCode != "" || rep.Country != "" {
		fmt.Fprintf(&sb, " [%s, %s]", rep.CountryCode, rep.Country)
	}
	sb.WriteString("\n")
	if rep.PingMs > 0 {
		fmt.Fprintf(&sb, "Пинг:          %d мс\n", rep.PingMs)
	}
	fmt.Fprintf(&sb, "Транспорт:     %s\n", rep.Transport)
	fmt.Fprintf(&sb, "PQ-768:        %s\n", rep.PQ768)
	fmt.Fprintf(&sb, "Shaper:        %s\n", rep.Shaper)
	fmt.Fprintf(&sb, "CDN:           %s", rep.CDN)
	if rep.CDNFallbacks > 0 {
		fmt.Fprintf(&sb, " (+%d резервных)", rep.CDNFallbacks)
	}
	sb.WriteString("\n")
	fmt.Fprintf(&sb, "TUN:           %s\n", rep.TunStatus)
	fmt.Fprintf(&sb, "DNS leak:      %s\n", rep.DnsLeakRisk)
	fmt.Fprintf(&sb, "IPv6 leak:     %s\n", rep.IPv6LeakRisk)
	fmt.Fprintf(&sb, "Kill Switch:   %v\n", rep.KillSwitch)
	fmt.Fprintf(&sb, "Failover:      %v\n", rep.FailoverEnabled)
	fmt.Fprintf(&sb, "LAN Sharing:   %v\n", rep.AllowLAN)
	if len(rep.Errors) > 0 {
		sb.WriteString("Замечания:\n")
		for _, e := range rep.Errors {
			fmt.Fprintf(&sb, "  - %s\n", e)
		}
	}
	return sb.String()
}

// splitNonEmpty — разбиение CSV-строки на непустые элементы.
func splitNonEmpty(csv string) []string {
	var out []string
	for _, p := range strings.Split(csv, ",") {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}
