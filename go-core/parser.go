package shermecore

import (
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"sherme-core/pkg/proto"
)

type ServerNode struct {
	ID           string  `json:"id"`
	Name         string  `json:"name"`
	Protocol     string  `json:"protocol"` // vless, vmess, hysteria2, ss, socks, trojan, wireguard, tuic
	Server       string  `json:"server"`
	ResolvedIP   string  `json:"resolvedIp"`
	Port         int     `json:"port"`
	UUID         string  `json:"uuid"`
	Password     string  `json:"password"`
	Username     string  `json:"username"`
	AlterID      int     `json:"alterId"`
	Cipher       string  `json:"cipher"`
	Flow         string  `json:"flow"`
	Encryption   string  `json:"encryption,omitempty"`
	Network      string  `json:"network"`  // tcp, udp, ws, grpc, http, xhttp, httpupgrade
	Security     string  `json:"security"` // none, tls, reality
	SNI          string  `json:"sni"`
	Fingerprint  string  `json:"fingerprint"`
	PublicKey    string  `json:"publicKey"`
	ShortID      string  `json:"shortId"`
	Path         string  `json:"path"`
	Host         string  `json:"host"`
	ServiceName  string  `json:"serviceName"`
	ALPN         string  `json:"alpn"`
	ObfsType     string  `json:"obfsType"`
	ObfsPassword string  `json:"obfsPassword"`
	Insecure     bool    `json:"insecure"`
	SubID        string  `json:"subId"`
	Country      string  `json:"country"`
	CountryCode  string  `json:"countryCode"`
	City         string  `json:"city"`
	Lat          float64 `json:"lat"`
	Lon          float64 `json:"lon"`
	Ping         int     `json:"ping"`
	SpeedMbps    float64 `json:"speedMbps"`        // Р РµР·СѓР»СЊС‚Р°С‚ РІСЃС‚СЂРѕРµРЅРЅРѕРіРѕ СЃРїРёРґС‚РµСЃС‚Р° (#3)
	Favorite     bool    `json:"favorite"`         // РР·Р±СЂР°РЅРЅС‹Р№ СЃРµСЂРІРµСЂ (#9)
	Tag          string  `json:"tag"`              // РљР°С‚РµРіРѕСЂРёСЏ/С‚РµРі (#9)
	RawURI       string  `json:"rawUri,omitempty"` // РСЃС…РѕРґРЅС‹Р№ РёР»Рё РєР°РЅРѕРЅРёС‡РµСЃРєРёР№ URI РґР»СЏ QR-РєРѕРґР°
	// WireGuard / AmneziaWG
	PrivateKey      string `json:"privateKey,omitempty"`
	PeerPublicKey   string `json:"peerPublicKey,omitempty"`
	PreSharedKey    string `json:"preSharedKey,omitempty"`
	LocalAddress    string `json:"localAddress,omitempty"`
	MTU             int    `json:"mtu,omitempty"`
	Reserved        string `json:"reserved,omitempty"`
	JunkPacketCount int    `json:"junkPacketCount,omitempty"`
	Jmin            int    `json:"jmin,omitempty"`
	Jmax            int    `json:"jmax,omitempty"`
	// TUIC
	CongestionControl string `json:"congestionControl,omitempty"`
	UDPRelayMode      string `json:"udpRelayMode,omitempty"`
	// XHTTP / SplitHTTP
	XhttpMode  string `json:"xhttpMode,omitempty"`
	XhttpExtra string `json:"xhttpExtra,omitempty"`
	// VSM (Video Segment Masking)
	VsmBaseURL       string `json:"vsmBaseUrl,omitempty"`
	VsmEdgeIP        string `json:"vsmEdgeIp,omitempty"`
	VsmDoH           string `json:"vsmDoh,omitempty"`
	VsmPoolSize      int    `json:"vsmPoolSize,omitempty"`
	VsmRotationMin   int    `json:"vsmRotationMin,omitempty"`
	VsmTLSFrag       *bool  `json:"vsmTlsFrag,omitempty"`
	VsmEcoCache      *bool  `json:"vsmEcoCache,omitempty"`
	VsmFallbackChans string `json:"vsmFallbackChannels,omitempty"`
	VsmTransport     string `json:"vsmTransport,omitempty"`
	VsmXHTTPMode     string `json:"vsmXhttpMode,omitempty"`
	VsmFallbackCDNs  string `json:"vsmFallbackCdns,omitempty"`
	// VSM v3/v4: PQ-ключ, профиль ML-DPI шейпера и пресет камуфляжа
	VsmPQPublicKey          string `json:"vsmPqPublicKey,omitempty"`
	VsmShaperProfile        string `json:"vsmShaperProfile,omitempty"`
	VsmCamouflagePresetFile string `json:"vsmCamouflagePresetFile,omitempty"`
	// VSM v5: domain fronting, браузерный профиль, ECH, MTU-хинт, H3 decoy, chaff
	VsmHostHeader      string `json:"vsmHostHeader,omitempty"`
	VsmBrowserProfile  string `json:"vsmBrowserProfile,omitempty"`
	VsmECHEnabled      bool   `json:"vsmEchEnabled,omitempty"`
	VsmMTUHint         int    `json:"vsmMtuHint,omitempty"`
	VsmH3Decoy         bool   `json:"vsmH3Decoy,omitempty"`
	VsmBackgroundChaff bool   `json:"vsmBackgroundChaff,omitempty"`
	// Мульти-серверные JSON-конфиги (sing-box urltest / Xray leastPing balancer)
	RawJSON    string        `json:"rawJson,omitempty"`
	JSONEngine string        `json:"jsonEngine,omitempty"`
	SubNodes   []*ServerNode `json:"subNodes,omitempty"`
}

func ParseRawLinks(input string, subID string) []*ServerNode {
	trimmed := strings.TrimSpace(input)
	trimmed = strings.TrimPrefix(trimmed, "\xef\xbb\xbf")
	trimmed = strings.ReplaceAll(trimmed, "\u200b", "")
	trimmed = strings.ReplaceAll(trimmed, "\ufeff", "")
	trimmed = strings.TrimSpace(trimmed)
	if trimmed == "" {
		return nil
	}

	lower := strings.ToLower(trimmed)

	// 1. WireGuard / AmneziaWG .conf С„Р°Р№Р» (РЅРµС‡СѓРІСЃС‚РІРёС‚РµР»СЊРЅРѕ Рє СЂРµРіРёСЃС‚СЂСѓ)
	if (strings.Contains(lower, "[interface]") || strings.Contains(lower, "privatekey")) && strings.Contains(lower, "endpoint") {
		if node, err := parseWireGuardConf(trimmed, subID); err == nil && node != nil {
			return []*ServerNode{node}
		}
	}

	// 2. Clash / Mihomo YAML РєРѕРЅС„РёРіСѓСЂР°С†РёСЏ
	if strings.Contains(lower, "proxies:") {
		if clashNodes := parseClashYAML(trimmed, subID); len(clashNodes) > 0 {
			return clashNodes
		}
	}

	// 2.5. VSM (Video Segment Masking) client.json РєРѕРЅС„РёРіСѓСЂР°С†РёСЏ
	if strings.HasPrefix(trimmed, "{") && strings.Contains(lower, "\"serverpubhex\"") && strings.Contains(lower, "\"userpskhex\"") {
		if node, err := parseVsmClientJSON(trimmed, subID); err == nil && node != nil {
			return []*ServerNode{node}
		}
	}

	// 3. sing-box / Xray JSON (включая мульти-серверные JSON и массивы JSON-подписок с авто-выбором)
	if strings.HasPrefix(trimmed, "{") || strings.HasPrefix(trimmed, "[") {
		if jsonNodes := ParseAnyJSONConfig(trimmed, subID); len(jsonNodes) > 0 {
			return jsonNodes
		}
	}

	// 4. РР·РІР»РµС‡РµРЅРёРµ РІСЃРµС… РїРѕРґРґРµСЂР¶РёРІР°РµРјС‹С… URI РёР· Р»СЋР±РѕРіРѕ С‚РµРєСЃС‚Р° (РІРєР»СЋС‡Р°СЏ СЃРїРёСЃРєРё, markdown, РєР°РІС‹С‡РєРё)
	uris := extractURIsFromText(trimmed)
	if len(uris) > 0 {
		var nodes []*ServerNode
		for _, u := range uris {
			if node := parseSingleURI(u, subID); node != nil {
				nodes = append(nodes, node)
			}
		}
		if len(nodes) > 0 {
			return nodes
		}
	}

	// 5. Base64-РїРѕРґРїРёСЃРєР° РёР»Рё Р·Р°РєРѕРґРёСЂРѕРІР°РЅРЅС‹Р№ РєРѕРЅС„РёРі (РјРѕР¶РµС‚ СЃРѕРґРµСЂР¶Р°С‚СЊ URI, Clash YAML, JSON РёР»Рё .conf)
	if decoded, err := decodeBase64Flexible(trimmed); err == nil && strings.TrimSpace(decoded) != "" && decoded != trimmed {
		if b64Nodes := ParseRawLinks(decoded, subID); len(b64Nodes) > 0 {
			return b64Nodes
		}
	}

	return nil
}

