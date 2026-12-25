package shermecore

import (
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
)

type AppSettings struct {
	Mode              string `json:"mode"`      // "tun" | "proxy"
	TunStack          string `json:"tunStack"`  // "gvisor" | "system" | "mixed"
	RouteMode         string `json:"routeMode"` // "all" | "ru_bypass" | "custom"
	RemoteDNS         string `json:"remoteDns"` // "1.1.1.1" | "8.8.8.8" | "9.9.9.9" | "94.140.14.14" | "custom"
	CustomDNS         string `json:"customDns"`
	KillSwitch        bool   `json:"killSwitch"`
	DnsLeakProtection bool   `json:"dnsLeakProtection"`
	MinimizeToTray    bool   `json:"minimizeToTray"`
	AutoStartWindows  bool   `json:"autoStartWindows"`
	AutoConnect       bool   `json:"autoConnect"`
	AutoConnectID     string `json:"autoConnectId"`
	AllowLAN          bool   `json:"allowLan"`
	WebRtcProtection  bool   `json:"webRtcProtection"`
	TlsFragment       bool   `json:"tlsFragment"`
	FailoverEnabled   bool   `json:"failoverEnabled"`
	AutoUpdateSubs    bool   `json:"autoUpdateSubs"`
	AutoCheckUpdates  bool   `json:"autoCheckUpdates"`
	SubUpdateInterval int    `json:"subUpdateInterval"`
	ActivePreset      string `json:"activePreset"`
	DirectDomains     string `json:"directDomains"`
	ProxyDomains      string `json:"proxyDomains"`
	BlockDomains      string `json:"blockDomains"`
	ProxyProcesses    string `json:"proxyProcesses"`
	DirectProcesses   string `json:"directProcesses"`
	MixedPort         int    `json:"mixedPort"`
	BinaryPath        string `json:"binaryPath"`
	// Wi-Fi авто-подключение: доверенные SSID (JSON-массив строк) и
	// поведение в сетях, где SSID недоступен (Android 10+ Location-ограничение).
	TrustedWifiSSIDs         []string `json:"trustedWifiSSIDs,omitempty"`
	AutoConnectUntrustedWifi bool     `json:"autoConnectUntrustedWifi"`
}

