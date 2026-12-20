package com.narutotimer.subtimer

import android.content.Context
import android.util.Base64
import android.util.Log
import org.json.JSONArray
import org.json.JSONObject
import java.io.ByteArrayInputStream
import java.io.ByteArrayOutputStream
import java.io.File
import java.io.FileOutputStream
import java.text.SimpleDateFormat
import java.util.Date
import java.util.Locale
import java.util.zip.GZIPInputStream
import java.util.zip.GZIPOutputStream
import kotlin.math.PI
import kotlin.math.abs
import kotlin.math.cos
import kotlin.math.floor
import kotlin.math.ln
import kotlin.math.log10
import kotlin.math.max
import kotlin.math.min
import kotlin.math.pow
import kotlin.math.roundToInt
import kotlin.math.sin
import kotlin.math.sqrt

data class AcousticTemplate(
    val id: String,
    val version: Int = AcousticTemplateStore.CURRENT_FEATURE_VERSION,
    val targetKind: VoiceCommandKind,
    val scrollName: String,
    val label: String,
    val heardText: String,
    val numFrames: Int,
    val dim: Int,
    val features: FloatArray,
    val rawPcm16Gz: String = "",
    val rawSampleRate: Int = 0,
    val createdAt: String = "",
)

data class AcousticMatch(
    val template: AcousticTemplate,
    val command: VoiceCommand,
    val similarity: Double,
    val margin: Double,
    val sampleHits: Int = 1,
)

data class AcousticScoreReport(
    val matched: Boolean = false,
    val match: AcousticMatch? = null,
    val topLabel: String = "",
    val topSim: Double = 0.0,
    val runnerUpSim: Double = -2.0,
)

/**
 * Pure-Kotlin personal acoustic voiceprint matcher mirroring Go internal/voice/acoustic.go:
 *   - Immutable source master: rawPcm16Gz (trimmed 16 kHz int16 LE gzipped PCM, ~15-22 KB) so
 *     future denoiser/extractor upgrades silently re-extract features with ZERO re-recording.
 *   - Regenerable v2 features: GTCRN-denoised, 42 dB dynamic-range clamped, utterance-CMVN
 *     13-MFCC + 13-Delta -> Per-frame L2 norm -> Sakoe-Chiba Band Cosine-DTW (< 2 ms CPU).
 *   - Atomic save + rolling .bak recovery + corrupt quarantine + Windows↔Android JSON compatibility.
 */
class AcousticTemplateStore(context: Context) {
    private val file = File(context.applicationContext.filesDir, "voice_templates.json")
    private val bakFile = File(context.applicationContext.filesDir, "voice_templates.json.bak")
    private val lock = Any()
    private val templates = ArrayList<AcousticTemplate>()

    @Volatile var recoveredFrom: String = ""
        private set

    init {
        load()
    }

    fun count(): Int = synchronized(lock) { templates.size }

    fun rawMasterCount(): Int = synchronized(lock) { templates.count { it.rawPcm16Gz.isNotBlank() } }

    fun countForTarget(kind: VoiceCommandKind, itemKey: String): Int = synchronized(lock) {
        templates.count { it.targetKind == kind && it.scrollName == itemKey }
    }

    fun list(): List<AcousticTemplate> = synchronized(lock) { templates.toList() }

    fun summaryText(): String = synchronized(lock) {
        if (templates.isEmpty()) {
            return@synchronized "已录制声学模板：暂无（建议先给常用的「霸体 / 解术·散 / 通灵 / 螃蟹 / 熊猫」各连录 2 遍）"
        }
        val counts = LinkedHashMap<String, Int>()
        var rawCnt = 0
        for (t in templates) {
            counts[t.label] = (counts[t.label] ?: 0) + 1
            if (t.rawPcm16Gz.isNotBlank()) rawCnt++
        }
        val joined = counts.entries.joinToString("、") { "${it.key}×${it.value}" }
        "已录 ${templates.size} 条词声纹（含防重录母带 $rawCnt 条）：$joined"
    }

    fun addFromSamples(
        samples: FloatArray,
        kind: VoiceCommandKind,
        scrollName: String,
        label: String,
        heardText: String,
    ): Result<AcousticTemplate> = addFromSamplesWithRaw(samples, samples, kind, scrollName, label, heardText)

