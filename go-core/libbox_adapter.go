package shermecore

import (
	"container/list"
	"fmt"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"sync"

	"github.com/sagernet/sing-box/experimental/libbox"
)

// MobilePlatform — минимальный интерфейс, который реализует Kotlin VpnService на Android.
type MobilePlatform interface {
	OpenTun(mtu int32, ipv4Addr string, dnsServer string, excludeCIDRs string) (int32, error)
	ProtectFd(fd int32) error
	FindConnectionOwnerUid(ipProtocol int32, sourceAddress string, sourcePort int32, destinationAddress string, destinationPort int32) (int32, error)
	// FindConnectionOwner — единый вызов платформы: возвращает "uid:packageName"
	// (имя пакета может отсутствовать) или пустую строку, если владелец не найден.
	FindConnectionOwner(ipProtocol int32, sourceAddr string, sourcePort int32, destAddr string, destPort int32) string
	PackageNamesByUid(uid int32) string
	OnLog(line string)
	OnServiceStop()
}

type androidIfaceInfo struct {
	Name      string
	Index     int32
	MTU       int32
	Type      int32
	Addresses []string
	DNS       []string
}

type libboxBridge struct {
	mobile   MobilePlatform
	mu       sync.Mutex
	listener libbox.InterfaceUpdateListener
	// ownerCache — LRU 5-tuple -> владелец соединения; pkgCache — LRU uid -> имена пакетов.
	// Оба ограничивают число дорогих вызовов Android API (getConnectionOwnerUid / getNameForUid).
	ownerCache *lruCache
	pkgCache   *lruCache
}

func newLibboxBridge(mobile MobilePlatform) *libboxBridge {
	return &libboxBridge{
		mobile:     mobile,
		ownerCache: newLRUCache(connectionOwnerCacheSize),
		pkgCache:   newLRUCache(connectionOwnerCacheSize),
	}
}

var (
	activeBridgeMu   sync.RWMutex
	activeBridge     *libboxBridge
	cachedAndroidIfc *androidIfaceInfo
)

// UpdateAndroidNetworkInterface вызывается из Android ConnectivityManager при старте VPN и при смене сети Wi-Fi <-> 4G/5G.
// На Android 11+ (API 30+) Go net.Interfaces() заблокирован SELinux, поэтому передаём реальный интерфейс из Android API.
func UpdateAndroidNetworkInterface(ifaceName string, ifaceIndex int32, mtu int32, ifaceType int32, addrsCsv string, dnsCsv string) {
	ifaceName = strings.TrimSpace(ifaceName)
	if ifaceName == "" || strings.HasPrefix(ifaceName, "tun") {
		return
	}
	if mtu <= 0 {
		mtu = 1500
	}
	if ifaceIndex <= 1 {
		// Индекс 1 на Linux/Android — это loopback (lo); если Java не смогла получить индекс, пробуем Go или ставим безопасный индекс > 1
		if iface, err := net.InterfaceByName(ifaceName); err == nil && iface.Index > 1 {
			ifaceIndex = int32(iface.Index)
		} else {
			ifaceIndex = 2
		}
	}

	var validAddrs []string
	for _, raw := range strings.Split(addrsCsv, ",") {
		a := strings.TrimSpace(raw)
		if a == "" {
			continue
		}
		// Убираем zone (%wlan0) если есть, чтобы netip.MustParsePrefix в libbox никогда не паниковал
		if idx := strings.Index(a, "%"); idx >= 0 {
			if slash := strings.Index(a[idx:], "/"); slash >= 0 {
				a = a[:idx] + a[idx+slash:]
			} else {
				a = a[:idx]
			}
		}
		if p, err := netip.ParsePrefix(a); err == nil {
			validAddrs = append(validAddrs, p.String())
		}
	}

	var validDNS []string
	for _, raw := range strings.Split(dnsCsv, ",") {
		d := strings.TrimSpace(raw)
		if d == "" {
			continue
		}
		if addr, err := netip.ParseAddr(d); err == nil {
			validDNS = append(validDNS, addr.Unmap().String())
		}
	}

	info := &androidIfaceInfo{
		Name:      ifaceName,
		Index:     ifaceIndex,
		MTU:       mtu,
		Type:      ifaceType,
		Addresses: validAddrs,
		DNS:       validDNS,
	}

	activeBridgeMu.Lock()
	cachedAndroidIfc = info
	b := activeBridge
	activeBridgeMu.Unlock()

	if b != nil {
		b.mu.Lock()
		l := b.listener
		b.mu.Unlock()
		if l != nil {
			l.UpdateDefaultInterface(info.Name, info.Index, false, false)
		}
	}
}

