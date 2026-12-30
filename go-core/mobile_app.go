package shermecore

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/oschwald/geoip2-golang"
)

type Subscription struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	URL       string `json:"url"`
	UpdatedAt string `json:"updatedAt"`
}

type RoutingPreset struct {
	ID              string `json:"id"`
	Name            string `json:"name"`
	Description     string `json:"description"`
	RouteMode       string `json:"routeMode"`
	DirectDomains   string `json:"directDomains"`
	ProxyDomains    string `json:"proxyDomains"`
	BlockDomains    string `json:"blockDomains"`
	DirectProcesses string `json:"directProcesses"`
	ProxyProcesses  string `json:"proxyProcesses"`
	IsDefault       bool   `json:"isDefault"`
}

type PersistentState struct {
	Servers       []*ServerNode      `json:"servers"`
	Subscriptions []*Subscription    `json:"subscriptions"`
	Settings      AppSettings        `json:"settings"`
	CustomPresets []RoutingPreset    `json:"customPresets"`
	GeoCache      map[string]GeoInfo `json:"geoCache"`
	ManualGeo     map[string]GeoInfo `json:"manualGeo"`
	Favorites     map[string]bool    `json:"favorites"`
}

type StatusPayload struct {
	Connected    bool        `json:"connected"`
	ActiveID     string      `json:"activeId"`
	Server       *ServerNode `json:"server"`
	Mode         string      `json:"mode"`
	Source       *RouteHop   `json:"source"`
	Cascade      *RouteHop   `json:"cascade"`
	Exit         *RouteHop   `json:"exit"`
	IsCascade    bool        `json:"isCascade"`
	CheckingExit bool        `json:"checkingExit"`
	HasMMDB      bool        `json:"hasMmdb"`
}

type EventBridge interface {
	OnEvent(eventName string, payloadJSON string)
}

type MobileApp struct {
	mu           sync.Mutex
	baseDir      string
	nativeLibDir string
	stateFile    string
	state        PersistentState
	activeID     string
	sourceHop    *RouteHop
	cascadeHop   *RouteHop
	exitHop      *RouteHop
	isCascade    bool
	checkingExit bool
	geoDB        *geoip2.Reader
	events       EventBridge
	// Smart Failover: фоновый монитор живости активного узла.
	platform         MobilePlatform
	failoverRunning  bool
	failFails        int
	failoverRejected []string
	failoverState    *FailoverState
}

var globalApp = &MobileApp{}

func getDefaultPresets() []RoutingPreset {
	return []RoutingPreset{
		{
			ID:            "ru_bypass",
			Name:          "Обход блокировок (РФ напрямую)",
			Description:   "Российские сайты и банки идут напрямую, зарубежные ресурсы — через VPN.",
			RouteMode:     "ru_bypass",
			DirectDomains: ".ru, .рф, yandex.ru, vk.com, sberbank.ru, tbank.ru, gosuslugi.ru, ozon.ru, wildberries.ru",
			BlockDomains:  "doubleclick.net, googleadservices.com",
			IsDefault:     true,
		},
		{
			ID:            "gaming",
			Name:          "Игровой (Discord + Игры)",
			Description:   "Discord и медиа через VPN, игровые сервисы и РФ напрямую.",
			RouteMode:     "all",
			DirectDomains: ".ru, yandex.ru, mail.ru, sberbank.ru",
			ProxyDomains:  "discord.com, discord.gg, discordapp.com, discordapp.net, steamcommunity.com, steampowered.com",
			IsDefault:     true,
		},
		{
			ID:            "streaming",
			Name:          "Стриминг (YouTube / Соцсети)",
			Description:   "YouTube, Instagram, X, Telegram, Netflix, Spotify через VPN, остальное напрямую.",
			RouteMode:     "custom",
			DirectDomains: ".ru, .рф, yandex.ru, vk.com, gosuslugi.ru",
			ProxyDomains:  "youtube.com, googlevideo.com, ytimg.com, youtu.be, instagram.com, cdninstagram.com, twitter.com, x.com, t.me, telegram.org, tiktok.com, netflix.com, spotify.com",
			BlockDomains:  "doubleclick.net, ads.tiktok.com",
			IsDefault:     true,
		},
		{
			ID:          "all",
			Name:        "Полный туннель (All Traffic)",
			Description: "Весь трафик смартфона и все приложения идут через VPN.",
			RouteMode:   "all",
			IsDefault:   true,
		},
	}
}

