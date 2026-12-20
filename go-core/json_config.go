package shermecore

import (
	"encoding/json"
	"fmt"
	"strings"
)

// ParseAnyJSONConfig разбирает любые JSON-конфиги (sing-box JSON, Xray/v2ray JSON, массивы JSON-подписок)
// и при наличии нескольких серверов в одном JSON автоматически создаёт узел авто-выбора (urltest / leastPing).
func ParseAnyJSONConfig(input string, subID string) []*ServerNode {
	trimmed := strings.TrimSpace(input)
	if trimmed == "" || (trimmed[0] != '{' && trimmed[0] != '[') {
		return nil
	}

	// 1. Массив конфигов (формат JSON-подписок Happ / v2rayNG / Remnawave / Marzban)
	if trimmed[0] == '[' {
		var rawArr []json.RawMessage
		if err := json.Unmarshal([]byte(trimmed), &rawArr); err != nil || len(rawArr) == 0 {
			return nil
		}
		var allNodes []*ServerNode
		var flatSubNodes []*ServerNode
		for _, elem := range rawArr {
			parsed := parseSingleJSONDocument(string(elem), subID)
			for _, n := range parsed {
				allNodes = append(allNodes, n)
				if n.Protocol != "auto_json" {
					flatSubNodes = append(flatSubNodes, n)
				}
			}
		}
		// Если в массиве несколько одиночных серверов и ещё нет общего автовыбора — добавляем общий узел автовыбора наверх
		hasAuto := false
		for _, n := range allNodes {
			if n.Protocol == "auto_json" {
				hasAuto = true
				break
			}
		}
		if !hasAuto && len(flatSubNodes) >= 2 {
			autoNode := buildAutoJSONNode("JSON Подписка", flatSubNodes, "", subID)
			allNodes = append([]*ServerNode{autoNode}, allNodes...)
		}
		return allNodes
	}

	// 2. Одиночный JSON-объект (sing-box или Xray)
	return parseSingleJSONDocument(trimmed, subID)
}

func parseSingleJSONDocument(raw string, subID string) []*ServerNode {
	var doc map[string]interface{}
	if err := json.Unmarshal([]byte(raw), &doc); err != nil || doc == nil {
		return nil
	}

	remarks := firstNonEmpty(
		asString(doc["remarks"]),
		asString(doc["remark"]),
		asString(doc["name"]),
		asString(doc["tag"]),
	)

	// Определяем формат: Xray использует "protocol" в outbounds, sing-box использует "type"
	outboundsRaw, _ := doc["outbounds"].([]interface{})
	endpointsRaw, _ := doc["endpoints"].([]interface{})

	isXray := false
	isSingBox := false
	for _, item := range outboundsRaw {
		m, ok := item.(map[string]interface{})
		if !ok {
			continue
		}
		if asString(m["protocol"]) != "" {
			isXray = true
			break
		}
		if asString(m["type"]) != "" {
			isSingBox = true
			break
		}
	}
	if !isXray && !isSingBox && len(endpointsRaw) > 0 {
		isSingBox = true
	}
	// Также поддерживаем одиночный outbound-объект без обёртки {"outbounds": [...]}
	if !isXray && !isSingBox {
		if asString(doc["protocol"]) != "" {
			outboundsRaw = []interface{}{doc}
			isXray = true
		} else if asString(doc["type"]) != "" {
			outboundsRaw = []interface{}{doc}
			isSingBox = true
		}
	}

	var parsedNodes []*ServerNode
	if isXray {
		for _, item := range outboundsRaw {
			m, ok := item.(map[string]interface{})
			if !ok {
				continue
			}
			if n := parseXrayOutbound(m, remarks, subID); n != nil {
				parsedNodes = append(parsedNodes, n)
			}
		}
	} else if isSingBox {
		for _, item := range outboundsRaw {
			m, ok := item.(map[string]interface{})
			if !ok {
				continue
			}
			if n := parseSingBoxOutbound(m, remarks, subID); n != nil {
				parsedNodes = append(parsedNodes, n)
			}
		}
		for _, item := range endpointsRaw {
			m, ok := item.(map[string]interface{})
			if !ok {
				continue
			}
			if n := parseSingBoxEndpoint(m, remarks, subID); n != nil {
				parsedNodes = append(parsedNodes, n)
			}
		}
	}

	if len(parsedNodes) == 0 {
		return nil
	}

	// Если в одном JSON сразу >= 2 серверов — создаём главный узел «⚡ Авто-выбор» + оставляем отдельные серверы
	if len(parsedNodes) >= 2 {
		rawToKeep := ""
		if isXray {
			rawToKeep = raw
		}
		autoNode := buildAutoJSONNode(firstNonEmpty(remarks, "Мульти-JSON"), parsedNodes, rawToKeep, subID)
		return append([]*ServerNode{autoNode}, parsedNodes...)
	}

	return parsedNodes
}

