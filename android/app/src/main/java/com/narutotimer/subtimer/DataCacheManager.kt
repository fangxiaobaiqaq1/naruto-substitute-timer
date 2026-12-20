package com.narutotimer.subtimer

import android.content.Context
import com.narutotimer.Settings
import org.json.JSONArray
import org.json.JSONObject
import java.io.File
import java.text.SimpleDateFormat
import java.util.Date
import java.util.Locale

data class StorageSummary(
    val userDataBytes: Long,
    val modelsBytes: Long,
    val runtimeCacheBytes: Long,
    val cleanableCacheBytes: Long,
    val staleDirCount: Int,
)

data class BackupImportResult(
    val addedTemplates: Int,
    val mergedCustomSummons: Int,
)

/**
 * Separates precious user data (voiceprints + raw audio masters, settings, identity, sounds)
 * from downloadable offline models and expendable temporary caches, and implements the
 * Windows↔Android compatible `.ntbackup.json` personal backup format.
 */
object DataCacheManager {
    const val BACKUP_FORMAT = "naruto-timer-backup"
    const val BACKUP_VERSION = 1

    fun currentAsrSha(context: Context): String = runCatching {
        context.applicationContext.assets.open("asr/sha256.txt").bufferedReader().use { it.readText().trim() }
    }.getOrDefault("v1").ifEmpty { "v1" }

    fun computeSummary(context: Context): StorageSummary {
        val appCtx = context.applicationContext
        val files = appCtx.filesDir
        val cache = appCtx.cacheDir

        // 1. Precious user data (NEVER auto-deleted).
        var userBytes = 0L
        for (name in listOf("voice_templates.json", "voice_templates.json.bak")) {
            val f = File(files, name)
            if (f.isFile) userBytes += f.length()
        }
        userBytes += dirSize(File(files, "identity"))
        userBytes += dirSize(File(files, "sounds"))

        // 2. Long-term downloaded models (OTA AI models + SenseVoice 226MB voice pack).
        var modelBytes = 0L
        modelBytes += dirSize(File(files, "neural-models"))
        modelBytes += dirSize(File(files, "voice-models"))

        // 3. Versioned runtime extraction cache + expendable temp folders.
        val activeSha = currentAsrSha(appCtx)
        var runtimeBytes = 0L
        var cleanableBytes = 0L
        var staleCount = 0

        val voiceAsrDir = File(cache, "voice-asr")
        voiceAsrDir.listFiles()?.forEach { child ->
            val sz = if (child.isDirectory) dirSize(child) else child.length()
            if (child.isDirectory && child.name == activeSha) {
                runtimeBytes += sz
            } else {
                cleanableBytes += sz
                staleCount++
            }
        }
        for (tempName in listOf("updates", "calibration")) {
            val d = File(cache, tempName)
            val sz = dirSize(d)
            if (sz > 0L) {
                cleanableBytes += sz
                staleCount++
            }
        }
        return StorageSummary(userBytes, modelBytes, runtimeBytes, cleanableBytes, staleCount)
    }

    /** Safely deletes obsolete versioned ASR caches and temporary update/calibration files. */
    fun cleanStaleCaches(context: Context): Pair<Int, Long> {
        val appCtx = context.applicationContext
        val cache = appCtx.cacheDir
        val activeSha = currentAsrSha(appCtx)
        var removed = 0
        var freed = 0L

        val voiceAsrDir = File(cache, "voice-asr")
        voiceAsrDir.listFiles()?.forEach { child ->
            if (!(child.isDirectory && child.name == activeSha)) {
                val sz = if (child.isDirectory) dirSize(child) else child.length()
                if (runCatching { child.deleteRecursively() }.getOrDefault(false)) {
                    removed++
                    freed += sz
                }
            }
        }
        for (tempName in listOf("updates", "calibration")) {
            val d = File(cache, tempName)
            d.listFiles()?.forEach { child ->
                val sz = if (child.isDirectory) dirSize(child) else child.length()
                if (runCatching { child.deleteRecursively() }.getOrDefault(false)) {
                    removed++
                    freed += sz
                }
            }
        }
        return removed to freed
    }