    fun addFromSamplesWithRaw(
        rawSamples: FloatArray,
        denoisedSamples: FloatArray,
        kind: VoiceCommandKind,
        itemKey: String,
        label: String,
        heardText: String,
    ): Result<AcousticTemplate> {
        val featInput = if (denoisedSamples.isNotEmpty()) denoisedSamples else rawSamples
        val extracted = extractFeatures(featInput) ?: return Result.failure(
            IllegalArgumentException("语音过短或声音过小，请靠近麦克风清晰读一遍"),
        )
        val (feats, nFrames) = extracted
        val cleanLabel = label.ifEmpty { itemKey.ifEmpty { kind.name } }
        val rawEnc = if (rawSamples.size >= FRAME_LEN) encodeRawAudioPcm16Gz(rawSamples) else ""
        val nowStr = SimpleDateFormat("yyyy-MM-dd HH:mm:ss", Locale.US).format(Date())
        val tpl = AcousticTemplate(
            id = "tpl_${System.nanoTime()}",
            version = CURRENT_FEATURE_VERSION,
            targetKind = kind,
            scrollName = itemKey,
            label = cleanLabel,
            heardText = heardText.trim(),
            numFrames = nFrames,
            dim = FEAT_DIM,
            features = feats,
            rawPcm16Gz = rawEnc,
            rawSampleRate = if (rawEnc.isNotEmpty()) SAMPLE_RATE else 0,
            createdAt = nowStr,
        )
        synchronized(lock) {
            val same = templates.count { it.targetKind == kind && it.scrollName == itemKey }
            if (same >= 5) {
                val idx = templates.indexOfFirst { it.targetKind == kind && it.scrollName == itemKey }
                if (idx >= 0) templates.removeAt(idx)
            }
            templates += tpl
            saveLocked()
        }
        return Result.success(tpl)
    }

    /** Silently re-extracts features from stored raw audio masters whenever algorithm version bumps. */
    fun migrateFeatures(enhance: ((FloatArray) -> FloatArray)? = null): Int {
        val snap = synchronized(lock) { templates.toList() }
        val updates = HashMap<String, Pair<FloatArray, Int>>()
        for (t in snap) {
            val needs = t.version < CURRENT_FEATURE_VERSION ||
                t.numFrames < MIN_FRAMES ||
                t.dim != FEAT_DIM ||
                t.features.size != t.numFrames * t.dim
            if (!needs || t.rawPcm16Gz.isBlank()) continue
            val raw = decodeRawAudioPcm16Gz(t.rawPcm16Gz) ?: continue
            val proc = enhance?.invoke(raw) ?: raw
            val ext = extractFeatures(proc) ?: continue
            updates[t.id] = ext
        }
        if (updates.isEmpty()) return 0
        var migrated = 0
        synchronized(lock) {
            for (i in templates.indices) {
                val fx = updates[templates[i].id] ?: continue
                templates[i] = templates[i].copy(
                    version = CURRENT_FEATURE_VERSION,
                    numFrames = fx.second,
                    dim = FEAT_DIM,
                    features = fx.first,
                )
                migrated++
            }
            if (migrated > 0) saveLocked()
        }
        return migrated
    }

    /** Merges cross-platform backup templates cleanly (deduplicates by ID, caps 5 per target). */
    fun mergeTemplates(incoming: List<AcousticTemplate>, enhance: ((FloatArray) -> FloatArray)? = null): Int {
        if (incoming.isEmpty()) return 0
        var added = 0
        synchronized(lock) {
            val existingIds = templates.map { it.id }.toHashSet()
            for (rawTpl in incoming) {
                if (rawTpl.targetKind == VoiceCommandKind.NONE) continue
                if (rawTpl.id.isNotEmpty() && rawTpl.id in existingIds) continue
                var tpl = rawTpl
                var hasFeats = tpl.numFrames >= MIN_FRAMES && tpl.dim == FEAT_DIM && tpl.features.size == tpl.numFrames * tpl.dim
                if ((!hasFeats || tpl.version < CURRENT_FEATURE_VERSION) && tpl.rawPcm16Gz.isNotBlank()) {
                    val pcm = decodeRawAudioPcm16Gz(tpl.rawPcm16Gz)
                    if (pcm != null) {
                        val proc = enhance?.invoke(pcm) ?: pcm
                        val ext = extractFeatures(proc)
                        if (ext != null) {
                            tpl = tpl.copy(
                                version = CURRENT_FEATURE_VERSION,
                                numFrames = ext.second,
                                dim = FEAT_DIM,
                                features = ext.first,
                            )
                            hasFeats = true
                        }
                    }
                }
                if (!hasFeats) continue
                if (tpl.id.isEmpty()) tpl = tpl.copy(id = "tpl_${System.nanoTime()}")
                val same = templates.count { it.targetKind == tpl.targetKind && it.scrollName == tpl.scrollName }
                if (same >= 5) {
                    val idx = templates.indexOfFirst { it.targetKind == tpl.targetKind && it.scrollName == tpl.scrollName }
                    if (idx >= 0) templates.removeAt(idx)
                }
                templates += tpl
                existingIds += tpl.id
                added++
            }
            if (added > 0) saveLocked()
        }
        return added
    }