// NotifyDefaultInterface сохранён для обратной совместимости.
func NotifyDefaultInterface(ifaceName string, ifaceIndex int32) {
	UpdateAndroidNetworkInterface(ifaceName, ifaceIndex, 1500, libbox.InterfaceTypeOther, "", "")
}

var (
	_ libbox.PlatformInterface    = (*libboxBridge)(nil)
	_ libbox.CommandServerHandler = (*libboxBridge)(nil)
)

func (b *libboxBridge) LocalDNSTransport() libbox.LocalDNSTransport {
	return nil
}

func (b *libboxBridge) UsePlatformAutoDetectInterfaceControl() bool {
	return true
}

func (b *libboxBridge) AutoDetectInterfaceControl(fd int32) error {
	if b.mobile != nil {
		return b.mobile.ProtectFd(fd)
	}
	return nil
}

func (b *libboxBridge) OpenTun(options libbox.TunOptions) (int32, error) {
	if b.mobile == nil {
		return -1, fmt.Errorf("mobile platform not attached")
	}

	mtu := options.GetMTU()
	if mtu <= 0 {
		mtu = 1500
	}

	ipv4Addr := "172.19.0.1/30"
	if it := options.GetInet4Address(); it != nil && it.HasNext() {
		if p := it.Next(); p != nil {
			ipv4Addr = p.String()
		}
	}

	dnsServer := "172.19.0.2"
	if dnsIt, err := options.GetDNSServerAddress(); err == nil && dnsIt != nil && dnsIt.HasNext() {
		if d := dnsIt.Next(); d != "" {
			dnsServer = d
		}
	}

	var excludes []string
	if exIt := options.GetInet4RouteExcludeAddress(); exIt != nil {
		for exIt.HasNext() {
			if p := exIt.Next(); p != nil {
				excludes = append(excludes, p.String())
			}
		}
	}

	return b.mobile.OpenTun(mtu, ipv4Addr, dnsServer, strings.Join(excludes, ","))
}

func (b *libboxBridge) UseProcFS() bool {
	return false
}

// connectionOwnerInfo — результат поиска владельца соединения.
type connectionOwnerInfo struct {
	UID      int32
	Packages []string
}

const connectionOwnerCacheSize = 256

// ownerKey строит ключ LRU-кэша из 5-tuple соединения.
func ownerKey(ipProtocol int32, sourceAddress string, sourcePort int32, destinationAddress string, destinationPort int32) string {
	return strconv.FormatInt(int64(ipProtocol), 10) + "|" + sourceAddress + "|" +
		strconv.FormatInt(int64(sourcePort), 10) + "|" + destinationAddress + "|" +
		strconv.FormatInt(int64(destinationPort), 10)
}

// parseOwnerString разбирает ответ платформы "uid:packageName". Имя пакета
// может быть пустым ("uid") или содержать двоеточия (shared uid "pkgA:pkgB"),
// поэтому разделитель — первое двоеточие.
func parseOwnerString(s string) (connectionOwnerInfo, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return connectionOwnerInfo{}, false
	}
	uidPart := s
	pkgPart := ""
	if idx := strings.Index(s, ":"); idx >= 0 {
		uidPart, pkgPart = s[:idx], s[idx+1:]
	}
	uid64, err := strconv.ParseInt(strings.TrimSpace(uidPart), 10, 32)
	if err != nil || uid64 <= 0 {
		return connectionOwnerInfo{}, false
	}
	var pkgs []string
	for _, p := range strings.Split(pkgPart, ",") {
		if p = strings.TrimSpace(p); p != "" {
			pkgs = append(pkgs, p)
		}
	}
	return connectionOwnerInfo{UID: int32(uid64), Packages: pkgs}, true
}