    /** Builds the cross-platform `.ntbackup.json` payload compatible with Windows Go desktop builds. */
    fun exportBackupJson(settings: Settings, templates: AcousticTemplateStore, runtime: SubTimerRuntime): String {
        val root = JSONObject()
        root.put("format", BACKUP_FORMAT)
        root.put("version", BACKUP_VERSION)
        root.put("exportedAt", SimpleDateFormat("yyyy-MM-dd'T'HH:mm:ssXXX", Locale.US).format(Date()))
        root.put("platform", "android")

        val vpArr = JSONArray()
        for (t in templates.list()) vpArr.put(AcousticTemplateStore.templateToJson(t))
        root.put("voiceTemplates", vpArr)

        val kw = OverridesCodec.decodeCustomKeywords(settings.subTimerCustomKeywordsJson)
        val nOvs = OverridesCodec.decodeNinjaOverrides(settings.subTimerNinjaOverridesJson)
        val sOvs = OverridesCodec.decodeScrollOverrides(settings.subTimerScrollOverridesJson)
        val smOvs = OverridesCodec.decodeSummonOverrides(settings.subTimerSummonOverridesJson)
        val customSums = OverridesCodec.decodeStringList(settings.subTimerCustomSummonsJson)

        val st = JSONObject()
        st.put("selectedScroll", settings.subTimerScroll)
        st.put("leadTimeEnabled", settings.subTimerLeadEnabled)
        st.put("leadTimeSeconds", settings.subTimerLeadSeconds)
        st.put("summonSec", settings.subTimerSummonSec)
        st.put("customSkill1Keywords", JSONArray(kw.skill1))
        st.put("customSkill2Keywords", JSONArray(kw.skill2))
        st.put("customScrollKeywords", JSONArray(kw.scroll))
        st.put("customSummonKeywords", JSONArray(kw.summon))
        st.put("customResetKeywords", JSONArray(kw.reset))
        st.put("customSummons", JSONArray(customSums))
        st.put("starredScrolls", JSONArray(runtime.starredScrolls()))
        st.put("starredScrollsInit", true)
        st.put("starredSummons", JSONArray(runtime.starredSummons()))
        st.put("starredSummonsInit", true)
        st.put("starredNinjas", JSONArray(runtime.starredNinjas()))
        if (nOvs.isNotEmpty()) st.put("ninjaOverrides", JSONObject(OverridesCodec.encodeNinjaOverrides(nOvs)))
        if (sOvs.isNotEmpty()) st.put("scrollOverrides", JSONObject(OverridesCodec.encodeScrollOverrides(sOvs)))
        if (smOvs.isNotEmpty()) st.put("summonOverrides", JSONObject(OverridesCodec.encodeSummonOverrides(smOvs)))
        root.put("subTimer", st)
        return root.toString(2)
    }

