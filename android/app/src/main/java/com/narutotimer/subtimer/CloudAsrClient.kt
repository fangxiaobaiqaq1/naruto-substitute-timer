package com.narutotimer.subtimer

import android.annotation.SuppressLint
import android.content.Context
import android.media.AudioAttributes
import android.media.AudioFormat
import android.media.AudioManager
import android.media.AudioRecord
import android.media.AudioTrack
import android.media.MediaRecorder
import android.util.Base64
import org.json.JSONArray
import org.json.JSONObject
import java.io.ByteArrayOutputStream
import java.io.DataOutputStream
import java.net.HttpURLConnection
import java.net.URL
import java.util.Locale
import kotlin.math.PI
import kotlin.math.abs
import kotlin.math.min
import kotlin.math.roundToInt
import kotlin.math.sin
import kotlin.math.sqrt
import kotlin.math.tanh

data class CloudProviderPreset(
    val id: String,
    val label: String,
    val protocol: String, // "openai_multipart", "chat_audio", or "auto"
    val defaultUrl: String,
    val defaultModel: String,
    val consoleHint: String,
)

data class CloudAsrConfig(
    val provider: String = "siliconflow",
    val url: String = "",
    val apiKey: String = "",
    val model: String = "",
    val language: String = "zh",
)

data class AuditionStats(
    val peak: Float,
    val rms: Float,
    val advice: String,
)

/**
 * Optional BYOK (Bring Your Own Key) Cloud ASR client mirroring Go internal/voice/cloud.go,
 * plus pure-Android AudioTrack/AudioRecord audition & playback helpers.
 * Local offline models always remain the default; cloud expansion is strictly opt-in.
 */
class CloudAsrClient private constructor(val cfg: CloudAsrConfig) {
    private val useChatAudio: Boolean =
        cfg.url.trimEnd('/').lowercase(Locale.US).endsWith("/chat/completions") ||
            (findPreset(cfg.provider).protocol == "chat_audio" &&
                !cfg.url.lowercase(Locale.US).contains("/audio/transcriptions"))

    fun transcribe(samples: FloatArray, extraHotwords: String = ""): Result<String> = runCatching {
        if (samples.size < 800) return@runCatching ""
        val trimmed = AcousticTemplateStore.trimForDenoiser(samples)
        val wav = encodeWav16kMono(trimmed)
        val prompt = buildString {
            append(DEFAULT_NARUTO_HOTWORDS)
            if (extraHotwords.isNotBlank()) {
                append(' ')
                append(extraHotwords.trim())
            }
        }
        if (useChatAudio) transcribeChatAudio(wav, prompt) else transcribeOpenAiMultipart(wav, prompt)
    }

    fun testConnection(): Result<Long> = runCatching {
        val clip = FloatArray(6400) { i -> (0.01 * sin(2.0 * PI * 440.0 * i / 16000.0)).toFloat() }
        val t0 = System.nanoTime()
        transcribe(clip).getOrThrow()
        (System.nanoTime() - t0) / 1_000_000L
    }

