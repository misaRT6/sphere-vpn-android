package shermecore

import (
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"sherme-core/pkg/proto"
	"sherme-core/pkg/rutwisvpn"
)

func TestMobileParserAllProtocolsAndVSM(t *testing.T) {
	_, pubHex, err := proto.GenerateX25519Keypair()
	if err != nil {
		t.Fatal(err)
	}
	pskHex, err := proto.GenerateUserPSKHex()
	if err != nil {
		t.Fatal(err)
	}

	raw := strings.Join([]string{
		"vless://11111111-2222-3333-4444-555555555555@1.1.1.1:443?type=tcp&security=reality&pbk=abc&sni=ya.ru#VLESS",
		"hy2://pass@2.2.2.2:8443?sni=hy2.net#HY2",
		"tuic://u:p@3.3.3.3:8443?sni=tuic.net#TUIC",
		"wireguard://priv=@4.4.4.4:51820?public_key=pub=&ip=10.0.0.2/32#WG",
		"vsm://" + pskHex + "@5.5.5.5:443?pub=" + pubHex + "&baseUrl=https://stream.example.ru&pool=3&frag=1#RPN_Node",
	}, "\n")

	outJSON, err := ParseNodesJSON(raw, "sub-1")
	if err != nil {
		t.Fatalf("ParseNodesJSON failed: %v", err)
	}
	var nodes []ServerNode
	if err := json.Unmarshal([]byte(outJSON), &nodes); err != nil {
		t.Fatal(err)
	}
	if len(nodes) != 5 {
		t.Fatalf("expected 5 nodes, got %d", len(nodes))
	}
	if nodes[4].Protocol != "vsm" || nodes[4].VsmBaseURL != "https://stream.example.ru" {
		t.Fatalf("unexpected RPN node: %+v", nodes[4])
	}
}

func TestMobileSingBoxConfigValidation(t *testing.T) {
	nodes := ParseRawLinks("vsm://ca9ed717a44e148c70e0d3d459cd4d8b91d1c79f9a3545f7bd9b14f7daf803a6@1.2.3.4:443?pub=e41ef0310036e76bc6a154aa71f10800e9f91da3a8dab0281ae8b50ad044536d&baseUrl=https://stream.example.ru&edgeIp=1.2.3.4#RPN", "")
	if len(nodes) != 1 {
		t.Fatal("failed to parse rpn node")
	}

	cfgBytes, err := BuildAndroidSingBoxConfig(nodes[0], AppSettings{
		TunStack:          "gvisor",
		RouteMode:         "ru_bypass",
		RemoteDNS:         "1.1.1.1",
		WebRtcProtection:  true,
		DnsLeakProtection: true,
	}, 10808)
	if err != nil {
		t.Fatalf("BuildAndroidSingBoxConfig failed: %v", err)
	}
	if !strings.Contains(string(cfgBytes), `"route_exclude_address"`) || !strings.Contains(string(cfgBytes), `"1.2.3.4/32"`) {
		t.Fatalf("expected route_exclude_address in mobile tun config:\n%s", string(cfgBytes))
	}

	singBoxExe := filepath.Join("..", "..", "sphere-vpn", "bin", "sing-box.exe")
	if runtime.GOOS == "windows" {
		if _, err := os.Stat(singBoxExe); err == nil {
			tmp := filepath.Join(t.TempDir(), "android_sb.json")
			if err := os.WriteFile(tmp, cfgBytes, 0644); err != nil {
				t.Fatal(err)
			}
			if out, err := exec.Command(singBoxExe, "check", "-c", tmp).CombinedOutput(); err != nil {
				t.Fatalf("sing-box check failed: %v\n%s", err, string(out))
			}
		}
	}
}

func TestMobileVSMLoopbackTunnel(t *testing.T) {
	privHex, pubHex, err := proto.GenerateX25519Keypair()
	if err != nil {
		t.Fatal(err)
	}
	pskHex, err := proto.GenerateUserPSKHex()
	if err != nil {
		t.Fatal(err)
	}

	echoLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer echoLn.Close()
	go func() {
		for {
			c, err := echoLn.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				_, _ = io.Copy(conn, conn)
			}(c)
		}
	}()

	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("ok")) })
	mux.HandleFunc("/css/style.css", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("body{}")) })
	mux.HandleFunc("/live/catalog", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"streams": []map[string]any{{"login": "nix", "live": true}}})
	})
	mux.HandleFunc("/watch.html", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("watch")) })
	mux.HandleFunc("/live/channel/nix", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"channel": map[string]any{"login": "nix", "live": true},
			"relay":   map[string]any{"hlsUrl": "/live/hls/master/nix.m3u8", "serverTime": time.Now().UnixMilli()},
		})
	})
	mux.HandleFunc("/live/hls/master/nix.m3u8", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("#EXTM3U\n/live/hls/variant/nix/1/idx.m3u8\n"))
	})
	mux.HandleFunc("/live/hls/variant/nix/1/idx.m3u8", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("#EXTM3U\n/live/hls/stream/nix/c1.ts\n"))
	})
	mux.HandleFunc("/live/hls/stream/", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("TS")) })

	siteSrv := httptest.NewServer(mux)
	defer siteSrv.Close()

	edgeHandler, err := rutwisvpn.NewEdgeHandler(rutwisvpn.ServerConfig{
		RelayUpstream: siteSrv.URL,
		ServerPrivHex: privHex,
		AllowPrivate:  true,
		Users:         []proto.UserConfig{{Name: "mobile", PSKHex: pskHex}},
	})
	if err != nil {
		t.Fatal(err)
	}
	edgeSrv := httptest.NewTLSServer(edgeHandler)
	defer edgeSrv.Close()

	falseEco := false
	trueFrag := true
	sess, err := startVsmBridgeSession(&ServerNode{
		Protocol:    "vsm",
		PublicKey:   pubHex,
		Password:    pskHex,
		VsmBaseURL:  edgeSrv.URL,
		VsmPoolSize: 1,
		VsmTLSFrag:  &trueFrag,
		VsmEcoCache: &falseEco,
		Insecure:    true,
	}, AppSettings{}, nil)
	if err != nil {
		t.Fatalf("startVsmBridgeSession failed: %v", err)
	}
	defer sess.Close()

	conn, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(sess.port)), 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()

	_, _ = conn.Write([]byte{0x05, 0x01, 0x00})
	var auth [2]byte
	if _, err := io.ReadFull(conn, auth[:]); err != nil || auth[1] != 0x00 {
		t.Fatalf("socks5 auth failed: %v %x", err, auth)
	}
	echoAddr := echoLn.Addr().(*net.TCPAddr)
	_, _ = conn.Write([]byte{0x05, 0x01, 0x00, 0x01, 127, 0, 0, 1, byte(echoAddr.Port >> 8), byte(echoAddr.Port)})
	var rep [10]byte
	if _, err := io.ReadFull(conn, rep[:]); err != nil || rep[1] != 0x00 {
		t.Fatalf("socks5 connect failed: %v %x", err, rep)
	}
	msg := []byte("mobile-rpn-ok")
	_, _ = conn.Write(msg)
	got := make([]byte, len(msg))
	if _, err := io.ReadFull(conn, got); err != nil {
		t.Fatal(err)
	}
	if string(got) != string(msg) {
		t.Fatalf("expected %q, got %q", msg, got)
	}
}
