package shermecore

import (
	"testing"

	"github.com/sagernet/sing-box/experimental/libbox"
)

func TestAndroidSingBoxConfigsValid(t *testing.T) {
	settings := AppSettings{
		Mode:              "tun",
		TunStack:          "gvisor",
		RouteMode:         "all",
		RemoteDNS:         "1.1.1.1",
		KillSwitch:        true,
		DnsLeakProtection: true,
		WebRtcProtection:  true,
		MixedPort:         2080,
	}

	cases := []struct {
		name       string
		node       *ServerNode
		bridgePort int
	}{
		{
			name: "vless-reality",
			node: &ServerNode{
				ID:          "1",
				Name:        "VLESS Reality",
				Protocol:    "vless",
				Server:      "1.2.3.4",
				Port:        443,
				UUID:        "11111111-1111-1111-1111-111111111111",
				Security:    "reality",
				SNI:         "yahoo.com",
				PublicKey:   "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA",
				ShortID:     "abcd1234",
				Fingerprint: "chrome",
				Network:     "tcp",
			},
		},
		{
			name: "vless-ws-tls",
			node: &ServerNode{
				ID:       "2",
				Name:     "VLESS WS TLS",
				Protocol: "vless",
				Server:   "example.com",
				Port:     443,
				UUID:     "11111111-1111-1111-1111-111111111111",
				Security: "tls",
				SNI:      "example.com",
				Network:  "ws",
				Path:     "/ws",
				Host:     "example.com",
			},
		},
		{
			name: "hysteria2",
			node: &ServerNode{
				ID:       "3",
				Name:     "Hysteria2",
				Protocol: "hysteria2",
				Server:   "1.2.3.4",
				Port:     8443,
				Password: "secret",
				SNI:      "example.com",
			},
		},
		{
			name: "vsm-bridge",
			node: &ServerNode{
				ID:       "4",
				Name:     "VSM Bridge",
				Protocol: "vsm",
				Server:   "1.2.3.4",
				Port:     443,
			},
			bridgePort: 18080,
		},
		{
			name: "wireguard",
			node: &ServerNode{
				ID:            "5",
				Name:          "WG",
				Protocol:      "wireguard",
				Server:        "1.2.3.4",
				Port:          51820,
				PrivateKey:    "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=",
				PeerPublicKey: "BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBB=",
				LocalAddress:  "10.0.0.2/32",
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg, err := buildAndroidSingBoxConfigWithSecret(tc.node, settings, tc.bridgePort, "testsecret")
			if err != nil {
				t.Fatalf("build config failed: %v", err)
			}
			if err := libbox.CheckConfig(string(cfg)); err != nil {
				t.Fatalf("libbox.CheckConfig FAILED for %s:\nERR: %v\nCONFIG:\n%s", tc.name, err, string(cfg))
			}
		})
	}
}

func TestMultiServerJSONAutoSelect(t *testing.T) {
	// 1. Мульти-серверный sing-box JSON (2 сервера -> узел ⚡ Авто-выбор urltest + 2 отдельных узла)
	sbJSON := `{
		"remarks": "Europe Pool",
		"outbounds": [
			{"type":"vless","tag":"DE-1","server":"1.1.1.2","server_port":443,"uuid":"11111111-1111-1111-1111-111111111111","tls":{"enabled":true,"server_name":"a.com"}},
			{"type":"hysteria2","tag":"NL-2","server":"2.2.2.3","server_port":8443,"password":"pass","tls":{"enabled":true,"server_name":"b.com"}}
		]
	}`
	sbNodes := ParseRawLinks(sbJSON, "sub-test")
	if len(sbNodes) != 3 {
		t.Fatalf("expected 3 nodes (1 auto_json + 2 servers), got %d", len(sbNodes))
	}
	if sbNodes[0].Protocol != "auto_json" || sbNodes[0].JSONEngine != "singbox" || len(sbNodes[0].SubNodes) != 2 {
		t.Fatalf("unexpected auto_json node: %+v", sbNodes[0])
	}
	cfg, err := buildAndroidSingBoxConfigWithSecret(sbNodes[0], AppSettings{Mode: "tun", RouteMode: "all"}, 0, "sec")
	if err != nil {
		t.Fatalf("build auto_json sing-box config failed: %v", err)
	}
	if err := libbox.CheckConfig(string(cfg)); err != nil {
		t.Fatalf("libbox.CheckConfig failed for auto_json urltest: %v\n%s", err, string(cfg))
	}

	// 2. Мульти-серверный Xray JSON с VLESS Encryption -> узел ⚡ Авто-выбор (Xray leastPing balancer)
	xrJSON := `{
		"remarks": "Xray PQ Auto",
		"outbounds": [
			{
				"tag": "lv-1",
				"protocol": "vless",
				"settings": {"vnext": [{"address": "139.100.213.149", "port": 443, "users": [{"id": "11111111-1111-1111-1111-111111111111", "encryption": "mlkem768x25519plus.xorpub.0rtt.test"}]}]},
				"streamSettings": {"network": "ws", "security": "tls", "tlsSettings": {"serverName": "ez-pz.top"}, "wsSettings": {"path": "/ws", "host": "ez-pz.top"}}
			},
			{
				"tag": "de-2",
				"protocol": "vless",
				"settings": {"vnext": [{"address": "1.2.3.4", "port": 443, "users": [{"id": "22222222-2222-2222-2222-222222222222", "encryption": "none"}]}]},
				"streamSettings": {"network": "xhttp", "security": "reality", "realitySettings": {"serverName": "yahoo.com", "publicKey": "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"}}
			}
		]
	}`
	xrNodes := ParseRawLinks(xrJSON, "sub-xr")
	if len(xrNodes) != 3 {
		t.Fatalf("expected 3 xray nodes (1 auto_json + 2 servers), got %d", len(xrNodes))
	}
	if xrNodes[0].Protocol != "auto_json" || !needsXrayBackend(xrNodes[0]) {
		t.Fatalf("expected auto_json xray backend, got proto=%s eng=%s", xrNodes[0].Protocol, xrNodes[0].JSONEngine)
	}
	xrBuilt, err := BuildMobileXrayConfig(xrNodes[0], 18888)
	if err != nil {
		t.Fatalf("BuildMobileXrayConfig for auto_json failed: %v", err)
	}
	if len(xrBuilt) < 100 {
		t.Fatalf("xray auto_json config too short")
	}
}
