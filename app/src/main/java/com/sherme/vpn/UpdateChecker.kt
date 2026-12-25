package com.sherme.vpn

import android.content.Context
import android.content.Intent
import android.os.Build
import androidx.core.content.FileProvider
import org.json.JSONArray
import org.json.JSONObject
import java.io.File
import java.io.FileOutputStream
import java.net.HttpURLConnection
import java.net.URL
import java.text.SimpleDateFormat
import java.util.Date
import java.util.Locale

class UpdateChecker(
    private val context: Context,
    private val emitEvent: (String, String) -> Unit
) {
    companion object {
        const val CURRENT_APP_VERSION = "2.0.3"
        const val CURRENT_SINGBOX_VERSION = "1.14.9"
        const val CURRENT_XRAY_VERSION = "26.11.9"
        // Репозиторий GitHub Releases с автосборкой APK (GitHub Actions workflow .github/workflows/auto-build-apk.yml)
        const val APP_GITHUB_REPO = "misaRT6/sphere-vpn-android"
    }

    @Volatile
    private var cachedApkUrl: String = ""
    @Volatile
    private var cachedApkSha256Url: String = ""

    fun checkAllUpdates(autoPopup: Boolean): String {
        val checkedAt = SimpleDateFormat("HH:mm:ss dd.MM.yyyy", Locale.getDefault()).format(Date())
        val cores = JSONArray()
        var hasAnyUpdate = false

        // 1. Проверка новой версии самого Android-приложения (если задан репозиторий релизов)
        if (APP_GITHUB_REPO.isNotBlank()) {
            val appRel = fetchGitHubRelease(APP_GITHUB_REPO)
            val latestApp = appRel?.optString("tag_name", "")?.removePrefix("v")?.ifBlank { CURRENT_APP_VERSION } ?: CURRENT_APP_VERSION
            val hasAppUpd = compareVersions(CURRENT_APP_VERSION, latestApp) < 0
            var apkUrl = ""
            var shaUrl = ""
            if (appRel != null) {
                val assets = appRel.optJSONArray("assets")
                if (assets != null) {
                    for (i in 0 until assets.length()) {
                        val a = assets.getJSONObject(i)
                        val name = a.optString("name")
                        if (name.endsWith(".apk", ignoreCase = true)) {
                            apkUrl = a.optString("browser_download_url")
                        } else if (name.endsWith(".sha256", ignoreCase = true) || name.contains("sha256", ignoreCase = true)) {
                            shaUrl = a.optString("browser_download_url")
                        }
                    }
                }
            }
            cachedApkUrl = apkUrl
            cachedApkSha256Url = shaUrl
            if (hasAppUpd) hasAnyUpdate = true
            cores.put(JSONObject().apply {
                put("name", "sherme-android")
                put("displayName", "Sherme VPN Android (APK)")
                put("currentVersion", CURRENT_APP_VERSION)
                put("latestVersion", latestApp)
                put("hasUpdate", hasAppUpd)
                put("downloadUrl", apkUrl)
                put("releaseNotes", appRel?.optString("body", "")?.take(300) ?: "")
                put("publishedAt", appRel?.optString("published_at", "") ?: "")
            })
        }

        // 2. Проверка обновлений ядра sing-box
        val sbRel = fetchGitHubRelease("SagerNet/sing-box")
        val latestSb = sbRel?.optString("tag_name", "")?.removePrefix("v")?.ifBlank { CURRENT_SINGBOX_VERSION } ?: CURRENT_SINGBOX_VERSION
        val hasSbUpd = compareVersions(CURRENT_SINGBOX_VERSION, latestSb) < 0
        if (hasSbUpd) hasAnyUpdate = true
        cores.put(JSONObject().apply {
            put("name", "sing-box")
            put("displayName", "sing-box Core (libbox + VSM)")
            put("currentVersion", CURRENT_SINGBOX_VERSION)
            put("latestVersion", latestSb)
            put("hasUpdate", hasSbUpd)
            put("downloadUrl", sbRel?.optString("html_url", "https://github.com/SagerNet/sing-box/releases") ?: "")
            put("releaseNotes", sbRel?.optString("body", "")?.take(260) ?: "")
            put("publishedAt", sbRel?.optString("published_at", "") ?: "")
        })

        // 3. Проверка обновлений Xray-core (XHTTP)
        val xrRel = fetchGitHubRelease("XTLS/Xray-core")
        val latestXr = xrRel?.optString("tag_name", "")?.removePrefix("v")?.ifBlank { CURRENT_XRAY_VERSION } ?: CURRENT_XRAY_VERSION
        val hasXrUpd = compareVersions(CURRENT_XRAY_VERSION, latestXr) < 0
        if (hasXrUpd) hasAnyUpdate = true
        cores.put(JSONObject().apply {
            put("name", "xray")
            put("displayName", "Xray-core (libxray.so XHTTP)")
            put("currentVersion", CURRENT_XRAY_VERSION)
            put("latestVersion", latestXr)
            put("hasUpdate", hasXrUpd)
            put("downloadUrl", xrRel?.optString("html_url", "https://github.com/XTLS/Xray-core/releases") ?: "")
            put("releaseNotes", xrRel?.optString("body", "")?.take(260) ?: "")
            put("publishedAt", xrRel?.optString("published_at", "") ?: "")
        })

        val result = JSONObject().apply {
            put("hasAnyUpdate", hasAnyUpdate)
            put("cores", cores)
            put("checkedAt", checkedAt)
        }.toString()

        if (autoPopup && hasAnyUpdate) {
            emitEvent("vpn:update_available", result)
        }
        return result
    }

    fun performUpdate(coreName: String, downloadUrl: String = ""): String {
        val apkCandidate = when {
            downloadUrl.endsWith(".apk", ignoreCase = true) && downloadUrl.startsWith("https://", ignoreCase = true) -> downloadUrl
            cachedApkUrl.startsWith("https://", ignoreCase = true) -> cachedApkUrl
            else -> ""
        }
        // На Android ядра sing-box / VSM / libxray.so встроены в APK:
        // если в GitHub Releases доступна автосборка свежего APK — скачиваем и ставим её одним тапом!
        if (apkCandidate.isNotBlank() && (coreName == "sherme-android" || coreName == "all" || coreName == "sing-box" || coreName == "xray")) {
            return downloadAndInstallApk(apkCandidate, cachedApkSha256Url)
        }
        emitProgress(coreName, "completed", 100.0, "Релиз с новым APK ещё не опубликован в GitHub ($APP_GITHUB_REPO). Запустите auto-update-apk.ps1 или GitHub Actions.")
        return "\"Для обновления встроенных ядер sing-box/Xray/VSM дождитесь автосборки APK на GitHub или запустите auto-update-apk.ps1\""
    }

    private fun downloadAndInstallApk(apkUrl: String, sha256Url: String): String {
        emitProgress("sherme-android", "downloading", 5.0, "Скачивание новой версии Sherme VPN APK...")
        val outDir = File(context.cacheDir, "updates").apply { mkdirs() }
        val apkFile = File(outDir, "ShermeVPN-update.apk")

        val conn = (URL(apkUrl).openConnection() as HttpURLConnection).apply {
            connectTimeout = 10_000
            readTimeout = 30_000
            setRequestProperty("User-Agent", "ShermeAndroid/$CURRENT_APP_VERSION")
        }
        try {
            if (conn.responseCode !in 200..299) {
                throw IllegalStateException("HTTP ${conn.responseCode}")
            }
            val total = conn.contentLengthLong.coerceAtLeast(1L)
            var downloaded = 0L
            conn.inputStream.use { input ->
                FileOutputStream(apkFile).use { output ->
                    val buf = ByteArray(32 * 1024)
                    var lastPct = -1
                    while (true) {
                        val n = input.read(buf)
                        if (n <= 0) break
                        output.write(buf, 0, n)
                        downloaded += n
                        val pct = ((downloaded * 95) / total).toInt().coerceIn(5, 95)
                        if (pct != lastPct && pct % 5 == 0) {
                            lastPct = pct
                            emitProgress("sherme-android", "downloading", pct.toDouble(), "Загрузка APK: $pct%...")
                        }
                    }
                }
            }
            if (sha256Url.startsWith("https://", ignoreCase = true)) {
                verifyApkSha256(apkFile, sha256Url)
            }
            emitProgress("sherme-android", "completed", 100.0, "APK загружен — запуск установщика Android...")

            val uri = FileProvider.getUriForFile(context, "${context.packageName}.fileprovider", apkFile)
            val installIntent = Intent(Intent.ACTION_VIEW).apply {
                setDataAndType(uri, "application/vnd.android.package-archive")
                addFlags(Intent.FLAG_ACTIVITY_NEW_TASK or Intent.FLAG_GRANT_READ_URI_PERMISSION)
            }
            context.startActivity(installIntent)
            return "\"Установщик APK запущен\""
        } catch (t: Throwable) {
            // Fail-closed: не оставляем частично скачанный APK, установку не запускаем.
            apkFile.delete()
            emitProgress("sherme-android", "error", 0.0, "Ошибка загрузки: ${t.message}")
            throw t
        } finally {
            conn.disconnect()
        }
    }

    private fun verifyApkSha256(apkFile: File, sha256Url: String) {
        val expected = runCatching {
            val c = (URL(sha256Url).openConnection() as HttpURLConnection).apply {
                connectTimeout = 6_000
                readTimeout = 8_000
            }
            try {
                if (c.responseCode in 200..299) {
                    Regex("[0-9a-fA-F]{64}").find(c.inputStream.bufferedReader().use { it.readText() })?.value?.lowercase()
                } else null
            } finally {
                c.disconnect()
            }
        }.getOrNull() ?: throw SecurityException("Не удалось загрузить или проверить файл контрольной суммы SHA-256")

        val digest = java.security.MessageDigest.getInstance("SHA-256")
        apkFile.inputStream().use { input ->
            val buf = ByteArray(32 * 1024)
            while (true) {
                val n = input.read(buf)
                if (n <= 0) break
                digest.update(buf, 0, n)
            }
        }
        val actual = digest.digest().joinToString("") { "%02x".format(it) }
        if (actual != expected) {
            apkFile.delete()
            throw SecurityException("Ошибка контрольной суммы APK (SHA256 mismatch)")
        }
    }

    private fun emitProgress(coreName: String, status: String, percent: Double, message: String) {
        val payload = JSONObject().apply {
            put("coreName", coreName)
            put("status", status)
            put("percent", percent)
            put("message", message)
        }.toString()
        emitEvent("vpn:update_progress", payload)
    }

    private fun fetchGitHubRelease(repo: String): JSONObject? {
        return runCatching {
            val conn = (URL("https://api.github.com/repos/$repo/releases/latest").openConnection() as HttpURLConnection).apply {
                connectTimeout = 6_000
                readTimeout = 8_000
                setRequestProperty("User-Agent", "ShermeAndroid/$CURRENT_APP_VERSION")
                setRequestProperty("Accept", "application/vnd.github.v3+json")
            }
            try {
                if (conn.responseCode in 200..299) {
                    val body = conn.inputStream.bufferedReader().use { it.readText() }
                    JSONObject(body)
                } else null
            } finally {
                conn.disconnect()
            }
        }.getOrNull()
    }

    private fun compareVersions(v1: String, v2: String): Int {
        val p1 = v1.removePrefix("v").split(".")
        val p2 = v2.removePrefix("v").split(".")
        val max = maxOf(p1.size, p2.size)
        for (i in 0 until max) {
            val n1 = p1.getOrNull(i)?.takeWhile { it.isDigit() }?.toIntOrNull() ?: 0
            val n2 = p2.getOrNull(i)?.takeWhile { it.isDigit() }?.toIntOrNull() ?: 0
            if (n1 != n2) return n1.compareTo(n2)
        }
        return 0
    }
}