func splitList(raw string) []string {
	var out []string
	for _, line := range strings.Split(strings.ReplaceAll(raw, ",", "\n"), "\n") {
		p := strings.TrimSpace(line)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

// BuildAndroidSingBoxConfig собирает JSON-конфиг sing-box для Android VpnService (libbox), включая мосты VSM и Xray XHTTP.
func BuildAndroidSingBoxConfig(node *ServerNode, s AppSettings, bridgeSocksPort int) ([]byte, error) {
	return buildAndroidSingBoxConfigFull(node, s, bridgeSocksPort, "", "")
}

func buildAndroidSingBoxConfigWithSecret(node *ServerNode, s AppSettings, bridgeSocksPort int, clashSecret string) ([]byte, error) {
	return buildAndroidSingBoxConfigFull(node, s, bridgeSocksPort, clashSecret, "")
}

func buildAndroidSingBoxConfigFull(node *ServerNode, s AppSettings, bridgeSocksPort int, clashSecret string, logOutputPath string) ([]byte, error) {
	if s.MixedPort <= 0 {
		s.MixedPort = 2080
	}
	// На Android (VpnService без root) работает только user-space стек gvisor — игнорируем system/mixed из старых конфигов.
	s.TunStack = "gvisor"
	s.Mode = "tun"

	dnsInput := s.RemoteDNS
	if dnsInput == "custom" && strings.TrimSpace(s.CustomDNS) != "" {
		dnsInput = strings.TrimSpace(s.CustomDNS)
	}
	dnsHost := "1.1.1.1"
	dnsPath := "/dns-query"
	if dnsInput != "" {
		if strings.Contains(dnsInput, "://") {
			if u, err := url.Parse(dnsInput); err == nil && u.Hostname() != "" {
				dnsHost = u.Hostname()
				if u.Path != "" {
					dnsPath = u.Path
				}
			}
		} else {
			dnsHost = dnsInput
		}
	}
	dnsTlsName := dnsHost
	switch dnsHost {
	case "1.1.1.1", "1.0.0.1":
		dnsTlsName = "cloudflare-dns.com"
	case "8.8.8.8", "8.8.4.4":
		dnsTlsName = "dns.google"
	case "9.9.9.9":
		dnsTlsName = "dns.quad9.net"
	case "94.140.14.14":
		dnsTlsName = "dns.adguard-dns.com"
	}

	listenIP := "127.0.0.1"
	if s.AllowLAN {
		listenIP = "0.0.0.0"
	}

	inbounds := []map[string]interface{}{
		{
			"type":        "mixed",
			"tag":         "mixed-in",
			"listen":      listenIP,
			"listen_port": s.MixedPort,
		},
	}

	// LAN Sharing: отдельный inbound на 0.0.0.0:10808 для раздачи VPN
	// устройствам в Wi-Fi-сети (в дополнение к внутреннему mixed на 127.0.0.1).
	if s.AllowLAN {
		inbounds = append(inbounds, map[string]interface{}{
			"type":        "mixed",
			"tag":         "lan-share-in",
			"listen":      "0.0.0.0",
			"listen_port": LanSharePort,
		})
	}

	if s.Mode != "proxy" {
		tunInbound := map[string]interface{}{
			"type":         "tun",
			"tag":          "tun-in",
			"address":      []string{"172.19.0.1/30", "fdfe:dcba:9876::1/126"},
			"mtu":          1500,
			"auto_route":   true,
			"strict_route": s.KillSwitch,
			"stack":        s.TunStack,
		}
		if bridgeSocksPort > 0 {
			excludeIP := ""
			if needsVsmBackend(node) {
				excludeIP = vsmExcludeTargetIP(node)
			} else if node.ResolvedIP != "" && net.ParseIP(node.ResolvedIP) != nil {
				excludeIP = node.ResolvedIP
			} else if net.ParseIP(node.Server) != nil {
				excludeIP = node.Server
			}
			if excludeIP != "" {
				tunInbound["route_exclude_address"] = []string{excludeIP + "/32"}
			}
		}
		inbounds = append(inbounds, tunInbound)
	}

	var endpoints []map[string]interface{}
	outbounds := []map[string]interface{}{
		{"type": "direct", "tag": "direct"},
	}

	if bridgeSocksPort > 0 {
		proxyOutbound := map[string]interface{}{
			"type":        "socks",
			"tag":         "proxy",
			"server":      "127.0.0.1",
			"server_port": bridgeSocksPort,
			"version":     "5",
		}
		outbounds = append([]map[string]interface{}{proxyOutbound}, outbounds...)
	} else if strings.EqualFold(node.Protocol, "auto_json") && len(node.SubNodes) > 0 {
		var childTags []string
		var childOutbounds []map[string]interface{}
		for i, child := range node.SubNodes {
			tag := fmt.Sprintf("auto-%d", i)
			if strings.EqualFold(child.Protocol, "wireguard") {
				ep := buildWireGuardEndpoint(child)
				ep["tag"] = tag
				endpoints = append(endpoints, ep)
			} else {
				ob := buildStandardOutbound(child, s)
				ob["tag"] = tag
				childOutbounds = append(childOutbounds, ob)
			}
			childTags = append(childTags, tag)
		}
		urltestOutbound := map[string]interface{}{
			"type":      "urltest",
			"tag":       "proxy",
			"outbounds": childTags,
			"url":       "https://www.gstatic.com/generate_204",
			"interval":  "2m",
			"tolerance": 50,
		}
		outbounds = append([]map[string]interface{}{urltestOutbound}, append(childOutbounds, outbounds...)...)
	} else if strings.ToLower(node.Protocol) == "wireguard" {
		endpoints = append(endpoints, buildWireGuardEndpoint(node))
	} else {
		proxyOutbound := buildStandardOutbound(node, s)
		outbounds = append([]map[string]interface{}{proxyOutbound}, outbounds...)
	}

	routeRules := []map[string]interface{}{
		{"action": "sniff"},
		{"protocol": "dns", "action": "hijack-dns"},
		// Мгновенный отказ на DoT (порт 853) к виртуальному TUN DNS, чтобы Android Private DNS (Авто) сразу слал DNS на 53 -> hijack-dns
		{"ip_cidr": []string{"172.19.0.2/32"}, "port": []int{853}, "action": "reject"},
		{"ip_is_private": true, "outbound": "direct"},
	}
	if bridgeSocksPort > 0 {
		excludeIP := vsmExcludeTargetIP(node)
		if excludeIP != "" {
			routeRules = append(routeRules, map[string]interface{}{
				"ip_cidr":  []string{excludeIP + "/32"},
				"outbound": "direct",
			})
		}
		var bypassDomains []string
		if node.Server != "" && net.ParseIP(node.Server) == nil {
			bypassDomains = append(bypassDomains, node.Server)
		}
		if bh := vsmBaseHost(node); bh != "" && net.ParseIP(bh) == nil && bh != node.Server {
			bypassDomains = append(bypassDomains, bh)
		}
		if len(bypassDomains) > 0 {
			routeRules = append(routeRules, map[string]interface{}{
				"domain":   bypassDomains,
				"outbound": "direct",
			})
		}
	}

	if s.WebRtcProtection {
		routeRules = append(routeRules, map[string]interface{}{
			"protocol": "udp",
			"port":     []int{3478, 5349},
			"action":   "reject",
		})
	}
	if s.DnsLeakProtection {
		routeRules = append(routeRules, map[string]interface{}{
			"ip_version": 6,
			"action":     "reject",
		})
	}
	if blockDoms := splitList(s.BlockDomains); len(blockDoms) > 0 {
		routeRules = append(routeRules, map[string]interface{}{
			"domain_suffix": blockDoms,
			"action":        "reject",
		})
	}
	if dirProcs := splitList(s.DirectProcesses); len(dirProcs) > 0 {
		routeRules = append(routeRules, map[string]interface{}{
			"package_name": dirProcs,
			"outbound":     "direct",
		})
	}
	if prxProcs := splitList(s.ProxyProcesses); len(prxProcs) > 0 {
		routeRules = append(routeRules, map[string]interface{}{
			"package_name": prxProcs,
			"outbound":     "proxy",
		})
	}
	if dirDoms := splitList(s.DirectDomains); len(dirDoms) > 0 {
		routeRules = append(routeRules, map[string]interface{}{
			"domain_suffix": dirDoms,
			"outbound":      "direct",
		})
	}
	if prxDoms := splitList(s.ProxyDomains); len(prxDoms) > 0 {
		routeRules = append(routeRules, map[string]interface{}{
			"domain_suffix": prxDoms,
			"outbound":      "proxy",
		})
	}

	if s.RouteMode == "ru_bypass" {
		routeRules = append(routeRules,
			map[string]interface{}{
				"domain_suffix": []string{
					".ru", ".su", ".рф", ".xn--p1ai",
					"yandex.ru", "yandex.net", "ya.ru", "dzen.ru",
					"vk.com", "userapi.com", "mail.ru",
					"gosuslugi.ru", "sberbank.ru", "tbank.ru", "tinkoff.ru", "vtb.ru", "alfabank.ru",
					"ozon.ru", "wildberries.ru", "avito.ru", "mos.ru", "kinopoisk.ru",
				},
				"outbound": "direct",
			},
			map[string]interface{}{
				"ip_cidr": []string{
					"77.88.0.0/18", "87.250.224.0/19", "95.108.128.0/17", "213.180.192.0/19",
					"87.240.128.0/18", "93.186.224.0/21", "95.213.0.0/18",
				},
				"outbound": "direct",
			},
		)
	}

	finalOutbound := "proxy"
	if s.RouteMode == "custom" {
		finalOutbound = "direct"
	}

	var dnsRules []map[string]interface{}
	if s.RouteMode == "ru_bypass" {
		dnsRules = append(dnsRules, map[string]interface{}{
			"domain_suffix": []string{
				".ru", ".su", ".рф", ".xn--p1ai",
				"yandex.ru", "yandex.net", "ya.ru", "dzen.ru",
				"vk.com", "userapi.com", "mail.ru",
				"gosuslugi.ru", "sberbank.ru", "tbank.ru", "tinkoff.ru", "vtb.ru", "alfabank.ru",
			},
			"server": "dns-direct",
		})
	}
	if dirDoms := splitList(s.DirectDomains); len(dirDoms) > 0 {
		dnsRules = append(dnsRules, map[string]interface{}{
			"domain_suffix": dirDoms,
			"server":        "dns-direct",
		})
	}

	dnsConfig := map[string]interface{}{
		"servers": []map[string]interface{}{
			{
				"type":            "https",
				"tag":             "dns-remote",
				"server":          dnsHost,
				"server_port":     443,
				"path":            dnsPath,
				"domain_resolver": "dns-direct",
				"detour":          "proxy",
				"tls": map[string]interface{}{
					"enabled":     true,
					"server_name": dnsTlsName,
				},
			},
			{
				"type":        "udp",
				"tag":         "dns-direct",
				"server":      "77.88.8.8",
				"server_port": 53,
			},
		},
		"final":    "dns-remote",
		"strategy": "ipv4_only",
	}
	if len(dnsRules) > 0 {
		dnsConfig["rules"] = dnsRules
	}

	logCfg := map[string]interface{}{
		"level":     "info",
		"timestamp": true,
	}
	if logOutputPath != "" {
		logCfg["output"] = logOutputPath
	}

	config := map[string]interface{}{
		"log":       logCfg,
		"dns":       dnsConfig,
		"inbounds":  inbounds,
		"outbounds": outbounds,
		"route": map[string]interface{}{
			"rules":                   routeRules,
			"final":                   finalOutbound,
			"default_domain_resolver": "dns-direct",
		},
		"experimental": map[string]interface{}{
			"clash_api": map[string]interface{}{
				"external_controller": "127.0.0.1:19090",
				"secret":              clashSecret,
			},
		},
	}
	if len(endpoints) > 0 {
		config["endpoints"] = endpoints
	}

	return json.MarshalIndent(config, "", "  ")
}

func buildWireGuardEndpoint(node *ServerNode) map[string]interface{} {
	peer := map[string]interface{}{
		"address":     node.Server,
		"port":        node.Port,
		"public_key":  node.PeerPublicKey,
		"allowed_ips": []string{"0.0.0.0/0"},
	}
	if node.PreSharedKey != "" {
		peer["pre_shared_key"] = node.PreSharedKey
	}
	if node.Reserved != "" {
		var rBytes []int
		for _, part := range strings.Split(node.Reserved, ",") {
			if v, err := strconv.Atoi(strings.TrimSpace(part)); err == nil {
				rBytes = append(rBytes, v)
			}
		}
		if len(rBytes) > 0 {
			peer["reserved"] = rBytes
		}
	}

	var addrs []string
	for _, a := range strings.Split(firstNonEmpty(node.LocalAddress, "10.0.0.2/32"), ",") {
		a = strings.TrimSpace(a)
		if a != "" {
			if !strings.Contains(a, "/") {
				a += "/32"
			}
			addrs = append(addrs, a)
		}
	}
	if len(addrs) == 0 {
		addrs = []string{"10.0.0.2/32"}
	}

	ep := map[string]interface{}{
		"type":        "wireguard",
		"tag":         "proxy",
		"system":      false,
		"address":     addrs,
		"private_key": node.PrivateKey,
		"peers":       []map[string]interface{}{peer},
	}
	if node.MTU > 0 {
		ep["mtu"] = node.MTU
	}
	return ep
}

func buildStandardOutbound(node *ServerNode, s AppSettings) map[string]interface{} {
	switch node.Protocol {
	case "hysteria2":
		ob := map[string]interface{}{
			"type":        "hysteria2",
			"tag":         "proxy",
			"server":      node.Server,
			"server_port": node.Port,
			"password":    node.Password,
			"tls": map[string]interface{}{
				"enabled":     true,
				"server_name": firstNonEmpty(node.SNI, node.Server),
				"insecure":    node.Insecure,
			},
		}
		if node.ObfsType != "" && strings.ToLower(node.ObfsType) != "none" {
			ob["obfs"] = map[string]interface{}{
				"type":     node.ObfsType,
				"password": node.ObfsPassword,
			}
		}
		return ob

	case "tuic":
		var alpnList []string
		for _, a := range strings.Split(firstNonEmpty(node.ALPN, "h3"), ",") {
			a = strings.TrimSpace(a)
			if a != "" {
				alpnList = append(alpnList, a)
			}
		}
		return map[string]interface{}{
			"type":               "tuic",
			"tag":                "proxy",
			"server":             node.Server,
			"server_port":        node.Port,
			"uuid":               node.UUID,
			"password":           node.Password,
			"congestion_control": firstNonEmpty(node.CongestionControl, "bbr"),
			"udp_relay_mode":     firstNonEmpty(node.UDPRelayMode, "native"),
			"zero_rtt_handshake": true,
			"tls": map[string]interface{}{
				"enabled":     true,
				"server_name": firstNonEmpty(node.SNI, node.Server),
				"alpn":        alpnList,
				"insecure":    node.Insecure,
			},
		}

	case "ss":
		return map[string]interface{}{
			"type":        "shadowsocks",
			"tag":         "proxy",
			"server":      node.Server,
			"server_port": node.Port,
			"method":      firstNonEmpty(node.Cipher, "aes-256-gcm"),
			"password":    node.Password,
		}

	case "socks":
		ob := map[string]interface{}{
			"type":        "socks",
			"tag":         "proxy",
			"server":      node.Server,
			"server_port": node.Port,
			"version":     "5",
		}
		if node.Username != "" {
			ob["username"] = node.Username
			ob["password"] = node.Password
		}
		return ob

	case "trojan":
		ob := map[string]interface{}{
			"type":        "trojan",
			"tag":         "proxy",
			"server":      node.Server,
			"server_port": node.Port,
			"password":    node.Password,
		}
		attachTLSAndTransport(ob, node, s)
		return ob

	default:
		ob := map[string]interface{}{
			"type":        node.Protocol,
			"tag":         "proxy",
			"server":      node.Server,
			"server_port": node.Port,
			"uuid":        node.UUID,
		}
		if node.Protocol == "vless" && node.Flow != "" {
			ob["flow"] = node.Flow
		}
		if node.Protocol == "vmess" {
			ob["security"] = firstNonEmpty(node.Cipher, "auto")
			ob["alter_id"] = node.AlterID
		}
		attachTLSAndTransport(ob, node, s)
		return ob
	}
}

func attachTLSAndTransport(ob map[string]interface{}, node *ServerNode, s AppSettings) {
	if node.Security == "tls" || node.Security == "reality" {
		tlsObj := map[string]interface{}{
			"enabled":     true,
			"server_name": firstNonEmpty(node.SNI, node.Server),
			"insecure":    node.Insecure,
			"utls": map[string]interface{}{
				"enabled":     true,
				"fingerprint": firstNonEmpty(node.Fingerprint, "chrome"),
			},
		}
		if s.TlsFragment {
			tlsObj["fragment"] = true
			tlsObj["fragment_fallback_delay"] = "500ms"
		}
		if node.ALPN != "" {
			tlsObj["alpn"] = strings.Split(node.ALPN, ",")
		}
		if node.Security == "reality" {
			realityObj := map[string]interface{}{
				"enabled": true,
			}
			if node.PublicKey != "" {
				realityObj["public_key"] = node.PublicKey
			}
			if node.ShortID != "" {
				realityObj["short_id"] = node.ShortID
			}
			tlsObj["reality"] = realityObj
		}
		ob["tls"] = tlsObj
	}

	switch node.Network {
	case "ws":
		wsObj := map[string]interface{}{
			"type": "ws",
			"path": firstNonEmpty(node.Path, "/"),
		}
		if node.Host != "" {
			wsObj["headers"] = map[string]string{
				"Host": node.Host,
			}
		}
		ob["transport"] = wsObj
	case "grpc":
		ob["transport"] = map[string]interface{}{
			"type":         "grpc",
			"service_name": node.ServiceName,
		}
	case "http", "h2":
		ob["transport"] = map[string]interface{}{
			"type": "http",
			"path": firstNonEmpty(node.Path, "/"),
		}
	case "httpupgrade", "xhttp":
		ob["transport"] = map[string]interface{}{
			"type": "httpupgrade",
			"path": firstNonEmpty(node.Path, "/"),
			"host": node.Host,
		}
	}
}