func (b *libboxBridge) FindConnectionOwner(ipProtocol int32, sourceAddress string, sourcePort int32, destinationAddress string, destinationPort int32) (*libbox.ConnectionOwner, error) {
	if b.mobile == nil {
		return &libbox.ConnectionOwner{}, nil
	}
	key := ownerKey(ipProtocol, sourceAddress, sourcePort, destinationAddress, destinationPort)
	if cached, ok := b.ownerCache.Get(key); ok {
		if info, ok := cached.(connectionOwnerInfo); ok {
			return buildConnectionOwner(info), nil
		}
	}
	info := b.lookupConnectionOwner(ipProtocol, sourceAddress, sourcePort, destinationAddress, destinationPort)
	b.ownerCache.Put(key, info)
	return buildConnectionOwner(info), nil
}

// lookupConnectionOwner предпочитает единый вызов платформы FindConnectionOwner
// ("uid:packageName") и падает обратно на раздельные FindConnectionOwnerUid +
// PackageNamesByUid для старых биндингов.
func (b *libboxBridge) lookupConnectionOwner(ipProtocol int32, sourceAddress string, sourcePort int32, destinationAddress string, destinationPort int32) connectionOwnerInfo {
	if ownerStr := strings.TrimSpace(b.mobile.FindConnectionOwner(ipProtocol, sourceAddress, sourcePort, destinationAddress, destinationPort)); ownerStr != "" {
		if info, ok := parseOwnerString(ownerStr); ok {
			return info
		}
	}
	uid, err := b.mobile.FindConnectionOwnerUid(ipProtocol, sourceAddress, sourcePort, destinationAddress, destinationPort)
	if err != nil || uid <= 0 {
		return connectionOwnerInfo{}
	}
	return connectionOwnerInfo{UID: uid, Packages: b.packageNamesByUid(uid)}
}

// packageNamesByUid возвращает имена пакетов uid через LRU-кэш поверх платформы.
func (b *libboxBridge) packageNamesByUid(uid int32) []string {
	if uid <= 0 {
		return nil
	}
	if cached, ok := b.pkgCache.Get(strconv.FormatInt(int64(uid), 10)); ok {
		if pkgs, ok := cached.([]string); ok {
			return pkgs
		}
	}
	var pkgs []string
	for _, p := range strings.Split(strings.TrimSpace(b.mobile.PackageNamesByUid(uid)), ",") {
		if p = strings.TrimSpace(p); p != "" {
			pkgs = append(pkgs, p)
		}
	}
	b.pkgCache.Put(strconv.FormatInt(int64(uid), 10), pkgs)
	return pkgs
}

func buildConnectionOwner(info connectionOwnerInfo) *libbox.ConnectionOwner {
	owner := &libbox.ConnectionOwner{UserId: info.UID}
	if len(info.Packages) > 0 {
		owner.ProcessPath = info.Packages[0]
		owner.SetAndroidPackageNames(&simpleStrIter{items: info.Packages})
	}
	return owner
}

// lruCache — потокобезопасный LRU-кэш фиксированного размера (чистая Go-логика,
// без Android-зависимостей — покрывается unit-тестами).
type lruCache struct {
	mu    sync.Mutex
	cap   int
	items map[string]*list.Element
	order *list.List // front = MRU
}

func newLRUCache(capacity int) *lruCache {
	if capacity <= 0 {
		capacity = 1
	}
	return &lruCache{
		cap:   capacity,
		items: make(map[string]*list.Element, capacity),
		order: list.New(),
	}
}