func toLowerASCII(s string) string {
	b := make([]byte, len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		b[i] = c
	}
	return string(b)
}

func extractURIsFromText(text string) []string {
	schemes := []string{
		"vless://", "vmess://", "hysteria2://", "hy2://",
		"trojan://", "ss://", "socks5://", "socks://",
		"tuic://", "wireguard://", "wg://", "awg://",
		"vsm://", "rpn://",
	}

	var results []string
	lower := toLowerASCII(text)
	pos := 0
	for pos < len(text) {
		bestIdx := -1
		bestScheme := ""
		for _, s := range schemes {
			idx := strings.Index(lower[pos:], s)
			if idx != -1 {
				absIdx := pos + idx
				if bestIdx == -1 || absIdx < bestIdx {
					bestIdx = absIdx
					bestScheme = s
				}
			}
		}
		if bestIdx == -1 {
			break
		}

		start := bestIdx
		end := len(text)
		for i := start + len(bestScheme); i < len(text); i++ {
			c := text[i]
			if c == ' ' || c == '\t' || c == '\r' || c == '\n' || c == '"' || c == '\'' || c == '`' || c == '<' || c == '>' || c == '[' || c == ']' || c == '(' || c == ')' || c == ',' {
				end = i
				break
			}
		}
		uri := strings.TrimSpace(text[start:end])
		if len(uri) > len(bestScheme) {
			results = append(results, uri)
		}
		pos = end
	}
	return results
}

func parseSingleURI(line string, subID string) *ServerNode {
	line = strings.TrimSpace(line)
	lower := strings.ToLower(line)
	var node *ServerNode
	var err error

	switch {
	case strings.HasPrefix(lower, "vless://"):
		node, err = parseVLESS(line, subID)
	case strings.HasPrefix(lower, "vmess://"):
		node, err = parseVMess(line, subID)
	case strings.HasPrefix(lower, "hysteria2://"), strings.HasPrefix(lower, "hy2://"):
		node, err = parseHysteria2(line, subID)
	case strings.HasPrefix(lower, "trojan://"):
		node, err = parseTrojan(line, subID)
	case strings.HasPrefix(lower, "ss://"):
		node, err = parseShadowsocks(line, subID)
	case strings.HasPrefix(lower, "socks://"), strings.HasPrefix(lower, "socks5://"):
		node, err = parseSocks(line, subID)
	case strings.HasPrefix(lower, "tuic://"):
		node, err = parseTUIC(line, subID)
	case strings.HasPrefix(lower, "wireguard://"), strings.HasPrefix(lower, "wg://"), strings.HasPrefix(lower, "awg://"):
		node, err = parseWireGuardURI(line, subID)
	case strings.HasPrefix(lower, "vsm://"), strings.HasPrefix(lower, "rpn://"):
		node, err = parseVsmURI(line, subID)
	}

	if err == nil && node != nil {
		hostLower := strings.ToLower(strings.TrimSpace(node.Server))
		if hostLower == "" || hostLower == "0.0.0.0" || hostLower == "::" || hostLower == "[::]" {
			return nil
		}
		if node.RawURI == "" {
			node.RawURI = line
		}
		return node
	}
	return nil
}

func parseSingBoxJSON(input string, subID string) []*ServerNode {
	var root struct {
		Outbounds []map[string]interface{} `json:"outbounds"`
	}
	if err := json.Unmarshal([]byte(input), &root); err != nil || len(root.Outbounds) == 0 {
		var list []map[string]interface{}
		if err := json.Unmarshal([]byte(input), &list); err != nil || len(list) == 0 {
			return nil
		}
		root.Outbounds = list
	}

	var nodes []*ServerNode
	for _, ob := range root.Outbounds {
		proto := strings.ToLower(asString(ob["type"]))
		switch proto {
		case "shadowsocks":
			proto = "ss"
		case "vless", "vmess", "hysteria2", "trojan", "ss", "socks", "tuic", "wireguard":
		default:
			continue
		}
		server := asString(ob["server"])
		port := asInt(ob["server_port"], 0)
		if port == 0 {
			port = asInt(ob["port"], 443)
		}
		if server == "" {
			continue
		}

		name := firstNonEmpty(asString(ob["tag"]), asString(ob["name"]), fmt.Sprintf("%s %s:%d", strings.ToUpper(proto), server, port))
		node := &ServerNode{
			ID:          newNodeID(),
			Name:        name,
			Protocol:    proto,
			Server:      server,
			Port:        port,
			UUID:        firstNonEmpty(asString(ob["uuid"]), asString(ob["password"])),
			Password:    firstNonEmpty(asString(ob["password"]), asString(ob["uuid"])),
			Cipher:      firstNonEmpty(asString(ob["method"]), asString(ob["security"])),
			Flow:        asString(ob["flow"]),
			Network:     firstNonEmpty(asString(ob["network"]), "tcp"),
			Security:    "none",
			SubID:       subID,
			Country:     "Unknown",
			CountryCode: "UN",
		}

		if tlsObj, ok := ob["tls"].(map[string]interface{}); ok {
			if isTrueParam(asString(tlsObj["enabled"])) {
				node.Security = "tls"
				node.SNI = firstNonEmpty(asString(tlsObj["server_name"]), server)
				node.Insecure = isTrueParam(asString(tlsObj["insecure"]))
				if realityObj, ok := tlsObj["reality"].(map[string]interface{}); ok {
					if isTrueParam(asString(realityObj["enabled"])) {
						node.Security = "reality"
						node.PublicKey = asString(realityObj["public_key"])
						node.ShortID = asString(realityObj["short_id"])
					}
				}
			}
		}

		if trObj, ok := ob["transport"].(map[string]interface{}); ok {
			if t := asString(trObj["type"]); t != "" {
				node.Network = strings.ToLower(t)
			}
			node.Path = asString(trObj["path"])
			node.Host = asString(trObj["host"])
			node.ServiceName = asString(trObj["service_name"])
		}

		nodes = append(nodes, node)
	}
	return nodes
}

