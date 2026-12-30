package shermecore

import (
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"sherme-core/pkg/camouflage"
	"sherme-core/pkg/proto"
	"sherme-core/pkg/vsm"
)

func needsVsmBackend(node *ServerNode) bool {
	if node == nil {
		return false
	}
	p := strings.ToLower(strings.TrimSpace(node.Protocol))
	return p == "vsm" || p == "rpn"
}

func defaultVsmBaseURL(node *ServerNode) string {
	host := firstNonEmpty(node.SNI, node.Host, node.Server)
	if host == "" {
		return ""
	}
	port := node.Port
	if port <= 0 {
		port = 443
	}
	scheme := "https"
	if strings.EqualFold(node.Security, "none") {
		scheme = "http"
	}
	if (scheme == "https" && port == 443) || (scheme == "http" && port == 80) {
		return fmt.Sprintf("%s://%s", scheme, host)
	}
	return fmt.Sprintf("%s://%s:%d", scheme, host, port)
}

func vsmExcludeTargetIP(node *ServerNode) string {
	if node == nil {
		return ""
	}
	for _, cand := range []string{node.VsmEdgeIP, node.ResolvedIP, node.Server} {
		if ip := net.ParseIP(strings.TrimSpace(cand)); ip != nil {
			return ip.String()
		}
	}
	return ""
}

func vsmBaseHost(node *ServerNode) string {
	if node == nil || node.VsmBaseURL == "" {
		return ""
	}
	u, err := url.Parse(node.VsmBaseURL)
	if err != nil {
		return ""
	}
	return u.Hostname()
}

// BuildVsmClientConfig собирает конфигурацию VSM (Video Segment Masking) SDK для Android клиента.
func BuildVsmClientConfig(node *ServerNode, s AppSettings) (vsm.ClientConfig, error) {
	if node == nil {
		return vsm.ClientConfig{}, fmt.Errorf("пустая конфигурация узла VSM")
	}
	serverPub := strings.TrimSpace(node.PublicKey)
	userPSK := strings.TrimSpace(firstNonEmpty(node.Password, node.UUID, node.PreSharedKey))
	if serverPub == "" || userPSK == "" {
		return vsm.ClientConfig{}, fmt.Errorf("для VSM требуются serverPubHex и userPskHex")
	}
	baseURL := strings.TrimSpace(firstNonEmpty(node.VsmBaseURL, defaultVsmBaseURL(node)))
	if baseURL == "" {
		return vsm.ClientConfig{}, fmt.Errorf("для VSM требуется baseUrl или адрес сервера")
	}
	if !strings.Contains(baseURL, "://") {
		baseURL = "https://" + baseURL
	}

	// Явный EdgeIP берётся только из VsmEdgeIP (не из ResolvedIP при наличии
	// fallback CDN или H3Decoy — иначе ломается Multi-CDN failover и отключается H3).
	edgeIP := strings.TrimSpace(node.VsmEdgeIP)
	if edgeIP == "" && node.VsmFallbackCDNs == "" && !node.VsmH3Decoy {
		edgeIP = strings.TrimSpace(node.ResolvedIP)
	}
	if edgeIP == "" && net.ParseIP(strings.TrimSpace(node.Server)) != nil {
		edgeIP = strings.TrimSpace(node.Server)
	}

	poolSize := node.VsmPoolSize
	if poolSize <= 0 {
		poolSize = 3
	}
	rotMin := node.VsmRotationMin
	if rotMin <= 0 {
		rotMin = 35
	}

	fragEnabled := s.TlsFragment
	if node.VsmTLSFrag != nil {
		fragEnabled = *node.VsmTLSFrag
	}
	ecoEnabled := true
	if node.VsmEcoCache != nil {
		ecoEnabled = *node.VsmEcoCache
	}

	var fallbackChans []string
	if node.VsmFallbackChans != "" {
		for _, ch := range strings.Split(node.VsmFallbackChans, ",") {
			ch = strings.TrimSpace(ch)
			if ch != "" {
				fallbackChans = append(fallbackChans, ch)
			}
		}
	}

	var fallbackCDNs []string
	if node.VsmFallbackCDNs != "" {
		for _, u := range strings.Split(node.VsmFallbackCDNs, ",") {
			u = strings.TrimSpace(u)
			if u != "" {
				fallbackCDNs = append(fallbackCDNs, u)
			}
		}
	}

	return vsm.ClientConfig{
		Transport: strings.TrimSpace(node.VsmTransport),
		XHTTPMode: strings.TrimSpace(node.VsmXHTTPMode),
		PoolSize:  poolSize,
		// VSM v3/v4: PQ-гибридный handshake (пусто — классический X25519),
		// профиль ML-DPI шейпера (пусто/неизвестно — balanced в vsm-core)
		// и путь к внешнему JSON-пресету камуфляжа.
		PQPublicKey:          strings.TrimSpace(node.VsmPQPublicKey),
		ShaperProfile:        strings.TrimSpace(node.VsmShaperProfile),
		CamouflagePresetFile: strings.TrimSpace(node.VsmCamouflagePresetFile),
		// VSM v5: domain fronting, браузерный профиль, MTU-хинт, H3 decoy, chaff.
		// ECH идёт только через Camouflage.ECHEnabled (в ClientConfig поля нет).
		HostHeader:      strings.TrimSpace(node.VsmHostHeader),
		BrowserProfile:  strings.TrimSpace(node.VsmBrowserProfile),
		MtuHint:         node.VsmMTUHint,
		H3Decoy:         node.VsmH3Decoy,
		BackgroundChaff: node.VsmBackgroundChaff,
		ServerPubHex:    serverPub,
		UserPSKHex:      userPSK,
		RotationMinutes: rotMin,
		Camouflage: camouflage.Config{
			BaseURL:             strings.TrimRight(baseURL, "/"),
			FallbackBaseURLs:    fallbackCDNs,
			EdgeIP:              edgeIP,
			DoHServer:           firstNonEmpty(node.VsmDoH, "https://1.1.1.1/dns-query"),
			HandshakeTimeoutSec: 45,
			InsecureSkipVerify:  node.Insecure,
			FallbackChannels:    fallbackChans,
			// VSM v5: ECH (Encrypted ClientHello) и браузерный профиль —
			// согласованные поля движка декоя.
			ECHEnabled:     node.VsmECHEnabled,
			BrowserProfile: strings.TrimSpace(node.VsmBrowserProfile),
			HostHeader:     strings.TrimSpace(node.VsmHostHeader),
			TLSFragment: camouflage.TLSFragConfig{
				Enabled:       fragEnabled,
				LengthMin:     40,
				LengthMax:     160,
				IntervalMinMs: 4,
				IntervalMaxMs: 12,
			},
			EcoCache: camouflage.EcoCacheConfig{
				Enabled:        ecoEnabled,
				MinIntervalSec: 35,
				MaxIntervalSec: 95,
				MaxRatioPct:    3.0,
			},
		},
	}, nil
}

