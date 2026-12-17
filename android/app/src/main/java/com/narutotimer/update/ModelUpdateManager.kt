package com.narutotimer.update

import android.app.Activity
import android.app.AlertDialog
import android.content.Context
import android.os.Handler
import android.os.Looper
import android.widget.Toast
import com.narutotimer.BuildConfig
import com.narutotimer.NativeCore
import com.narutotimer.Settings as AppSettings
import org.json.JSONArray
import org.json.JSONObject
import java.io.BufferedInputStream
import java.io.ByteArrayInputStream
import java.io.ByteArrayOutputStream
import java.io.File
import java.io.FileOutputStream
import java.net.HttpURLConnection
import java.net.URL
import java.security.MessageDigest
import java.util.concurrent.Executors
import java.util.zip.GZIPInputStream

/**
 * 独立端侧 AI 模型热更新与历史版本管理器（GitHub + Gitee 双源）。
 *
 * - 与软件 APK 更新完全解耦，托管在独立模型仓库（naruto-substitute-models）；
 * - 支持按日期编号（mYYYY.MM.DD / mYYYY.MM.DD.N）查看全部历史版本、免重启热更新与一键回滚；
 * - 下载新版本绝不删除本地历史版本目录，内置 APK 基线模型永远保留作为安全兜底；
 * - 强制 HTTPS 官方域名白名单 + SHA256SUMS.txt + model-manifest.json 双重校验与最低软件版本兼容校验。
 */
object ModelUpdateManager {
    const val BUILTIN_MODEL_VERSION = "m2026.12.18"
    const val BUILTIN_LABEL = "builtin"
    private const val MOBILE_ARCHIVE = "naruto-models-mobile.tar.gz"
    private const val MANIFEST_NAME = "model-manifest.json"
    private const val MAX_RESPONSE = 2L * 1024 * 1024
    private const val MAX_ARCHIVE = 64L * 1024 * 1024
    private const val MAX_UNPACKED = 64L * 1024 * 1024
    private val MODEL_TAG_RE = Regex("^m(\\d{4})\\.(\\d{2})\\.(\\d{2})(?:\\.([1-9]\\d*))?$")
    private val REQUIRED_FILES = listOf(
        "m0_scene.ntm",
        "m1_beads.ntm",
        "m3_avatar.ntm",
        "avatar_gallery_128d_fp16.bin",
        "avatar_gallery_128d.json",
    )

    enum class Source(val key: String, val label: String, val apiBase: String, val repository: String) {
        GITEE(
            "gitee",
            "Gitee（国内）",
            "https://gitee.com/api/v5/repos/xiaobaiqaq/naruto-substitute-models",
            "xiaobaiqaq/naruto-substitute-models",
        ),
        GITHUB(
            "github",
            "GitHub（海外）",
            "https://api.github.com/repos/fangxiaobaiqaq1/naruto-substitute-models",
            "fangxiaobaiqaq1/naruto-substitute-models",
        ),
    }

    data class ActiveModel(val version: String, val isBuiltin: Boolean) {
        fun displayLabel(): String = if (isBuiltin) "$version（内置基线）" else "$version（独立更新）"
    }

    private data class Asset(val name: String, val url: String, val size: Long, val digest: String?)
    private data class ModelRelease(
        val id: Long,
        val tag: String,
        val title: String,
        val body: String,
        val published: String,
        val assets: List<Asset>,
        val source: Source,
    )

    private val executor = Executors.newSingleThreadExecutor { r -> Thread(r, "nt-model-updater") }
    private val main = Handler(Looper.getMainLooper())
    @Volatile private var busy = false
    @Volatile private var quietChecked = false

    private fun Activity.alive() = !isFinishing && !isDestroyed

    fun source(settings: AppSettings): Source =
        Source.entries.firstOrNull { it.key == settings.updateSource } ?: Source.GITEE

    // ---- 本地版本存储与历史保留 ----

    private fun storeRoot(context: Context): File = File(context.filesDir, "neural-models")
    private fun versionsRoot(context: Context): File = File(storeRoot(context), "versions")
    private fun activeFile(context: Context): File = File(storeRoot(context), "active.json")