func parseClashYAML(input string, subID string) []*ServerNode {
	lines := strings.Split(strings.ReplaceAll(input, "\r\n", "\n"), "\n")
	var nodes []*ServerNode
	inProxies := false
	var currentBlock []string

	flushBlock := func() {
		if len(currentBlock) == 0 {
			return
		}
		if node := parseClashProxyBlock(currentBlock, subID); node != nil {
			nodes = append(nodes, node)
		}
		currentBlock = nil
	}

	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		lower := strings.ToLower(trimmed)
		if lower == "proxies:" || strings.HasPrefix(lower, "proxies:") {
			inProxies = true
			continue
		}
		if inProxies && !strings.HasPrefix(line, " ") && !strings.HasPrefix(line, "\t") && !strings.HasPrefix(trimmed, "-") && strings.HasSuffix(trimmed, ":") {
			inProxies = false
			flushBlock()
			break
		}

		if inProxies {
			if strings.HasPrefix(trimmed, "- ") {
				flushBlock()
				rest := strings.TrimSpace(trimmed[2:])
				if strings.HasPrefix(rest, "{") && strings.HasSuffix(rest, "}") {
					// Inline YAML flow map: - {name: "...", type: vless, ...}
					inner := strings.TrimSuffix(strings.TrimPrefix(rest, "{"), "}")
					for _, part := range strings.Split(inner, ",") {
						currentBlock = append(currentBlock, strings.TrimSpace(part))
					}
					flushBlock()
				} else if rest != "" {
					currentBlock = append(currentBlock, rest)
				}
			} else if len(currentBlock) > 0 {
				currentBlock = append(currentBlock, trimmed)
			}
		}
	}
	flushBlock()
	return nodes
}

func parseClashProxyBlock(lines []string, subID string) *ServerNode {
	kv := map[string]string{}
	for _, l := range lines {
		parts := strings.SplitN(l, ":", 2)
		if len(parts) == 2 {
			k := strings.ToLower(strings.TrimSpace(parts[0]))
			v := strings.TrimSpace(parts[1])
			v = strings.Trim(v, `"'`)
			if v != "" {
				kv[k] = v
			}
		}
	}

	proto := strings.ToLower(kv["type"])
	switch proto {
	case "shadowsocks":
		proto = "ss"
	case "hy2":
		proto = "hysteria2"
	case "vless", "vmess", "hysteria2", "trojan", "ss", "wireguard", "tuic", "socks5":
		if proto == "socks5" {
			proto = "socks"
		}
	default:
		return nil
	}

	server := kv["server"]
	port := parsePortOrDefault(kv["port"], 443)
	if server == "" {
		return nil
	}

	name := firstNonEmpty(kv["name"], fmt.Sprintf("%s %s:%d", strings.ToUpper(proto), server, port))
	security := "none"
	if isTrueParam(kv["tls"]) || proto == "hysteria2" || proto == "trojan" || proto == "tuic" {
		security = "tls"
	}
	if kv["public-key"] != "" && proto != "wireguard" {
		security = "reality"
	}

	return &ServerNode{
		ID:            newNodeID(),
		Name:          name,
		Protocol:      proto,
		Server:        server,
		Port:          port,
		UUID:          firstNonEmpty(kv["uuid"], kv["password"]),
		Password:      firstNonEmpty(kv["password"], kv["uuid"]),
		Username:      kv["username"],
		Cipher:        firstNonEmpty(kv["cipher"], "auto"),
		Flow:          kv["flow"],
		Network:       firstNonEmpty(strings.ToLower(kv["network"]), "tcp"),
		Security:      security,
		SNI:           firstNonEmpty(kv["servername"], kv["sni"], server),
		Fingerprint:   firstNonEmpty(kv["client-fingerprint"], kv["fp"], "chrome"),
		PublicKey:     firstNonEmpty(kv["public-key"], kv["pbk"]),
		PeerPublicKey: kv["public-key"],
		PrivateKey:    kv["private-key"],
		LocalAddress:  kv["ip"],
		ShortID:       firstNonEmpty(kv["short-id"], kv["sid"]),
		Path:          kv["path"],
		Host:          kv["host"],
		ServiceName:   firstNonEmpty(kv["grpc-service-name"], kv["service-name"]),
		Insecure:      isTrueParam(kv["skip-cert-verify"]),
		SubID:         subID,
		Country:       "Unknown",
		CountryCode:   "UN",
	}
}

func parseVLESS(uri string, subID string) (*ServerNode, error) {
	u, err := url.Parse(uri)
	if err != nil {
		return nil, err
	}
	uuid := u.User.Username()
	host := u.Hostname()
	port := parsePortOrDefault(u.Port(), 443)
	if host == "" || uuid == "" {
		return nil, fmt.Errorf("invalid vless")
	}

	q := u.Query()
	remark := cleanRemark(u.Fragment, fmt.Sprintf("VLESS %s:%d", host, port))

	netType := strings.ToLower(firstNonEmpty(q.Get("type"), "tcp"))
	if netType == "splithttp" {
		netType = "xhttp"
	}
	security := strings.ToLower(firstNonEmpty(q.Get("security"), "none"))
	if q.Get("pbk") != "" {
		security = "reality"
	}

	return &ServerNode{
		ID:          newNodeID(),
		Name:        remark,
		Protocol:    "vless",
		Server:      host,
		Port:        port,
		UUID:        uuid,
		Flow:        q.Get("flow"),
		Encryption:  strings.TrimSpace(q.Get("encryption")),
		Network:     netType,
		Security:    security,
		SNI:         firstNonEmpty(q.Get("sni"), q.Get("peer"), host),
		Fingerprint: firstNonEmpty(q.Get("fp"), "chrome"),
		PublicKey:   q.Get("pbk"),
		ShortID:     q.Get("sid"),
		Path:        firstNonEmpty(q.Get("path"), "/"),
		Host:        firstNonEmpty(q.Get("host"), q.Get("sni")),
		ServiceName: firstNonEmpty(q.Get("serviceName"), q.Get("service_name"), strings.TrimPrefix(q.Get("path"), "/")),
		ALPN:        q.Get("alpn"),
		XhttpMode:   q.Get("mode"),
		XhttpExtra:  q.Get("extra"),
		Insecure:    isTrueParam(q.Get("allowInsecure")) || isTrueParam(q.Get("insecure")),
		SubID:       subID,
		Country:     "Unknown",
		CountryCode: "UN",
	}, nil
}

func parseVMess(uri string, subID string) (*ServerNode, error) {
	b64 := strings.TrimPrefix(uri, "vmess://")
	decoded, err := decodeBase64Flexible(b64)
	if err != nil {
		return nil, err
	}

	var raw map[string]interface{}
	if err := json.Unmarshal([]byte(decoded), &raw); err != nil {
		return nil, err
	}

	host := asString(raw["add"])
	uuid := asString(raw["id"])
	port := asInt(raw["port"], 443)
	if host == "" || uuid == "" {
		return nil, fmt.Errorf("invalid vmess")
	}

	remark := firstNonEmpty(asString(raw["ps"]), fmt.Sprintf("VMess %s:%d", host, port))
	netType := strings.ToLower(firstNonEmpty(asString(raw["net"]), "tcp"))
	if netType == "splithttp" {
		netType = "xhttp"
	}
	tlsVal := strings.ToLower(asString(raw["tls"]))
	security := "none"
	if tlsVal == "tls" || tlsVal == "true" {
		security = "tls"
	}

	return &ServerNode{
		ID:          newNodeID(),
		Name:        remark,
		Protocol:    "vmess",
		Server:      host,
		Port:        port,
		UUID:        uuid,
		AlterID:     asInt(raw["aid"], 0),
		Cipher:      firstNonEmpty(asString(raw["scy"]), "auto"),
		Network:     netType,
		Security:    security,
		SNI:         firstNonEmpty(asString(raw["sni"]), asString(raw["host"]), host),
		Fingerprint: firstNonEmpty(asString(raw["fp"]), "chrome"),
		Path:        firstNonEmpty(asString(raw["path"]), "/"),
		Host:        asString(raw["host"]),
		ServiceName: asString(raw["path"]),
		ALPN:        asString(raw["alpn"]),
		SubID:       subID,
		Country:     "Unknown",
		CountryCode: "UN",
	}, nil
}