type vsmBridgeSession struct {
	client   *vsm.Client
	cancel   context.CancelFunc
	listener net.Listener
	port     int
}

func (s *vsmBridgeSession) Close() {
	if s == nil {
		return
	}
	if s.cancel != nil {
		s.cancel()
	}
	if s.listener != nil {
		_ = s.listener.Close()
	}
	if s.client != nil {
		_ = s.client.Close()
	}
}

func startVsmBridgeSession(node *ServerNode, settings AppSettings, protect MobilePlatform) (*vsmBridgeSession, error) {
	cfg, err := BuildVsmClientConfig(node, settings)
	if err != nil {
		return nil, err
	}

	if cfg.Camouflage.EdgeIP == "" {
		if u, uErr := url.Parse(cfg.Camouflage.BaseURL); uErr == nil && u.Hostname() != "" {
			if ip, resErr := resolveIPv4WithFallback(context.Background(), u.Hostname()); resErr == nil && ip != "" {
				if len(cfg.Camouflage.FallbackBaseURLs) == 0 && !cfg.H3Decoy {
					cfg.Camouflage.EdgeIP = ip
				}
				if node.ResolvedIP == "" {
					node.ResolvedIP = ip
				}
			}
		}
	}

	cli, err := vsm.NewClient(cfg)
	if err != nil {
		return nil, fmt.Errorf("ошибка инициализации VSM: %w", err)
	}

	cli.SetRawDialer(func(ctx context.Context, network, addr string) (net.Conn, error) {
		dialer := &net.Dialer{
			Timeout:   12 * time.Second,
			KeepAlive: 30 * time.Second,
		}
		if protect != nil {
			dialer.Control = func(netw, address string, c syscall.RawConn) error {
				var pErr error
				_ = c.Control(func(fd uintptr) {
					pErr = protect.ProtectFd(int32(fd))
				})
				return pErr
			}
		}
		host, port, sErr := net.SplitHostPort(addr)
		if sErr == nil && net.ParseIP(host) == nil {
			if ip, rErr := resolveIPv4WithFallback(ctx, host); rErr == nil && ip != "" {
				addr = net.JoinHostPort(ip, port)
			}
		}
		return dialer.DialContext(ctx, "tcp4", addr)
	})

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("не удалось открыть локальный SOCKS5 порт VSM: %w", err)
	}
	socksPort := ln.Addr().(*net.TCPAddr).Port

	ctx, cancel := context.WithCancel(context.Background())
	if protect != nil {
		features := ""
		if cfg.PQPublicKey != "" {
			features += ", PQ-768"
		}
		if cfg.ShaperProfile != "" {
			features += ", Shaper=" + cfg.ShaperProfile
		}
		if strings.TrimSpace(node.VsmCamouflagePresetFile) != "" {
			features += ", Preset=" + strings.TrimSpace(node.VsmCamouflagePresetFile)
		}
		protect.OnLog(fmt.Sprintf("[VSM] Запуск VSM (Video Segment Masking) (%s, Edge=%s, Pool=%d, TLSFrag=%v%s)...",
			cfg.Camouflage.BaseURL, firstNonEmpty(cfg.Camouflage.EdgeIP, "auto"), cfg.PoolSize, cfg.Camouflage.TLSFragment.Enabled, features))
	}

	if err := cli.Start(ctx); err != nil {
		cancel()
		_ = ln.Close()
		_ = cli.Close()
		return nil, fmt.Errorf("VSM рукопожатие не удалось: %w", err)
	}

	stats := cli.Stats()
	if protect != nil {
		protect.OnLog(fmt.Sprintf("[VSM] Поднято потоков: %d/%d (канал #%s) -> 127.0.0.1:%d",
			stats.ActiveSlots, stats.TargetSlots, firstNonEmpty(stats.Channel, "default"), socksPort))
	}

	go func() {
		for {
			c, aErr := ln.Accept()
			if aErr != nil {
				return
			}
			go handleVsmSocks5(c, cli)
		}
	}()

	return &vsmBridgeSession{
		client:   cli,
		cancel:   cancel,
		listener: ln,
		port:     socksPort,
	}, nil
}