    private fun isValidVersionDir(dir: File): Boolean {
        if (!dir.isDirectory || !File(dir, ".ready").isFile) return false
        return REQUIRED_FILES.all { f -> File(dir, f).let { it.isFile && it.length() > 0L } }
    }

    /** 当前生效的外部模型目录；返回 null 表示使用 APK 内置基线模型。 */
    fun activeModelDir(context: Context): File? {
        val f = activeFile(context)
        if (!f.isFile) return null
        val ver = runCatching { JSONObject(f.readText()).optString("active_version").trim() }.getOrNull().orEmpty()
        if (ver.isEmpty() || ver == BUILTIN_LABEL || !isValidModelTag(ver)) return null
        val dir = File(versionsRoot(context), ver)
        return if (isValidVersionDir(dir)) dir else null
    }

    fun activeModel(context: Context): ActiveModel {
        val dir = activeModelDir(context)
        return if (dir != null) ActiveModel(dir.name, isBuiltin = false) else ActiveModel(BUILTIN_MODEL_VERSION, isBuiltin = true)
    }

    /** 列出本地已保留的全部历史模型版本（由新到旧）。 */
    fun installedVersions(context: Context): List<String> {
        val root = versionsRoot(context)
        if (!root.isDirectory) return emptyList()
        return root.listFiles()
            ?.filter { it.isDirectory && isValidModelTag(it.name) && isValidVersionDir(it) }
            ?.map { it.name }
            ?.sortedWith { a, b -> compareModelTag(b, a) }
            .orEmpty()
    }

    fun clearActiveToBuiltin(context: Context) {
        saveActiveVersion(context, "")
    }

    private fun saveActiveVersion(context: Context, version: String) {
        val root = storeRoot(context).apply { mkdirs() }
        val tmp = File(root, ".active.json.tmp")
        val json = JSONObject().put("active_version", version).put("updated_at_ms", System.currentTimeMillis())
        tmp.writeText(json.toString(2))
        val dst = activeFile(context)
        if (dst.exists()) dst.delete()
        check(tmp.renameTo(dst)) { "无法保存模型生效状态" }
    }

    // ---- 版本解析与比较 ----

    fun isValidModelTag(tag: String): Boolean = parseModelTag(tag) != null

    private fun parseModelTag(tag: String): IntArray? {
        val m = MODEL_TAG_RE.matchEntire(tag.trim()) ?: return null
        val y = m.groupValues[1].toIntOrNull() ?: return null
        val mo = m.groupValues[2].toIntOrNull() ?: return null
        val d = m.groupValues[3].toIntOrNull() ?: return null
        val rev = m.groupValues[4].takeIf { it.isNotEmpty() }?.toIntOrNull() ?: 0
        if (mo !in 1..12 || d !in 1..31) return null
        return intArrayOf(y, mo, d, rev)
    }

    fun compareModelTag(a: String, b: String): Int {
        val pa = parseModelTag(a) ?: return -1
        val pb = parseModelTag(b) ?: return 1
        for (i in 0..3) if (pa[i] != pb[i]) return pa[i].compareTo(pb[i])
        return 0
    }

    private fun compareAppVersion(a: String, b: String): Int {
        fun parse(s: String) = s.trim().removePrefix("v").split('.').mapNotNull { it.toIntOrNull() }
        val pa = parse(a)
        val pb = parse(b)
        for (i in 0 until maxOf(pa.size, pb.size)) {
            val d = pa.getOrElse(i) { 0 }.compareTo(pb.getOrElse(i) { 0 })
            if (d != 0) return d
        }
        return 0
    }

    // ---- UI 入口：静默检查 + 历史版本管理 ----

    /** 启动静默检查（仅提醒，绝不自动下载覆盖）。 */
    fun checkQuiet(activity: Activity, settings: AppSettings, onApplied: () -> Unit = {}) {
        if (quietChecked) return
        quietChecked = true
        val src = source(settings)
        val app = activity.applicationContext
        executor.execute {
            runCatching { fetchReleases(src) }
                .onSuccess { list ->
                    val latest = list.firstOrNull() ?: return@onSuccess
                    val cur = activeModel(app).version
                    if (compareModelTag(latest.tag, cur) <= 0) return@onSuccess
                    main.post {
                        if (!activity.alive()) return@post
                        AlertDialog.Builder(activity)
                            .setTitle("发现新版 AI 模型 ${latest.tag}")
                            .setMessage("当前生效：${activeModel(app).displayLabel()}\n\n${latest.body.ifBlank { latest.title }}")
                            .setNegativeButton("稍后", null)
                            .setPositiveButton("免重启热更新") { _, _ -> downloadAndActivate(activity, latest, onApplied) }
                            .setNeutralButton("查看历史版本") { _, _ -> showVersionPicker(activity, src, list, onApplied) }
                            .show()
                    }
                }
        }
    }