func parseHysteria2(uri string, subID string) (*ServerNode, error) {
	normalized := uri
	if strings.HasPrefix(strings.ToLower(normalized), "hy2://") {
		normalized = "hysteria2://" + normalized[6:]
	}
	u, err := url.Parse(normalized)
	if err != nil {
		return nil, err
	}
	host := u.Hostname()
	port := parsePortOrDefault(u.Port(), 443)
	password := u.User.Username()
	if pass, ok := u.User.Password(); ok && pass != "" {
		password = password + ":" + pass
	}
	if host == "" {
		return nil, fmt.Errorf("invalid hysteria2")
	}

	q := u.Query()
	remark := cleanRemark(u.Fragment, fmt.Sprintf("Hysteria2 %s:%d", host, port))

	return &ServerNode{
		ID:           newNodeID(),
		Name:         remark,
		Protocol:     "hysteria2",
		Server:       host,
		Port:         port,
		Password:     password,
		Network:      "udp",
		Security:     "tls",
		SNI:          firstNonEmpty(q.Get("sni"), q.Get("peer"), host),
		ALPN:         firstNonEmpty(q.Get("alpn"), "h3"),
		ObfsType:     q.Get("obfs"),
		ObfsPassword: q.Get("obfs-password"),
		Insecure:     isTrueParam(q.Get("insecure")) || isTrueParam(q.Get("allowInsecure")),
		SubID:        subID,
		Country:      "Unknown",
		CountryCode:  "UN",
	}, nil
}

func parseTrojan(uri string, subID string) (*ServerNode, error) {
	u, err := url.Parse(uri)
	if err != nil {
		return nil, err
	}
	password := u.User.Username()
	host := u.Hostname()
	port := parsePortOrDefault(u.Port(), 443)
	if host == "" || password == "" {
		return nil, fmt.Errorf("invalid trojan")
	}

	q := u.Query()
	remark := cleanRemark(u.Fragment, fmt.Sprintf("Trojan %s:%d", host, port))
	netType := strings.ToLower(firstNonEmpty(q.Get("type"), "tcp"))
	if netType == "splithttp" {
		netType = "xhttp"
	}
	security := strings.ToLower(firstNonEmpty(q.Get("security"), "tls"))

	return &ServerNode{
		ID:          newNodeID(),
		Name:        remark,
		Protocol:    "trojan",
		Server:      host,
		Port:        port,
		Password:    password,
		Network:     netType,
		Security:    security,
		SNI:         firstNonEmpty(q.Get("sni"), q.Get("peer"), host),
		Fingerprint: firstNonEmpty(q.Get("fp"), "chrome"),
		PublicKey:   q.Get("pbk"),
		ShortID:     q.Get("sid"),
		Path:        firstNonEmpty(q.Get("path"), "/"),
		Host:        q.Get("host"),
		ServiceName: q.Get("serviceName"),
		ALPN:        q.Get("alpn"),
		Insecure:    isTrueParam(q.Get("allowInsecure")) || isTrueParam(q.Get("insecure")),
		SubID:       subID,
		Country:     "Unknown",
		CountryCode: "UN",
	}, nil
}

func parseShadowsocks(uri string, subID string) (*ServerNode, error) {
	raw := uri
	if strings.HasPrefix(strings.ToLower(raw), "ss://") {
		raw = raw[5:]
	}
	remark := ""
	if idx := strings.Index(raw, "#"); idx != -1 {
		remark, _ = url.QueryUnescape(raw[idx+1:])
		raw = raw[:idx]
	}
	if idx := strings.Index(raw, "?"); idx != -1 {
		raw = raw[:idx]
	}

	if !strings.Contains(raw, "@") {
		if dec, err := decodeBase64Flexible(raw); err == nil {
			raw = dec
		}
	}

	atIdx := strings.LastIndex(raw, "@")
	if atIdx == -1 {
		return nil, fmt.Errorf("invalid ss url")
	}

	userInfo := raw[:atIdx]
	hostPort := raw[atIdx+1:]

	if !strings.Contains(userInfo, ":") {
		if dec, err := decodeBase64Flexible(userInfo); err == nil {
			userInfo = dec
		}
	}

	colonIdx := strings.Index(userInfo, ":")
	if colonIdx == -1 {
		return nil, fmt.Errorf("invalid ss cipher:password")
	}
	method := userInfo[:colonIdx]
	password := userInfo[colonIdx+1:]

	host, portStr, err := net.SplitHostPort(hostPort)
	if err != nil {
		u, uErr := url.Parse("http://" + hostPort)
		if uErr != nil {
			return nil, err
		}
		host = u.Hostname()
		portStr = u.Port()
	}
	port := parsePortOrDefault(portStr, 8388)
	if strings.TrimSpace(remark) == "" {
		remark = fmt.Sprintf("SS %s:%d", host, port)
	}

	return &ServerNode{
		ID:          newNodeID(),
		Name:        remark,
		Protocol:    "ss",
		Server:      host,
		Port:        port,
		Cipher:      method,
		Password:    password,
		Network:     "tcp",
		Security:    "none",
		SubID:       subID,
		Country:     "Unknown",
		CountryCode: "UN",
	}, nil
}

func parseSocks(uri string, subID string) (*ServerNode, error) {
	u, err := url.Parse(uri)
	if err != nil {
		return nil, err
	}
	host := u.Hostname()
	port := parsePortOrDefault(u.Port(), 1080)
	if host == "" {
		return nil, fmt.Errorf("invalid socks")
	}

	user := u.User.Username()
	pass, hasPass := u.User.Password()
	if !hasPass && user != "" {
		if dec, err := decodeBase64Flexible(user); err == nil && strings.Contains(dec, ":") {
			parts := strings.SplitN(dec, ":", 2)
			user = parts[0]
			pass = parts[1]
		}
	}

	remark := cleanRemark(u.Fragment, fmt.Sprintf("Socks5 %s:%d", host, port))
	return &ServerNode{
		ID:          newNodeID(),
		Name:        remark,
		Protocol:    "socks",
		Server:      host,
		Port:        port,
		Username:    user,
		Password:    pass,
		Network:     "tcp",
		Security:    "none",
		SubID:       subID,
		Country:     "Unknown",
		CountryCode: "UN",
	}, nil
}

// parseTUIC РїР°СЂСЃРёС‚ СЃСЃС‹Р»РєРё TUIC v5: tuic://uuid:password@server:port?sni=...#Remark
func parseTUIC(uri string, subID string) (*ServerNode, error) {
	u, err := url.Parse(uri)
	if err != nil {
		return nil, err
	}
	uuid := u.User.Username()
	password, _ := u.User.Password()
	host := u.Hostname()
	port := parsePortOrDefault(u.Port(), 8443)
	if host == "" {
		return nil, fmt.Errorf("invalid tuic host")
	}

	q := u.Query()
	remark := cleanRemark(u.Fragment, fmt.Sprintf("TUIC %s:%d", host, port))

	return &ServerNode{
		ID:                newNodeID(),
		Name:              remark,
		Protocol:          "tuic",
		Server:            host,
		Port:              port,
		UUID:              uuid,
		Password:          password,
		Network:           "udp",
		Security:          "tls",
		SNI:               firstNonEmpty(q.Get("sni"), host),
		ALPN:              firstNonEmpty(q.Get("alpn"), "h3"),
		CongestionControl: firstNonEmpty(q.Get("congestion_control"), q.Get("cc"), "bbr"),
		UDPRelayMode:      firstNonEmpty(q.Get("udp_relay_mode"), "native"),
		Insecure:          isTrueParam(q.Get("allow_insecure")) || isTrueParam(q.Get("insecure")),
		SubID:             subID,
		Country:           "Unknown",
		CountryCode:       "UN",
	}, nil
}

