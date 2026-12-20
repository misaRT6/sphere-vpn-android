package shermecore

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

func needsXrayBackend(node *ServerNode) bool {
	if node == nil {
		return false
	}
	if strings.EqualFold(node.Protocol, "auto_json") {
		if strings.EqualFold(node.JSONEngine, "xray") || strings.TrimSpace(node.RawJSON) != "" {
			return true
		}
		for _, ch := range node.SubNodes {
			if needsXrayBackend(ch) {
				return true
			}
		}
		return false
	}
	n := strings.ToLower(strings.TrimSpace(node.Network))
	if n == "xhttp" || n == "splithttp" {
		return true
	}
	// Постквантовое VLESS Encryption (mlkem768x25519plus...) поддерживается только в Xray-core v25/v26, sing-box его не умеет
	if strings.EqualFold(node.Protocol, "vless") {
		enc := strings.TrimSpace(node.Encryption)
		if enc != "" && !strings.EqualFold(enc, "none") {
			return true
		}
	}
	return false
}

func BuildMobileXrayConfig(node *ServerNode, socksPort int) ([]byte, error) {
	if node != nil && strings.EqualFold(node.Protocol, "auto_json") {
		return BuildMultiServerXrayConfig(node, socksPort)
	}
	if socksPort <= 0 {
		socksPort = 10808
	}
	serverAddr := node.Server
	if node.ResolvedIP != "" && net.ParseIP(node.ResolvedIP) != nil {
		serverAddr = node.ResolvedIP
	}

	var outbound map[string]interface{}
	switch strings.ToLower(node.Protocol) {
	case "vmess":
		outbound = map[string]interface{}{
			"tag":      "proxy",
			"protocol": "vmess",
			"settings": map[string]interface{}{
				"vnext": []map[string]interface{}{
					{
						"address": serverAddr,
						"port":    node.Port,
						"users": []map[string]interface{}{
							{
								"id":       node.UUID,
								"alterId":  node.AlterID,
								"security": firstNonEmpty(node.Cipher, "auto"),
							},
						},
					},
				},
			},
		}
	case "trojan":
		outbound = map[string]interface{}{
			"tag":      "proxy",
			"protocol": "trojan",
			"settings": map[string]interface{}{
				"servers": []map[string]interface{}{
					{
						"address":  serverAddr,
						"port":     node.Port,
						"password": node.Password,
					},
				},
			},
		}
	default:
		userObj := map[string]interface{}{
			"id":         node.UUID,
			"encryption": firstNonEmpty(strings.TrimSpace(node.Encryption), "none"),
		}
		if node.Flow != "" {
			userObj["flow"] = node.Flow
		}
		outbound = map[string]interface{}{
			"tag":      "proxy",
			"protocol": "vless",
			"settings": map[string]interface{}{
				"vnext": []map[string]interface{}{
					{
						"address": serverAddr,
						"port":    node.Port,
						"users":   []map[string]interface{}{userObj},
					},
				},
			},
		}
	}

	netType := strings.ToLower(strings.TrimSpace(node.Network))
	if netType == "" || netType == "raw" {
		netType = "tcp"
	}
	if netType == "splithttp" {
		netType = "xhttp"
	}

	streamSettings := map[string]interface{}{
		"network": netType,
	}

	switch netType {
	case "xhttp":
		xhttpSettings := map[string]interface{}{
			"path": firstNonEmpty(node.Path, "/"),
			"mode": firstNonEmpty(node.XhttpMode, "auto"),
		}
		if node.Host != "" {
			xhttpSettings["host"] = node.Host
		}
		if node.XhttpExtra != "" {
			var extraObj interface{}
			if json.Unmarshal([]byte(node.XhttpExtra), &extraObj) == nil {
				xhttpSettings["extra"] = extraObj
			}
		}
		streamSettings["xhttpSettings"] = xhttpSettings
	case "ws":
		wsSettings := map[string]interface{}{
			"path": firstNonEmpty(node.Path, "/"),
		}
		if h := firstNonEmpty(node.Host, node.SNI); h != "" {
			wsSettings["host"] = h
		}
		streamSettings["wsSettings"] = wsSettings
	case "httpupgrade":
		huSettings := map[string]interface{}{
			"path": firstNonEmpty(node.Path, "/"),
		}
		if h := firstNonEmpty(node.Host, node.SNI); h != "" {
			huSettings["host"] = h
		}
		streamSettings["httpupgradeSettings"] = huSettings
	case "grpc":
		streamSettings["grpcSettings"] = map[string]interface{}{
			"serviceName": firstNonEmpty(node.ServiceName, strings.TrimPrefix(node.Path, "/")),
		}
	}

	switch strings.ToLower(node.Security) {
	case "tls":
		streamSettings["security"] = "tls"
		tlsSet := map[string]interface{}{
			"serverName":    firstNonEmpty(node.SNI, node.Host, node.Server),
			"fingerprint":   firstNonEmpty(node.Fingerprint, "chrome"),
			"allowInsecure": node.Insecure,
		}
		if node.ALPN != "" {
			var alpn []string
			for _, a := range strings.Split(node.ALPN, ",") {
				a = strings.TrimSpace(a)
				if a != "" {
					alpn = append(alpn, a)
				}
			}
			if len(alpn) > 0 {
				tlsSet["alpn"] = alpn
			}
		}
		streamSettings["tlsSettings"] = tlsSet
	case "reality":
		streamSettings["security"] = "reality"
		streamSettings["realitySettings"] = map[string]interface{}{
			"serverName":  firstNonEmpty(node.SNI, node.Server),
			"fingerprint": firstNonEmpty(node.Fingerprint, "chrome"),
			"publicKey":   node.PublicKey,
			"shortId":     node.ShortID,
			"spiderX":     "/",
		}
	default:
		streamSettings["security"] = "none"
	}

	outbound["streamSettings"] = streamSettings

	full := map[string]interface{}{
		"log": map[string]interface{}{
			"loglevel": "warning",
		},
		"inbounds": []map[string]interface{}{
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
		},
		"outbounds": []map[string]interface{}{outbound},
	}
	return json.MarshalIndent(full, "", "  ")
}