func (m *MobileApp) init(baseDir, nativeLibDir string, ev EventBridge) {
	m.mu.Lock()
	m.baseDir = baseDir
	if nativeLibDir != "" {
		m.nativeLibDir = nativeLibDir
	}
	if ev != nil {
		m.events = ev
	}
	alreadyLoaded := m.stateFile != ""
	m.stateFile = filepath.Join(baseDir, "state.json")
	m.mu.Unlock()

	if !alreadyLoaded {
		m.loadState()
		m.initGeoDB()
		go m.detectSourceGeo()
		go m.subAutoUpdateLoop()
		m.startFailoverMonitor()
	}
}

func (m *MobileApp) emitEvent(name string, payload interface{}) {
	m.mu.Lock()
	ev := m.events
	m.mu.Unlock()
	if ev == nil {
		return
	}
	if s, ok := payload.(string); ok {
		b, _ := json.Marshal(s)
		ev.OnEvent(name, string(b))
		return
	}
	b, err := json.Marshal(payload)
	if err == nil {
		ev.OnEvent(name, string(b))
	}
}

func (m *MobileApp) emitLog(line string) {
	m.emitEvent("vpn:log", line)
}

func (m *MobileApp) emitError(msg string) {
	m.emitLog("[ERROR] " + msg)
	m.emitEvent("vpn:error", msg)
}

func (m *MobileApp) loadState() {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.state = PersistentState{
		Servers:       []*ServerNode{},
		Subscriptions: []*Subscription{},
		CustomPresets: getDefaultPresets(),
		GeoCache:      map[string]GeoInfo{},
		ManualGeo:     map[string]GeoInfo{},
		Favorites:     map[string]bool{},
		Settings: AppSettings{
			Mode:              "tun",
			TunStack:          "gvisor",
			RouteMode:         "ru_bypass",
			RemoteDNS:         "1.1.1.1",
			MixedPort:         2080,
			KillSwitch:        true,
			DnsLeakProtection: true,
			WebRtcProtection:  true,
			FailoverEnabled:   true,
			AutoUpdateSubs:    true,
			ActivePreset:      "ru_bypass",
		},
	}

	if data, err := os.ReadFile(m.stateFile); err == nil {
		_ = json.Unmarshal(data, &m.state)
		if m.state.GeoCache == nil {
			m.state.GeoCache = map[string]GeoInfo{}
		}
		if m.state.ManualGeo == nil {
			m.state.ManualGeo = map[string]GeoInfo{}
		}
		if m.state.Favorites == nil {
			m.state.Favorites = map[string]bool{}
		}
		if len(m.state.CustomPresets) == 0 {
			m.state.CustomPresets = getDefaultPresets()
		}
		// Автомиграция: допарсиваем VLESS encryption (например mlkem768x25519plus...) из RawURI для ранее импортированных узлов
		for _, srv := range m.state.Servers {
			if srv != nil && strings.EqualFold(srv.Protocol, "vless") && srv.Encryption == "" && strings.Contains(srv.RawURI, "encryption=") {
				if parsed, pErr := url.Parse(srv.RawURI); pErr == nil {
					if enc := strings.TrimSpace(parsed.Query().Get("encryption")); enc != "" {
						srv.Encryption = enc
					}
				}
			}
		}
	}
}

func (m *MobileApp) saveStateLocked() {
	if m.stateFile == "" {
		return
	}
	data, err := json.MarshalIndent(m.state, "", "  ")
	if err != nil {
		m.emitLog("[state] сериализация не удалась: " + err.Error())
		return
	}
	// Атомарная запись: временный файл с правами 0600 + переименование, чтобы
	// прерванная запись не оставила битый state.json.
	tmpPath := m.stateFile + ".tmp"
	if err := os.WriteFile(tmpPath, data, 0600); err != nil {
		m.emitLog("[state] запись state.json не удалась: " + err.Error())
		return
	}
	if err := os.Rename(tmpPath, m.stateFile); err != nil {
		m.emitLog("[state] замена state.json не удалась: " + err.Error())
	}
}

func (m *MobileApp) getStatusLocked() StatusPayload {
	var activeSrv *ServerNode
	for _, s := range m.state.Servers {
		if s.ID == m.activeID {
			activeSrv = s
			break
		}
	}
	return StatusPayload{
		Connected:    IsRunning() && m.activeID != "",
		ActiveID:     m.activeID,
		Server:       activeSrv,
		Mode:         firstNonEmpty(m.state.Settings.Mode, "tun"),
		Source:       m.sourceHop,
		Cascade:      m.cascadeHop,
		Exit:         m.exitHop,
		IsCascade:    m.isCascade,
		CheckingExit: m.checkingExit,
		HasMMDB:      m.geoDB != nil,
	}
}