// parseWireGuardURI РїР°СЂСЃРёС‚ URI РІРёРґР° wireguard://private_key@server:port?public_key=...&ip=...#Remark
func parseWireGuardURI(uri string, subID string) (*ServerNode, error) {
	normalized := uri
	for _, p := range []string{"wireguard://", "wg://", "awg://"} {
		if strings.HasPrefix(strings.ToLower(normalized), p) {
			normalized = "wireguard://" + normalized[len(p):]
			break
		}
	}
	u, err := url.Parse(normalized)
	if err != nil {
		return nil, err
	}
	privKey := u.User.Username()
	host := u.Hostname()
	port := parsePortOrDefault(u.Port(), 51820)
	if host == "" {
		return nil, fmt.Errorf("invalid wireguard endpoint")
	}

	q := u.Query()
	remark := cleanRemark(u.Fragment, fmt.Sprintf("WireGuard %s:%d", host, port))

	jc := asInt(q.Get("jc"), 0)
	jmin := asInt(q.Get("jmin"), 0)
	jmax := asInt(q.Get("jmax"), 0)

	return &ServerNode{
		ID:              newNodeID(),
		Name:            remark,
		Protocol:        "wireguard",
		Server:          host,
		Port:            port,
		PrivateKey:      privKey,
		PeerPublicKey:   firstNonEmpty(q.Get("public_key"), q.Get("pubkey"), q.Get("peer_public_key")),
		PreSharedKey:    firstNonEmpty(q.Get("preshared_key"), q.Get("psk")),
		LocalAddress:    firstNonEmpty(q.Get("ip"), q.Get("address"), "10.0.0.2/32"),
		MTU:             asInt(q.Get("mtu"), 1420),
		Reserved:        q.Get("reserved"),
		JunkPacketCount: jc,
		Jmin:            jmin,
		Jmax:            jmax,
		Network:         "udp",
		Security:        "none",
		SubID:           subID,
		Country:         "Unknown",
		CountryCode:     "UN",
	}, nil
}

// parseWireGuardConf РїР°СЂСЃРёС‚ С‚РµРєСЃС‚ СЃС‚Р°РЅРґР°СЂС‚РЅРѕРіРѕ С„Р°Р№Р»Р° .conf (WireGuard / AmneziaWG)
func parseWireGuardConf(confText string, subID string) (*ServerNode, error) {
	lines := strings.Split(strings.ReplaceAll(confText, "\r\n", "\n"), "\n")

	var (
		privKey  string
		address  string
		dns      string
		pubKey   string
		psk      string
		endpoint string
		mtu      int
		reserved string
		jc       int
		jmin     int
		jmax     int
	)

	for _, line := range lines {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") || line == "" {
			continue
		}
		parts := strings.SplitN(line, "=", 2)
		if len(parts) != 2 {
			continue
		}
		k := strings.ToLower(strings.TrimSpace(parts[0]))
		v := strings.TrimSpace(parts[1])

		switch k {
		case "privatekey":
			privKey = v
		case "address":
			address = v
		case "dns":
			dns = v
		case "publickey":
			pubKey = v
		case "presharedkey":
			psk = v
		case "endpoint":
			endpoint = v
		case "mtu":
			mtu = asInt(v, 1420)
		case "reserved":
			reserved = v
		case "jc":
			jc = asInt(v, 0)
		case "jmin":
			jmin = asInt(v, 0)
		case "jmax":
			jmax = asInt(v, 0)
		}
	}

	if endpoint == "" || (privKey == "" && pubKey == "") {
		return nil, fmt.Errorf("invalid wireguard conf")
	}

	host, portStr, err := net.SplitHostPort(endpoint)
	if err != nil {
		host = endpoint
		portStr = "51820"
	}
	port := parsePortOrDefault(portStr, 51820)
	name := fmt.Sprintf("WireGuard %s:%d", host, port)
	if jc > 0 || jmin > 0 {
		name = fmt.Sprintf("AmneziaWG %s:%d", host, port)
	}

	return &ServerNode{
		ID:              newNodeID(),
		Name:            name,
		Protocol:        "wireguard",
		Server:          host,
		Port:            port,
		PrivateKey:      privKey,
		PeerPublicKey:   pubKey,
		PreSharedKey:    psk,
		LocalAddress:    firstNonEmpty(address, "10.0.0.2/32"),
		MTU:             mtu,
		Reserved:        reserved,
		JunkPacketCount: jc,
		Jmin:            jmin,
		Jmax:            jmax,
		Network:         "udp",
		Security:        "none",
		SNI:             dns,
		SubID:           subID,
		RawURI:          fmt.Sprintf("wireguard://%s@%s:%d?public_key=%s&ip=%s#%s", privKey, host, port, url.QueryEscape(pubKey), url.QueryEscape(address), url.QueryEscape(name)),
		Country:         "Unknown",
		CountryCode:     "UN",
	}, nil
}

// parseVsmPQKey проверяет base64url ML-KEM-768 ключ сервера.
// Пустое значение — классический X25519; явно переданный, но повреждённый ключ
// отклоняется ошибкой (без молчаливого понижения PQ -> Classic).
func parseVsmPQKey(s string) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", nil
	}
	if _, err := proto.ParsePQPublicKeyB64(s); err != nil {
		return "", fmt.Errorf("invalid pqPublicKey: %w", err)
	}
	return s, nil
}

// normalizeShaperProfile приводит профиль ML-DPI шейпера к каноническому виду.
// Пустое значение — профиль не задан; неизвестное — безопасный фоллбэк balanced
// (тот же дефолт, что у proto.ParseShaperProfile в vsm-core).
func normalizeShaperProfile(vals ...string) string {
	switch strings.ToLower(firstNonEmpty(vals...)) {
	case "off":
		return "off"
	case "stealth":
		return "stealth"
	case "balanced":
		return "balanced"
	case "":
		return ""
	default:
		return "balanced"
	}
}