func handleVsmSocks5(conn net.Conn, client *vsm.Client) {
	defer conn.Close()
	if tc, ok := conn.(*net.TCPConn); ok {
		_ = tc.SetNoDelay(true)
	}
	_ = conn.SetReadDeadline(time.Now().Add(15 * time.Second))

	var hdr [2]byte
	if _, err := io.ReadFull(conn, hdr[:]); err != nil || hdr[0] != 0x05 {
		return
	}
	methods := make([]byte, hdr[1])
	if _, err := io.ReadFull(conn, methods); err != nil {
		return
	}
	if _, err := conn.Write([]byte{0x05, 0x00}); err != nil {
		return
	}

	var req [4]byte
	if _, err := io.ReadFull(conn, req[:]); err != nil || req[0] != 0x05 {
		return
	}
	cmd := req[1]
	atyp := req[3]

	var host string
	switch atyp {
	case 0x01:
		var ip [4]byte
		if _, err := io.ReadFull(conn, ip[:]); err != nil {
			return
		}
		host = net.IP(ip[:]).String()
	case 0x03:
		var l [1]byte
		if _, err := io.ReadFull(conn, l[:]); err != nil {
			return
		}
		dom := make([]byte, l[0])
		if _, err := io.ReadFull(conn, dom); err != nil {
			return
		}
		host = string(dom)
	case 0x04:
		var ip [16]byte
		if _, err := io.ReadFull(conn, ip[:]); err != nil {
			return
		}
		host = net.IP(ip[:]).String()
	default:
		_, _ = conn.Write([]byte{0x05, 0x08, 0x00, 0x01, 0, 0, 0, 0, 0, 0})
		return
	}

	var portBuf [2]byte
	if _, err := io.ReadFull(conn, portBuf[:]); err != nil {
		return
	}
	port := binary.BigEndian.Uint16(portBuf[:])
	_ = conn.SetReadDeadline(time.Time{})

	if cmd == 0x01 {
		remote, err := client.OpenTargetStream(proto.CmdTCP, host, port)
		if err != nil {
			_, _ = conn.Write([]byte{0x05, 0x05, 0x00, 0x01, 0, 0, 0, 0, 0, 0})
			return
		}
		_, _ = conn.Write([]byte{0x05, 0x00, 0x00, 0x01, 0, 0, 0, 0, 0, 0})
		proto.RelayBiDi(conn, remote)
		return
	}

	if cmd == 0x03 {
		handleVsmSocks5UDPAssociate(conn, client)
		return
	}

	_, _ = conn.Write([]byte{0x05, 0x07, 0x00, 0x01, 0, 0, 0, 0, 0, 0})
}