    /** 打开独立模型更新与历史版本管理器。 */
    fun openManager(activity: Activity, settings: AppSettings, onApplied: () -> Unit = {}) {
        val src = source(settings)
        Toast.makeText(activity, "正在从 ${src.label} 获取模型与历史版本…", Toast.LENGTH_SHORT).show()
        executor.execute {
            val remote = runCatching { fetchReleases(src) }
            main.post {
                if (!activity.alive()) return@post
                remote.onSuccess { list ->
                    showVersionPicker(activity, src, list, onApplied)
                }.onFailure { err ->
                    Toast.makeText(activity, "拉取远端模型列表失败（${err.message}），仅显示本地历史与内置模型", Toast.LENGTH_LONG).show()
                    showVersionPicker(activity, src, emptyList(), onApplied)
                }
            }
        }
    }

    private fun showVersionPicker(
        activity: Activity,
        source: Source,
        remoteList: List<ModelRelease>,
        onApplied: () -> Unit,
    ) {
        val app = activity.applicationContext
        val cur = activeModel(app)
        val installed = installedVersions(app).toSet()

        data class Entry(
            val label: String,
            val version: String,
            val isBuiltin: Boolean,
            val installed: Boolean,
            val remote: ModelRelease?,
        )

        val entries = ArrayList<Entry>()
        val seen = HashSet<String>()
        remoteList.forEachIndexed { idx, r ->
            val tags = ArrayList<String>()
            if (idx == 0) tags += "最新"
            if (!cur.isBuiltin && cur.version == r.tag) tags += "当前"
            else if (r.tag in installed) tags += "已保留"
            val badge = if (tags.isEmpty()) "" else " [${tags.joinToString("/")}]"
            entries += Entry("${r.tag}$badge", r.tag, isBuiltin = false, installed = r.tag in installed, remote = r)
            seen += r.tag
        }
        installed.filter { it !in seen }.sortedWith { a, b -> compareModelTag(b, a) }.forEach { ver ->
            val badge = if (!cur.isBuiltin && cur.version == ver) " [当前/本地历史]" else " [本地历史]"
            entries += Entry("$ver$badge", ver, isBuiltin = false, installed = true, remote = null)
        }
        val builtinBadge = if (cur.isBuiltin) " [内置基线/当前]" else " [内置基线]"
        entries += Entry("$BUILTIN_MODEL_VERSION$builtinBadge", BUILTIN_LABEL, isBuiltin = true, installed = true, remote = null)

        val labels = entries.map { it.label }.toTypedArray()
        AlertDialog.Builder(activity)
            .setTitle("AI 模型独立更新 · ${source.label}\n当前：${cur.displayLabel()}")
            .setItems(labels) { _, which ->
                val e = entries[which]
                if (e.isBuiltin) {
                    confirmSwitchBuiltin(activity, onApplied)
                } else {
                    val notes = e.remote?.body?.ifBlank { e.remote.title }
                        ?: "已保留在本地的历史模型版本，可直接免下载秒切。"
                    val btnText = when {
                        !cur.isBuiltin && cur.version == e.version -> null
                        e.installed -> "切换到此历史版本（免下载）"
                        else -> "下载并热更新"
                    }
                    val dlg = AlertDialog.Builder(activity)
                        .setTitle("AI 模型 ${e.version}")
                        .setMessage(notes)
                        .setNegativeButton("关闭", null)
                    if (btnText != null) {
                        dlg.setPositiveButton(btnText) { _, _ ->
                            if (e.installed) switchInstalled(activity, e.version, onApplied)
                            else if (e.remote != null) downloadAndActivate(activity, e.remote, onApplied)
                        }
                    }
                    dlg.show()
                }
            }
            .setNeutralButton("恢复内置模型") { _, _ -> confirmSwitchBuiltin(activity, onApplied) }
            .setNegativeButton("关闭", null)
            .show()
    }