    private fun transcribeOpenAiMultipart(wav: ByteArray, prompt: String): String {
        val boundary = "----NarutoTimerASR${System.nanoTime()}"
        val bos = ByteArrayOutputStream(wav.size + 1024)
        val out = DataOutputStream(bos)

        fun writeField(name: String, value: String) {
            out.writeBytes("--$boundary\r\n")
            out.writeBytes("Content-Disposition: form-data; name=\"$name\"\r\n\r\n")
            out.write(value.toByteArray(Charsets.UTF_8))
            out.writeBytes("\r\n")
        }

        out.writeBytes("--$boundary\r\n")
        out.writeBytes("Content-Disposition: form-data; name=\"file\"; filename=\"speech.wav\"\r\n")
        out.writeBytes("Content-Type: audio/wav\r\n\r\n")
        out.write(wav)
        out.writeBytes("\r\n")
        writeField("model", cfg.model)
        val lang = cloudLangCode(cfg.language)
        if (lang.isNotEmpty()) writeField("language", lang)
        if (prompt.isNotEmpty() && cfg.provider != "siliconflow") {
            writeField("prompt", prompt)
        }
        out.writeBytes("--$boundary--\r\n")
        out.flush()

        val conn = (URL(cfg.url).openConnection() as HttpURLConnection).apply {
            requestMethod = "POST"
            connectTimeout = 2800
            readTimeout = 3500
            doOutput = true
            setRequestProperty("Authorization", "Bearer ${cfg.apiKey}")
            setRequestProperty("Content-Type", "multipart/form-data; boundary=$boundary")
        }
        try {
            conn.outputStream.use { it.write(bos.toByteArray()) }
            val code = conn.responseCode
            val stream = if (code in 200..299) conn.inputStream else (conn.errorStream ?: conn.inputStream)
            val body = stream?.bufferedReader(Charsets.UTF_8)?.use { it.readText() }.orEmpty()
            if (code !in 200..299) throw IllegalStateException(formatHttpError(code, body))
            val trimmed = body.trim()
            if (!trimmed.startsWith("{")) return cleanTranscript(trimmed)
            return cleanTranscript(JSONObject(trimmed).optString("text", ""))
        } finally {
            conn.disconnect()
        }
    }

    private fun transcribeChatAudio(wav: ByteArray, prompt: String): String {
        val dataUri = "data:audio/wav;base64," + Base64.encodeToString(wav, Base64.NO_WRAP)
        val payload = JSONObject().apply {
            put("model", cfg.model)
            put(
                "messages",
                JSONArray().apply {
                    put(JSONObject().apply {
                        put("role", "system")
                        put("content", prompt)
                    })
                    put(JSONObject().apply {
                        put("role", "user")
                        put("content", JSONArray().apply {
                            put(JSONObject().apply {
                                put("type", "input_audio")
                                put("input_audio", JSONObject().apply { put("data", dataUri) })
                            })
                        })
                    })
                },
            )
            put(
                "asr_options",
                JSONObject().apply {
                    put("enable_itn", true)
                    val lang = cloudLangCode(cfg.language)
                    if (lang.isNotEmpty()) put("language", lang)
                },
            )
        }

        val conn = (URL(cfg.url).openConnection() as HttpURLConnection).apply {
            requestMethod = "POST"
            connectTimeout = 2800
            readTimeout = 3500
            doOutput = true
            setRequestProperty("Authorization", "Bearer ${cfg.apiKey}")
            setRequestProperty("Content-Type", "application/json; charset=utf-8")
        }
        try {
            conn.outputStream.use { it.write(payload.toString().toByteArray(Charsets.UTF_8)) }
            val code = conn.responseCode
            val stream = if (code in 200..299) conn.inputStream else (conn.errorStream ?: conn.inputStream)
            val body = stream?.bufferedReader(Charsets.UTF_8)?.use { it.readText() }.orEmpty()
            if (code !in 200..299) throw IllegalStateException(formatHttpError(code, body))
            val obj = JSONObject(body)
            val choices = obj.optJSONArray("choices")
            if (choices != null && choices.length() > 0) {
                val content = choices.optJSONObject(0)?.optJSONObject("message")?.optString("content", "").orEmpty()
                return cleanTranscript(content)
            }
            return cleanTranscript(obj.optString("text", ""))
        } finally {
            conn.disconnect()
        }
    }

