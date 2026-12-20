package shermecore

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	box "github.com/sagernet/sing-box"
	"github.com/sagernet/sing-box/include"
	"github.com/sagernet/sing-box/option"
	M "github.com/sagernet/sing/common/metadata"
	sjson "github.com/sagernet/sing/common/json"
)

// PingNodeViaProxyHEAD измеряет реальную задержку (мс) до интернета через сам прокси-узел
// с помощью HTTP HEAD запроса (https://www.gstatic.com/generate_204), а не голого TCP-пинга.
func PingNodeViaProxyHEAD(node *ServerNode, settings AppSettings, nativeLibDir string, workDir string) int {
	if node == nil || node.Server == "" || node.Port <= 0 {
		return -1
	}

	// 1. VSM (Video Segment Masking) — реальный HEAD через VSM туннель
	if needsVsmBackend(node) {
		return pingVsmViaHEAD(node, settings)
	}

	// 2. Xray XHTTP — реальный HEAD через временный libxray.so SOCKS5
	if needsXrayBackend(node) && nativeLibDir != "" {
		return pingXrayViaHEAD(node, workDir, nativeLibDir)
	}

	// 3. Все стандартные протоколы sing-box (VLESS, Reality, VMess, Trojan, Hy2, TUIC, SS, WG, SOCKS)
	return pingSingBoxViaHEAD(node, settings)
}

func pingSingBoxViaHEAD(node *ServerNode, settings AppSettings) int {
	var endpoints []map[string]interface{}
	outbounds := []map[string]interface{}{
		{"type": "direct", "tag": "direct"},
	}

	if strings.EqualFold(node.Protocol, "auto_json") && len(node.SubNodes) > 0 {
		var childTags []string
		var childOutbounds []map[string]interface{}
		for i, child := range node.SubNodes {
			tag := fmt.Sprintf("auto-%d", i)
			if strings.EqualFold(child.Protocol, "wireguard") {
				ep := buildWireGuardEndpoint(child)
				ep["tag"] = tag
				endpoints = append(endpoints, ep)
			} else {
				ob := buildStandardOutbound(child, settings)
				ob["tag"] = tag
				childOutbounds = append(childOutbounds, ob)
			}
			childTags = append(childTags, tag)
		}
		urltestOb := map[string]interface{}{
			"type":      "urltest",
			"tag":       "proxy",
			"outbounds": childTags,
			"url":       "https://www.gstatic.com/generate_204",
			"interval":  "2m",
			"tolerance": 50,
		}
		outbounds = append([]map[string]interface{}{urltestOb}, append(childOutbounds, outbounds...)...)
	} else if strings.ToLower(node.Protocol) == "wireguard" {
		endpoints = append(endpoints, buildWireGuardEndpoint(node))
	} else {
		proxyOb := buildStandardOutbound(node, settings)
		outbounds = append([]map[string]interface{}{proxyOb}, outbounds...)
	}

	cfgMap := map[string]interface{}{
		"log": map[string]interface{}{
			"disabled": true,
		},
		"dns": map[string]interface{}{
			"servers": []map[string]interface{}{
				{
					"type":        "udp",
					"tag":         "dns-direct",
					"server":      "77.88.8.8",
					"server_port": 53,
				},
			},
			"final":    "dns-direct",
			"strategy": "ipv4_only",
		},
		"outbounds": outbounds,
		"route": map[string]interface{}{
			"final":                   "proxy",
			"default_domain_resolver": "dns-direct",
		},
	}
	if len(endpoints) > 0 {
		cfgMap["endpoints"] = endpoints
	}

	raw, err := json.Marshal(cfgMap)
	if err != nil {
		return -1
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	boxCtx := include.Context(ctx)
	opts, err := sjson.UnmarshalExtendedContext[option.Options](boxCtx, raw)
	if err != nil {
		return -1
	}

	instance, err := box.New(box.Options{
		Context: boxCtx,
		Options: opts,
	})
	if err != nil {
		return -1
	}
	defer instance.Close()

	if err := instance.Start(); err != nil {
		return -1
	}

	ob, ok := instance.Outbound().Outbound("proxy")
	if !ok || ob == nil {
		return -1
	}

	transport := &http.Transport{
		DialContext: func(dCtx context.Context, network, addr string) (net.Conn, error) {
			return ob.DialContext(dCtx, network, M.ParseSocksaddr(addr))
		},
		TLSClientConfig:   &tls.Config{MinVersion: tls.VersionTLS12},
		DisableKeepAlives: true,
	}
	defer transport.CloseIdleConnections()

	client := &http.Client{
		Transport: transport,
		Timeout:   4500 * time.Millisecond,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}

	return doHeadProbe(ctx, client)
}

func pingVsmViaHEAD(node *ServerNode, settings AppSettings) int {
	sess, err := startVsmBridgeSession(node, settings, nil)
	if err != nil {
		return -1
	}
	defer sess.Close()
	return pingSocks5ViaHEAD(sess.port)
}

func pingXrayViaHEAD(node *ServerNode, workDir string, nativeLibDir string) int {
	sess, err := startXrayBridgeSession(node, workDir, nativeLibDir, nil)
	if err != nil {
		return -1
	}
	defer sess.Close()
	return pingSocks5ViaHEAD(sess.port)
}

func pingSocks5ViaHEAD(socksPort int) int {
	proxyURL, err := url.Parse(fmt.Sprintf("socks5://127.0.0.1:%d", socksPort))
	if err != nil {
		return -1
	}
	transport := &http.Transport{
		Proxy:             http.ProxyURL(proxyURL),
		TLSClientConfig:   &tls.Config{MinVersion: tls.VersionTLS12},
		DisableKeepAlives: true,
	}
	defer transport.CloseIdleConnections()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	client := &http.Client{
		Transport: transport,
		Timeout:   4500 * time.Millisecond,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	return doHeadProbe(ctx, client)
}

func doHeadProbe(ctx context.Context, client *http.Client) int {
	endpoints := []string{
		"https://www.gstatic.com/generate_204",
		"http://cp.cloudflare.com/",
	}
	for _, ep := range endpoints {
		req, err := http.NewRequestWithContext(ctx, http.MethodHead, ep, nil)
		if err != nil {
			continue
		}
		req.Header.Set("User-Agent", "Mozilla/5.0")
		start := time.Now()
		resp, err := client.Do(req)
		if err != nil {
			continue
		}
		_ = resp.Body.Close()
		if resp.StatusCode >= 200 && resp.StatusCode < 400 {
			ms := int(time.Since(start).Milliseconds())
			if ms < 1 {
				ms = 1
			}
			return ms
		}
	}
	return -1
}

// PingNodeViaActiveProxyHEAD замеряет реальный HEAD пинг через уже поднятый локальный прокси (127.0.0.1:mixedPort).
func PingNodeViaActiveProxyHEAD(mixedPort int) int {
	if mixedPort <= 0 {
		mixedPort = 2080
	}
	proxyURL, err := url.Parse("http://127.0.0.1:" + strconv.Itoa(mixedPort))
	if err != nil {
		return -1
	}
	transport := &http.Transport{
		Proxy:             http.ProxyURL(proxyURL),
		TLSClientConfig:   &tls.Config{MinVersion: tls.VersionTLS12},
		DisableKeepAlives: true,
	}
	defer transport.CloseIdleConnections()

	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()

	client := &http.Client{
		Transport: transport,
		Timeout:   3500 * time.Millisecond,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	return doHeadProbe(ctx, client)
}