func parseVsmURI(uri string, subID string) (*ServerNode, error) {
	normalized := uri
	lower := strings.ToLower(normalized)
	if strings.HasPrefix(lower, "rpn://") {
		normalized = "vsm://" + normalized[len("rpn://"):]
	}
	u, err := url.Parse(normalized)
	if err != nil {
		return nil, err
	}

	q := u.Query()
	var serverPub, userPSK string
	if pass, hasPass := u.User.Password(); hasPass && pass != "" {
		serverPub = u.User.Username()
		userPSK = pass
	} else {
		userPSK = firstNonEmpty(u.User.Username(), q.Get("psk"), q.Get("userPskHex"), q.Get("user_psk"))
		serverPub = firstNonEmpty(q.Get("pub"), q.Get("pbk"), q.Get("serverPubHex"), q.Get("server_pub"))
	}
	if serverPub == "" || userPSK == "" {
		return nil, fmt.Errorf("invalid vsm keys")
	}

	host := u.Hostname()
	port := parsePortOrDefault(u.Port(), 0)
	baseURL := firstNonEmpty(q.Get("baseUrl"), q.Get("baseurl"), q.Get("url"))
	edgeIP := firstNonEmpty(q.Get("edgeIp"), q.Get("edgeip"), q.Get("edge_ip"))

	if baseURL != "" {
		if !strings.Contains(baseURL, "://") {
			baseURL = "https://" + baseURL
		}
		if bu, bErr := url.Parse(baseURL); bErr == nil {
			if host == "" {
				host = bu.Hostname()
			}
			if port == 0 {
				port = parsePortOrDefault(bu.Port(), 443)
			}
		}
	}
	if host == "" {
		host = edgeIP
	}
	if host == "" {
		return nil, fmt.Errorf("invalid vsm host")
	}
	if port <= 0 {
		port = 443
	}
	if baseURL == "" {
		if port == 443 {
			baseURL = "https://" + host
		} else {
			baseURL = fmt.Sprintf("https://%s:%d", host, port)
		}
	}

	sni := host
	if bu, bErr := url.Parse(baseURL); bErr == nil && bu.Hostname() != "" {
		sni = bu.Hostname()
	}

	var tlsFragPtr *bool
	if fragStr := firstNonEmpty(q.Get("frag"), q.Get("tlsFragment"), q.Get("fragment")); fragStr != "" {
		b := isTrueParam(fragStr)
		tlsFragPtr = &b
	}
	var ecoPtr *bool
	if ecoStr := firstNonEmpty(q.Get("eco"), q.Get("ecoCache")); ecoStr != "" {
		b := isTrueParam(ecoStr)
		ecoPtr = &b
	}

	resolvedIP := ""
	if ip := net.ParseIP(edgeIP); ip != nil {
		resolvedIP = ip.String()
	} else if ip := net.ParseIP(host); ip != nil {
		resolvedIP = ip.String()
	}

	pqKey, err := parseVsmPQKey(firstNonEmpty(q.Get("pq"), q.Get("pqPublicKey"), q.Get("pq_public_key")))
	if err != nil {
		return nil, err
	}
	shaper := normalizeShaperProfile(q.Get("shaper"), q.Get("shaperProfile"), q.Get("shaper_profile"))
	preset := firstNonEmpty(q.Get("preset"), q.Get("presetFile"), q.Get("camouflagePreset"))

	// VSM v5: domain fronting, браузерный профиль, ECH, MTU-хинт, H3 decoy, chaff.
	hostHeader := firstNonEmpty(q.Get("host"), q.Get("hostHeader"))
	browserProfile := normalizeVsmBrowserProfile(firstNonEmpty(q.Get("fp"), q.Get("browserProfile")))
	mtuHint := asInt(q.Get("mtu"), 0)

	remark := cleanRemark(u.Fragment, fmt.Sprintf("VSM %s", sni))
	node := &ServerNode{
		ID:                      newNodeID(),
		Name:                    remark,
		Protocol:                "vsm",
		Server:                  host,
		ResolvedIP:              resolvedIP,
		Port:                    port,
		Password:                userPSK,
		PublicKey:               serverPub,
		Network:                 "wss",
		Security:                "tls",
		SNI:                     sni,
		Fingerprint:             "chrome",
		Insecure:                isTrueParam(q.Get("insecure")) || isTrueParam(q.Get("allowInsecure")),
		SubID:                   subID,
		Country:                 "Unknown",
		CountryCode:             "UN",
		RawURI:                  uri,
		VsmBaseURL:              strings.TrimRight(baseURL, "/"),
		VsmEdgeIP:               edgeIP,
		VsmDoH:                  firstNonEmpty(q.Get("doh"), q.Get("dohServer")),
		VsmPoolSize:             asInt(q.Get("pool"), 3),
		VsmRotationMin:          asInt(q.Get("rot"), 35),
		VsmTLSFrag:              tlsFragPtr,
		VsmEcoCache:             ecoPtr,
		VsmFallbackChans:        firstNonEmpty(q.Get("channels"), q.Get("fallbackChannels")),
		VsmTransport:            firstNonEmpty(q.Get("transport"), q.Get("tr")),
		VsmXHTTPMode:            firstNonEmpty(q.Get("xhttpMode"), q.Get("xhttp_mode"), q.Get("mode")),
		VsmFallbackCDNs:         firstNonEmpty(q.Get("cdn"), q.Get("fallbackBaseUrls")),
		VsmPQPublicKey:          pqKey,
		VsmShaperProfile:        shaper,
		VsmCamouflagePresetFile: preset,
		VsmHostHeader:           hostHeader,
		VsmBrowserProfile:       browserProfile,
		VsmECHEnabled:           isTrueParam(q.Get("ech")),
		VsmMTUHint:              mtuHint,
		VsmH3Decoy:              isTrueParam(q.Get("h3")),
		VsmBackgroundChaff:      isTrueParam(q.Get("chaff")),
	}
	return node, nil
}

func parseVsmClientJSON(input string, subID string) (*ServerNode, error) {
	var raw struct {
		Name            string `json:"name"`
		Transport       string `json:"transport"`
		XHTTPMode       string `json:"xhttpMode"`
		PoolSize        int    `json:"poolSize"`
		ServerPubHex    string `json:"serverPubHex"`
		UserPSKHex      string `json:"userPskHex"`
		RotationMinutes int    `json:"rotationMinutes"`
		PQPublicKey     string `json:"pqPublicKey"`
		ShaperProfile   string `json:"shaperProfile"`
		// VSM v5: domain fronting, браузерный профиль, ECH, MTU-хинт, H3 decoy, chaff.
		HostHeader      string `json:"hostHeader"`
		BrowserProfile  string `json:"browserProfile"`
		ECHEnabled      bool   `json:"echEnabled"`
		MtuHint         int    `json:"mtuHint"`
		H3Decoy         bool   `json:"h3Decoy"`
		BackgroundChaff bool   `json:"backgroundChaff"`
		Camouflage      struct {
			BaseURL            string   `json:"baseUrl"`
			FallbackBaseURLs   []string `json:"fallbackBaseUrls"`
			EdgeIP             string   `json:"edgeIp"`
			DoHServer          string   `json:"dohServer"`
			InsecureSkipVerify bool     `json:"insecureSkipVerify"`
			FallbackChannels   []string `json:"fallbackChannels"`
			TLSFragment        struct {
				Enabled bool `json:"enabled"`
			} `json:"tlsFragment"`
			PresetFile string `json:"presetFile"`
			EcoCache   struct {
				Enabled bool `json:"enabled"`
			} `json:"ecoCache"`
		} `json:"camouflage"`
	}
	if err := json.Unmarshal([]byte(input), &raw); err != nil {
		return nil, err
	}
	if strings.TrimSpace(raw.ServerPubHex) == "" || strings.TrimSpace(raw.UserPSKHex) == "" {
		return nil, fmt.Errorf("missing serverPubHex or userPskHex")
	}

	baseURL := strings.TrimRight(strings.TrimSpace(raw.Camouflage.BaseURL), "/")
	edgeIP := strings.TrimSpace(raw.Camouflage.EdgeIP)
	host := edgeIP
	port := 443
	sni := ""
	if baseURL != "" {
		if !strings.Contains(baseURL, "://") {
			baseURL = "https://" + baseURL
		}
		if bu, err := url.Parse(baseURL); err == nil {
			sni = bu.Hostname()
			if host == "" {
				host = sni
			}
			port = parsePortOrDefault(bu.Port(), 443)
		}
	}
	if host == "" {
		return nil, fmt.Errorf("missing camouflage.baseUrl or edgeIp")
	}
	if baseURL == "" {
		baseURL = fmt.Sprintf("https://%s", host)
		sni = host
	}

	resolvedIP := ""
	if ip := net.ParseIP(edgeIP); ip != nil {
		resolvedIP = ip.String()
	} else if ip := net.ParseIP(host); ip != nil {
		resolvedIP = ip.String()
	}

	frag := raw.Camouflage.TLSFragment.Enabled
	eco := raw.Camouflage.EcoCache.Enabled
	remark := firstNonEmpty(strings.TrimSpace(raw.Name), fmt.Sprintf("VSM %s", firstNonEmpty(sni, host)))

	pqKey, err := parseVsmPQKey(raw.PQPublicKey)
	if err != nil {
		return nil, err
	}

	node := &ServerNode{
		ID:                      newNodeID(),
		Name:                    remark,
		Protocol:                "vsm",
		Server:                  host,
		ResolvedIP:              resolvedIP,
		Port:                    port,
		Password:                strings.TrimSpace(raw.UserPSKHex),
		PublicKey:               strings.TrimSpace(raw.ServerPubHex),
		Network:                 "wss",
		Security:                "tls",
		SNI:                     firstNonEmpty(sni, host),
		Fingerprint:             "chrome",
		Insecure:                raw.Camouflage.InsecureSkipVerify,
		SubID:                   subID,
		Country:                 "Unknown",
		CountryCode:             "UN",
		VsmBaseURL:              baseURL,
		VsmEdgeIP:               edgeIP,
		VsmDoH:                  strings.TrimSpace(raw.Camouflage.DoHServer),
		VsmPoolSize:             raw.PoolSize,
		VsmRotationMin:          raw.RotationMinutes,
		VsmTLSFrag:              &frag,
		VsmEcoCache:             &eco,
		VsmFallbackChans:        strings.Join(raw.Camouflage.FallbackChannels, ","),
		VsmTransport:            strings.TrimSpace(raw.Transport),
		VsmXHTTPMode:            strings.TrimSpace(raw.XHTTPMode),
		VsmFallbackCDNs:         strings.Join(raw.Camouflage.FallbackBaseURLs, ","),
		VsmPQPublicKey:          pqKey,
		VsmShaperProfile:        normalizeShaperProfile(raw.ShaperProfile),
		VsmCamouflagePresetFile: strings.TrimSpace(raw.Camouflage.PresetFile),
		VsmHostHeader:           strings.TrimSpace(raw.HostHeader),
		VsmBrowserProfile:       normalizeVsmBrowserProfile(raw.BrowserProfile),
		VsmECHEnabled:           raw.ECHEnabled,
		VsmMTUHint:              raw.MtuHint,
		VsmH3Decoy:              raw.H3Decoy,
		VsmBackgroundChaff:      raw.BackgroundChaff,
	}
	node.RawURI = NodeToURI(node)
	return node, nil
}