    private fun confirmSwitchBuiltin(activity: Activity, onApplied: () -> Unit) {
        if (busy) {
            Toast.makeText(activity, "模型任务进行中，请稍候…", Toast.LENGTH_SHORT).show()
            return
        }
        busy = true
        val app = activity.applicationContext
        executor.execute {
            val ok = runCatching {
                check(NativeCore.nativeSetAIModelDir(null)) { NativeCore.lastError().ifBlank { "恢复内置模型失败" } }
                saveActiveVersion(app, "")
            }
            main.post {
                busy = false
                ok.onSuccess {
                    Toast.makeText(app, "已免重启恢复内置基线模型 $BUILTIN_MODEL_VERSION", Toast.LENGTH_LONG).show()
                    onApplied()
                }.onFailure { err ->
                    Toast.makeText(app, "恢复失败：${err.message}", Toast.LENGTH_LONG).show()
                }
            }
        }
    }

    private fun switchInstalled(activity: Activity, version: String, onApplied: () -> Unit) {
        if (busy) {
            Toast.makeText(activity, "模型任务进行中，请稍候…", Toast.LENGTH_SHORT).show()
            return
        }
        busy = true
        val app = activity.applicationContext
        Toast.makeText(activity, "正在热切换模型至 $version…", Toast.LENGTH_SHORT).show()
        executor.execute {
            val res = runCatching {
                val dir = File(versionsRoot(app), version)
                check(isValidVersionDir(dir)) { "本地历史模型 $version 文件不完整" }
                check(NativeCore.nativeSetAIModelDir(dir.absolutePath)) {
                    NativeCore.lastError().ifBlank { "热加载模型失败，已自动保持原模型" }
                }
                saveActiveVersion(app, version)
            }
            main.post {
                busy = false
                res.onSuccess {
                    Toast.makeText(app, "已免重启切换至历史模型 $version", Toast.LENGTH_LONG).show()
                    onApplied()
                }.onFailure { err ->
                    Toast.makeText(app, "切换失败：${err.message}", Toast.LENGTH_LONG).show()
                }
            }
        }
    }

    private fun downloadAndActivate(activity: Activity, release: ModelRelease, onApplied: () -> Unit) {
        if (busy) {
            Toast.makeText(activity, "模型正在更新，请稍候…", Toast.LENGTH_SHORT).show()
            return
        }
        busy = true
        Toast.makeText(activity, "正在下载并校验 AI 模型 ${release.tag}…", Toast.LENGTH_LONG).show()
        val app = activity.applicationContext
        executor.execute {
            val res = runCatching {
                val dir = downloadAndInstallMobile(app, release)
                check(NativeCore.nativeSetAIModelDir(dir.absolutePath)) {
                    NativeCore.lastError().ifBlank { "原生引擎加载新模型失败，已自动回退原模型" }
                }
                saveActiveVersion(app, release.tag)
            }
            main.post {
                busy = false
                res.onSuccess {
                    Toast.makeText(app, "AI 模型 ${release.tag} 已热更新生效（历史版本已保留）", Toast.LENGTH_LONG).show()
                    onApplied()
                }.onFailure { err ->
                    if (activity.alive()) {
                        AlertDialog.Builder(activity)
                            .setTitle("模型更新未应用")
                            .setMessage(err.message ?: "未知错误")
                            .setPositiveButton("知道了", null)
                            .show()
                    } else {
                        Toast.makeText(app, "模型更新失败：${err.message}", Toast.LENGTH_LONG).show()
                    }
                }
            }
        }
    }

    // ---- 网络拉取、校验与解压 ----