func buildAutoJSONNode(title string, subNodes []*ServerNode, rawXrayJSON string, subID string) *ServerNode {
	engine := "singbox"
	if rawXrayJSON != "" {
		engine = "xray"
	} else {
		for _, sn := range subNodes {
			if needsXrayBackend(sn) {
				engine = "xray"
				break
			}
		}
	}

	first := subNodes[0]
	label := fmt.Sprintf("⚡ %s [Авто · %d узл.]", strings.TrimSpace(title), len(subNodes))
	if strings.HasPrefix(strings.TrimSpace(title), "⚡") {
		label = fmt.Sprintf("%s [Авто · %d узл.]", strings.TrimSpace(title), len(subNodes))
	}

	// Копируем дочерние узлы без рекурсии
	children := make([]*ServerNode, 0, len(subNodes))
	for _, sn := range subNodes {
		cp := *sn
		cp.SubNodes = nil
		cp.RawJSON = ""
		children = append(children, &cp)
	}

	return &ServerNode{
		ID:          newNodeID(),
		Name:        label,
		Protocol:    "auto_json",
		Server:      first.Server,
		Port:        first.Port,
		Network:     engine,
		Security:    "auto",
		SubID:       subID,
		Country:     "Auto",
		CountryCode: "UN",
		RawJSON:     rawXrayJSON,
		JSONEngine:  engine,
		SubNodes:    children,
	}
}

