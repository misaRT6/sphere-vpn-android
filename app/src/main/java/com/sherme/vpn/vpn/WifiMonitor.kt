package com.sherme.vpn.vpn

import android.annotation.SuppressLint
import android.content.Context
import android.net.ConnectivityManager
import android.net.Network
import android.net.NetworkCapabilities
import android.net.wifi.WifiInfo
import android.net.wifi.WifiManager
import android.os.Build
import android.util.Log
import shermecore.Shermecore
import org.json.JSONArray
import org.json.JSONObject

/**
 * WifiMonitor — авто-подключение VPN на доверенных Wi-Fi SSID.
 *
 * Права на Android 10+ (документируется для ревью):
 * - Чтение SSID формально требует ACCESS_FINE_LOCATION (и включённой геолокации),
 *   иначе SSID возвращает "<unknown ssid>" (transportInfo на API 31+ или
 *   WifiManager.getConnectionInfo() на старых API).
 * - Мы НЕ запрашиваем Location жёстко: если SSID недоступен, монитор просто
 *   бездействует (graceful degradation), а пользователь может включить
 *   авто-подключение «на любой сети» через существующую настройку AutoConnect.
 * - Список доверенных SSID хранится в Go-ядре (state.json), UI редактирует его
 *   через CallAPI("SaveSettings").
 */
object WifiMonitor {

    private const val TAG = "ShermeWifi"
    private const val UNKNOWN_SSID = "<unknown ssid>"

    /**
     * Возвращает текущий SSID или null, если он недоступен (нет Wi-Fi,
     * нет разрешения Location, геолокация выключена).
     *
     * API-safe: на API 31+ SSID берётся из NetworkCapabilities.transportInfo
     * (WifiInfo без deprecated WifiManager.getConnectionInfo); на старых API —
     * прежний путь через WifiManager с @Suppress("DEPRECATION").
     */
    @SuppressLint("MissingPermission")
    @JvmStatic
    fun currentSsid(context: Context): String? {
        return runCatching {
            val cm = context.getSystemService(ConnectivityManager::class.java) ?: return null
            val network: Network = cm.activeNetwork ?: return null
            val caps = cm.getNetworkCapabilities(network) ?: return null
            if (!caps.hasTransport(NetworkCapabilities.TRANSPORT_WIFI)) return null

            val info: WifiInfo? = if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.S) {
                // API 31+: transportInfo — рекомендуемый источник WifiInfo.
                caps.transportInfo as? WifiInfo
            } else {
                val wifi = context.applicationContext.getSystemService(WifiManager::class.java)
                @Suppress("DEPRECATION")
                wifi?.connectionInfo
            }
            val raw = info?.ssid ?: return null
            val ssid = raw.removeSurrounding("\"")
            if (ssid.isBlank() || ssid == UNKNOWN_SSID) null else ssid
        }.getOrNull()
    }

    /**
     * Читает настройки авто-подключения из Go-ядра:
     * { trustedWifiSSIDs: [..], autoConnectUntrustedWifi: bool, autoConnect: bool }.
     */
    @JvmStatic
    fun readWifiSettings(): JSONObject? {
        return runCatching {
            val raw = Shermecore.callAPI("GetInitialData", "[]")
            val data = JSONObject(raw)
            val settings = data.optJSONObject("settings") ?: return null
            JSONObject().apply {
                put("trustedWifiSSIDs", settings.optJSONArray("trustedWifiSSIDs") ?: JSONArray())
                put("autoConnectUntrustedWifi", settings.optBoolean("autoConnectUntrustedWifi", false))
                put("autoConnect", settings.optBoolean("autoConnect", false))
            }
        }.getOrNull()
    }

    /**
     * Решение: нужно ли подключать VPN в текущей сети.
     * - SSID в списке доверенных -> подключать.
     * - SSID неизвестен (нет Location) и включён autoConnectUntrustedWifi -> подключать.
     * - Иначе -> не подключать.
     */
    @JvmStatic
    fun shouldAutoConnect(context: Context, settings: JSONObject): Boolean {
        val ssid = currentSsid(context)
        val trusted = settings.optJSONArray("trustedWifiSSIDs") ?: JSONArray()
        for (i in 0 until trusted.length()) {
            if (trusted.optString(i) == ssid) return true
        }
        // SSID недоступен (Location-ограничение): решение принимает пользователь
        // явной настройкой autoConnectUntrustedWifi.
        if (ssid == null && settings.optBoolean("autoConnectUntrustedWifi", false)) return true
        return false
    }

    /**
     * Вызывается из MainActivity при старте и при смене сети:
     * если сеть доверенная и VPN ещё не подключён — инициируем подключение
     * через существующий JS-мост (тот же путь, что кнопка ⚡ Авто).
     */
    @JvmStatic
    fun maybeAutoConnect(context: Context, connectAction: (String) -> Unit) {
        val settings = readWifiSettings() ?: return
        if (!shouldAutoConnect(context, settings)) return
        Log.i(TAG, "Доверенная Wi-Fi сеть — авто-подключение VPN")
        connectAction("auto_best")
    }
}