    private fun fetchReleases(source: Source): List<ModelRelease> {
        val url = if (source == Source.GITEE) {
            "${source.apiBase}/releases?per_page=100&direction=desc"
        } else {
            "${source.apiBase}/releases?per_page=100"
        }
        val arr = JSONArray(getText(url, source, MAX_RESPONSE, asset = false))
        val out = ArrayList<ModelRelease>()
        for (i in 0 until arr.length()) {
            val item = arr.optJSONObject(i) ?: continue
            val tag = item.optString("tag_name").trim()
            if (!isValidModelTag(tag)) continue
            if (item.optBoolean("draft") || item.optBoolean("prerelease")) continue
            val id = item.optLong("id", 0L)
            val assets = ArrayList<Asset>()
            if (source == Source.GITHUB) {
                val aj = item.optJSONArray("assets")
                if (aj != null) {
                    for (k in 0 until aj.length()) {
                        val a = aj.optJSONObject(k) ?: continue
                        val name = a.optString("name")
                        val dl = a.optString("browser_download_url")
                        if (name.isNotBlank() && dl.isNotBlank()) {
                            assets += Asset(name, dl, a.optLong("size", 0L), a.optString("digest").takeIf { it.isNotBlank() })
                        }
                    }
                }
            }
            out += ModelRelease(
                id = id,
                tag = tag,
                title = item.optString("name"),
                body = item.optString("body").take(4000),
                published = item.optString("published_at").ifBlank { item.optString("created_at") },
                assets = assets,
                source = source,
            )
        }
        out.sortWith { a, b -> compareModelTag(b.tag, a.tag) }
        return out
    }

    private fun resolveAssets(release: ModelRelease): List<Asset> {
        if (release.source == Source.GITHUB) return release.assets
        require(release.id > 0L) { "Gitee 模型发行版 ID 无效" }
        val api = "${Source.GITEE.apiBase}/releases/${release.id}/attach_files?per_page=100"
        val arr = JSONArray(getText(api, Source.GITEE, MAX_RESPONSE, asset = false))
        val out = ArrayList<Asset>()
        for (i in 0 until arr.length()) {
            val a = arr.optJSONObject(i) ?: continue
            val name = a.optString("name")
            val aid = a.optLong("id", 0L)
            if (name.isNotBlank() && aid > 0L) {
                val dl = "${Source.GITEE.apiBase}/releases/${release.id}/attach_files/$aid/download"
                out += Asset(name, dl, a.optLong("size", 0L), null)
            }
        }
        return out
    }

    private fun downloadAndInstallMobile(context: Context, release: ModelRelease): File {
        val target = File(versionsRoot(context), release.tag)
        if (isValidVersionDir(target)) return target

        val assets = resolveAssets(release)
        val sumsAsset = assets.firstOrNull { it.name == "SHA256SUMS.txt" } ?: error("模型版本缺少 SHA256SUMS.txt")
        val manifestAsset = assets.firstOrNull { it.name == MANIFEST_NAME } ?: error("模型版本缺少 $MANIFEST_NAME")
        val mobileAsset = assets.firstOrNull { it.name == MOBILE_ARCHIVE } ?: error("模型版本缺少移动端模型包 $MOBILE_ARCHIVE")

        val sumsMap = parseSums(getText(sumsAsset.url, release.source, 64 * 1024, asset = true))
        val manifestWant = sumsMap[MANIFEST_NAME] ?: error("校验清单缺少 $MANIFEST_NAME 摘要")
        val mobileWant = sumsMap[MOBILE_ARCHIVE] ?: error("校验清单缺少 $MOBILE_ARCHIVE 摘要")
        mobileAsset.digest?.removePrefix("sha256:")?.lowercase()?.let { ghDigest ->
            require(ghDigest == mobileWant) { "GitHub digest 与 SHA256SUMS.txt 不一致" }
        }

        val manifestBytes = getBytes(manifestAsset.url, release.source, 256 * 1024, asset = true)
        require(sha256Hex(manifestBytes) == manifestWant) { "$MANIFEST_NAME SHA-256 校验失败" }
        val manifest = JSONObject(String(manifestBytes, Charsets.UTF_8))
        require(manifest.optInt("schema_version", 0) == 1) { "模型清单协议版本不兼容，请先更新 App" }
        require(manifest.optString("model_version") == release.tag) { "模型清单版本号与标签不一致" }
        val fmt = manifest.optString("mobile_format")
        require(fmt.isEmpty() || fmt == "ntm1") { "移动端模型格式（$fmt）与当前 App 不兼容，请先更新 App" }
        val minApp = manifest.optString("min_app_version")
        if (minApp.isNotBlank() && compareAppVersion(BuildConfig.VERSION_NAME, minApp) < 0) {
            error("该模型版本需要软件 v${minApp.removePrefix("v")} 及以上（当前 v${BuildConfig.VERSION_NAME}），请先更新软件或选择其他历史模型版本")
        }
        val pkg = manifest.optJSONObject("packages")?.optJSONObject("mobile")
        if (pkg != null) {
            val pkgSha = pkg.optString("sha256").lowercase()
            if (pkgSha.isNotEmpty()) require(pkgSha == mobileWant) { "清单移动端模型摘要与校验清单不一致" }
        }

        val archiveBytes = getBytes(mobileAsset.url, release.source, MAX_ARCHIVE, asset = true)
        if (mobileAsset.size > 0L) require(archiveBytes.size.toLong() == mobileAsset.size) { "模型包大小不符" }
        if (pkg != null && pkg.optLong("size", 0L) > 0L) {
            require(archiveBytes.size.toLong() == pkg.optLong("size")) { "模型包大小与清单不符" }
        }
        require(sha256Hex(archiveBytes) == mobileWant) { "移动端模型包 SHA-256 校验失败，已拒绝应用" }

        val vroot = versionsRoot(context).apply { mkdirs() }
        val stage = File(vroot, ".stage-${release.tag}-${System.currentTimeMillis()}").apply { mkdirs() }
        try {
            extractTarGz(archiveBytes, stage)
            for (req in REQUIRED_FILES) {
                val f = File(stage, req)
                require(f.isFile && f.length() > 0L) { "模型包缺少必要文件 $req" }
            }
            File(stage, ".ready").writeText("${release.tag}\n")
            if (target.exists()) target.deleteRecursively()
            check(stage.renameTo(target)) { "无法保存解压后的模型目录" }
            return target
        } catch (e: Exception) {
            stage.deleteRecursively()
            throw e
        }
    }