func parseXrayOutbound(ob map[string]interface{}, fallbackRemark string, subID string) *ServerNode {
	proto := strings.ToLower(strings.TrimSpace(asString(ob["protocol"])))
	switch proto {
	case "shadowsocks":
		proto = "ss"
	case "vless", "vmess", "trojan", "ss", "socks":
	default:
		// пропускаем freedom / blackhole / dns / loopback
		return nil
	}

	settings, _ := ob["settings"].(map[string]interface{})
	if settings == nil {
		return nil
	}

	node := &ServerNode{
		ID:          newNodeID(),
		Protocol:    proto,
		Network:     "tcp",
		Security:    "none",
		SubID:       subID,
		Country:     "Unknown",
		CountryCode: "UN",
	}

	switch proto {
	case "vless", "vmess":
		vnext, _ := settings["vnext"].([]interface{})
		if len(vnext) == 0 {
			return nil
		}
		v0, _ := vnext[0].(map[string]interface{})
		if v0 == nil {
			return nil
		}
		node.Server = asString(v0["address"])
		node.Port = asInt(v0["port"], 443)
		users, _ := v0["users"].([]interface{})
		if len(users) > 0 {
			if u0, ok := users[0].(map[string]interface{}); ok {
				node.UUID = asString(u0["id"])
				node.Flow = asString(u0["flow"])
				if proto == "vless" {
					node.Encryption = strings.TrimSpace(asString(u0["encryption"]))
				} else {
					node.Cipher = firstNonEmpty(asString(u0["security"]), "auto")
					node.AlterID = asInt(u0["alterId"], 0)
				}
			}
		}
	case "trojan", "ss", "socks":
		servers, _ := settings["servers"].([]interface{})
		if len(servers) == 0 {
			return nil
		}
		s0, _ := servers[0].(map[string]interface{})
		if s0 == nil {
			return nil
		}
		node.Server = asString(s0["address"])
		node.Port = asInt(s0["port"], 443)
		node.Password = asString(s0["password"])
		node.Cipher = asString(s0["method"])
		if users, ok := s0["users"].([]interface{}); ok && len(users) > 0 {
			if u0, ok := users[0].(map[string]interface{}); ok {
				node.Username = asString(u0["user"])
				node.Password = firstNonEmpty(asString(u0["pass"]), node.Password)
			}
		}
	}

	if node.Server == "" {
		return nil
	}

	tag := strings.TrimSpace(asString(ob["tag"]))
	if tag == "" || strings.EqualFold(tag, "proxy") {
		node.Name = firstNonEmpty(fallbackRemark, fmt.Sprintf("%s %s:%d", strings.ToUpper(proto), node.Server, node.Port))
	} else if fallbackRemark != "" && !strings.Contains(tag, fallbackRemark) {
		node.Name = fmt.Sprintf("%s · %s", fallbackRemark, tag)
	} else {
		node.Name = tag
	}

	if ss, ok := ob["streamSettings"].(map[string]interface{}); ok {
		netType := strings.ToLower(strings.TrimSpace(asString(ss["network"])))
		if netType == "splithttp" {
			netType = "xhttp"
		}
		if netType == "raw" || netType == "" {
			netType = "tcp"
		}
		node.Network = netType

		sec := strings.ToLower(strings.TrimSpace(asString(ss["security"])))
		if sec != "" {
			node.Security = sec
		}

		if tlsSet, ok := ss["tlsSettings"].(map[string]interface{}); ok {
			node.SNI = firstNonEmpty(asString(tlsSet["serverName"]), node.Server)
			node.Fingerprint = firstNonEmpty(asString(tlsSet["fingerprint"]), "chrome")
			node.Insecure = isTrueParam(asString(tlsSet["allowInsecure"]))
			if alpnArr, ok := tlsSet["alpn"].([]interface{}); ok && len(alpnArr) > 0 {
				var parts []string
				for _, a := range alpnArr {
					if s := strings.TrimSpace(asString(a)); s != "" {
						parts = append(parts, s)
					}
				}
				node.ALPN = strings.Join(parts, ",")
			}
		}

		if rSet, ok := ss["realitySettings"].(map[string]interface{}); ok {
			node.Security = "reality"
			node.SNI = firstNonEmpty(asString(rSet["serverName"]), node.Server)
			node.Fingerprint = firstNonEmpty(asString(rSet["fingerprint"]), "chrome")
			node.PublicKey = firstNonEmpty(asString(rSet["publicKey"]), asString(rSet["password"]))
			node.ShortID = asString(rSet["shortId"])
		}

		if wsSet, ok := ss["wsSettings"].(map[string]interface{}); ok {
			node.Path = firstNonEmpty(asString(wsSet["path"]), "/")
			node.Host = asString(wsSet["host"])
			if node.Host == "" {
				if hdrs, ok := wsSet["headers"].(map[string]interface{}); ok {
					node.Host = firstNonEmpty(asString(hdrs["Host"]), asString(hdrs["host"]))
				}
			}
		}
		if huSet, ok := ss["httpupgradeSettings"].(map[string]interface{}); ok {
			node.Path = firstNonEmpty(asString(huSet["path"]), "/")
			node.Host = asString(huSet["host"])
		}
		if xhSet, ok := ss["xhttpSettings"].(map[string]interface{}); ok {
			node.Path = firstNonEmpty(asString(xhSet["path"]), "/")
			node.Host = asString(xhSet["host"])
			node.XhttpMode = asString(xhSet["mode"])
			if extra, ok := xhSet["extra"]; ok && extra != nil {
				if eb, err := json.Marshal(extra); err == nil {
					node.XhttpExtra = string(eb)
				}
			}
		}
		if gSet, ok := ss["grpcSettings"].(map[string]interface{}); ok {
			node.ServiceName = asString(gSet["serviceName"])
		}
	}

	return node
}