func resolveIPv4WithFallback(ctx context.Context, host string) (string, error) {
	if ip := net.ParseIP(strings.TrimSpace(host)); ip != nil {
		return ip.String(), nil
	}

	sysCtx, cancelSys := context.WithTimeout(ctx, 1500*time.Millisecond)
	ips, err := (&net.Resolver{}).LookupIP(sysCtx, "ip4", host)
	cancelSys()
	if err == nil && len(ips) > 0 {
		return ips[0].String(), nil
	}

	for _, dnsAddr := range []string{"8.8.8.8:53", "1.1.1.1:53", "77.88.8.8:53"} {
		r := &net.Resolver{
			PreferGo: true,
			Dial: func(c context.Context, _, _ string) (net.Conn, error) {
				d := &net.Dialer{Timeout: 2 * time.Second}
				return d.DialContext(c, "udp4", dnsAddr)
			},
		}
		pubCtx, cancelPub := context.WithTimeout(ctx, 2500*time.Millisecond)
		pubIPs, pubErr := r.LookupIP(pubCtx, "ip4", host)
		cancelPub()
		if pubErr == nil && len(pubIPs) > 0 {
			return pubIPs[0].String(), nil
		}
	}

	if err != nil {
		return "", err
	}
	return "", fmt.Errorf("failed to resolve %s", host)
}

func dialIPv4WithDNSFallback(ctx context.Context, network, addr string) (net.Conn, error) {
	dialer := &net.Dialer{Timeout: 6 * time.Second}
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return dialer.DialContext(ctx, "tcp4", addr)
	}
	if net.ParseIP(host) != nil {
		return dialer.DialContext(ctx, "tcp4", addr)
	}
	ip, resErr := resolveIPv4WithFallback(ctx, host)
	if resErr == nil && ip != "" {
		return dialer.DialContext(ctx, "tcp4", net.JoinHostPort(ip, port))
	}
	return dialer.DialContext(ctx, "tcp4", addr)
}

func FetchSubscriptionBody(subURL string) (string, error) {
	return fetchSubscriptionBodyWithHWID(subURL, DeviceHWID(""))
}

// fetchSubscriptionBodyWithHWID — загрузка подписки с device-binding (VSM v5)
// и строгой проверкой TLS-сертификата. HWID передаётся только в заголовках
// X-Device-ID / X-VSM-HWID (без утечки в URL query string).
func fetchSubscriptionBodyWithHWID(subURL, hwid string) (string, error) {
	parsed, err := url.Parse(strings.TrimSpace(subURL))
	if err != nil || (parsed.Scheme != "https" && parsed.Scheme != "http") {
		return "", fmt.Errorf("некорректный URL подписки")
	}
	client := &http.Client{
		Timeout: 20 * time.Second,
		Transport: &http.Transport{
			DialContext:     dialIPv4WithDNSFallback,
			TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12},
		},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return fmt.Errorf("слишком много редиректов подписки")
			}
			if parsed.Scheme == "https" && req.URL.Scheme != "https" {
				return fmt.Errorf("редирект с HTTPS на небезопасный %s запрещён", req.URL.Scheme)
			}
			if !strings.EqualFold(req.URL.Host, parsed.Host) {
				req.Header.Del(DeviceHWIDHeader)
				req.Header.Del("X-VSM-HWID")
				req.Header.Del("Referer")
			}
			return nil
		},
	}
	req, err := http.NewRequest("GET", subURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "v2rayN/6.23; clash.meta/1.14.0; sing-box/1.9.0; Sherme/2.0")
	req.Header.Set("Accept", "*/*")
	req.Header.Set("Accept-Language", "ru-RU,ru;q=0.9,en-US;q=0.8,en;q=0.7")
	if hw := strings.TrimSpace(hwid); hw != "" {
		req.Header.Set(DeviceHWIDHeader, hw)
		req.Header.Set("X-VSM-HWID", hw)
	}

	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("HTTP status %d", resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, 10<<20))
	if err != nil {
		return "", err
	}
	return string(body), nil
}

var idCounter int64

func newNodeID() string {
	idCounter++
	return fmt.Sprintf("node-%d-%d", time.Now().UnixNano(), idCounter)
}

// isVsmSubURL — VSM-подписка панели: путь содержит /sub/ (панель VSM Control
// раздаёт профили через /sub/<token>?hwid=...).
func isVsmSubURL(u *url.URL) bool {
	if u == nil {
		return false
	}
	return strings.Contains(strings.ToLower(u.Path), "/sub/")
}

func parsePortOrDefault(s string, def int) int {
	if i, err := strconv.Atoi(strings.TrimSpace(s)); err == nil && i > 0 {
		return i
	}
	return def
}

func cleanRemark(frag, fallback string) string {
	r, _ := url.QueryUnescape(frag)
	r = strings.TrimSpace(r)
	if r == "" {
		return fallback
	}
	return r
}

func isTrueParam(v string) bool {
	v = strings.ToLower(strings.TrimSpace(v))
	return v == "1" || v == "true" || v == "yes"
}

// normalizeVsmBrowserProfile — каноническое имя браузерного профиля VSM v5
// (chrome133 | firefox135 | safari18 | random). Неизвестное/пустое — "" (ядро
// само применит default chrome133).
func normalizeVsmBrowserProfile(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "chrome133", "chrome":
		return "chrome133"
	case "firefox135", "firefox":
		return "firefox135"
	case "safari18", "safari":
		return "safari18"
	case "random":
		return "random"
	}
	return ""
}

func decodeBase64Flexible(s string) (string, error) {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(s, "\xef\xbb\xbf")
	s = strings.ReplaceAll(strings.ReplaceAll(strings.ReplaceAll(strings.ReplaceAll(s, "\r", ""), "\n", ""), " ", ""), "\t", "")
	encodings := []*base64.Encoding{
		base64.StdEncoding,
		base64.RawStdEncoding,
		base64.URLEncoding,
		base64.RawURLEncoding,
	}
	for _, enc := range encodings {
		if b, err := enc.DecodeString(s); err == nil {
			return string(b), nil
		}
	}
	return "", fmt.Errorf("failed to decode base64")
}