    fun removeTarget(kind: VoiceCommandKind, itemKey: String): Int = synchronized(lock) {
        val before = templates.size
        templates.removeAll { it.targetKind == kind && it.scrollName == itemKey }
        val removed = before - templates.size
        if (removed > 0) saveLocked()
        removed
    }

    fun clearAll() = synchronized(lock) {
        templates.clear()
        saveLocked()
    }

    fun match(samples: FloatArray, minSim: Double = 0.66): AcousticMatch? =
        matchDetailed(samples, minSim).let { if (it.matched) it.match else null }

    fun matchDetailed(samples: FloatArray, minSim: Double = 0.66): AcousticScoreReport {
        val snap = synchronized(lock) {
            if (templates.isEmpty()) return AcousticScoreReport()
            templates.toList()
        }
        val extracted = extractFeatures(samples) ?: return AcousticScoreReport()
        val (qFeats, qFrames) = extracted

        class TargetAgg(
            var bestTpl: AcousticTemplate,
            var bestSim: Double = -2.0,
            var secondSim: Double = -2.0,
            var nearHits: Int = 0,
        )

        val aggByTarget = HashMap<Pair<VoiceCommandKind, String>, TargetAgg>()
        for (t in snap) {
            if (t.numFrames < MIN_FRAMES || t.dim != FEAT_DIM || t.features.size != t.numFrames * t.dim) continue
            val ratio = qFrames.toDouble() / t.numFrames.toDouble()
            if (ratio < 0.48 || ratio > 2.10) continue
            val sim = cosineDtwSimilarity(qFeats, qFrames, t.features, t.numFrames, FEAT_DIM)
            val key = t.targetKind to t.scrollName
            val ag = aggByTarget.getOrPut(key) { TargetAgg(t) }
            if (sim >= minSim - 0.08) ag.nearHits++
            if (sim > ag.bestSim) {
                ag.secondSim = ag.bestSim
                ag.bestSim = sim
                ag.bestTpl = t
            } else if (sim > ag.secondSim) {
                ag.secondSim = sim
            }
        }
        if (aggByTarget.isEmpty()) return AcousticScoreReport()

        // Group competing runner-up margin by effective action: all summons ("通灵", "螃蟹", "熊猫"...)
        // share the same fixed 20s SUMMON action so similar summon voiceprints never suppress each other!
        val bestByAction = HashMap<Pair<VoiceCommandKind, String>, AcousticMatch>()
        for (ag in aggByTarget.values) {
            var effSim = ag.bestSim
            if (ag.nearHits >= 2 && ag.secondSim >= minSim - 0.08) {
                effSim = min(0.995, ag.bestSim + 0.025)
            }
            val cmdScroll = if (ag.bestTpl.targetKind == VoiceCommandKind.SCROLL_NAMED) ag.bestTpl.scrollName else ""
            val cand = AcousticMatch(
                template = ag.bestTpl,
                command = VoiceCommand(ag.bestTpl.targetKind, cmdScroll, "${ag.bestTpl.label}(词声纹)"),
                similarity = effSim,
                margin = 1.0,
                sampleHits = ag.nearHits,
            )
            val actKey = ag.bestTpl.targetKind to cmdScroll
            val prev = bestByAction[actKey]
            if (prev == null || cand.similarity > prev.similarity) {
                bestByAction[actKey] = cand
            }
        }

        var best: AcousticMatch? = null
        var secondSim = -2.0
        for (cand in bestByAction.values) {
            if (best == null || cand.similarity > best.similarity) {
                if (best != null && best.similarity > secondSim) secondSim = best.similarity
                best = cand
            } else if (cand.similarity > secondSim) {
                secondSim = cand.similarity
            }
        }
        val win = best ?: return AcousticScoreReport()
        val req = if (win.template.numFrames < 22 && minSim < 0.72) 0.72 else minSim
        val margin = if (secondSim > -1.5) win.similarity - secondSim else 1.0
        val accepted = win.similarity >= req && (secondSim <= -1.5 || margin >= 0.05)
        return AcousticScoreReport(
            matched = accepted,
            match = if (accepted) win.copy(margin = margin) else null,
            topLabel = win.template.label,
            topSim = win.similarity,
            runnerUpSim = secondSim,
        )
    }