func parseSingBoxOutbound(ob map[string]interface{}, fallbackRemark string, subID string) *ServerNode {
	proto := strings.ToLower(strings.TrimSpace(asString(ob["type"])))
	switch proto {
	case "shadowsocks":
		proto = "ss"
	case "vless", "vmess", "hysteria2", "trojan", "ss", "socks", "tuic", "wireguard":
	default:
		return nil
	}

	server := asString(ob["server"])
	port := asInt(ob["server_port"], 0)
	if port == 0 {
		port = asInt(ob["port"], 443)
	}
	if server == "" {
		return nil
	}

	tag := strings.TrimSpace(asString(ob["tag"]))
	name := firstNonEmpty(tag, asString(ob["name"]), fallbackRemark, fmt.Sprintf("%s %s:%d", strings.ToUpper(proto), server, port))
	if fallbackRemark != "" && tag != "" && !strings.EqualFold(tag, "proxy") && !strings.Contains(tag, fallbackRemark) {
		name = fmt.Sprintf("%s · %s", fallbackRemark, tag)
	}

	node := &ServerNode{
		ID:          newNodeID(),
		Name:        name,
		Protocol:    proto,
		Server:      server,
		Port:        port,
		UUID:        firstNonEmpty(asString(ob["uuid"]), asString(ob["password"])),
		Password:    firstNonEmpty(asString(ob["password"]), asString(ob["uuid"])),
		Username:    asString(ob["username"]),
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
			if utlsObj, ok := tlsObj["utls"].(map[string]interface{}); ok {
				if fp := asString(utlsObj["fingerprint"]); fp != "" {
					node.Fingerprint = fp
				}
			}
			if alpnArr, ok := tlsObj["alpn"].([]interface{}); ok && len(alpnArr) > 0 {
				var parts []string
				for _, a := range alpnArr {
					if s := strings.TrimSpace(asString(a)); s != "" {
						parts = append(parts, s)
					}
				}
				node.ALPN = strings.Join(parts, ",")
			}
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
		if node.Host == "" {
			if hdrs, ok := trObj["headers"].(map[string]interface{}); ok {
				node.Host = firstNonEmpty(asString(hdrs["Host"]), asString(hdrs["host"]))
			}
		}
		node.ServiceName = asString(trObj["service_name"])
	}

	if obfsObj, ok := ob["obfs"].(map[string]interface{}); ok {
		node.ObfsType = asString(obfsObj["type"])
		node.ObfsPassword = asString(obfsObj["password"])
	}

	return node
}

func parseSingBoxEndpoint(ep map[string]interface{}, fallbackRemark string, subID string) *ServerNode {
	if !strings.EqualFold(asString(ep["type"]), "wireguard") {
		return nil
	}
	peers, _ := ep["peers"].([]interface{})
	if len(peers) == 0 {
		return nil
	}
	p0, _ := peers[0].(map[string]interface{})
	if p0 == nil {
		return nil
	}
	server := asString(p0["address"])
	port := asInt(p0["port"], 51820)
	if server == "" {
		return nil
	}
	var addrs []string
	if arr, ok := ep["address"].([]interface{}); ok {
		for _, a := range arr {
			if s := strings.TrimSpace(asString(a)); s != "" {
				addrs = append(addrs, s)
			}
		}
	}
	return &ServerNode{
		ID:            newNodeID(),
		Name:          firstNonEmpty(asString(ep["tag"]), fallbackRemark, fmt.Sprintf("WG %s:%d", server, port)),
		Protocol:      "wireguard",
		Server:        server,
		Port:          port,
		PrivateKey:    asString(ep["private_key"]),
		PeerPublicKey: asString(p0["public_key"]),
		PreSharedKey:  asString(p0["pre_shared_key"]),
		LocalAddress:  firstNonEmpty(strings.Join(addrs, ","), "10.0.0.2/32"),
		MTU:           asInt(ep["mtu"], 1280),
		Network:       "udp",
		Security:      "none",
		SubID:         subID,
		Country:       "Unknown",
		CountryCode:   "UN",
	}
}