    /** 纯标准库安全解压 tar.gz（拒绝绝对路径、父目录穿越、非普通文件与超限写入）。 */
    private fun extractTarGz(gzBytes: ByteArray, destDir: File) {
        val canonicalDest = destDir.canonicalFile
        var totalWritten = 0L
        GZIPInputStream(BufferedInputStream(ByteArrayInputStream(gzBytes))).use { gz ->
            val header = ByteArray(512)
            val copyBuf = ByteArray(32 * 1024)
            while (true) {
                if (!readExact(gz, header)) break
                if (header.all { it == 0.toByte() }) break
                val name = readTarString(header, 0, 100)
                val prefix = readTarString(header, 345, 155)
                val fullName = if (prefix.isNotEmpty()) "$prefix/$name" else name
                val sizeStr = readTarString(header, 124, 12).trim()
                val size = if (sizeStr.isEmpty()) 0L else sizeStr.toLong(8)
                val typeFlag = header[156].toInt().toChar()
                require(size in 0..MAX_UNPACKED) { "模型压缩包条目大小异常" }

                val isRegular = typeFlag == '0' || typeFlag == '\u0000'
                if (isRegular && fullName.isNotEmpty()) {
                    require(!fullName.startsWith("/") && !fullName.contains("..") && !fullName.contains("\\")) {
                        "模型压缩包含非法路径: $fullName"
                    }
                    val outFile = File(canonicalDest, fullName).canonicalFile
                    require(outFile.path.startsWith(canonicalDest.path + File.separator)) {
                        "模型路径越界: $fullName"
                    }
                    outFile.parentFile?.mkdirs()
                    FileOutputStream(outFile).use { fos ->
                        var rem = size
                        while (rem > 0L) {
                            val n = gz.read(copyBuf, 0, minOf(rem, copyBuf.size.toLong()).toInt())
                            require(n > 0) { "模型压缩包数据截断" }
                            totalWritten += n
                            require(totalWritten <= MAX_UNPACKED) { "解压后模型总大小超过安全上限" }
                            fos.write(copyBuf, 0, n)
                            rem -= n
                        }
                    }
                } else if (size > 0L) {
                    skipExact(gz, size)
                }
                val pad = (512 - (size % 512)) % 512
                if (pad > 0L) skipExact(gz, pad)
            }
        }
    }