    private fun load() {
        synchronized(lock) {
            templates.clear()
            recoveredFrom = ""
            if (file.isFile) {
                val parsed = runCatching { parseTemplatesJson(file.readText(Charsets.UTF_8)) }.getOrNull()
                if (parsed != null) {
                    templates += parsed
                    return
                }
                // Quarantine corrupted file instead of overwriting it!
                runCatching {
                    val corrupt = File(file.parentFile, "${file.name}.corrupt-${System.currentTimeMillis() / 1000}")
                    file.renameTo(corrupt)
                }
            }
            if (bakFile.isFile) {
                val parsedBak = runCatching { parseTemplatesJson(bakFile.readText(Charsets.UTF_8)) }.getOrNull()
                if (parsedBak != null && parsedBak.isNotEmpty()) {
                    templates += parsedBak
                    recoveredFrom = "bak"
                    saveLocked()
                }
            }
        }
    }

    private fun saveLocked() {
        runCatching {
            val payload = encodeEnvelopeJson(templates)
            atomicWriteText(file, payload)
            atomicWriteText(bakFile, payload)
        }.onFailure { Log.w(TAG, "save voice_templates failed", it) }
    }

    companion object {
        private const val TAG = "AcousticTemplateStore"
        const val CURRENT_SCHEMA_VERSION = 3
        const val CURRENT_FEATURE_VERSION = 2
        private const val SAMPLE_RATE = 16000
        private const val MAX_RAW_MASTER_SAMPLES = SAMPLE_RATE * 3
        private const val FRAME_LEN = 400
        private const val HOP_LEN = 160
        private const val FFT_SIZE = 512
        private const val MEL_BINS = 26
        private const val MFCC_DIM = 13
        private const val FEAT_DIM = 26
        private const val MIN_FRAMES = 8

        private fun atomicWriteText(target: File, content: String) {
            target.parentFile?.mkdirs()
            val tmp = File(target.parentFile, "${target.name}.tmp-${System.nanoTime()}")
            FileOutputStream(tmp).use { fos ->
                fos.write(content.toByteArray(Charsets.UTF_8))
                fos.fd.sync()
            }
            if (!tmp.renameTo(target)) {
                target.writeText(content, Charsets.UTF_8)
                tmp.delete()
            }
        }

        fun parseKindAny(o: JSONObject): VoiceCommandKind {
            val nameField = o.optString("targetKindName", "").trim()
            if (nameField.isNotEmpty()) {
                parseKindCode(nameField).takeIf { it != VoiceCommandKind.NONE }?.let { return it }
            }
            val raw = o.opt("targetKind") ?: return VoiceCommandKind.NONE
            return when (raw) {
                is Number -> when (raw.toInt()) {
                    1 -> VoiceCommandKind.SKILL1
                    2 -> VoiceCommandKind.SKILL2
                    3 -> VoiceCommandKind.SCROLL
                    4 -> VoiceCommandKind.SCROLL_NAMED
                    5 -> VoiceCommandKind.SUMMON
                    6 -> VoiceCommandKind.RESET
                    else -> VoiceCommandKind.NONE
                }
                is String -> parseKindCode(raw)
                else -> VoiceCommandKind.NONE
            }
        }

        private fun parseKindCode(code: String): VoiceCommandKind = when (code.trim().uppercase(Locale.US)) {
            "SKILL1", "1" -> VoiceCommandKind.SKILL1
            "SKILL2", "2" -> VoiceCommandKind.SKILL2
            "SCROLL", "3" -> VoiceCommandKind.SCROLL
            "SCROLL_NAMED", "4" -> VoiceCommandKind.SCROLL_NAMED
            "SUMMON", "5" -> VoiceCommandKind.SUMMON
            "RESET", "6" -> VoiceCommandKind.RESET
            else -> VoiceCommandKind.NONE
        }

        fun kindToNumeric(kind: VoiceCommandKind): Int = when (kind) {
            VoiceCommandKind.SKILL1 -> 1
            VoiceCommandKind.SKILL2 -> 2
            VoiceCommandKind.SCROLL -> 3
            VoiceCommandKind.SCROLL_NAMED -> 4
            VoiceCommandKind.SUMMON -> 5
            VoiceCommandKind.RESET -> 6
            VoiceCommandKind.NONE -> 0
        }

        fun templateToJson(t: AcousticTemplate): JSONObject = JSONObject().apply {
            put("id", t.id)
            put("version", t.version)
            put("targetKind", kindToNumeric(t.targetKind))
            put("targetKindName", t.targetKind.name)
            if (t.scrollName.isNotEmpty()) put("scrollName", t.scrollName)
            put("label", t.label)
            if (t.heardText.isNotEmpty()) put("heardText", t.heardText)
            put("numFrames", t.numFrames)
            put("dim", t.dim)
            val fa = JSONArray()
            for (v in t.features) fa.put(v.toDouble())
            put("features", fa)
            if (t.rawPcm16Gz.isNotEmpty()) {
                put("rawPcm16Gz", t.rawPcm16Gz)
                put("rawSampleRate", if (t.rawSampleRate > 0) t.rawSampleRate else SAMPLE_RATE)
            }
            if (t.createdAt.isNotEmpty()) put("createdAt", t.createdAt)
        }

        fun encodeEnvelopeJson(list: List<AcousticTemplate>): String {
            val arr = JSONArray()
            for (t in list) arr.put(templateToJson(t))
            val env = JSONObject()
            env.put("schemaVersion", CURRENT_SCHEMA_VERSION)
            env.put("featureVersion", CURRENT_FEATURE_VERSION)
            env.put("updatedAt", SimpleDateFormat("yyyy-MM-dd'T'HH:mm:ssXXX", Locale.US).format(Date()))
            env.put("templates", arr)
            return env.toString()
        }

        fun parseTemplatesJson(text: String): List<AcousticTemplate> {
            val trimmed = text.trim()
            if (trimmed.isEmpty()) throw IllegalArgumentException("empty voice_templates")
            val arr = if (trimmed.startsWith("{")) {
                JSONObject(trimmed).optJSONArray("templates") ?: JSONArray()
            } else {
                JSONArray(trimmed)
            }
            return parseTemplateArray(arr)
        }

        fun parseTemplateArray(arr: JSONArray): List<AcousticTemplate> {
            val out = ArrayList<AcousticTemplate>(arr.length())
            for (i in 0 until arr.length()) {
                val o = arr.optJSONObject(i) ?: continue
                val kind = parseKindAny(o)
                if (kind == VoiceCommandKind.NONE) continue
                val nf = o.optInt("numFrames", 0)
                val dim = o.optInt("dim", 0)
                val fArr = o.optJSONArray("features")
                val feats = if (fArr != null && nf >= MIN_FRAMES && dim == FEAT_DIM && fArr.length() == nf * dim) {
                    FloatArray(fArr.length()) { idx -> fArr.optDouble(idx, 0.0).toFloat() }
                } else {
                    FloatArray(0)
                }
                val rawPcm = o.optString("rawPcm16Gz", "").trim()
                if (feats.isEmpty() && rawPcm.isEmpty()) continue
                out += AcousticTemplate(
                    id = o.optString("id").ifEmpty { "tpl_${System.nanoTime()}_$i" },
                    version = o.optInt("version", 1),
                    targetKind = kind,
                    scrollName = o.optString("scrollName"),
                    label = o.optString("label").ifEmpty { o.optString("scrollName").ifEmpty { kind.name } },
                    heardText = o.optString("heardText"),
                    numFrames = if (feats.isNotEmpty()) nf else 0,
                    dim = if (feats.isNotEmpty()) dim else FEAT_DIM,
                    features = feats,
                    rawPcm16Gz = rawPcm,
                    rawSampleRate = o.optInt("rawSampleRate", if (rawPcm.isNotEmpty()) SAMPLE_RATE else 0),
                    createdAt = o.optString("createdAt"),
                )
            }
            return out
        }

        fun encodeRawAudioPcm16Gz(samples: FloatArray): String {
            if (samples.size < FRAME_LEN) return ""
            val trimmed = trimAudioMaster(samples)
            val len = min(trimmed.size, MAX_RAW_MASTER_SAMPLES)
            if (len < FRAME_LEN) return ""
            val pcm = ByteArray(len * 2)
            for (i in 0 until len) {
                val v = trimmed[i].coerceIn(-1f, 1f)
                val s16 = (v * 32767.0f).roundToInt().coerceIn(-32768, 32767)
                pcm[i * 2] = (s16 and 0xFF).toByte()
                pcm[i * 2 + 1] = ((s16 ushr 8) and 0xFF).toByte()
            }
            val bos = ByteArrayOutputStream()
            GZIPOutputStream(bos).use { it.write(pcm) }
            return Base64.encodeToString(bos.toByteArray(), Base64.NO_WRAP)
        }

        fun decodeRawAudioPcm16Gz(encoded: String): FloatArray? = runCatching {
            val gzBytes = Base64.decode(encoded.trim(), Base64.DEFAULT)
            val pcm = GZIPInputStream(ByteArrayInputStream(gzBytes)).use { it.readBytes() }
            val n = min(pcm.size / 2, MAX_RAW_MASTER_SAMPLES)
            if (n < FRAME_LEN) return@runCatching null
            FloatArray(n) { i ->
                val lo = pcm[i * 2].toInt() and 0xFF
                val hi = pcm[i * 2 + 1].toInt()
                val s16 = (hi shl 8) or lo
                s16.toFloat() / 32768.0f
            }
        }.getOrNull()

        private fun trimAudioMaster(samples: FloatArray): FloatArray {
            val win = 160
            val n = samples.size
            if (n <= win * 4) return samples
            var peak = 0f
            for (s in samples) {
                val a = abs(s)
                if (a > peak) peak = a
            }
            if (peak < 1e-4f) return samples
            val thr = max(0.0025f, peak * 0.04f)
            var start = 0
            var i = 0
            while (i < n) {
                val end = min(n, i + win)
                var wp = 0f
                for (k in i until end) {
                    val a = abs(samples[k])
                    if (a > wp) wp = a
                }
                if (wp >= thr) {
                    start = i
                    break
                }
                i += win
            }
            var endPos = n
            i = n
            while (i > start) {
                val lo = max(start, i - win)
                var wp = 0f
                for (k in lo until i) {
                    val a = abs(samples[k])
                    if (a > wp) wp = a
                }
                if (wp >= thr) {
                    endPos = i
                    break
                }
                i -= win
            }
            val pad = 1920 // 120 ms margin
            start = max(0, start - pad)
            endPos = min(n, endPos + pad)
            return if (endPos - start >= FRAME_LEN) samples.copyOfRange(start, endPos) else samples
        }
        private const val MAX_FRAMES = 220

        private val hannWin = DoubleArray(FRAME_LEN) { i ->
            0.5 - 0.5 * cos(2.0 * PI * i / (FRAME_LEN - 1))
        }

        private class MelWeight(val bin: Int, val w: Double)

        private val melFilters: Array<List<MelWeight>> by lazy {
            fun hzToMel(hz: Double) = 2595.0 * log10(1.0 + hz / 700.0)
            fun melToHz(m: Double) = 700.0 * (10.0.pow(m / 2595.0) - 1.0)
            val low = hzToMel(80.0)
            val high = hzToMel(7600.0)
            val pts = IntArray(MEL_BINS + 2) { i ->
                val mel = low + (high - low) * i / (MEL_BINS + 1)
                floor((FFT_SIZE + 1) * melToHz(mel) / SAMPLE_RATE).toInt().coerceIn(0, FFT_SIZE / 2)
            }
            Array(MEL_BINS) { m ->
                val l = pts[m]
                val c = max(pts[m + 1], l + 1)
                val r = max(pts[m + 2], c + 1)
                val ws = ArrayList<MelWeight>()
                for (k in l..min(r, FFT_SIZE / 2)) {
                    val w = if (k < c) (k - l).toDouble() / (c - l) else (r - k).toDouble() / (r - c)
                    if (w > 0.0) ws += MelWeight(k, w)
                }
                ws
            }
        }

        private val dctMatrix: Array<DoubleArray> by lazy {
            val scale = sqrt(2.0 / MEL_BINS)
            Array(MFCC_DIM) { c ->
                val k = (c + 1).toDouble()
                DoubleArray(MEL_BINS) { m -> scale * cos(PI * k * (m + 0.5) / MEL_BINS) }
            }
        }

        fun extractFeatures(samples: FloatArray): Pair<FloatArray, Int>? {
            val trimmed = trimEndpoints(samples) ?: return null
            if (trimmed.size < FRAME_LEN + HOP_LEN * MIN_FRAMES) return null
            val numFrames = min(MAX_FRAMES, 1 + (trimmed.size - FRAME_LEN) / HOP_LEN)
            if (numFrames < MIN_FRAMES) return null

            val logMelFrames = Array(numFrames) { DoubleArray(MEL_BINS) }
            var peakLogMel = -1e9
            val re = DoubleArray(FFT_SIZE)
            val im = DoubleArray(FFT_SIZE)

            for (f in 0 until numFrames) {
                val start = f * HOP_LEN
                re.fill(0.0)
                im.fill(0.0)
                var prev = if (start > 0) trimmed[start - 1].toDouble() else 0.0
                for (i in 0 until FRAME_LEN) {
                    val cur = trimmed[start + i].toDouble()
                    re[i] = (cur - 0.97 * prev) * hannWin[i]
                    prev = cur
                }
                fft512(re, im)
                val row = logMelFrames[f]
                for (m in 0 until MEL_BINS) {
                    var e = 1e-10
                    for (mw in melFilters[m]) {
                        val r = re[mw.bin]
                        val ii = im[mw.bin]
                        e += (r * r + ii * ii) * mw.w
                    }
                    val lm = ln(e)
                    row[m] = lm
                    if (lm > peakLogMel) peakLogMel = lm
                }
            }

            // Whisper-style 42 dB dynamic-range clamping so noisy inter-syllable pauses never distort CMVN.
            val floorLogMel = peakLogMel - 9.5
            val static = Array(numFrames) { DoubleArray(MFCC_DIM) }
            for (f in 0 until numFrames) {
                val lm = logMelFrames[f]
                for (m in 0 until MEL_BINS) {
                    if (lm[m] < floorLogMel) lm[m] = floorLogMel
                }
                for (c in 0 until MFCC_DIM) {
                    var sum = 0.0
                    val row = dctMatrix[c]
                    for (m in 0 until MEL_BINS) sum += row[m] * lm[m]
                    static[f][c] = sum
                }
            }

            val raw = DoubleArray(numFrames * FEAT_DIM)
            val mean = DoubleArray(FEAT_DIM)
            val sq = DoubleArray(FEAT_DIM)
            for (f in 0 until numFrames) {
                val base = f * FEAT_DIM
                val fm2 = max(0, f - 2)
                val fm1 = max(0, f - 1)
                val fp1 = min(numFrames - 1, f + 1)
                val fp2 = min(numFrames - 1, f + 2)
                for (c in 0 until MFCC_DIM) {
                    val v = static[f][c]
                    raw[base + c] = v
                    mean[c] += v
                    sq[c] += v * v
                    val dv = (2.0 * (static[fp2][c] - static[fm2][c]) + (static[fp1][c] - static[fm1][c])) / 10.0
                    raw[base + MFCC_DIM + c] = dv
                    mean[MFCC_DIM + c] += dv
                    sq[MFCC_DIM + c] += dv * dv
                }
            }

            val invN = 1.0 / numFrames
            val invStd = DoubleArray(FEAT_DIM) { d ->
                mean[d] *= invN
                val variance = sq[d] * invN - mean[d] * mean[d]
                if (variance < 1e-6) 1.0 else 1.0 / sqrt(variance)
            }

            val out = FloatArray(numFrames * FEAT_DIM)
            for (f in 0 until numFrames) {
                val base = f * FEAT_DIM
                var normSq = 0.0
                for (d in 0 until FEAT_DIM) {
                    var v = (raw[base + d] - mean[d]) * invStd[d]
                    if (d >= MFCC_DIM) v *= 0.75
                    raw[base + d] = v
                    normSq += v * v
                }
                val invNorm = 1.0 / sqrt(normSq + 1e-12)
                for (d in 0 until FEAT_DIM) {
                    out[base + d] = ((raw[base + d] * invNorm * 10000.0).roundToInt() / 10000.0).toFloat()
                }
            }
            return out to numFrames
        }

        /** Strips excess outer dead silence while preserving 140 ms context on both ends for fast GTCRN denoising. */
        fun trimForDenoiser(samples: FloatArray): FloatArray {
            if (samples.size < SAMPLE_RATE / 2) return samples
            val nHops = samples.size / HOP_LEN
            val rms = DoubleArray(nHops)
            var peak = 0.0
            for (h in 0 until nHops) {
                val s0 = h * HOP_LEN
                var sum = 0.0
                for (i in s0 until s0 + HOP_LEN) {
                    val v = samples[i].toDouble()
                    sum += v * v
                }
                val r = sqrt(sum / HOP_LEN)
                rms[h] = r
                if (r > peak) peak = r
            }
            if (peak < 0.004) return samples
            val sorted = rms.copyOf().also { it.sort() }
            var floor = sorted[nHops * 5 / 100]
            if (floor > peak * 0.25) floor = 0.0
            val thresh = max(0.005, floor + (peak - floor) * 0.10)
            var first = 0
            var last = nHops - 1
            while (first < nHops && rms[first] < thresh) first++
            while (last > first && rms[last] < thresh) last--
            if (first >= last) return samples
            first = max(0, first - 14)
            last = min(nHops - 1, last + 14)
            val end = min(samples.size, (last + 1) * HOP_LEN)
            return samples.copyOfRange(first * HOP_LEN, end)
        }

        private fun trimEndpoints(samples: FloatArray): FloatArray? {
            if (samples.size < HOP_LEN * 4) return null
            val nHops = samples.size / HOP_LEN
            val rms = DoubleArray(nHops)
            var peak = 0.0
            for (h in 0 until nHops) {
                val s0 = h * HOP_LEN
                var sum = 0.0
                for (i in s0 until s0 + HOP_LEN) {
                    val v = samples[i].toDouble()
                    sum += v * v
                }
                val r = sqrt(sum / HOP_LEN)
                rms[h] = r
                if (r > peak) peak = r
            }
            if (peak < 0.004) return null
            val sorted = rms.copyOf().also { it.sort() }
            var noiseFloor = sorted[nHops * 5 / 100]
            if (noiseFloor > peak * 0.25) noiseFloor = 0.0
            if (peak - noiseFloor < 0.005) return null
            val thresh = max(0.006, noiseFloor + (peak - noiseFloor) * 0.12)
            var first = 0
            var last = nHops - 1
            while (first < nHops && rms[first] < thresh) first++
            while (last > first && rms[last] < thresh) last--
            if (first >= last) return null
            first = max(0, first - 3)
            last = min(nHops - 1, last + 3)
            val end = min(samples.size, (last + 1) * HOP_LEN)
            return samples.copyOfRange(first * HOP_LEN, end)
        }

        private fun cosineDtwSimilarity(a: FloatArray, n: Int, b: FloatArray, m: Int, dim: Int): Double {
            val diff = abs(n - m)
            val band = max(max(6, (0.28 * max(n, m)).toInt()), diff + 2)
            val inf = 1e9
            var prev = DoubleArray(m + 1) { inf }
            var curr = DoubleArray(m + 1) { inf }
            prev[0] = 0.0
            for (i in 1..n) {
                curr.fill(inf)
                val center = (i * m) / n
                val jStart = max(1, center - band)
                val jEnd = min(m, center + band)
                val aOff = (i - 1) * dim
                for (j in jStart..jEnd) {
                    val bOff = (j - 1) * dim
                    var dot = 0.0
                    for (d in 0 until dim) dot += a[aOff + d] * b[bOff + d]
                    val dist = max(0.0, 1.0 - dot)
                    val cDiag = prev[j - 1] + 2.0 * dist
                    val cUp = prev[j] + dist
                    val cLeft = curr[j - 1] + dist
                    curr[j] = min(cDiag, min(cUp, cLeft))
                }
                val tmp = prev
                prev = curr
                curr = tmp
            }
            if (prev[m] >= inf * 0.5) return -1.0
            return 1.0 - prev[m] / (n + m)
        }

        private fun fft512(re: DoubleArray, im: DoubleArray) {
            val n = FFT_SIZE
            var j = 0
            for (i in 1 until n) {
                var bit = n shr 1
                while (j and bit != 0) {
                    j = j xor bit
                    bit = bit shr 1
                }
                j = j xor bit
                if (i < j) {
                    val tr = re[i]; re[i] = re[j]; re[j] = tr
                    val ti = im[i]; im[i] = im[j]; im[j] = ti
                }
            }
            var len = 2
            while (len <= n) {
                val ang = -2.0 * PI / len
                val wLenRe = cos(ang)
                val wLenIm = sin(ang)
                val half = len shr 1
                var i = 0
                while (i < n) {
                    var wRe = 1.0
                    var wIm = 0.0
                    for (k in 0 until half) {
                        val uRe = re[i + k]
                        val uIm = im[i + k]
                        val vRe = re[i + k + half] * wRe - im[i + k + half] * wIm
                        val vIm = re[i + k + half] * wIm + im[i + k + half] * wRe
                        re[i + k] = uRe + vRe
                        im[i + k] = uIm + vIm
                        re[i + k + half] = uRe - vRe
                        im[i + k + half] = uIm - vIm
                        val nRe = wRe * wLenRe - wIm * wLenIm
                        wIm = wRe * wLenIm + wIm * wLenRe
                        wRe = nRe
                    }
                    i += len
                }
                len = len shl 1
            }
        }
    }
}