// BuildMultiServerXrayConfig собирает Xray-конфиг с авто-выбором (burstObservatory + leastPing balancer)
// либо адаптирует исходный RawJSON, подменяя inbounds на локальный SOCKS5.
func BuildMultiServerXrayConfig(node *ServerNode, socksPort int) ([]byte, error) {
	if socksPort <= 0 {
		socksPort = 10808
	}

	socksInbound := []map[string]interface{}{
		{
			"tag":      "socks-in",
			"listen":   "127.0.0.1",
			"port":     socksPort,
			"protocol": "socks",
			"settings": map[string]interface{}{
				"auth": "noauth",
				"udp":  true,
			},
		},
	}

	// Если есть оригинальный Xray RawJSON — сохраняем все его тонкие настройки (balancers, observatory, extra)
	if strings.TrimSpace(node.RawJSON) != "" {
		var doc map[string]interface{}
		if err := json.Unmarshal([]byte(node.RawJSON), &doc); err == nil && doc != nil {
			doc["log"] = map[string]interface{}{"loglevel": "warning"}
			doc["inbounds"] = socksInbound
			// Если в исходном Xray JSON нет balancers — добавим автоматический leastPing по всем прокси-outbounds
			var proxyTags []string
			if obs, ok := doc["outbounds"].([]interface{}); ok {
				for i, item := range obs {
					m, ok := item.(map[string]interface{})
					if !ok {
						continue
					}
					p := strings.ToLower(asString(m["protocol"]))
					if p == "vless" || p == "vmess" || p == "trojan" || p == "shadowsocks" || p == "socks" {
						tag := asString(m["tag"])
						if tag == "" {
							tag = fmt.Sprintf("auto-node-%d", i)
							m["tag"] = tag
						}
						proxyTags = append(proxyTags, tag)
					}
				}
			}
			if len(proxyTags) >= 2 {
				routing, _ := doc["routing"].(map[string]interface{})
				if routing == nil {
					routing = map[string]interface{}{}
				}
				if _, hasBal := routing["balancers"]; !hasBal {
					routing["balancers"] = []map[string]interface{}{
						{
							"tag":      "auto-balancer",
							"selector": proxyTags,
							"strategy": map[string]interface{}{"type": "leastPing"},
						},
					}
					rules, _ := routing["rules"].([]interface{})
					rules = append(rules, map[string]interface{}{
						"type":        "field",
						"inboundTag":  []string{"socks-in"},
						"balancerTag": "auto-balancer",
					})
					routing["rules"] = rules
					doc["routing"] = routing
				}
				if _, hasObs := doc["observatory"]; !hasObs {
					if _, hasBurst := doc["burstObservatory"]; !hasBurst {
						doc["burstObservatory"] = map[string]interface{}{
							"subjectSelector": proxyTags,
							"pingConfig": map[string]interface{}{
								"destination":  "https://www.gstatic.com/generate_204",
								"connectivity": "",
								"interval":     "30s",
								"sampling":     3,
								"timeout":      "4s",
							},
						}
					}
				}
			}
			return json.MarshalIndent(doc, "", "  ")
		}
	}

	// Иначе строим мульти-серверный Xray-конфиг из node.SubNodes с burstObservatory + leastPing
	var outbounds []map[string]interface{}
	var tags []string
	for i, child := range node.SubNodes {
		rawSingle, err := BuildMobileXrayConfig(child, socksPort)
		if err != nil {
			continue
		}
		var tmp map[string]interface{}
		if json.Unmarshal(rawSingle, &tmp) != nil {
			continue
		}
		if obs, ok := tmp["outbounds"].([]interface{}); ok && len(obs) > 0 {
			if ob, ok := obs[0].(map[string]interface{}); ok {
				tag := fmt.Sprintf("node-%d", i)
				ob["tag"] = tag
				outbounds = append(outbounds, ob)
				tags = append(tags, tag)
			}
		}
	}
	if len(outbounds) == 0 {
		return nil, fmt.Errorf("в мульти-JSON нет валидных серверов")
	}

	full := map[string]interface{}{
		"log":       map[string]interface{}{"loglevel": "warning"},
		"inbounds":  socksInbound,
		"outbounds": outbounds,
		"burstObservatory": map[string]interface{}{
			"subjectSelector": tags,
			"pingConfig": map[string]interface{}{
				"destination": "https://www.gstatic.com/generate_204",
				"interval":    "30s",
				"sampling":    3,
				"timeout":     "4s",
			},
		},
		"routing": map[string]interface{}{
			"balancers": []map[string]interface{}{
				{
					"tag":      "auto-balancer",
					"selector": tags,
					"strategy": map[string]interface{}{"type": "leastPing"},
				},
			},
			"rules": []map[string]interface{}{
				{
					"type":        "field",
					"inboundTag":  []string{"socks-in"},
					"balancerTag": "auto-balancer",
				},
			},
		},
	}
	return json.MarshalIndent(full, "", "  ")
}