type xrayBridgeSession struct {
	cmd     *exec.Cmd
	port    int
	cfgPath string
}

func (s *xrayBridgeSession) Close() {
	if s != nil && s.cmd != nil && s.cmd.Process != nil {
		_ = s.cmd.Process.Kill()
		_ = s.cmd.Wait()
	}
	if s != nil && s.cfgPath != "" {
		_ = os.Remove(s.cfgPath)
	}
}

func startXrayBridgeSession(node *ServerNode, workDir string, nativeLibDir string, platform MobilePlatform) (*xrayBridgeSession, error) {
	var candidates []string
	if nativeLibDir != "" {
		candidates = append(candidates, filepath.Join(nativeLibDir, "libxray.so"))
	}
	candidates = append(candidates,
		filepath.Join(workDir, "bin", "libxray.so"),
		filepath.Join(workDir, "bin", "xray"),
	)

	xrayBin := ""
	for _, c := range candidates {
		if st, err := os.Stat(c); err == nil && !st.IsDir() {
			xrayBin = c
			break
		}
	}
	if xrayBin == "" {
		return nil, fmt.Errorf("libxray.so не найден (%v)", candidates)
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	socksPort := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()

	cfgBytes, err := BuildMobileXrayConfig(node, socksPort)
	if err != nil {
		return nil, err
	}
	cfgPath := filepath.Join(workDir, fmt.Sprintf("xray_mobile_%d.json", socksPort))
	if err := os.WriteFile(cfgPath, cfgBytes, 0600); err != nil {
		return nil, err
	}

	startMsg := fmt.Sprintf("[XRAY] Запуск libxray.so (%s/%s %s:%d -> 127.0.0.1:%d)...", node.Protocol, node.Network, node.Server, node.Port, socksPort)
	globalApp.emitLog(startMsg)
	if platform != nil {
		platform.OnLog(startMsg)
	}

	cmd := exec.Command(xrayBin, "run", "-c", cfgPath)
	cmd.Dir = workDir
	stdout, _ := cmd.StdoutPipe()
	stderr, _ := cmd.StderrPipe()
	if err := cmd.Start(); err != nil {
		_ = os.Remove(cfgPath)
		return nil, fmt.Errorf("ошибка запуска libxray.so: %w", err)
	}

	streamPipe := func(rc io.ReadCloser) {
		if rc == nil {
			return
		}
		sc := bufio.NewScanner(rc)
		for sc.Scan() {
			line := strings.TrimSpace(sc.Text())
			if line == "" {
				continue
			}
			globalApp.emitLog("[XRAY] " + line)
			if platform != nil {
				platform.OnLog("[XRAY] " + line)
			}
		}
	}
	go streamPipe(stdout)
	go streamPipe(stderr)

	addr := fmt.Sprintf("127.0.0.1:%d", socksPort)
	ready := false
	for i := 0; i < 25; i++ {
		c, dErr := net.DialTimeout("tcp", addr, 150*time.Millisecond)
		if dErr == nil {
			_ = c.Close()
			ready = true
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if !ready {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		_ = os.Remove(cfgPath)
		return nil, fmt.Errorf("Xray не открыл локальный порт %s", addr)
	}

	return &xrayBridgeSession{cmd: cmd, port: socksPort, cfgPath: cfgPath}, nil
}
