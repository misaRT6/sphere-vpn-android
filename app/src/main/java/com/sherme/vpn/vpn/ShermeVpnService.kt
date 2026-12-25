package com.sherme.vpn.vpn

import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.content.Intent
import android.content.pm.ServiceInfo
import android.net.ConnectivityManager
import android.net.IpPrefix
import android.net.LinkProperties
import android.net.Network
import android.net.NetworkCapabilities
import android.net.VpnService
import android.os.Build
import android.os.ParcelFileDescriptor
import android.util.Log
import com.sherme.vpn.MainActivity
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancel
import kotlinx.coroutines.launch
import shermecore.MobilePlatform
import shermecore.Shermecore
import java.net.InetAddress
import java.net.InetSocketAddress
import java.net.NetworkInterface
import java.util.concurrent.ConcurrentHashMap
import java.util.concurrent.atomic.AtomicBoolean

class ShermeVpnService : VpnService(), MobilePlatform {
    companion object {
        const val ACTION_START = "com.sherme.vpn.ACTION_START"
        const val ACTION_STOP = "com.sherme.vpn.ACTION_STOP"
        const val EXTRA_NODE_ID = "node_id"
        const val EXTRA_CALL_ID = "call_id"
        private const val CHANNEL_ID = "sherme_vpn_channel"
        private const val NOTIF_ID = 2026

        val pendingCallbacks = ConcurrentHashMap<Int, (Boolean, String) -> Unit>()
    }

    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.IO)
    private val tunLock = Any()
    private var tunInterface: ParcelFileDescriptor? = null
    private val stopping = AtomicBoolean(false)
    private var netCallback: ConnectivityManager.NetworkCallback? = null
    // LRU-кэш uid -> имя пакета: ограничивает число вызовов PackageManager.getNameForUid
    // при активном per-app split tunneling. Потокобезопасность — через synchronized.
    private val uidPackageCache = object : LinkedHashMap<Int, String>(16, 0.75f, true) {
        override fun removeEldestEntry(eldest: MutableMap.MutableEntry<Int, String>?): Boolean = size > 128
    }

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        when (intent?.action) {
            ACTION_STOP -> {
                val callId = intent.getIntExtra(EXTRA_CALL_ID, -1)
                stopVpnAsync(callId)
                return START_NOT_STICKY
            }
            ACTION_START -> {
                stopping.set(false)
                val nodeId = intent.getStringExtra(EXTRA_NODE_ID).orEmpty()
                val callId = intent.getIntExtra(EXTRA_CALL_ID, -1)
                startForegroundCompat("Подключение туннеля...")
                registerNetworkMonitor()

                scope.launch {
                    try {
                        val statusJson = Shermecore.startActiveNode(
                            nodeId,
                            applicationInfo.nativeLibraryDir,
                            this@ShermeVpnService
                        )
                        // Защита от гонки ACTION_START vs ACTION_STOP: если пока ядро стартовало, нажали «Отключить»
                        if (stopping.get()) {
                            runCatching { Shermecore.stopTunnel() }
                            if (callId >= 0) {
                                pendingCallbacks.remove(callId)?.invoke(false, "Подключение отменено")
                            }
                            return@launch
                        }
                        updateNotification("ONLINE — Защищённый туннель активен")
                        if (callId >= 0) {
                            pendingCallbacks.remove(callId)?.invoke(true, statusJson)
                        }
                    } catch (t: Throwable) {
                        val err = t.message ?: t.toString()
                        if (callId >= 0) {
                            pendingCallbacks.remove(callId)?.invoke(false, err)
                        }
                        stopVpnAsync(-1)
                    }
                }
            }
            else -> {
                // Защита от рестарта с null-intent: не оставляем сервис без foreground
                stopSelf()
            }
        }
        return START_NOT_STICKY
    }

    override fun onRevoke() {
        stopVpnAsync(-1)
        super.onRevoke()
    }

    override fun onDestroy() {
        stopping.set(true)
        unregisterNetworkMonitor()
        runCatching { Shermecore.stopTunnel() }
        synchronized(tunLock) {
            runCatching { tunInterface?.close() }
            tunInterface = null
        }
        scope.cancel()
        super.onDestroy()
    }

    private fun registerNetworkMonitor() {
        unregisterNetworkMonitor()
        val cm = getSystemService(ConnectivityManager::class.java) ?: return
        // Сразу передаём текущий активный интерфейс Android в Go ДО старта sing-box
        runCatching {
            val active = cm.activeNetwork
            if (active != null) {
                notifyInterfaceFromNetwork(cm, active, cm.getLinkProperties(active))
            }
        }
        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.N) return
        val cb = object : ConnectivityManager.NetworkCallback() {
            override fun onLinkPropertiesChanged(network: Network, linkProperties: LinkProperties) {
                notifyInterfaceFromNetwork(cm, network, linkProperties)
            }
            override fun onAvailable(network: Network) {
                runCatching {
                    notifyInterfaceFromNetwork(cm, network, cm.getLinkProperties(network))
                }
            }
        }
        runCatching {
            cm.registerDefaultNetworkCallback(cb)
            netCallback = cb
        }
    }

    private fun notifyInterfaceFromNetwork(cm: ConnectivityManager, network: Network, lp: LinkProperties?) {
        if (lp == null) return
        val name = lp.interfaceName ?: return
        if (name.startsWith("tun")) return
        val idx = runCatching { NetworkInterface.getByName(name)?.index ?: 0 }.getOrDefault(0)
        val mtu = if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.Q && lp.mtu > 0) lp.mtu else 1500
        val caps = runCatching { cm.getNetworkCapabilities(network) }.getOrNull()
        val ifaceType = when {
            caps?.hasTransport(NetworkCapabilities.TRANSPORT_WIFI) == true -> 0      // InterfaceTypeWIFI
            caps?.hasTransport(NetworkCapabilities.TRANSPORT_CELLULAR) == true -> 1  // InterfaceTypeCellular
            caps?.hasTransport(NetworkCapabilities.TRANSPORT_ETHERNET) == true -> 2  // InterfaceTypeEthernet
            else -> 3                                                                // InterfaceTypeOther
        }
        val addrs = lp.linkAddresses.mapNotNull { la ->
            val host = la.address?.hostAddress?.substringBefore('%')
            if (!host.isNullOrBlank()) "$host/${la.prefixLength}" else null
        }.joinToString(",")
        val dns = lp.dnsServers.mapNotNull { it.hostAddress?.substringBefore('%') }.joinToString(",")
        runCatching {
            Shermecore.updateAndroidNetworkInterface(name, idx, mtu, ifaceType, addrs, dns)
        }
    }

    private fun unregisterNetworkMonitor() {
        val cb = netCallback ?: return
        netCallback = null
        runCatching {
            val cm = getSystemService(ConnectivityManager::class.java)
            cm?.unregisterNetworkCallback(cb)
        }
    }

    private fun stopVpnAsync(callId: Int) {
        if (!stopping.compareAndSet(false, true) && callId < 0) return
        unregisterNetworkMonitor()
        scope.launch {
            runCatching { Shermecore.stopTunnel() }
            synchronized(tunLock) {
                runCatching { tunInterface?.close() }
                tunInterface = null
            }
            val st = runCatching { Shermecore.callAPI("GetStatus", "[]") }.getOrDefault("{}")
            if (callId >= 0) {
                pendingCallbacks.remove(callId)?.invoke(true, st)
            }
            runCatching {
                if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.N) {
                    stopForeground(STOP_FOREGROUND_REMOVE)
                } else {
                    @Suppress("DEPRECATION")
                    stopForeground(true)
                }
                stopSelf()
            }
        }
    }

    override fun openTun(mtu: Int, ipv4Addr: String, dnsServer: String, excludeCIDRs: String): Int {
        val builder = Builder()
            .setSession("Sherme VPN")
            .setMtu(if (mtu > 0) mtu else 1500)
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.Q) {
            builder.setMetered(false)
        }

        val parts = ipv4Addr.split("/")
        val ip = parts.getOrNull(0)?.ifBlank { "172.19.0.1" } ?: "172.19.0.1"
        val prefix = parts.getOrNull(1)?.toIntOrNull() ?: 30
        builder.addAddress(ip, prefix)
        // Захватываем IPv6 в TUN, чтобы исключить утечку IPv6 мимо VPN на 4G/5G сетях
        runCatching {
            builder.addAddress("fdfe:dcba:9876::1", 126)
            builder.addRoute("::", 0)
        }
        builder.addDnsServer(dnsServer.ifBlank { "172.19.0.2" })

        builder.addRoute("0.0.0.0", 0)
        // Применяем excludeCIDRs на Android 13+ (API 33+)
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU && excludeCIDRs.isNotBlank()) {
            for (cidr in excludeCIDRs.split(",")) {
                val clean = cidr.trim()
                if (clean.isEmpty()) continue
                val cp = clean.split("/")
                val host = cp.getOrNull(0)?.trim().orEmpty()
                val pfx = cp.getOrNull(1)?.trim()?.toIntOrNull() ?: 32
                if (host.isNotEmpty()) {
                    runCatching {
                        builder.excludeRoute(IpPrefix(InetAddress.getByName(host), pfx))
                    }
                }
            }
        }
        runCatching { builder.addDisallowedApplication(packageName) }

        val pfd = builder.establish()
            ?: throw IllegalStateException("Android VpnService.establish() вернул null")
        synchronized(tunLock) {
            runCatching { tunInterface?.close() }
            tunInterface = pfd
        }
        return pfd.fd
    }

    override fun protectFd(fd: Int) {
        protect(fd)
    }

    // Единый вызов платформы для Go-ядра: возвращает "uid:packageName",
    // либо "uid" без имени пакета, либо пустую строку (Android < Q или ошибка).
    override fun findConnectionOwner(
        ipProtocol: Int,
        sourceAddress: String?,
        sourcePort: Int,
        destAddress: String?,
        destPort: Int
    ): String {
        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.Q) return ""
        if (sourceAddress.isNullOrBlank() || destAddress.isNullOrBlank()) return ""
        val uid = runCatching {
            val cm = getSystemService(ConnectivityManager::class.java) ?: return ""
            val local = InetSocketAddress(InetAddress.getByName(sourceAddress), sourcePort)
            val remote = InetSocketAddress(InetAddress.getByName(destAddress), destPort)
            cm.getConnectionOwnerUid(ipProtocol, local, remote)
        }.getOrDefault(-1)
        if (uid <= 0) return ""
        val pkg = synchronized(uidPackageCache) {
            uidPackageCache[uid] ?: run {
                val name = runCatching { packageManager.getNameForUid(uid) }.getOrNull()?.trim().orEmpty()
                uidPackageCache[uid] = name
                name
            }
        }
        return if (pkg.isNotBlank()) "$uid:$pkg" else uid.toString()
    }

    override fun findConnectionOwnerUid(
        ipProtocol: Int,
        sourceAddress: String?,
        sourcePort: Int,
        destinationAddress: String?,
        destinationPort: Int
    ): Int {
        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.Q) return -1
        if (sourceAddress.isNullOrBlank() || destinationAddress.isNullOrBlank()) return -1
        return runCatching {
            val cm = getSystemService(ConnectivityManager::class.java) ?: return -1
            val local = InetSocketAddress(InetAddress.getByName(sourceAddress), sourcePort)
            val remote = InetSocketAddress(InetAddress.getByName(destinationAddress), destinationPort)
            cm.getConnectionOwnerUid(ipProtocol, local, remote)
        }.getOrDefault(-1)
    }

    override fun packageNamesByUid(uid: Int): String {
        if (uid <= 0) return ""
        return runCatching {
            packageManager.getPackagesForUid(uid)?.joinToString(",") ?: ""
        }.getOrDefault("")
    }

    override fun onLog(line: String?) {
        if (!line.isNullOrBlank()) {
            Log.i("ShermeCore", line)
        }
    }

    override fun onServiceStop() {
        stopVpnAsync(-1)
    }

    private fun ensureChannel() {
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
            val nm = getSystemService(NotificationManager::class.java)
            if (nm.getNotificationChannel(CHANNEL_ID) == null) {
                nm.createNotificationChannel(
                    NotificationChannel(CHANNEL_ID, "Sherme VPN", NotificationManager.IMPORTANCE_LOW)
                )
            }
        }
    }

    private fun buildNotification(text: String): Notification {
        ensureChannel()
        val openIntent = PendingIntent.getActivity(
            this,
            0,
            Intent(this, MainActivity::class.java),
            PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT
        )
        val stopIntent = PendingIntent.getService(
            this,
            1,
            Intent(this, ShermeVpnService::class.java).apply { action = ACTION_STOP },
            PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT
        )

        val builder = if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
            Notification.Builder(this, CHANNEL_ID)
        } else {
            @Suppress("DEPRECATION")
            Notification.Builder(this)
        }

        return builder
            .setContentTitle("Sherme VPN")
            .setContentText(text)
            .setSmallIcon(com.sherme.vpn.R.drawable.ic_stat_vpn)
            .setOngoing(true)
            .setContentIntent(openIntent)
            .addAction(Notification.Action.Builder(null, "Отключить", stopIntent).build())
            .build()
    }

    private fun startForegroundCompat(text: String) {
        val notif = buildNotification(text)
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.UPSIDE_DOWN_CAKE) {
            startForeground(NOTIF_ID, notif, ServiceInfo.FOREGROUND_SERVICE_TYPE_SPECIAL_USE)
        } else {
            startForeground(NOTIF_ID, notif)
        }
    }

    private fun updateNotification(text: String) {
        val nm = getSystemService(NotificationManager::class.java)
        nm?.notify(NOTIF_ID, buildNotification(text))
    }
}