    /** Imports either a `.ntbackup.json` bundle (from Windows or Android) or a raw `voice_templates.json`. */
    fun importBackupJson(
        rawJson: String,
        settings: Settings,
        runtime: SubTimerRuntime,
    ): Result<BackupImportResult> = runCatching {
        val trimmed = rawJson.trim()
        if (trimmed.isEmpty()) throw IllegalArgumentException("备份文件为空")

        val enhance: ((FloatArray) -> FloatArray)? = if (runtime.isVoiceRunning()) {
            { pcm -> runtime.enhanceAudio(pcm) }
        } else null

        if (trimmed.startsWith("{")) {
            val root = JSONObject(trimmed)
            if (root.optString("format") == BACKUP_FORMAT) {
                val vpArr = root.optJSONArray("voiceTemplates")
                val incomingTpls = if (vpArr != null) AcousticTemplateStore.parseTemplateArray(vpArr) else emptyList()
                val addedVP = runtime.templates.mergeTemplates(incomingTpls, enhance)

                var mergedCustomSumCount = 0
                val st = root.optJSONObject("subTimer")
                if (st != null) {
                    val scroll = st.optString("selectedScroll", "").trim()
                    if (scroll.isNotEmpty()) settings.subTimerScroll = scroll
                    val sumSec = st.optDouble("summonSec", 0.0)
                    if (sumSec.isFinite() && sumSec in 1.0..120.0) settings.subTimerSummonSec = sumSec
                    val leadSec = st.optDouble("leadTimeSeconds", 0.0)
                    if (leadSec.isFinite() && leadSec in 0.0..10.0 && st.has("leadTimeEnabled")) {
                        settings.subTimerLeadEnabled = st.optBoolean("leadTimeEnabled", settings.subTimerLeadEnabled)
                        if (leadSec > 0) settings.subTimerLeadSeconds = leadSec
                    }

                    val curKw = OverridesCodec.decodeCustomKeywords(settings.subTimerCustomKeywordsJson)
                    val mergedKw = CustomKeywords(
                        skill1 = mergeUnique(curKw.skill1, st.optStrList("customSkill1Keywords")),
                        skill2 = mergeUnique(curKw.skill2, st.optStrList("customSkill2Keywords")),
                        scroll = mergeUnique(curKw.scroll, st.optStrList("customScrollKeywords")),
                        summon = mergeUnique(curKw.summon, st.optStrList("customSummonKeywords")),
                        reset = mergeUnique(curKw.reset, st.optStrList("customResetKeywords")),
                    )
                    settings.subTimerCustomKeywordsJson = OverridesCodec.encodeCustomKeywords(mergedKw)

                    val curSums = OverridesCodec.decodeStringList(settings.subTimerCustomSummonsJson)
                    val incSums = st.optStrList("customSummons")
                    val mergedSums = mergeUnique(curSums, incSums)
                    mergedCustomSumCount = mergedSums.size - curSums.size
                    settings.subTimerCustomSummonsJson = OverridesCodec.encodeStringList(mergedSums)

                    val incStarScroll = st.optStrList("starredScrolls")
                    if (st.optBoolean("starredScrollsInit", false) || incStarScroll.isNotEmpty()) {
                        settings.subTimerStarredScrollsJson = OverridesCodec.encodeStringList(mergeUnique(runtime.starredScrolls(), incStarScroll))
                        settings.subTimerStarredScrollsInit = true
                    }
                    val incStarSum = st.optStrList("starredSummons")
                    if (st.optBoolean("starredSummonsInit", false) || incStarSum.isNotEmpty()) {
                        settings.subTimerStarredSummonsJson = OverridesCodec.encodeStringList(mergeUnique(runtime.starredSummons(), incStarSum))
                        settings.subTimerStarredSummonsInit = true
                    }
                    val incStarNinja = st.optStrList("starredNinjas")
                    if (incStarNinja.isNotEmpty()) {
                        settings.subTimerStarredNinjasJson = OverridesCodec.encodeStringList(mergeUnique(runtime.starredNinjas(), incStarNinja))
                    }

                    st.optJSONObject("ninjaOverrides")?.let { no ->
                        val cur = OverridesCodec.decodeNinjaOverrides(settings.subTimerNinjaOverridesJson)
                        cur.putAll(OverridesCodec.decodeNinjaOverrides(no.toString()))
                        settings.subTimerNinjaOverridesJson = OverridesCodec.encodeNinjaOverrides(cur)
                    }
                    st.optJSONObject("scrollOverrides")?.let { so ->
                        val cur = OverridesCodec.decodeScrollOverrides(settings.subTimerScrollOverridesJson)
                        cur.putAll(OverridesCodec.decodeScrollOverrides(so.toString()))
                        settings.subTimerScrollOverridesJson = OverridesCodec.encodeScrollOverrides(cur)
                    }
                    st.optJSONObject("summonOverrides")?.let { smo ->
                        val cur = OverridesCodec.decodeSummonOverrides(settings.subTimerSummonOverridesJson)
                        cur.putAll(OverridesCodec.decodeSummonOverrides(smo.toString()))
                        settings.subTimerSummonOverridesJson = OverridesCodec.encodeSummonOverrides(cur)
                    }
                }
                runtime.reloadFromSettings()
                return@runCatching BackupImportResult(addedVP, mergedCustomSumCount.coerceAtLeast(0))
            }
        }

        // Fallback: allow directly importing a bare voice_templates.json!
        val bare = AcousticTemplateStore.parseTemplatesJson(trimmed)
        if (bare.isEmpty()) throw IllegalArgumentException("无效的备份文件（请选择 .ntbackup.json 或 voice_templates.json）")
        val addedVP = runtime.templates.mergeTemplates(bare, enhance)
        BackupImportResult(addedVP, 0)
    }

    fun formatBytes(n: Long): String {
        if (n <= 0L) return "0 KB"
        if (n < 1024L * 1024L) {
            val kb = n / 1024.0
            return if (kb < 1.0) "< 1 KB" else "${kb.toInt()} KB"
        }
        val mb = n / (1024.0 * 1024.0)
        return if (mb >= 100.0) "${mb.toInt()} MB" else String.format(Locale.US, "%.1f MB", mb)
    }

    private fun dirSize(root: File): Long {
        if (!root.exists()) return 0L
        if (root.isFile) return root.length()
        var total = 0L
        val stack = ArrayDeque<File>()
        stack.add(root)
        while (stack.isNotEmpty()) {
            val cur = stack.removeLast()
            cur.listFiles()?.forEach { child ->
                if (child.isDirectory) stack.add(child) else total += child.length()
            }
        }
        return total
    }

    private fun JSONObject.optStrList(key: String): List<String> {
        val arr = optJSONArray(key) ?: return emptyList()
        val out = ArrayList<String>(arr.length())
        for (i in 0 until arr.length()) {
            val s = arr.optString(i).trim()
            if (s.isNotEmpty()) out += s
        }
        return out
    }

    private fun mergeUnique(a: List<String>, b: List<String>): List<String> {
        val seen = HashSet<String>()
        val out = ArrayList<String>(a.size + b.size)
        for (src in listOf(a, b)) {
            for (raw in src) {
                val t = raw.trim()
                if (t.isNotEmpty() && seen.add(t.lowercase(Locale.US))) out += t
            }
        }
        return out
    }
}