func (c *lruCache) Get(key string) (interface{}, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if el, ok := c.items[key]; ok {
		c.order.MoveToFront(el)
		return el.Value.(*cacheEntry).value, true
	}
	return nil, false
}

func (c *lruCache) Put(key string, value interface{}) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if el, ok := c.items[key]; ok {
		el.Value.(*cacheEntry).value = value
		c.order.MoveToFront(el)
		return
	}
	if len(c.items) >= c.cap {
		if oldest := c.order.Back(); oldest != nil {
			c.order.Remove(oldest)
			delete(c.items, oldest.Value.(*cacheEntry).key)
		}
	}
	el := c.order.PushFront(&cacheEntry{key: key, value: value})
	c.items[key] = el
}

// cacheEntry — пара ключ/значение в списке LRU-порядка; ключ нужен при
// вытеснении старейшего элемента, значение отдаётся через Get.
type cacheEntry struct {
	key   string
	value interface{}
}

func (b *libboxBridge) StartDefaultInterfaceMonitor(listener libbox.InterfaceUpdateListener) error {
	b.mu.Lock()
	b.listener = listener
	b.mu.Unlock()

	activeBridgeMu.Lock()
	activeBridge = b
	cached := cachedAndroidIfc
	activeBridgeMu.Unlock()

	if listener != nil {
		if cached != nil && cached.Name != "" {
			listener.UpdateDefaultInterface(cached.Name, cached.Index, false, false)
			return nil
		}
		ifaces, err := net.Interfaces()
		if err == nil {
			for _, iface := range ifaces {
				if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 || strings.HasPrefix(iface.Name, "tun") {
					continue
				}
				listener.UpdateDefaultInterface(iface.Name, int32(iface.Index), false, false)
				return nil
			}
		}
	}
	return nil
}

func (b *libboxBridge) CloseDefaultInterfaceMonitor(listener libbox.InterfaceUpdateListener) error {
	b.mu.Lock()
	b.listener = nil
	b.mu.Unlock()
	activeBridgeMu.Lock()
	if activeBridge == b {
		activeBridge = nil
	}
	activeBridgeMu.Unlock()
	return nil
}

type simpleIfaceIter struct {
	items []*libbox.NetworkInterface
	idx   int
}

func (it *simpleIfaceIter) HasNext() bool { return it.idx < len(it.items) }
func (it *simpleIfaceIter) Next() *libbox.NetworkInterface {
	v := it.items[it.idx]
	it.idx++
	return v
}

type simpleStrIter struct {
	items []string
	idx   int
}

func (it *simpleStrIter) Len() int32    { return int32(len(it.items)) }
func (it *simpleStrIter) HasNext() bool { return it.idx < len(it.items) }
func (it *simpleStrIter) Next() string {
	v := it.items[it.idx]
	it.idx++
	return v
}

func (b *libboxBridge) GetInterfaces() (libbox.NetworkInterfaceIterator, error) {
	var out []*libbox.NetworkInterface
	seen := make(map[string]bool)

	activeBridgeMu.RLock()
	cached := cachedAndroidIfc
	activeBridgeMu.RUnlock()

	if cached != nil && cached.Name != "" {
		seen[cached.Name] = true
		out = append(out, &libbox.NetworkInterface{
			Index:     cached.Index,
			MTU:       cached.MTU,
			Name:      cached.Name,
			Addresses: &simpleStrIter{items: cached.Addresses},
			Flags:     int32(net.FlagUp | net.FlagRunning | net.FlagMulticast),
			Type:      cached.Type,
			DNSServer: &simpleStrIter{items: cached.DNS},
			Gateway:   &simpleStrIter{},
		})
	}

	ifaces, err := net.Interfaces()
	if err == nil {
		for _, iface := range ifaces {
			if seen[iface.Name] {
				continue
			}
			var addrs []string
			if ifAddrs, aErr := iface.Addrs(); aErr == nil {
				for _, a := range ifAddrs {
					s := a.String()
					if p, pErr := netip.ParsePrefix(s); pErr == nil {
						addrs = append(addrs, p.String())
					}
				}
			}
			iType := libbox.InterfaceTypeOther
			lower := strings.ToLower(iface.Name)
			if strings.HasPrefix(lower, "wlan") || strings.HasPrefix(lower, "wi") {
				iType = libbox.InterfaceTypeWIFI
			} else if strings.HasPrefix(lower, "rmnet") || strings.HasPrefix(lower, "ccmni") {
				iType = libbox.InterfaceTypeCellular
			} else if strings.HasPrefix(lower, "eth") {
				iType = libbox.InterfaceTypeEthernet
			}
			out = append(out, &libbox.NetworkInterface{
				Index:     int32(iface.Index),
				MTU:       int32(iface.MTU),
				Name:      iface.Name,
				Addresses: &simpleStrIter{items: addrs},
				Flags:     int32(iface.Flags),
				Type:      iType,
				DNSServer: &simpleStrIter{},
				Gateway:   &simpleStrIter{},
			})
		}
	}
	return &simpleIfaceIter{items: out}, nil
}

