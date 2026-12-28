package com.sherme.vpn

import android.Manifest
import android.annotation.SuppressLint
import android.content.ClipData
import android.content.ClipboardManager
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.graphics.Color
import android.net.Uri
import android.net.VpnService
import android.os.Build
import android.os.Bundle
import android.provider.Settings
import android.view.ViewGroup
import android.webkit.JavascriptInterface
import android.webkit.WebChromeClient
import android.webkit.WebResourceRequest
import android.webkit.WebResourceResponse
import android.webkit.WebSettings
import android.webkit.WebView
import android.webkit.WebViewClient
import androidx.activity.ComponentActivity
import androidx.activity.OnBackPressedCallback
import androidx.activity.result.contract.ActivityResultContracts
import androidx.core.content.ContextCompat
import androidx.core.view.WindowCompat
import androidx.webkit.WebViewAssetLoader
import com.sherme.vpn.vpn.ShermeVpnService
import com.sherme.vpn.vpn.WifiMonitor
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancel
import kotlinx.coroutines.launch
import org.json.JSONArray
import org.json.JSONObject
import shermecore.EventBridge
import shermecore.Shermecore
import java.io.File

class MainActivity : ComponentActivity(), EventBridge {
    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.IO)
    private val coreReady = CompletableDeferred<Unit>()
    private lateinit var webView: WebView
    private lateinit var updateChecker: UpdateChecker
    private var pendingVpnCallId: Int = -1
    private var pendingVpnNodeId: String = ""

    private val vpnConsentLauncher = registerForActivityResult(
        ActivityResultContracts.StartActivityForResult()
    ) { res ->
        val cId = pendingVpnCallId
        val nId = pendingVpnNodeId
        pendingVpnCallId = -1
        pendingVpnNodeId = ""
        if (res.resultCode == RESULT_OK) {
            launchVpnService(cId, nId)
        } else if (cId >= 0) {
            resolveJs(cId, false, "Разрешение на создание VPN отклонено")
        }
    }

    private val notifPermLauncher = registerForActivityResult(
        ActivityResultContracts.RequestPermission()
    ) { }

    /**
     * Цвет системных баров (терминальный фон #09090B) без deprecated
     * Window.setStatusBarColor/setNavigationBarColor (deprecated в API 35):
     * на API 35+ фон задаётся через edge-to-edge (WindowCompat) — бары
     * наследуют фон окна; ниже — прежний явный цвет через совместимый сеттер.
     */
    private fun applySystemBarColors() {
        val bg = android.graphics.Color.parseColor("#09090B")
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.VANILLA_ICE_CREAM) {
            // Edge-to-edge включён (WindowCompat.setDecorFitsSystemWindows выше):
            // системные бары рисуются поверх фона окна — deprecated-сеттеры не нужны.
            return
        }
        @Suppress("DEPRECATION")
        window.statusBarColor = bg
        @Suppress("DEPRECATION")
        window.navigationBarColor = bg
    }

    @SuppressLint("SetJavaScriptEnabled")
    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        WindowCompat.setDecorFitsSystemWindows(window, true)
        applySystemBarColors()

        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU &&
            ContextCompat.checkSelfPermission(this, Manifest.permission.POST_NOTIFICATIONS) != PackageManager.PERMISSION_GRANTED
        ) {
            notifPermLauncher.launch(Manifest.permission.POST_NOTIFICATIONS)
        }

        updateChecker = UpdateChecker(this) { ev, payload -> onEvent(ev, payload) }

        // Авто-подключение на доверенных Wi-Fi SSID (после готовности Go-ядра).
        scope.launch {
            coreReady.await()
            runCatching {
                WifiMonitor.maybeAutoConnect(this@MainActivity) { nodeId ->
                    // Тот же путь, что кнопка ⚡ Авто: через VpnService с системным диалогом.
                    runOnUiThread {
                        val prep = VpnService.prepare(this@MainActivity)
                        if (prep == null) {
                            launchVpnService(-1, nodeId)
                        }
                        // Если нужно согласие — не подключаем автоматически в фоне:
                        // системный диалог требует видимой активности.
                    }
                }
            }
        }

        // Распаковка встроенной офлайн-базы GeoLite2-City.mmdb при первом запуске и инициализация Go-ядра
        scope.launch {
            extractBundledMmdbIfNeeded()
            runCatching {
                Shermecore.initMobileApp(
                    filesDir.absolutePath,
                    applicationInfo.nativeLibraryDir,
                    this@MainActivity
                )
            }
            coreReady.complete(Unit)
            handleDeepLinkIntent(intent)
            kotlinx.coroutines.delay(4500)
            runCatching { updateChecker.checkAllUpdates(autoPopup = true) }
        }

        val assetLoader = WebViewAssetLoader.Builder()
            .addPathHandler("/assets/", WebViewAssetLoader.AssetsPathHandler(this))
            .build()

        webView = WebView(this).apply {
            layoutParams = ViewGroup.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT,
                ViewGroup.LayoutParams.MATCH_PARENT
            )
            setBackgroundColor(Color.parseColor("#09090B"))
            settings.apply {
                javaScriptEnabled = true
                domStorageEnabled = true
                databaseEnabled = true
                mediaPlaybackRequiresUserGesture = false
                allowFileAccess = false
                allowContentAccess = false
                cacheMode = WebSettings.LOAD_DEFAULT
                textZoom = 100
            }
            webChromeClient = WebChromeClient()
            webViewClient = object : WebViewClient() {
                override fun shouldInterceptRequest(
                    view: WebView,
                    request: WebResourceRequest
                ): WebResourceResponse? {
                    return assetLoader.shouldInterceptRequest(request.url)
                }

                override fun shouldOverrideUrlLoading(
                    view: WebView,
                    request: WebResourceRequest
                ): Boolean {
                    val uri = request.url
                    // Разрешаем внутри WebView только локальные ассеты (защита @JavascriptInterface ShermeNative)
                    if (uri.scheme == "https" && uri.host == "appassets.androidplatform.net") {
                        return false
                    }
                    runCatching {
                        startActivity(Intent(Intent.ACTION_VIEW, uri))
                    }
                    return true
                }
            }
            addJavascriptInterface(JsBridge(), "ShermeNative")
            loadUrl("https://appassets.androidplatform.net/assets/www/index.html")
        }

        setContentView(webView)

        onBackPressedDispatcher.addCallback(this, object : OnBackPressedCallback(true) {
            override fun handleOnBackPressed() {
                webView.evaluateJavascript(
                    """
                    (function() {
                      const openModal = document.querySelector('.overlay:not(.hidden), .modal-overlay:not(.hidden), .dialog-overlay:not(.hidden)');
                      if (openModal) { openModal.classList.add('hidden'); return 'closed_modal'; }
                      const hud = document.getElementById('floatingHud');
                      if (hud && !hud.classList.contains('hidden')) { hud.classList.add('hidden'); return 'closed_hud'; }
                      const sheet = document.getElementById('bottomSheet');
                      if (sheet && !sheet.classList.contains('collapsed')) { sheet.classList.add('collapsed'); return 'collapsed_sheet'; }
                      return 'exit';
                    })();
                    """.trimIndent()
                ) { res ->
                    if (res == null || res.contains("exit")) {
                        moveTaskToBack(true)
                    }
                }
            }
        })
    }

    override fun onNewIntent(intent: Intent) {
        super.onNewIntent(intent)
        scope.launch {
            coreReady.await()
            handleDeepLinkIntent(intent)
        }
    }

    override fun onDestroy() {
        scope.cancel()
        super.onDestroy()
    }

    private fun extractBundledMmdbIfNeeded() {
        val target = File(filesDir, "bin/GeoLite2-City.mmdb")
        if (target.exists() && target.length() > 1_000_000L) return
        runCatching {
            target.parentFile?.mkdirs()
            assets.open("GeoLite2-City.mmdb").use { input ->
                target.outputStream().use { output ->
                    input.copyTo(output, bufferSize = 64 * 1024)
                }
            }
        }
    }

    private fun handleDeepLinkIntent(intent: Intent?) {
        val raw = intent?.dataString ?: return
        // Поддержка deep-links vsm:// / vless:// наравне с фирменным sherme:// —
        // AddLinks парсит все поддерживаемые схемы (ParseRawLinks).
        val isSupported = listOf("sherme://", "vsm://", "vless://").any { raw.startsWith(it, ignoreCase = true) }
        if (!isSupported) return
        runCatching {
            val args = JSONArray().put(raw).toString()
            Shermecore.callAPI("AddLinks", args)
            val initJson = Shermecore.callAPI("GetInitialData", "[]")
            onEvent("vpn:deeplink", initJson)
        }
    }

    override fun onEvent(eventName: String?, payloadJSON: String?) {
        if (eventName.isNullOrBlank()) return
        val evQuoted = JSONObject.quote(eventName)
        val payloadQuoted = JSONObject.quote(payloadJSON ?: "null")
        runOnUiThread {
            if (::webView.isInitialized) {
                webView.evaluateJavascript("window.__shermeEmit && window.__shermeEmit($evQuoted, $payloadQuoted);", null)
            }
        }
    }

    private fun resolveJs(callId: Int, ok: Boolean, payload: String) {
        val quoted = JSONObject.quote(payload)
        runOnUiThread {
            if (::webView.isInitialized) {
                webView.evaluateJavascript("window.__shermeResolve && window.__shermeResolve($callId, $ok, $quoted);", null)
            }
        }
    }

    private fun launchVpnService(callId: Int, nodeId: String) {
        ShermeVpnService.pendingCallbacks[callId] = { ok, payload ->
            resolveJs(callId, ok, payload)
        }
        val svcIntent = Intent(this, ShermeVpnService::class.java).apply {
            action = ShermeVpnService.ACTION_START
            putExtra(ShermeVpnService.EXTRA_NODE_ID, nodeId)
            putExtra(ShermeVpnService.EXTRA_CALL_ID, callId)
        }
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
            startForegroundService(svcIntent)
        } else {
            startService(svcIntent)
        }
    }

    inner class JsBridge {
        @JavascriptInterface
        fun invokeAsync(callId: Int, method: String, argsJson: String) {
            when (method) {
                "Connect" -> {
                    val nodeId = runCatching {
                        JSONArray(argsJson).optString(0, "")
                    }.getOrDefault("")
                    scope.launch {
                        coreReady.await()
                        runOnUiThread {
                            val prep = VpnService.prepare(this@MainActivity)
                            if (prep != null) {
                                pendingVpnCallId = callId
                                pendingVpnNodeId = nodeId
                                vpnConsentLauncher.launch(prep)
                            } else {
                                launchVpnService(callId, nodeId)
                            }
                        }
                    }
                }
                "Disconnect" -> {
                    ShermeVpnService.pendingCallbacks[callId] = { ok, payload ->
                        resolveJs(callId, ok, payload)
                    }
                    val svcIntent = Intent(this@MainActivity, ShermeVpnService::class.java).apply {
                        action = ShermeVpnService.ACTION_STOP
                        putExtra(ShermeVpnService.EXTRA_CALL_ID, callId)
                    }
                    runCatching { startService(svcIntent) }.onFailure {
                        scope.launch {
                            coreReady.await()
                            runCatching { Shermecore.stopTunnel() }
                            val st = runCatching { Shermecore.callAPI("GetStatus", "[]") }.getOrDefault("{}")
                            ShermeVpnService.pendingCallbacks.remove(callId)?.invoke(true, st)
                        }
                    }
                }
                "OpenVpnSettings" -> {
                    // Кнопка Kill Switch / Always-On: переход в системные настройки VPN,
                    // где пользователь включает Always-On VPN и Block connections without VPN.
                    runCatching {
                        startActivity(Intent(Settings.ACTION_VPN_SETTINGS))
                        resolveJs(callId, true, "\"ok\"")
                    }.onFailure {
                        resolveJs(callId, false, it.message ?: it.toString())
                    }
                }
                "CheckForCoreUpdates" -> {
                    scope.launch {
                        try {
                            val autoPopup = runCatching { JSONArray(argsJson).optBoolean(0, false) }.getOrDefault(false)
                            val res = updateChecker.checkAllUpdates(autoPopup)
                            resolveJs(callId, true, res)
                        } catch (t: Throwable) {
                            resolveJs(callId, false, t.message ?: t.toString())
                        }
                    }
                }
                "UpdateCore" -> {
                    scope.launch {
                        try {
                            val arr = runCatching { JSONArray(argsJson) }.getOrNull()
                            val coreName = arr?.optString(0, "").orEmpty()
                            val downloadUrl = arr?.optString(1, "").orEmpty()
                            val res = updateChecker.performUpdate(coreName, downloadUrl)
                            resolveJs(callId, true, res)
                        } catch (t: Throwable) {
                            resolveJs(callId, false, t.message ?: t.toString())
                        }
                    }
                }
                else -> {
                    scope.launch {
                        try {
                            coreReady.await()
                            val res = Shermecore.callAPI(method, argsJson)
                            resolveJs(callId, true, res)
                        } catch (t: Throwable) {
                            resolveJs(callId, false, t.message ?: t.toString())
                        }
                    }
                }
            }
        }

        @JavascriptInterface
        fun readClipboard(): String {
            var clipText = ""
            val latch = java.util.concurrent.CountDownLatch(1)
            runOnUiThread {
                runCatching {
                    val cm = getSystemService(Context.CLIPBOARD_SERVICE) as ClipboardManager
                    val item = cm.primaryClip?.getItemAt(0)
                    clipText = item?.coerceToText(this@MainActivity)?.toString().orEmpty()
                }
                latch.countDown()
            }
            runCatching { latch.await(500, java.util.concurrent.TimeUnit.MILLISECONDS) }
            return clipText
        }

        @JavascriptInterface
        fun writeClipboard(text: String) {
            runOnUiThread {
                val cm = getSystemService(Context.CLIPBOARD_SERVICE) as ClipboardManager
                cm.setPrimaryClip(ClipData.newPlainText("ShermeVPN", text))
            }
        }

        @JavascriptInterface
        fun openExternalUrl(url: String) {
            runCatching {
                startActivity(Intent(Intent.ACTION_VIEW, Uri.parse(url)))
            }
        }

        /**
         * Смена иконки лаунчера через activity-alias.
         * mode: "shirme" | "calculator" | "notes".
         *
         * Порядок критичен: СНАЧАЛА включаем целевой алиас, только ПОТОМ отключаем
         * текущий — иначе между двумя вызовами приложение исчезнет с лаунчера
         * (все MAIN/LAUNCHER-компоненты disabled).
         */
        @JavascriptInterface
        fun setAppIcon(mode: String) {
            val targetAlias = when (mode.lowercase().trim()) {
                "calculator" -> "com.sherme.vpn.LauncherCalculator"
                "notes" -> "com.sherme.vpn.LauncherNotes"
                "shirme", "default", "vpn" -> "com.sherme.vpn.LauncherSherme"
                else -> {
                    resolveJs(-1, false, "неизвестный пресет иконки: $mode")
                    return
                }
            }
            runOnUiThread {
                runCatching {
                    val pm = packageManager
                    val componentName = { name: String ->
                        android.content.ComponentName(this@MainActivity, name)
                    }
                    val allAliases = listOf(
                        "com.sherme.vpn.LauncherSherme",
                        "com.sherme.vpn.LauncherCalculator",
                        "com.sherme.vpn.LauncherNotes"
                    )
                    // 1. Включаем целевой алиас (лаунчер остаётся рабочим).
                    pm.setComponentEnabledSetting(
                        componentName(targetAlias),
                        PackageManager.COMPONENT_ENABLED_STATE_ENABLED,
                        PackageManager.DONT_KILL_APP
                    )
                    // 2. Отключаем все остальные алиасы (текущая иконка исчезает,
                    //    целевая уже активна — лаунчер не пустует).
                    allAliases.filter { it != targetAlias }.forEach { alias ->
                        pm.setComponentEnabledSetting(
                            componentName(alias),
                            PackageManager.COMPONENT_ENABLED_STATE_DISABLED,
                            PackageManager.DONT_KILL_APP
                        )
                    }
                    resolveJs(-1, true, "\"ok\"")
                }.onFailure {
                    resolveJs(-1, false, it.message ?: it.toString())
                }
            }
        }
    }
}