func (m *MobileApp) getLANAddressesLocked() []string {
	port := m.state.Settings.MixedPort
	if port <= 0 {
		port = 2080
	}
	out := []string{}
	ifaces, err := net.Interfaces()
	if err != nil {
		return out
	}
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		if strings.HasPrefix(iface.Name, "tun") {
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

func (m *MobileApp) getInitialDataLocked() map[string]interface{} {
	srvs := m.state.Servers
	if srvs == nil {
		srvs = []*ServerNode{}
	}
	subs := m.state.Subscriptions
	if subs == nil {
		subs = []*Subscription{}
	}
	return map[string]interface{}{
		"servers":       srvs,
		"subscriptions": subs,
		"settings":      m.state.Settings,
		"favorites":     m.state.Favorites,
		"presets":       m.state.CustomPresets,
		"lanAddresses":  m.getLANAddressesLocked(),
		"status":        m.getStatusLocked(),
	}
}

func (m *MobileApp) applyInstantGeo(nodes []*ServerNode) {
	for _, n := range nodes {
		m.mu.Lock()
		manual, hasManual := m.state.ManualGeo[n.ID]
		fav := m.state.Favorites[n.ID]
		m.mu.Unlock()
		n.Favorite = fav
		if hasManual {
			n.Country = manual.Country
			n.CountryCode = manual.CountryCode
			n.City = manual.City
			n.Lat = manual.Lat
			n.Lon = manual.Lon
			continue
		}
		ipCandidate := firstNonEmpty(n.ResolvedIP, n.VsmEdgeIP, n.Server)
		if mmdb, ok := m.lookupIPInMMDB(ipCandidate); ok {
			n.Country = mmdb.Country
			n.CountryCode = mmdb.CountryCode
			n.City = mmdb.City
			n.Lat = mmdb.Lat
			n.Lon = mmdb.Lon
		}
		hop := &RouteHop{
			IP:          ipCandidate,
			Country:     firstNonEmpty(n.Country, "Europe"),
			CountryCode: firstNonEmpty(n.CountryCode, "EU"),
			City:        firstNonEmpty(n.City, "Server"),
			Lat:         n.Lat,
			Lon:         n.Lon,
		}
		if hop.Lat == 0 && hop.Lon == 0 {
			hop.Lat = 50.1109
			hop.Lon = 8.6821
		}
		applySmartGeoHeuristics(hop, n.Name+" "+n.Server+" "+n.SNI, n.Ping)
		n.Country = hop.Country
		n.CountryCode = hop.CountryCode
		n.City = hop.City
		n.Lat = hop.Lat
		n.Lon = hop.Lon
	}
}

func (m *MobileApp) enrichNodesInBackground(nodes []*ServerNode) {
	if len(nodes) == 0 {
		return
	}
	type targetSnap struct {
		node  *ServerNode
		id    string
		host  string
		port  int
		hasIP bool
	}
	m.mu.Lock()
	snaps := make([]targetSnap, len(nodes))
	for i, n := range nodes {
		host := n.Server
		if needsVsmBackend(n) {
			host = firstNonEmpty(n.VsmEdgeIP, vsmBaseHost(n), n.Server)
		}
		snaps[i] = targetSnap{node: n, id: n.ID, host: host, port: n.Port, hasIP: n.ResolvedIP != ""}
	}
	m.mu.Unlock()

	go func() {
		sem := make(chan struct{}, 12)
		var wg sync.WaitGroup
		for _, sn := range snaps {
			wg.Add(1)
			go func(t targetSnap) {
				defer wg.Done()
				sem <- struct{}{}
				defer func() { <-sem }()

				resolved := ""
				dialHost := t.host
				if net.ParseIP(dialHost) == nil {
					if ip, err := resolveIPv4WithFallback(context.Background(), dialHost); err == nil && ip != "" {
						resolved = ip
						dialHost = ip
					}
				} else if !t.hasIP {
					resolved = dialHost
				}

				ms := int(PingNode(dialHost, int32(t.port)))
				var geo GeoInfo
				hasGeo := false
				if resolved != "" {
					if g, ok := m.lookupIPInMMDB(resolved); ok {
						geo = g
						hasGeo = true
					}
				}

				m.mu.Lock()
				if resolved != "" {
					t.node.ResolvedIP = resolved
				}
				t.node.Ping = ms
				if hasGeo {
					if _, hasMan := m.state.ManualGeo[t.id]; !hasMan {
						t.node.Country = geo.Country
						t.node.CountryCode = geo.CountryCode
						t.node.City = geo.City
						t.node.Lat = geo.Lat
						t.node.Lon = geo.Lon
					}
				}
				m.mu.Unlock()
			}(sn)
		}
		wg.Wait()

		m.mu.Lock()
		m.saveStateLocked()
		all := append([]*ServerNode{}, m.state.Servers...)
		m.mu.Unlock()
		m.emitEvent("vpn:nodes_updated", all)
	}()
}

func (m *MobileApp) detectSourceGeo() {
	client := &http.Client{
		Timeout: 6 * time.Second,
		Transport: &http.Transport{
			DialContext: dialIPv4WithDNSFallback,
		},
	}
	hop, err := m.resolveHopGeo(client, "", "source", "", 0)
	if err != nil || hop == nil {
		hop = &RouteHop{
			Role:        "source",
			IP:          "не определён",
			Country:     "Offline",
			CountryCode: "--",
			City:        "проверьте сеть",
		}
	} else {
		m.emitLog(fmt.Sprintf("[GEO] Исходный IPv4: %s [%s, %s]", hop.IP, hop.CountryCode, hop.City))
	}
	m.mu.Lock()
	m.sourceHop = hop
	st := m.getStatusLocked()
	m.mu.Unlock()
	m.emitEvent("vpn:status", st)
}

func (m *MobileApp) probeExitHop(expectedID string, mixedPort int, target *ServerNode) {
	if mixedPort <= 0 {
		mixedPort = 2080
	}
	proxyAddr := fmt.Sprintf("127.0.0.1:%d", mixedPort)
	ready := false
	for i := 0; i < 20; i++ {
		time.Sleep(300 * time.Millisecond)
		m.mu.Lock()
		same := m.activeID == expectedID && IsRunning()
		m.mu.Unlock()
		if !same {
			return
		}
		if c, err := net.DialTimeout("tcp", proxyAddr, 300*time.Millisecond); err == nil {
			_ = c.Close()
			ready = true
			break
		}
	}
	if !ready {
		m.mu.Lock()
		m.checkingExit = false
		st := m.getStatusLocked()
		m.mu.Unlock()
		m.emitEvent("vpn:status", st)
		return
	}

	pURL, _ := url.Parse("http://" + proxyAddr)
	tunClient := &http.Client{
		Timeout: 8 * time.Second,
		Transport: &http.Transport{
			Proxy:           http.ProxyURL(pURL),
			TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12},
		},
	}

	var exitHop *RouteHop
	for i := 0; i < 3; i++ {
		if h, err := m.resolveHopGeo(tunClient, "", "exit", target.Name+" "+target.Server, target.Ping); err == nil && h != nil {
			exitHop = h
			break
		}
		time.Sleep(600 * time.Millisecond)
	}

	m.mu.Lock()
	if m.activeID != expectedID || !IsRunning() {
		m.mu.Unlock()
		return
	}
	m.checkingExit = false
	if exitHop != nil {
		m.exitHop = exitHop
		if m.cascadeHop != nil && exitHop.IP != "" && m.cascadeHop.IP != exitHop.IP {
			m.isCascade = true
		}
	}
	st := m.getStatusLocked()
	m.mu.Unlock()

	if exitHop != nil {
		m.emitLog(fmt.Sprintf("[VPN] Выходной узел: %s [%s, %s]", exitHop.IP, exitHop.CountryCode, exitHop.City))
	}
	m.emitEvent("vpn:status", st)
}

func (m *MobileApp) subAutoUpdateLoop() {
	time.Sleep(4 * time.Second)
	for {
		m.mu.Lock()
		auto := m.state.Settings.AutoUpdateSubs
		intervalH := m.state.Settings.SubUpdateInterval
		hasSubs := len(m.state.Subscriptions) > 0
		m.mu.Unlock()
		if auto && hasSubs {
			_, _ = m.updateSubscriptionsInternal()
		}
		if intervalH <= 0 {
			intervalH = 12
		}
		time.Sleep(time.Duration(intervalH) * time.Hour)
	}
}

func (m *MobileApp) updateSubscriptionsInternal() (map[string]interface{}, error) {
	m.mu.Lock()
	subs := append([]*Subscription{}, m.state.Subscriptions...)
	m.mu.Unlock()

	for _, sub := range subs {
		m.emitLog(fmt.Sprintf("[SUB] Обновление %s...", sub.Name))
		body, err := fetchSubscriptionBodyWithHWID(sub.URL, DeviceHWID(m.baseDir))
		if err != nil {
			m.emitError(fmt.Sprintf("Ошибка подписки %s: %v", sub.Name, err))
			continue
		}
		nodes := ParseRawLinks(body, sub.ID)
		if len(nodes) == 0 {
			continue
		}
		m.applyInstantGeo(nodes)

		m.mu.Lock()
		var kept []*ServerNode
		for _, s := range m.state.Servers {
			if s.SubID != sub.ID {
				kept = append(kept, s)
			}
		}
		m.state.Servers = append(kept, nodes...)
		sub.UpdatedAt = time.Now().Format("02.01 15:04")
		m.saveStateLocked()
		all := append([]*ServerNode{}, m.state.Servers...)
		m.mu.Unlock()

		m.emitEvent("vpn:nodes_updated", all)
		m.enrichNodesInBackground(nodes)
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	return map[string]interface{}{
		"servers":       m.state.Servers,
		"subscriptions": m.state.Subscriptions,
	}, nil
}

// CallAPI обрабатывает все вызовы window.go.main.App.* из фронтенда Sherme VPN.
func CallAPI(method string, argsJSON string) (string, error) {
	var rawArgs []json.RawMessage
	if strings.TrimSpace(argsJSON) != "" && strings.TrimSpace(argsJSON) != "[]" {
		_ = json.Unmarshal([]byte(argsJSON), &rawArgs)
	}
	argStr := func(idx int) string {
		if idx >= len(rawArgs) {
			return ""
		}
		var s string
		if json.Unmarshal(rawArgs[idx], &s) == nil {
			return s
		}
		return strings.Trim(string(rawArgs[idx]), `"`)
	}
	argFloat := func(idx int) float64 {
		if idx >= len(rawArgs) {
			return 0
		}
		var f float64
		_ = json.Unmarshal(rawArgs[idx], &f)
		return f
	}
	marshalOut := func(v interface{}) (string, error) {
		b, err := json.Marshal(v)
		return string(b), err
	}

	switch method {
	case "GetInitialData":
		globalApp.mu.Lock()
		res := globalApp.getInitialDataLocked()
		globalApp.mu.Unlock()
		return marshalOut(res)

	case "GetStatus":
		globalApp.mu.Lock()
		st := globalApp.getStatusLocked()
		globalApp.mu.Unlock()
		return marshalOut(st)

	case "AddLinks":
		txt := strings.TrimSpace(argStr(0))
		if strings.HasPrefix(strings.ToLower(txt), "http://") || strings.HasPrefix(strings.ToLower(txt), "https://") {
			return CallAPI("AddSubscription", fmt.Sprintf(`["Подписка", %q]`, txt))
		}
		if strings.HasPrefix(strings.ToLower(txt), "sherme://") {
			if u, err := url.Parse(txt); err == nil {
				if qUrl := u.Query().Get("url"); qUrl != "" {
					return CallAPI("AddSubscription", fmt.Sprintf(`[%q, %q]`, firstNonEmpty(u.Query().Get("name"), "Sherme Sub"), qUrl))
				}
			}
		}
		nodes := ParseRawLinks(txt, "")
		if len(nodes) == 0 {
			msg := "Не найдено поддерживаемых ключей (vless, vmess, hy2, trojan, ss, socks, wg/awg, tuic, vsm, clash, sing-box)"
			globalApp.emitError(msg)
			return "", fmt.Errorf("%s", msg)
		}
		globalApp.applyInstantGeo(nodes)
		globalApp.mu.Lock()
		globalApp.state.Servers = append(globalApp.state.Servers, nodes...)
		globalApp.saveStateLocked()
		all := append([]*ServerNode{}, globalApp.state.Servers...)
		globalApp.mu.Unlock()
		globalApp.emitLog(fmt.Sprintf("[+] Добавлено узлов: %d", len(nodes)))
		globalApp.enrichNodesInBackground(nodes)
		return marshalOut(all)

	case "AddSubscription":
		name := firstNonEmpty(strings.TrimSpace(argStr(0)), "Подписка")
		subURL := strings.TrimSpace(argStr(1))
		globalApp.emitLog(fmt.Sprintf("[SUB] Скачивание подписки %s...", name))
		body, err := fetchSubscriptionBodyWithHWID(subURL, DeviceHWID(globalApp.baseDir))
		if err != nil {
			globalApp.emitError("Ошибка загрузки подписки: " + err.Error())
			return "", err
		}
		subID := fmt.Sprintf("sub-%d", time.Now().UnixNano())
		nodes := ParseRawLinks(body, subID)
		if len(nodes) == 0 {
			msg := "По ссылке подписки не найдено поддерживаемых узлов"
			globalApp.emitError(msg)
			return "", fmt.Errorf("%s", msg)
		}
		globalApp.applyInstantGeo(nodes)
		sub := &Subscription{
			ID:        subID,
			Name:      name,
			URL:       subURL,
			UpdatedAt: time.Now().Format("02.01 15:04"),
		}
		globalApp.mu.Lock()
		globalApp.state.Subscriptions = append(globalApp.state.Subscriptions, sub)
		globalApp.state.Servers = append(globalApp.state.Servers, nodes...)
		globalApp.saveStateLocked()
		res := map[string]interface{}{
			"servers":       globalApp.state.Servers,
			"subscriptions": globalApp.state.Subscriptions,
		}
		globalApp.mu.Unlock()
		globalApp.enrichNodesInBackground(nodes)
		return marshalOut(res)

	case "UpdateSubscriptions":
		res, err := globalApp.updateSubscriptionsInternal()
		if err != nil {
			return "", err
		}
		return marshalOut(res)

	case "DeleteSubscription":
		subID := argStr(0)
		globalApp.mu.Lock()
		var subs []*Subscription
		for _, s := range globalApp.state.Subscriptions {
			if s.ID != subID {
				subs = append(subs, s)
			}
		}
		var srvs []*ServerNode
		for _, s := range globalApp.state.Servers {
			if s.SubID != subID {
				srvs = append(srvs, s)
			}
		}
		globalApp.state.Subscriptions = subs
		globalApp.state.Servers = srvs
		globalApp.saveStateLocked()
		res := map[string]interface{}{
			"servers":       srvs,
			"subscriptions": subs,
		}
		globalApp.mu.Unlock()
		return marshalOut(res)

	case "DeleteServer":
		id := argStr(0)
		globalApp.mu.Lock()
		var kept []*ServerNode
		for _, s := range globalApp.state.Servers {
			if s.ID != id {
				kept = append(kept, s)
			}
		}
		globalApp.state.Servers = kept
		delete(globalApp.state.Favorites, id)
		globalApp.saveStateLocked()
		globalApp.mu.Unlock()
		return marshalOut(kept)

	case "ToggleFavorite":
		id := argStr(0)
		globalApp.mu.Lock()
		newVal := !globalApp.state.Favorites[id]
		globalApp.state.Favorites[id] = newVal
		for _, s := range globalApp.state.Servers {
			if s.ID == id {
				s.Favorite = newVal
			}
		}
		globalApp.saveStateLocked()
		srvs := append([]*ServerNode{}, globalApp.state.Servers...)
		globalApp.mu.Unlock()
		return marshalOut(srvs)

	case "SetManualGeo":
		id := argStr(0)
		country := argStr(1)
		cc := strings.ToUpper(argStr(2))
		city := argStr(3)
		lat := argFloat(4)
		lon := argFloat(5)
		globalApp.mu.Lock()
		globalApp.state.ManualGeo[id] = GeoInfo{Country: country, CountryCode: cc, City: city, Lat: lat, Lon: lon}
		for _, s := range globalApp.state.Servers {
			if s.ID == id {
				s.Country = country
				s.CountryCode = cc
				s.City = city
				s.Lat = lat
				s.Lon = lon
			}
		}
		globalApp.saveStateLocked()
		srvs := append([]*ServerNode{}, globalApp.state.Servers...)
		globalApp.mu.Unlock()
		return marshalOut(srvs)

	case "PingAllServers":
		globalApp.mu.Lock()
		srvs := append([]*ServerNode{}, globalApp.state.Servers...)
		settings := globalApp.state.Settings
		nativeLib := globalApp.nativeLibDir
		workDir := filepath.Join(globalApp.baseDir, "work")
		activeID := globalApp.activeID
		running := IsRunning()
		globalApp.mu.Unlock()

		globalApp.emitLog(fmt.Sprintf("[PING] Проверка %d узлов через прокси (HEAD)...", len(srvs)))
		sem := make(chan struct{}, 6)
		var wg sync.WaitGroup
		var okCount int
		var cntMu sync.Mutex
		for _, srv := range srvs {
			wg.Add(1)
			go func(node *ServerNode) {
				defer wg.Done()
				sem <- struct{}{}
				defer func() { <-sem }()
				var ms int
				if running && node.ID == activeID {
					ms = PingNodeViaActiveProxyHEAD(settings.MixedPort)
				} else {
					ms = PingNodeViaProxyHEAD(node, settings, nativeLib, workDir)
				}
				globalApp.mu.Lock()
				node.Ping = ms
				globalApp.mu.Unlock()
				if ms > 0 {
					cntMu.Lock()
					okCount++
					cntMu.Unlock()
				}
			}(srv)
		}
		wg.Wait()
		globalApp.mu.Lock()
		globalApp.saveStateLocked()
		outSrvs := append([]*ServerNode{}, globalApp.state.Servers...)
		globalApp.mu.Unlock()
		globalApp.emitLog(fmt.Sprintf("[PING] Готово (via proxy HEAD): рабочих %d / %d", okCount, len(outSrvs)))
		globalApp.emitEvent("vpn:nodes_updated", outSrvs)
		return marshalOut(outSrvs)

	case "GetServerURI":
		id := argStr(0)
		globalApp.mu.Lock()
		var target *ServerNode
		for _, s := range globalApp.state.Servers {
			if s.ID == id {
				target = s
				break
			}
		}
		globalApp.mu.Unlock()
		return marshalOut(NodeToURI(target))

	case "SaveSettings":
		if len(rawArgs) > 0 {
			var s AppSettings
			if err := json.Unmarshal(rawArgs[0], &s); err == nil {
				if s.MixedPort <= 0 {
					s.MixedPort = 2080
				}
				if s.TunStack == "" {
					s.TunStack = "gvisor"
				}
				globalApp.mu.Lock()
				globalApp.state.Settings = s
				globalApp.saveStateLocked()
				globalApp.mu.Unlock()
				globalApp.emitLog("[CONFIG] Настройки сохранены")
			}
		}
		return marshalOut("ok")

	case "GetPresets":
		globalApp.mu.Lock()
		p := append([]RoutingPreset{}, globalApp.state.CustomPresets...)
		globalApp.mu.Unlock()
		return marshalOut(p)

	case "ApplyPreset":
		id := argStr(0)
		globalApp.mu.Lock()
		for _, p := range globalApp.state.CustomPresets {
			if p.ID == id {
				globalApp.state.Settings.ActivePreset = p.ID
				globalApp.state.Settings.RouteMode = p.RouteMode
				globalApp.state.Settings.DirectDomains = p.DirectDomains
				globalApp.state.Settings.ProxyDomains = p.ProxyDomains
				globalApp.state.Settings.BlockDomains = p.BlockDomains
				globalApp.state.Settings.DirectProcesses = p.DirectProcesses
				globalApp.state.Settings.ProxyProcesses = p.ProxyProcesses
				globalApp.saveStateLocked()
				break
			}
		}
		st := globalApp.state.Settings
		globalApp.mu.Unlock()
		return marshalOut(st)

	case "SavePreset":
		if len(rawArgs) > 0 {
			var p RoutingPreset
			if json.Unmarshal(rawArgs[0], &p) == nil {
				if p.ID == "" {
					p.ID = fmt.Sprintf("preset-%d", time.Now().UnixNano())
				}
				p.IsDefault = false
				globalApp.mu.Lock()
				found := false
				for i, ex := range globalApp.state.CustomPresets {
					if ex.ID == p.ID {
						globalApp.state.CustomPresets[i] = p
						found = true
						break
					}
				}
				if !found {
					globalApp.state.CustomPresets = append(globalApp.state.CustomPresets, p)
				}
				globalApp.saveStateLocked()
				out := append([]RoutingPreset{}, globalApp.state.CustomPresets...)
				globalApp.mu.Unlock()
				return marshalOut(out)
			}
		}
		return marshalOut(globalApp.state.CustomPresets)

	case "DeletePreset":
		id := argStr(0)
		globalApp.mu.Lock()
		var kept []RoutingPreset
		for _, p := range globalApp.state.CustomPresets {
			if p.ID != id || p.IsDefault {
				kept = append(kept, p)
			}
		}
		globalApp.state.CustomPresets = kept
		globalApp.saveStateLocked()
		globalApp.mu.Unlock()
		return marshalOut(kept)

	case "GetLANAddresses":
		globalApp.mu.Lock()
		addrs := globalApp.getLANAddressesLocked()
		globalApp.mu.Unlock()
		return marshalOut(addrs)

	case "GetLanShareInfo":
		return marshalOut(GetLanShareInfo())

	case "BenchmarkVsmCDNs":
		res, err := BenchmarkVsmCDNs(argStr(0))
		if err != nil {
			return "", err
		}
		return marshalOut(res)

	case "ApplyFastestCDN":
		res, err := ApplyFastestCDN(argStr(0))
		if err != nil {
			return "", err
		}
		return marshalOut(res)

	case "GetFailoverStatus":
		return marshalOut(GetFailoverStatus())

	case "RunDiagnostics":
		repJSON, err := RunDiagnostics()
		if err != nil {
			return "", err
		}
		return marshalOut(map[string]interface{}{
			"report": repJSON,
			"text":   FormatDiagnosticReportText(repJSON),
		})

	case "ExportBackup":
		globalApp.mu.Lock()
		b, err := json.MarshalIndent(globalApp.state, "", "  ")
		globalApp.mu.Unlock()
		if err != nil {
			return "", err
		}
		return marshalOut(string(b))

	case "ImportBackup":
		raw := argStr(0)
		var st PersistentState
		if err := json.Unmarshal([]byte(raw), &st); err != nil {
			return "", fmt.Errorf("некорректный файл резервной копии: %w", err)
		}
		globalApp.mu.Lock()
		if len(st.CustomPresets) == 0 {
			st.CustomPresets = getDefaultPresets()
		}
		globalApp.state = st
		globalApp.saveStateLocked()
		res := globalApp.getInitialDataLocked()
		globalApp.mu.Unlock()
		return marshalOut(res)

	case "RunSpeedTest":
		if !IsRunning() {
			return "", fmt.Errorf("сначала подключитесь к VPN для замера скорости")
		}
		globalApp.mu.Lock()
		port := globalApp.state.Settings.MixedPort
		activeID := globalApp.activeID
		globalApp.mu.Unlock()
		if port <= 0 {
			port = 2080
		}
		pURL, _ := url.Parse(fmt.Sprintf("http://127.0.0.1:%d", port))
		client := &http.Client{
			Timeout: 25 * time.Second,
			Transport: &http.Transport{
				Proxy:           http.ProxyURL(pURL),
				TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12},
			},
		}
		globalApp.emitLog("[SPEEDTEST] Загрузка тестового блока 10 МБ через VPN...")
		start := time.Now()
		resp, err := client.Get("https://speed.cloudflare.com/__down?bytes=10000000")
		if err != nil {
			return "", err
		}
		n, copyErr := io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
		if copyErr != nil && n == 0 {
			return "", copyErr
		}
		sec := time.Since(start).Seconds()
		if sec <= 0 {
			sec = 0.1
		}
		mbps := float64(n*8) / (sec * 1000000.0)
		globalApp.mu.Lock()
		for _, s := range globalApp.state.Servers {
			if s.ID == activeID {
				s.SpeedMbps = mbps
			}
		}
		globalApp.saveStateLocked()
		srvs := append([]*ServerNode{}, globalApp.state.Servers...)
		globalApp.mu.Unlock()
		globalApp.emitEvent("vpn:nodes_updated", srvs)
		globalApp.emitLog(fmt.Sprintf("[SPEEDTEST] Скорость: %.1f Мбит/с", mbps))
		return marshalOut(mbps)

	case "GetCoreVersions":
		return marshalOut(map[string]string{
			"singBox": "1.14.3 (libbox + VSM (Video Segment Masking) SDK)",
			"xray":    "встроено (libxray.so XHTTP)",
		})

	case "CheckForCoreUpdates":
		return marshalOut(map[string]interface{}{
			"hasAnyUpdate": false,
			"checkedAt":    time.Now().Format("15:04:05"),
			"cores":        []interface{}{},
		})

	case "DownloadGeoDB":
		dest := filepath.Join(globalApp.baseDir, "bin", "GeoLite2-City.mmdb")
		_ = os.MkdirAll(filepath.Dir(dest), 0755)
		client := &http.Client{
			Timeout:   120 * time.Second,
			Transport: &http.Transport{DialContext: dialIPv4WithDNSFallback},
		}
		resp, err := client.Get("https://raw.gitmirror.com/P3TERX/GeoLite.mmdb/download/GeoLite2-City.mmdb")
		if err != nil {
			return "", err
		}
		defer resp.Body.Close()
		tmp := dest + ".tmp"
		f, err := os.Create(tmp)
		if err != nil {
			return "", err
		}
		_, err = io.Copy(f, resp.Body)
		_ = f.Close()
		if err != nil {
			return "", err
		}
		_ = os.Rename(tmp, dest)
		globalApp.initGeoDB()
		return marshalOut(dest)

	case "RegisterProtocols", "EnsureEmbeddedCore", "UpdateCore":
		return marshalOut("ok")
	}

	return marshalOut(nil)
}

var _ = strconv.Itoa