func (b *libboxBridge) UnderNetworkExtension() bool                                { return false }
func (b *libboxBridge) UnderAppStore() bool                                        { return false }
func (b *libboxBridge) IncludeAllNetworks() bool                                   { return false }
func (b *libboxBridge) ReadWIFIState() *libbox.WIFIState                           { return nil }
func (b *libboxBridge) ClearDNSCache()                                             {}
func (b *libboxBridge) SendNotification(_ *libbox.Notification) error              { return nil }
func (b *libboxBridge) CancelNotification(_ string, _ int32) error                 { return nil }
func (b *libboxBridge) StartNeighborMonitor(_ libbox.NeighborUpdateListener) error { return nil }
func (b *libboxBridge) CloseNeighborMonitor(_ libbox.NeighborUpdateListener) error { return nil }
func (b *libboxBridge) RegisterMyInterface(_ string)                               {}
func (b *libboxBridge) UsePlatformShell() bool                                     { return false }
func (b *libboxBridge) CheckPlatformShell() error                                  { return fmt.Errorf("unsupported") }
func (b *libboxBridge) OpenShellSession(_ *libbox.PlatformUser, _ string, _ libbox.StringIterator, _ string, _ int32, _ int32) (libbox.ShellSession, error) {
	return nil, fmt.Errorf("unsupported")
}
func (b *libboxBridge) LookupUser(_ string) (*libbox.PlatformUser, error) {
	return nil, fmt.Errorf("unsupported")
}
func (b *libboxBridge) LookupSFTPServer() (string, error)     { return "", fmt.Errorf("unsupported") }
func (b *libboxBridge) ReadSystemSSHHostKey() (string, error) { return "", fmt.Errorf("unsupported") }
func (b *libboxBridge) TailscaleHostname() string             { return "" }
func (b *libboxBridge) UsePlatformBridge() bool               { return false }
func (b *libboxBridge) CreateBridge(_ *libbox.BridgeOptions) (libbox.BridgeSession, error) {
	return nil, fmt.Errorf("unsupported")
}

func (b *libboxBridge) ServiceStop() error {
	if b.mobile != nil {
		b.mobile.OnServiceStop()
	}
	return nil
}

func (b *libboxBridge) ServiceReload() error { return nil }
func (b *libboxBridge) GetSystemProxyStatus() (*libbox.SystemProxyStatus, error) {
	return &libbox.SystemProxyStatus{}, nil
}
func (b *libboxBridge) SetSystemProxyEnabled(_ bool) error { return nil }
func (b *libboxBridge) TriggerNativeCrash() error          { return nil }
func (b *libboxBridge) WriteDebugMessage(message string) {
	if message != "" {
		globalApp.emitLog("[CORE] " + message)
		if b.mobile != nil {
			b.mobile.OnLog(message)
		}
	}
}
func (b *libboxBridge) ConnectSSHAgent() (int32, error) { return -1, fmt.Errorf("unsupported") }