func asString(v interface{}) string {
	if v == nil {
		return ""
	}
	return strings.TrimSpace(fmt.Sprintf("%v", v))
}

func asInt(v interface{}, def int) int {
	if v == nil {
		return def
	}
	switch val := v.(type) {
	case float64:
		return int(val)
	case int:
		return val
	case string:
		if i, err := strconv.Atoi(strings.TrimSpace(val)); err == nil {
			return i
		}
	}
	return def
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

// NodeToURI generates a canonical URI string for sharing/QR codes from a ServerNode
func NodeToURI(s *ServerNode) string {
	if s == nil {
		return ""
	}
	if s.RawURI != "" {
		return s.RawURI
	}
	namePart := url.QueryEscape(s.Name)
	switch strings.ToLower(s.Protocol) {
	case "vless":
		v := url.Values{}
		if s.Network != "" {
			v.Set("type", s.Network)
		}
		if s.Security != "" {
			v.Set("security", s.Security)
		}
		if s.SNI != "" {
			v.Set("sni", s.SNI)
		}
		if s.PublicKey != "" {
			v.Set("pbk", s.PublicKey)
		}
		if s.ShortID != "" {
			v.Set("sid", s.ShortID)
		}
		if s.Fingerprint != "" {
			v.Set("fp", s.Fingerprint)
		}
		if s.Flow != "" {
			v.Set("flow", s.Flow)
		}
		if s.Path != "" {
			v.Set("path", s.Path)
		}
		if s.Host != "" {
			v.Set("host", s.Host)
		}
		if s.ServiceName != "" {
			v.Set("serviceName", s.ServiceName)
		}
		return fmt.Sprintf("vless://%s@%s:%d?%s#%s", s.UUID, s.Server, s.Port, v.Encode(), namePart)

	case "hysteria2":
		v := url.Values{}
		if s.SNI != "" {
			v.Set("sni", s.SNI)
		}
		if s.Insecure {
			v.Set("insecure", "1")
		}
		if s.ObfsType != "" && s.ObfsPassword != "" {
			v.Set("obfs", s.ObfsType)
			v.Set("obfs-password", s.ObfsPassword)
		}
		qs := ""
		if len(v) > 0 {
			qs = "?" + v.Encode()
		}
		return fmt.Sprintf("hysteria2://%s@%s:%d%s#%s", s.Password, s.Server, s.Port, qs, namePart)

	case "tuic":
		v := url.Values{}
		if s.CongestionControl != "" {
			v.Set("congestion_control", s.CongestionControl)
		}
		if s.UDPRelayMode != "" {
			v.Set("udp_relay_mode", s.UDPRelayMode)
		}
		if s.ALPN != "" {
			v.Set("alpn", s.ALPN)
		}
		if s.SNI != "" {
			v.Set("sni", s.SNI)
		}
		if s.Insecure {
			v.Set("allow_insecure", "1")
		}
		qs := ""
		if len(v) > 0 {
			qs = "?" + v.Encode()
		}
		return fmt.Sprintf("tuic://%s:%s@%s:%d%s#%s", s.UUID, s.Password, s.Server, s.Port, qs, namePart)

	case "wireguard":
		v := url.Values{}
		if s.PeerPublicKey != "" {
			v.Set("public_key", s.PeerPublicKey)
		}
		if s.LocalAddress != "" {
			v.Set("ip", s.LocalAddress)
		}
		if s.PreSharedKey != "" {
			v.Set("preshared_key", s.PreSharedKey)
		}
		if s.Reserved != "" {
			v.Set("reserved", s.Reserved)
		}
		return fmt.Sprintf("wireguard://%s@%s:%d?%s#%s", s.PrivateKey, s.Server, s.Port, v.Encode(), namePart)

	case "trojan":
		v := url.Values{}
		if s.Security != "" {
			v.Set("security", s.Security)
		}
		if s.SNI != "" {
			v.Set("sni", s.SNI)
		}
		if s.Network != "" {
			v.Set("type", s.Network)
		}
		return fmt.Sprintf("trojan://%s@%s:%d?%s#%s", s.Password, s.Server, s.Port, v.Encode(), namePart)

	case "ss":
		userInfo := base64.StdEncoding.EncodeToString([]byte(fmt.Sprintf("%s:%s", s.Cipher, s.Password)))
		return fmt.Sprintf("ss://%s@%s:%d#%s", userInfo, s.Server, s.Port, namePart)

	case "vmess":
		m := map[string]interface{}{
			"v":    "2",
			"ps":   s.Name,
			"add":  s.Server,
			"port": s.Port,
			"id":   s.UUID,
			"aid":  s.AlterID,
			"net":  s.Network,
			"type": "none",
			"host": s.Host,
			"path": s.Path,
			"tls":  s.Security,
			"sni":  s.SNI,
		}
		if data, err := json.Marshal(m); err == nil {
			return "vmess://" + base64.StdEncoding.EncodeToString(data)
		}

	case "vsm", "rpn":
		v := url.Values{}
		if s.PublicKey != "" {
			v.Set("pub", s.PublicKey)
		}
		if s.VsmBaseURL != "" {
			v.Set("baseUrl", s.VsmBaseURL)
		}
		if s.VsmEdgeIP != "" {
			v.Set("edgeIp", s.VsmEdgeIP)
		}
		if s.VsmDoH != "" {
			v.Set("doh", s.VsmDoH)
		}
		if s.VsmPoolSize > 0 {
			v.Set("pool", strconv.Itoa(s.VsmPoolSize))
		}
		if s.VsmRotationMin > 0 {
			v.Set("rot", strconv.Itoa(s.VsmRotationMin))
		}
		if s.VsmTLSFrag != nil {
			if *s.VsmTLSFrag {
				v.Set("frag", "1")
			} else {
				v.Set("frag", "0")
			}
		}
		if s.VsmEcoCache != nil {
			if *s.VsmEcoCache {
				v.Set("eco", "1")
			} else {
				v.Set("eco", "0")
			}
		}
		if s.Insecure {
			v.Set("insecure", "1")
		}
		if s.VsmFallbackChans != "" {
			v.Set("channels", s.VsmFallbackChans)
		}
		if s.VsmTransport != "" {
			v.Set("transport", s.VsmTransport)
		}
		if s.VsmXHTTPMode != "" {
			v.Set("xhttpMode", s.VsmXHTTPMode)
		}
		if s.VsmFallbackCDNs != "" {
			v.Set("cdn", s.VsmFallbackCDNs)
		}
		if s.VsmPQPublicKey != "" {
			v.Set("pq", s.VsmPQPublicKey)
		}
		if s.VsmShaperProfile != "" {
			v.Set("shaper", s.VsmShaperProfile)
		}
		if s.VsmCamouflagePresetFile != "" {
			v.Set("preset", s.VsmCamouflagePresetFile)
		}
		// VSM v5: domain fronting, браузерный профиль, ECH, MTU-хинт, H3 decoy, chaff.
		if s.VsmHostHeader != "" {
			v.Set("host", s.VsmHostHeader)
		}
		if s.VsmBrowserProfile != "" {
			v.Set("fp", s.VsmBrowserProfile)
		}
		if s.VsmECHEnabled {
			v.Set("ech", "1")
		}
		if s.VsmMTUHint > 0 {
			v.Set("mtu", strconv.Itoa(s.VsmMTUHint))
		}
		if s.VsmH3Decoy {
			v.Set("h3", "1")
		}
		if s.VsmBackgroundChaff {
			v.Set("chaff", "1")
		}
		userPSK := firstNonEmpty(s.Password, s.UUID, s.PreSharedKey)
		qs := ""
		if len(v) > 0 {
			qs = "?" + v.Encode()
		}
		return fmt.Sprintf("vsm://%s@%s:%d%s#%s", userPSK, s.Server, s.Port, qs, namePart)
	}
	return ""
}