    companion object {
        private const val SAMPLE_RATE = 16000
        private const val DEFAULT_NARUTO_HOTWORDS =
            "火影忍者手游决斗场语音报点：一技能、二技能、秘卷、通灵、霸体、解术散、气旋、解术复、查克拉、冻雪、扦插、地动、雷电击、风杀阵、真空波、宇智波反弹、熊猫、螃蟹、猿魔、二尾、梦貘、蜃、贝壳、蛞蝓、万蛇、乌鸦、蛤蟆仙人、镰鼬、守鹤、辛牙。"

        val PRESETS = listOf(
            CloudProviderPreset(
                id = "siliconflow",
                label = "硅基流动 SiliconFlow（SenseVoiceSmall · 免费/极低价）",
                protocol = "openai_multipart",
                defaultUrl = "https://api.siliconflow.cn/v1/audio/transcriptions",
                defaultModel = "FunAudioLLM/SenseVoiceSmall",
                consoleHint = "cloud.siliconflow.cn 获取 API Key，可选 FunAudioLLM/SenseVoiceSmall 或 TeleAI/TeleSpeechASR",
            ),
            CloudProviderPreset(
                id = "aliyun",
                label = "阿里云百炼 DashScope（Qwen3-ASR-Flash · 强方言/热词）",
                protocol = "chat_audio",
                defaultUrl = "https://dashscope.aliyuncs.com/compatible-mode/v1/chat/completions",
                defaultModel = "qwen3-asr-flash",
                consoleHint = "百炼控制台获取 API Key（也支持业务空间域名 https://<WorkspaceId>.cn-beijing.maas.aliyuncs.com/compatible-mode/v1/chat/completions）",
            ),
            CloudProviderPreset(
                id = "zhipu",
                label = "智谱 AI BigModel（GLM-ASR · 中文大模型）",
                protocol = "openai_multipart",
                defaultUrl = "https://open.bigmodel.cn/api/paas/v4/audio/transcriptions",
                defaultModel = "glm-asr-2512",
                consoleHint = "open.bigmodel.cn 获取 API Key，默认模型 glm-asr-2512",
            ),
            CloudProviderPreset(
                id = "stepfun",
                label = "阶跃星辰 StepFun（Step-ASR · 中文高精度）",
                protocol = "openai_multipart",
                defaultUrl = "https://api.stepfun.com/v1/audio/transcriptions",
                defaultModel = "step-asr",
                consoleHint = "platform.stepfun.com 获取 API Key，默认模型 step-asr",
            ),
            CloudProviderPreset(
                id = "groq",
                label = "Groq（Whisper-Large-V3-Turbo · 极速）",
                protocol = "openai_multipart",
                defaultUrl = "https://api.groq.com/openai/v1/audio/transcriptions",
                defaultModel = "whisper-large-v3-turbo",
                consoleHint = "console.groq.com 获取 API Key，默认模型 whisper-large-v3-turbo",
            ),
            CloudProviderPreset(
                id = "custom",
                label = "自定义 OpenAI 兼容接口（任意 URL + API Key）",
                protocol = "auto",
                defaultUrl = "",
                defaultModel = "",
                consoleHint = "支持 OneAPI / NewAPI / 自建 FunASR / Faster-Whisper；/chat/completions 自动走多模态音频协议，否则走 /audio/transcriptions",
            ),
        )

        fun findPreset(id: String): CloudProviderPreset =
            PRESETS.firstOrNull { it.id.equals(id.trim(), ignoreCase = true) } ?: PRESETS[0]

        fun create(raw: CloudAsrConfig): Result<CloudAsrClient> {
            val preset = findPreset(raw.provider)
            val url = raw.url.trim().ifEmpty { preset.defaultUrl }
            val model = raw.model.trim().ifEmpty { preset.defaultModel }
            val key = raw.apiKey.trim()
            if (url.isEmpty()) return Result.failure(IllegalArgumentException("请先填写云端语音 API URL"))
            if (!url.startsWith("https://") && !url.startsWith("http://")) {
                return Result.failure(IllegalArgumentException("接口 URL 必须以 https:// 或 http:// 开头"))
            }
            if (key.isEmpty()) return Result.failure(IllegalArgumentException("请先填写云端语音 API Key"))
            if (model.isEmpty()) return Result.failure(IllegalArgumentException("请先填写模型名称"))
            return Result.success(
                CloudAsrClient(
                    CloudAsrConfig(
                        provider = preset.id,
                        url = url,
                        apiKey = key,
                        model = model,
                        language = raw.language,
                    ),
                ),
            )
        }

        fun encodeWav16kMono(samples: FloatArray): ByteArray {
            val dataLen = samples.size * 2
            val buf = ByteArray(44 + dataLen)
            fun putAscii(off: Int, s: String) { for (i in s.indices) buf[off + i] = s[i].code.toByte() }
            fun putU32(off: Int, v: Int) {
                buf[off] = (v and 0xFF).toByte()
                buf[off + 1] = ((v ushr 8) and 0xFF).toByte()
                buf[off + 2] = ((v ushr 16) and 0xFF).toByte()
                buf[off + 3] = ((v ushr 24) and 0xFF).toByte()
            }
            fun putU16(off: Int, v: Int) {
                buf[off] = (v and 0xFF).toByte()
                buf[off + 1] = ((v ushr 8) and 0xFF).toByte()
            }
            putAscii(0, "RIFF"); putU32(4, 36 + dataLen); putAscii(8, "WAVE")
            putAscii(12, "fmt "); putU32(16, 16); putU16(20, 1); putU16(22, 1)
            putU32(24, SAMPLE_RATE); putU32(28, SAMPLE_RATE * 2); putU16(32, 2); putU16(34, 16)
            putAscii(36, "data"); putU32(40, dataLen)
            for (i in samples.indices) {
                val s16 = (samples[i].coerceIn(-1f, 1f) * 32767f).roundToInt().coerceIn(-32768, 32767)
                putU16(44 + i * 2, s16)
            }
            return buf
        }

        fun analyzeAuditionClip(samples: FloatArray): AuditionStats {
            if (samples.isEmpty()) return AuditionStats(0f, 0f, "未采集到声音，请检查麦克风权限或设备")
            var peak = 0f
            var sumSq = 0.0
            for (s in samples) {
                val a = abs(s)
                if (a > peak) peak = a
                sumSq += s.toDouble() * s.toDouble()
            }
            val rms = sqrt(sumSq / samples.size).toFloat()
            val advice = when {
                peak < 0.03f -> "⚠️ 几乎没录到声音，请检查麦克风权限或把「麦克风音量增益」拉高到 3.0x 以上"
                peak < 0.14f || rms < 0.015f -> "🔉 声音偏小：建议把「麦克风音量增益」调高 0.5x ~ 1.5x 再试听"
                peak > 0.93f && rms > 0.25f -> "🔊 音量偏大略有爆麦：建议把「麦克风音量增益」适当调低一点"
                else -> "✅ 音量清晰适中，可以直接使用！"
            }
            return AuditionStats(peak, rms, advice)
        }

        /** Pure-Android SDK 16 kHz mono PCM playback via AudioTrack (used for audition & voiceprint playback). */
        fun playPcm16k(samples: FloatArray): Result<Unit> = runCatching {
            require(samples.size >= 320) { "音频片段过短，无法试听" }
            val pcm = ShortArray(samples.size) { i ->
                (samples[i].coerceIn(-1f, 1f) * 32767f).roundToInt().coerceIn(-32768, 32767).toShort()
            }
            val minBuf = AudioTrack.getMinBufferSize(
                SAMPLE_RATE,
                AudioFormat.CHANNEL_OUT_MONO,
                AudioFormat.ENCODING_PCM_16BIT,
            ).coerceAtLeast(3200)
            val track = AudioTrack.Builder()
                .setAudioAttributes(
                    AudioAttributes.Builder()
                        .setUsage(AudioAttributes.USAGE_MEDIA)
                        .setContentType(AudioAttributes.CONTENT_TYPE_SPEECH)
                        .build(),
                )
                .setAudioFormat(
                    AudioFormat.Builder()
                        .setEncoding(AudioFormat.ENCODING_PCM_16BIT)
                        .setSampleRate(SAMPLE_RATE)
                        .setChannelMask(AudioFormat.CHANNEL_OUT_MONO)
                        .build(),
                )
                .setBufferSizeInBytes(maxOf(minBuf, pcm.size * 2))
                .setTransferMode(AudioTrack.MODE_STATIC)
                .build()
            try {
                track.write(pcm, 0, pcm.size)
                track.play()
                val durMs = (samples.size * 1000L / SAMPLE_RATE) + 180L
                Thread.sleep(durMs)
            } finally {
                runCatching { track.stop() }
                runCatching { track.release() }
            }
        }

        /** Captures durationMs of 16 kHz mono audio with explicit user gain (no extra AGC) for true auditioning. */
        @SuppressLint("MissingPermission")
        fun recordAuditionClip(
            context: Context,
            micId: Int,
            gain: Float,
            durationMs: Long = 3000L,
            onLevel: (Float) -> Unit = {},
        ): Result<FloatArray> = runCatching {
            val g = gain.coerceIn(0.5f, 6.0f)
            val minBuf = AudioRecord.getMinBufferSize(
                SAMPLE_RATE,
                AudioFormat.CHANNEL_IN_MONO,
                AudioFormat.ENCODING_PCM_16BIT,
            ).coerceAtLeast(3200)
            val rec = AudioRecord(
                MediaRecorder.AudioSource.VOICE_RECOGNITION,
                SAMPLE_RATE,
                AudioFormat.CHANNEL_IN_MONO,
                AudioFormat.ENCODING_PCM_16BIT,
                maxOf(minBuf * 2, 6400),
            )
            if (rec.state != AudioRecord.STATE_INITIALIZED) {
                rec.release()
                throw IllegalStateException("无法初始化麦克风录音设备")
            }
            if (micId >= 0) {
                val am = context.getSystemService(AudioManager::class.java)
                val target = am?.getDevices(AudioManager.GET_DEVICES_INPUTS)?.firstOrNull { it.id == micId }
                if (target != null) rec.preferredDevice = target
            }
            val targetSamples = (durationMs * SAMPLE_RATE / 1000L).toInt().coerceIn(8000, SAMPLE_RATE * 6)
            val out = FloatArray(targetSamples)
            val buf = ShortArray(1600)
            var offset = 0
            try {
                rec.startRecording()
                while (offset < targetSamples) {
                    val toRead = min(buf.size, targetSamples - offset)
                    val n = rec.read(buf, 0, toRead)
                    if (n <= 0) break
                    var sumSq = 0.0
                    for (i in 0 until n) {
                        var v = (buf[i] / 32768f) * g
                        if (v > 0.96f || v < -0.96f) v = tanh(v.toDouble()).toFloat()
                        out[offset + i] = v
                        sumSq += v.toDouble() * v.toDouble()
                    }
                    offset += n
                    val rms = sqrt(sumSq / n)
                    onLevel(min(1f, (rms * 3.5).toFloat()))
                }
            } finally {
                onLevel(0f)
                runCatching { rec.stop() }
                runCatching { rec.release() }
            }
            if (offset == targetSamples) out else out.copyOf(offset)
        }

        private fun cloudLangCode(lang: String): String = when (lang.trim().lowercase(Locale.US)) {
            "yue" -> "yue"
            "multi", "auto" -> ""
            else -> "zh"
        }

        private fun formatHttpError(code: Int, body: String): String {
            val snippet = body.trim().take(160)
            return when (code) {
                401 -> "云端 API 鉴权失败 (401)：请检查 API Key 是否正确"
                402, 403 -> "云端 API 权限或余额不足 ($code)：$snippet"
                404 -> "接口 URL 或模型名无效 (404)：请检查填写"
                429 -> "云端 API 触发限流 (429)：请稍后重试"
                else -> "云端 API 返回 HTTP $code：$snippet"
            }
        }

        private fun cleanTranscript(raw: String): String {
            var s = raw.trim()
            while (true) {
                val lo = s.indexOf("<|")
                if (lo < 0) break
                val hi = s.indexOf("|>", lo)
                if (hi < 0) break
                s = s.substring(0, lo) + s.substring(hi + 2)
            }
            return s.trim()
        }
    }
}