func handleVsmSocks5UDPAssociate(tcpCtrl net.Conn, client *vsm.Client) {
	udpLn, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 0})
	if err != nil {
		_, _ = tcpCtrl.Write([]byte{0x05, 0x01, 0x00, 0x01, 0, 0, 0, 0, 0, 0})
		return
	}
	defer udpLn.Close()

	laddr := udpLn.LocalAddr().(*net.UDPAddr)
	rep := []byte{0x05, 0x00, 0x00, 0x01, 127, 0, 0, 1, 0, 0}
	binary.BigEndian.PutUint16(rep[8:10], uint16(laddr.Port))
	if _, err := tcpCtrl.Write(rep); err != nil {
		return
	}

	var mu sync.Mutex
	udpStreams := make(map[string]net.Conn)
	var clientAddrPtr atomic.Pointer[net.UDPAddr]

	defer func() {
		mu.Lock()
		for _, s := range udpStreams {
			_ = s.Close()
		}
		mu.Unlock()
	}()

	go func() {
		var tmp [16]byte
		for {
			if _, err := tcpCtrl.Read(tmp[:]); err != nil {
				_ = udpLn.Close()
				return
			}
		}
	}()

	buf := make([]byte, 65535)
	for {
		n, srcAddr, err := udpLn.ReadFromUDP(buf)
		if err != nil {
			return
		}
		if cur := clientAddrPtr.Load(); cur == nil && srcAddr != nil {
			cp := *srcAddr
			clientAddrPtr.Store(&cp)
		} else if cur != nil && srcAddr != nil && !cur.IP.Equal(srcAddr.IP) {
			continue
		}
		if n < 10 || buf[2] != 0x00 {
			continue
		}

		atyp := buf[3]
		off := 4
		var dstHost string
		switch atyp {
		case 0x01:
			if n < off+4+2 {
				continue
			}
			dstHost = net.IP(buf[off : off+4]).String()
			off += 4
		case 0x03:
			if n < off+1 {
				continue
			}
			dl := int(buf[off])
			off++
			if n < off+dl+2 {
				continue
			}
			dstHost = string(buf[off : off+dl])
			off += dl
		case 0x04:
			if n < off+16+2 {
				continue
			}
			dstHost = net.IP(buf[off : off+16]).String()
			off += 16
		default:
			continue
		}
		dstPort := binary.BigEndian.Uint16(buf[off : off+2])
		off += 2
		payload := buf[off:n]

		key := proto.JoinHostPort(dstHost, dstPort)
		mu.Lock()
		stream := udpStreams[key]
		if stream == nil {
			if len(udpStreams) >= 256 {
				mu.Unlock()
				continue
			}
			s, err := client.OpenTargetStream(proto.CmdUDP, dstHost, dstPort)
			if err != nil {
				mu.Unlock()
				continue
			}
			udpStreams[key] = s
			stream = s
			go func(k string, st net.Conn, h string, p uint16) {
				defer func() {
					mu.Lock()
					delete(udpStreams, k)
					mu.Unlock()
					_ = st.Close()
				}()
				rbuf := make([]byte, 65535)
				var lh [2]byte
				for {
					_ = st.SetReadDeadline(time.Now().Add(90 * time.Second))
					if _, err := io.ReadFull(st, lh[:]); err != nil {
						return
					}
					rl := int(binary.BigEndian.Uint16(lh[:]))
					if rl == 0 {
						continue
					}
					if _, err := io.ReadFull(st, rbuf[:rl]); err != nil {
						return
					}
					pkt := buildVsmSocks5UDPPacket(h, p, rbuf[:rl])
					if dst := clientAddrPtr.Load(); dst != nil {
						_, _ = udpLn.WriteToUDP(pkt, dst)
					}
				}
			}(key, stream, dstHost, dstPort)
		}
		mu.Unlock()

		var lh [2]byte
		binary.BigEndian.PutUint16(lh[:], uint16(len(payload)))
		pkt := make([]byte, 2+len(payload))
		copy(pkt[0:2], lh[:])
		copy(pkt[2:], payload)
		_ = stream.SetWriteDeadline(time.Now().Add(10 * time.Second))
		if _, err := stream.Write(pkt); err != nil {
			mu.Lock()
			if udpStreams[key] == stream {
				delete(udpStreams, key)
			}
			mu.Unlock()
			_ = stream.Close()
		}
	}
}

func buildVsmSocks5UDPPacket(host string, port uint16, data []byte) []byte {
	ip := net.ParseIP(host)
	var hdr []byte
	if ip != nil {
		if ip4 := ip.To4(); ip4 != nil {
			hdr = make([]byte, 4+4+2+len(data))
			hdr[3] = 0x01
			copy(hdr[4:8], ip4)
			binary.BigEndian.PutUint16(hdr[8:10], port)
			copy(hdr[10:], data)
			return hdr
		}
		ip16 := ip.To16()
		hdr = make([]byte, 4+16+2+len(data))
		hdr[3] = 0x04
		copy(hdr[4:20], ip16)
		binary.BigEndian.PutUint16(hdr[20:22], port)
		copy(hdr[22:], data)
		return hdr
	}
	hdr = make([]byte, 4+1+len(host)+2+len(data))
	hdr[3] = 0x03
	hdr[4] = byte(len(host))
	copy(hdr[5:5+len(host)], host)
	binary.BigEndian.PutUint16(hdr[5+len(host):7+len(host)], port)
	copy(hdr[7+len(host):], data)
	return hdr
}