    private fun readTarString(buf: ByteArray, off: Int, len: Int): String {
        var end = off
        val limit = off + len
        while (end < limit && buf[end] != 0.toByte()) end++
        return String(buf, off, end - off, Charsets.UTF_8)
    }

    private fun readExact(input: java.io.InputStream, buf: ByteArray): Boolean {
        var off = 0
        while (off < buf.size) {
            val n = input.read(buf, off, buf.size - off)
            if (n < 0) return if (off == 0) false else error("tar 数据流意外结束")
            off += n
        }
        return true
    }

    private fun skipExact(input: java.io.InputStream, count: Long) {
        val buf = ByteArray(8192)
        var rem = count
        while (rem > 0L) {
            val n = input.read(buf, 0, minOf(rem, buf.size.toLong()).toInt())
            require(n > 0) { "tar 数据流截断" }
            rem -= n
        }
    }

    private fun parseSums(text: String): Map<String, String> {
        val out = HashMap<String, String>()
        for (rawLine in text.removePrefix("\uFEFF").lineSequence()) {
            val parts = rawLine.trim().split(Regex("\\s+"))
            if (parts.size != 2) continue
            val sha = parts[0].lowercase()
            val name = parts[1].removePrefix("*")
            require(sha.matches(Regex("[0-9a-f]{64}"))) { "SHA256SUMS.txt 格式错误" }
            out[name] = sha
        }
        require(out.isNotEmpty()) { "SHA256SUMS.txt 为空" }
        return out
    }

    private fun sha256Hex(bytes: ByteArray): String =
        MessageDigest.getInstance("SHA-256").digest(bytes).joinToString("") { "%02x".format(it) }

    private fun getText(url: String, source: Source, limit: Long, asset: Boolean): String =
        String(getBytes(url, source, limit, asset), Charsets.UTF_8)

    private fun getBytes(raw: String, source: Source, limit: Long, asset: Boolean): ByteArray {
        val conn = open(raw, source, asset)
        try {
            require(conn.responseCode == HttpURLConnection.HTTP_OK) { "HTTP ${conn.responseCode}" }
            val out = ByteArrayOutputStream()
            val buf = ByteArray(16 * 1024)
            var total = 0L
            conn.inputStream.use { input ->
                while (true) {
                    val n = input.read(buf)
                    if (n < 0) break
                    total += n
                    require(total <= limit) { "响应超过大小限制" }
                    out.write(buf, 0, n)
                }
            }
            return out.toByteArray()
        } finally {
            conn.disconnect()
        }
    }

    private fun open(raw: String, source: Source, asset: Boolean): HttpURLConnection {
        var current = raw
        repeat(6) {
            val url = URL(current)
            require(isAllowedHost(url, source, asset)) { "拒绝非官方域名: ${url.host}" }
            val conn = (url.openConnection() as HttpURLConnection).apply {
                instanceFollowRedirects = false
                connectTimeout = 15_000
                readTimeout = if (asset) 60_000 else 20_000
                setRequestProperty("User-Agent", "Naruto-Substitute-Timer/${BuildConfig.VERSION_NAME}")
                if (!asset && source == Source.GITHUB) {
                    setRequestProperty("Accept", "application/vnd.github+json")
                    setRequestProperty("X-GitHub-Api-Version", "2022-11-28")
                }
            }
            val code = conn.responseCode
            if (code in listOf(301, 302, 303, 307, 308)) {
                val loc = conn.getHeaderField("Location") ?: error("重定向缺少目标")
                conn.disconnect()
                current = URL(url, loc).toString()
            } else {
                return conn
            }
        }
        error("重定向次数过多")
    }

    private fun isAllowedHost(url: URL, source: Source, asset: Boolean): Boolean {
        if (!url.protocol.equals("https", true) || url.userInfo != null || url.port != -1) return false
        val host = url.host.lowercase()
        return when (source) {
            Source.GITEE -> host == "gitee.com" || (asset && host == "foruda.gitee.com")
            Source.GITHUB -> host == "api.github.com" || host == "github.com" ||
                (asset && (host == "objects.githubusercontent.com" || host == "release-assets.githubusercontent.com"))
        }
    }
}
