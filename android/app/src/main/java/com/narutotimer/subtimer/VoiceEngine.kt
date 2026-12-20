package com.narutotimer.subtimer

import android.Manifest
import android.annotation.SuppressLint
import android.content.Context
import android.content.pm.PackageManager
import android.media.AudioDeviceInfo
import android.media.AudioFormat
import android.media.AudioManager
import android.media.AudioRecord
import android.media.MediaRecorder
import android.os.SystemClock
import android.util.Log
import com.k2fsa.sherpa.onnx.EndpointConfig
import com.k2fsa.sherpa.onnx.EndpointRule
import com.k2fsa.sherpa.onnx.FeatureConfig
import com.k2fsa.sherpa.onnx.OfflineModelConfig
import com.k2fsa.sherpa.onnx.OfflineRecognizer
import com.k2fsa.sherpa.onnx.OfflineRecognizerConfig
import com.k2fsa.sherpa.onnx.OfflineSenseVoiceModelConfig
import com.k2fsa.sherpa.onnx.OfflineSpeechDenoiser
import com.k2fsa.sherpa.onnx.OfflineSpeechDenoiserConfig
import com.k2fsa.sherpa.onnx.OfflineSpeechDenoiserGtcrnModelConfig
import com.k2fsa.sherpa.onnx.OfflineSpeechDenoiserModelConfig
import com.k2fsa.sherpa.onnx.OnlineModelConfig
import com.k2fsa.sherpa.onnx.OnlineRecognizer
import com.k2fsa.sherpa.onnx.OnlineRecognizerConfig
import com.k2fsa.sherpa.onnx.OnlineStream
import com.k2fsa.sherpa.onnx.OnlineZipformer2CtcModelConfig
import com.k2fsa.sherpa.onnx.SileroVadModelConfig
import com.k2fsa.sherpa.onnx.Vad
import com.k2fsa.sherpa.onnx.VadModelConfig
import java.io.File
import java.io.FileOutputStream
import java.util.zip.GZIPInputStream
import kotlin.math.max
import kotlin.math.min
import kotlin.math.sqrt
import kotlin.math.tanh

data class MicDevice(
    val id: Int, // -1 = system default
    val label: String,
    val info: AudioDeviceInfo? = null,
)

/**
 * Offline Chinese voice recognition engine for Android with 3 accent-proof layers:
 *   1. Silero VAD (onset-backtracked) + optional 400k-hour SenseVoiceSmall INT8 (when downloaded)
 *   2. Built-in 20MB Streaming Zipformer Small CTC INT8 (zero-download default)
 *   3. Personal Acoustic Voiceprint Matcher (CMVN 13-MFCC + Delta Cosine-DTW, <2ms CPU) running
 *      in parallel on both modes, plus 1-shot VAD voiceprint calibration!
 */
class VoiceEngine(
    private val context: Context,
    private val parser: VoiceCommandParser,
    private val templates: AcousticTemplateStore,
    private val onCommand: (VoiceCommand, String) -> Unit,
    private val onStatus: (ready: Boolean, message: String) -> Unit,
    private val onHeard: (displayMsg: String, rawTranscript: String) -> Unit = { _, _ -> },
    private val onLevel: (Float) -> Unit = {},
) {
    private val appCtx = context.applicationContext

    @Volatile private var running = false
    @Volatile private var worker: Thread? = null
    @Volatile private var currentMicId = -1
    @Volatile private var currentMicGain = 1.0f
    @Volatile private var currentThreshold = 0.25f
    @Volatile private var currentDebounceMs = 1200
    @Volatile private var currentEngineMode = "auto"
    @Volatile private var currentLanguage = "zh"
    @Volatile private var currentCloudConfig = CloudAsrConfig()

    private val calibLock = Any()
    private var calibCallback: ((FloatArray, FloatArray, String) -> Unit)? = null
    @Volatile private var activeDenoiser: OfflineSpeechDenoiser? = null

    private val lastSlotFireMs = HashMap<VoiceCommandKind, Long>()

    val isRunning: Boolean get() = running

    fun beginCalibration(cb: (rawSamples: FloatArray, cleanSamples: FloatArray, heardText: String) -> Unit) = synchronized(calibLock) {
        calibCallback = cb
    }

    fun cancelCalibration() = synchronized(calibLock) {
        calibCallback = null
    }

    private fun isCalibrating(): Boolean = synchronized(calibLock) { calibCallback != null }

    private fun takeCalibration(): ((FloatArray, FloatArray, String) -> Unit)? = synchronized(calibLock) {
        val cb = calibCallback
        calibCallback = null
        cb
    }

    fun enhanceAudio(raw: FloatArray): FloatArray {
        val d = activeDenoiser ?: return raw
        val trimmed = AcousticTemplateStore.trimForDenoiser(raw)
        return runCatching {
            val out = d.run(trimmed, SAMPLE_RATE).samples
            if (out.isNotEmpty()) out else trimmed
        }.getOrDefault(trimmed)
    }

    fun setMicGain(gain: Float) {
        currentMicGain = gain.coerceIn(0.5f, 6.0f)
    }

    fun start(
        micId: Int,
        threshold: Float,
        debounceMs: Int,
        engineMode: String = "auto",
        language: String = "zh",
        micGain: Float = 1.0f,
        cloudConfig: CloudAsrConfig = CloudAsrConfig(),
        forceRestart: Boolean = false,
    ) {
        if (appCtx.checkSelfPermission(Manifest.permission.RECORD_AUDIO) != PackageManager.PERMISSION_GRANTED) {
            onStatus(false, "未授予麦克风权限（请在设置中点击授权）")
            return
        }
        val clampedThresh = threshold.coerceIn(0.10f, 0.65f)
        val clampedDeb = debounceMs.coerceIn(400, 3000)
        val clampedGain = micGain.coerceIn(0.5f, 6.0f)
        val cloudChanged = engineMode == "cloud" && currentCloudConfig != cloudConfig

        if (!forceRestart && !cloudChanged && running &&
            currentMicId == micId &&
            currentEngineMode == engineMode &&
            currentLanguage == language
        ) {
            currentThreshold = clampedThresh
            currentDebounceMs = clampedDeb
            currentMicGain = clampedGain
            return
        }
        stop()

        currentMicId = micId
        currentMicGain = clampedGain
        currentThreshold = clampedThresh
        currentDebounceMs = clampedDeb
        currentEngineMode = engineMode
        currentLanguage = language
        currentCloudConfig = cloudConfig
        running = true

        val t = Thread({ runLoop(micId, engineMode, language, cloudConfig) }, "nt-voice-asr").apply {
            isDaemon = true
        }
        worker = t
        t.start()
    }

    fun stop() {
        running = false
        cancelCalibration()
        val t = worker
        worker = null
        if (t != null && t !== Thread.currentThread()) {
            runCatching { t.join(900) }
        }
        onLevel(0f)
        onStatus(false, "离线语音已关闭")
    }

    @SuppressLint("MissingPermission")
    private fun runLoop(micId: Int, engineMode: String, language: String, cloudConfig: CloudAsrConfig) {
        val cloudRes = if (engineMode == "cloud") CloudAsrClient.create(cloudConfig.copy(language = language)) else null
        val cloudClient = cloudRes?.getOrNull()
        if (engineMode == "cloud" && cloudClient == null) {
            onHeard("云端扩展初始化失败（${cloudRes?.exceptionOrNull()?.message ?: "配置无效"}），已自动回退本地", "")
        }
        val useSenseVoice = (engineMode != "sherpa") && SenseVoiceManager.isInstalled(appCtx)
        onStatus(
            false,
            when {
                cloudClient != null -> "正在启动云端扩展语音（${cloudClient.cfg.model}）…"
                useSenseVoice -> "正在加载 SenseVoice 方言高精度模型…"
                else -> "正在加载内置流式中文语音模型…"
            },
        )
        val cloudExec = if (cloudClient != null) java.util.concurrent.Executors.newSingleThreadExecutor() else null

        var onlineRec: OnlineRecognizer? = null
        var onlineStream: OnlineStream? = null
        var offlineRec: OfflineRecognizer? = null
        var vad: Vad? = null
        var denoiser: OfflineSpeechDenoiser? = null
        var recorder: AudioRecord? = null

        try {
            val builtIn = ensureBuiltInFilesExtracted()
            val asrModel = builtIn.asrModel
            val asrTokens = builtIn.asrTokens
            val vadModel = builtIn.vadModel
            val gtcrnModel = builtIn.gtcrnModel

            // Create embedded Silero VAD (208 KB) for both SenseVoice mode AND personal DTW templates.
            if (vadModel.isFile && vadModel.length() > 10_000) {
                val vadThresh = (0.24f + currentThreshold * 0.50f).coerceIn(0.24f, 0.62f)
                val vadCfg = VadModelConfig(
                    sileroVadModelConfig = SileroVadModelConfig(
                        model = vadModel.absolutePath,
                        threshold = vadThresh,
                        minSilenceDuration = 0.24f,
                        minSpeechDuration = 0.06f,
                        windowSize = VAD_WINDOW,
                        maxSpeechDuration = 5.0f,
                    ),
                    sampleRate = SAMPLE_RATE,
                    numThreads = 1,
                    provider = "cpu",
                    debug = false,
                )
                vad = runCatching { Vad(assetManager = null, config = vadCfg) }.getOrNull()
            }

            // Create embedded 0.51 MB GTCRN neural speech denoiser for noise-robust word voiceprints.
            if (gtcrnModel.isFile && gtcrnModel.length() > 100_000) {
                val denCfg = OfflineSpeechDenoiserConfig(
                    model = OfflineSpeechDenoiserModelConfig(
                        gtcrn = OfflineSpeechDenoiserGtcrnModelConfig(model = gtcrnModel.absolutePath),
                        numThreads = 2,
                        debug = false,
                        provider = "cpu",
                    ),
                )
                denoiser = runCatching { OfflineSpeechDenoiser(assetManager = null, config = denCfg) }.getOrNull()
                activeDenoiser = denoiser
            }

            fun enhanceForVoiceprint(raw: FloatArray): FloatArray {
                val d = denoiser ?: return raw
                val trimmed = AcousticTemplateStore.trimForDenoiser(raw)
                return runCatching {
                    val out = d.run(trimmed, SAMPLE_RATE).samples
                    if (out.isNotEmpty()) out else trimmed
                }.getOrDefault(trimmed)
            }

            // Silently migrate any legacy/older-version templates that carry raw audio masters.
            runCatching { templates.migrateFeatures(::enhanceForVoiceprint) }

            if (useSenseVoice && vad != null) {
                val svDir = SenseVoiceManager.installDir(appCtx)
                val lang = when (language.lowercase()) {
                    "yue" -> "yue"
                    "multi" -> "auto"
                    else -> "zh"
                }
                val svThreads = (Runtime.getRuntime().availableProcessors() / 2).coerceIn(2, 4)
                val offCfg = OfflineRecognizerConfig(
                    featConfig = FeatureConfig(sampleRate = SAMPLE_RATE, featureDim = 80),
                    modelConfig = OfflineModelConfig(
                        senseVoice = OfflineSenseVoiceModelConfig(
                            model = File(svDir, "model.int8.onnx").absolutePath,
                            language = lang,
                            useInverseTextNormalization = true,
                        ),
                        tokens = File(svDir, "tokens.txt").absolutePath,
                        numThreads = svThreads,
                        debug = false,
                        provider = "cpu",
                    ),
                    decodingMethod = "greedy_search",
                    maxActivePaths = 4,
                )
                offlineRec = OfflineRecognizer(assetManager = null, config = offCfg)
            } else if (cloudClient == null || vad == null) {
                val cfg = OnlineRecognizerConfig(
                    featConfig = FeatureConfig(sampleRate = SAMPLE_RATE, featureDim = 80),
                    modelConfig = OnlineModelConfig(
                        zipformer2Ctc = OnlineZipformer2CtcModelConfig(model = asrModel.absolutePath),
                        tokens = asrTokens.absolutePath,
                        numThreads = 2,
                        debug = false,
                        provider = "cpu",
                    ),
                    endpointConfig = EndpointConfig(
                        rule1 = EndpointRule(mustContainNonSilence = false, minTrailingSilence = 10.0f, minUtteranceLength = 0f),
                        rule2 = EndpointRule(mustContainNonSilence = true, minTrailingSilence = 0.65f, minUtteranceLength = 0f),
                        rule3 = EndpointRule(mustContainNonSilence = false, minTrailingSilence = 0f, minUtteranceLength = 12f),
                    ),
                    enableEndpoint = true,
                    decodingMethod = "greedy_search",
                    maxActivePaths = 4,
                )
                onlineRec = OnlineRecognizer(assetManager = null, config = cfg)
                onlineStream = onlineRec.createStream("")
            }

            val minBuf = AudioRecord.getMinBufferSize(
                SAMPLE_RATE,
                AudioFormat.CHANNEL_IN_MONO,
                AudioFormat.ENCODING_PCM_16BIT,
            ).coerceAtLeast(SAMPLE_RATE / 5)
            recorder = AudioRecord.Builder()
                .setAudioSource(MediaRecorder.AudioSource.VOICE_RECOGNITION)
                .setAudioFormat(
                    AudioFormat.Builder()
                        .setEncoding(AudioFormat.ENCODING_PCM_16BIT)
                        .setSampleRate(SAMPLE_RATE)
                        .setChannelMask(AudioFormat.CHANNEL_IN_MONO)
                        .build(),
                )
                .setBufferSizeInBytes(minBuf * 2)
                .build()

            if (recorder.state != AudioRecord.STATE_INITIALIZED) {
                throw IllegalStateException("麦克风初始化失败（可能被其他应用占用）")
            }

            var micLabel = "系统默认麦克风"
            if (micId >= 0) {
                val chosen = listMicrophones(appCtx).firstOrNull { it.id == micId }
                if (chosen?.info != null) {
                    recorder.preferredDevice = chosen.info
                    micLabel = chosen.label
                }
            }

            recorder.startRecording()
            val denTag = if (denoiser != null) " + GTCRN降噪" else ""
            if (cloudClient != null && vad != null) {
                onStatus(true, "云端扩展语音（${cloudClient.cfg.model}$denTag）· $micLabel")
            } else if (offlineRec != null) {
                val langLabel = when (language.lowercase()) {
                    "yue" -> "粤语"
                    "multi" -> "中粤英"
                    else -> "普通话/方言"
                }
                onStatus(true, "SenseVoice$denTag（$langLabel）· $micLabel")
            } else {
                onStatus(true, "内置流式语音（Zipformer$denTag）· $micLabel")
            }

            val pcm = ShortArray(CHUNK_SAMPLES)
            val floats = FloatArray(CHUNK_SAMPLES)
            val silence = FloatArray(CHUNK_SAMPLES)
            val vadHelper = vad?.let { VadSegmenter(it) }

            var lastLevelAt = 0L
            var agcGain = 1.0
            var consumedChars = 0
            var lastText = ""
            var quietChunks = 0

            while (running) {
                val n = recorder.read(pcm, 0, pcm.size)
                if (n <= 0) {
                    if (n < 0) Thread.sleep(20)
                    continue
                }

                val userGain = currentMicGain
                var sumSq = 0.0
                for (i in 0 until n) {
                    var f = (pcm[i] / 32768.0f) * userGain
                    if (f > 0.96f || f < -0.96f) f = tanh(f.toDouble()).toFloat()
                    floats[i] = f
                    sumSq += (f * f).toDouble()
                }
                val rms = sqrt(sumSq / n)

                // Smooth Adaptive Gain Control (AGC) gently supplements quiet mics without fighting user gain.
                val maxAgc = (4.5 / max(1.0, userGain * 0.75)).coerceAtLeast(1.0)
                if (rms > 0.0025) {
                    val desired = (0.12 / rms).coerceIn(1.0, maxAgc)
                    agcGain = if (desired > agcGain) agcGain * 0.7 + desired * 0.3 else agcGain * 0.4 + desired * 0.6
                } else {
                    agcGain = agcGain * 0.92 + 1.0 * 0.08
                }
                if (agcGain > 1.05) {
                    val g = agcGain.toFloat()
                    for (i in 0 until n) {
                        var s = floats[i] * g
                        if (s > 0.95f || s < -0.95f) s = tanh(s.toDouble()).toFloat()
                        floats[i] = s
                    }
                }

                val level = min(1f, (rms * agcGain * 3.5).toFloat())
                val nowMs = SystemClock.uptimeMillis()
                if (nowMs - lastLevelAt >= 70L) {
                    lastLevelAt = nowMs
                    onLevel(level)
                }

                val chunk = if (n == floats.size) floats else floats.copyOf(n)

                // ---- Path A: Hybrid Silero-VAD + GTCRN Word-Voiceprint + Cloud ASR or SenseVoiceSmall INT8 ----
                if ((cloudClient != null || offlineRec != null) && vadHelper != null) {
                    val segs = vadHelper.feed(chunk)
                    for (seg in segs) {
                        val calCb = takeCalibration()
                        if (calCb != null) {
                            val rawCopy = seg.copyOf()
                            val cleanSeg = enhanceForVoiceprint(seg)
                            var heard = ""
                            if (cloudClient != null) {
                                heard = cloudClient.transcribe(rawCopy).getOrDefault("")
                            }
                            if (heard.isEmpty() && offlineRec != null) {
                                heard = decodeOffline(offlineRec, rawCopy)
                                if (heard.isEmpty()) heard = decodeOffline(offlineRec, cleanSeg)
                            }
                            calCb(rawCopy, cleanSeg, heard)
                            continue
                        }
                        var vpNote = ""
                        if (templates.count() > 0) {
                            val cleanSeg = enhanceForVoiceprint(seg)
                            val rep = templates.matchDetailed(cleanSeg, 0.66)
                            val m = rep.match
                            if (rep.matched && m != null) {
                                val pct = (m.similarity * 100.0).toInt()
                                onHeard("词声纹命中：「${m.template.label}」($pct%)", "")
                                fireWithDebounce(m.command, m.template.label, nowMs)
                                continue
                            }
                            if (rep.topLabel.isNotEmpty() && rep.topSim >= 0.45) {
                                vpNote = " · 声纹参考 ${rep.topLabel} ${(rep.topSim * 100.0).toInt()}%"
                            }
                        }
                        if (cloudClient != null && cloudExec != null) {
                            val segCopy = seg.copyOf()
                            val noteCopy = vpNote
                            val fallbackRec = offlineRec
                            cloudExec.execute {
                                val res = cloudClient.transcribe(segCopy)
                                var text = res.getOrDefault("")
                                var prefix = "云端听写"
                                if (res.isFailure) {
                                    if (fallbackRec != null) {
                                        text = decodeOffline(fallbackRec, segCopy)
                                        prefix = "本地回退"
                                    } else {
                                        onHeard("云端识别失败：${res.exceptionOrNull()?.message ?: "网络异常"}", "")
                                        return@execute
                                    }
                                }
                                if (text.isEmpty()) return@execute
                                onHeard("$prefix：「$text」$noteCopy", text)
                                val (hits, _) = parser.scanStream(text, 0, true)
                                val hitMs = SystemClock.uptimeMillis()
                                for (hit in hits) fireWithDebounce(hit.command, hit.spokenText, hitMs)
                            }
                            continue
                        }
                        if (offlineRec != null) {
                            var text = decodeOffline(offlineRec, seg)
                            if (text.isEmpty() && denoiser != null) {
                                text = decodeOffline(offlineRec, enhanceForVoiceprint(seg))
                            }
                            if (text.isEmpty()) continue
                            onHeard("听写：「$text」$vpNote", text)
                            val (hits, _) = parser.scanStream(text, 0, true)
                            for (hit in hits) {
                                fireWithDebounce(hit.command, hit.spokenText, nowMs)
                            }
                        }
                    }
                    continue
                }

                // ---- Path B: Built-in Zipformer Streaming CTC + Embedded Silero-VAD + GTCRN Word-Voiceprint ----
                val calibrating = isCalibrating()
                val hasTemplates = templates.count() > 0
                if (vadHelper != null && (calibrating || hasTemplates)) {
                    val segs = vadHelper.feed(chunk)
                    var dtwHit = false
                    for (seg in segs) {
                        val cleanSeg = enhanceForVoiceprint(seg)
                        val calCb = takeCalibration()
                        if (calCb != null) {
                            val rawCopy = seg.copyOf()
                            val heard = lastText
                            onlineStream?.let { runCatching { it.release() } }
                            onlineStream = onlineRec?.createStream("")
                            consumedChars = 0
                            lastText = ""
                            calCb(rawCopy, cleanSeg, heard)
                            dtwHit = true
                            break
                        }
                        if (hasTemplates) {
                            val m = templates.match(cleanSeg, 0.66)
                            if (m != null) {
                                dtwHit = true
                                val pct = (m.similarity * 100.0).toInt()
                                onHeard("词声纹命中：「${m.template.label}」($pct%)", "")
                                fireWithDebounce(m.command, m.template.label, nowMs)
                            }
                        }
                    }
                    if (dtwHit) {
                        onlineStream?.let { runCatching { it.release() } }
                        onlineStream = onlineRec?.createStream("")
                        consumedChars = 0
                        lastText = ""
                        continue
                    }
                }

                if (level < 0.04f) quietChunks++ else quietChunks = 0
                val thresh = currentThreshold
                val gate = if (thresh > 0.25f) (thresh - 0.25f) * 0.28f else 0f
                val feedBuf: FloatArray
                if (gate > 0f && level < gate && quietChunks > 6) {
                    if (lastText.isEmpty()) continue
                    feedBuf = if (n == silence.size) silence else silence.copyOf(n)
                } else {
                    feedBuf = chunk
                }

                val rec = onlineRec ?: break
                val curStream = onlineStream ?: break
                curStream.acceptWaveform(feedBuf, SAMPLE_RATE)
                while (rec.isReady(curStream)) {
                    rec.decode(curStream)
                }
                val text = rec.getResult(curStream).text.trim()
                val endpoint = rec.isEndpoint(curStream)

                if (text.isNotEmpty() && text != lastText) {
                    lastText = text
                    if (!calibrating) onHeard("实时听写：「$text」", text)
                }

                if (text.isNotEmpty() && !calibrating) {
                    val (hits, nextConsumed) = parser.scanStream(text, consumedChars, endpoint)
                    consumedChars = nextConsumed
                    for (hit in hits) {
                        fireWithDebounce(hit.command, hit.spokenText, nowMs)
                    }
                }

                val shouldReset = (endpoint && (text.isNotEmpty() || quietChunks >= 8)) || text.length >= 18
                if (shouldReset) {
                    runCatching { curStream.release() }
                    onlineStream = rec.createStream("")
                    consumedChars = 0
                    lastText = ""
                }
            }
        } catch (t: Throwable) {
            Log.e(TAG, "voice loop error", t)
            if (running) {
                onStatus(false, "语音引擎异常：${t.message ?: t.javaClass.simpleName}")
            }
        } finally {
            running = false
            runCatching { cloudExec?.shutdownNow() }
            runCatching { recorder?.stop() }
            runCatching { recorder?.release() }
            runCatching { onlineStream?.release() }
            runCatching { onlineRec?.release() }
            runCatching { offlineRec?.release() }
            activeDenoiser = null
            runCatching { denoiser?.release() }
            runCatching { vad?.release() }
            onLevel(0f)
        }
    }

    private fun decodeOffline(rec: OfflineRecognizer, samples: FloatArray): String {
        val st = rec.createStream()
        return try {
            st.acceptWaveform(samples, SAMPLE_RATE)
            rec.decode(st)
            rec.getResult(st).text.trim()
        } finally {
            runCatching { st.release() }
        }
    }

    /**
     * Hybrid Silero-VAD + 10s rolling raw-audio ring buffer with 450..750 ms acoustic
     * onset backtracking and 150 ms zero-pad margins (mirroring Go sileroVAD).
     */
    private class VadSegmenter(private val vad: Vad) {
        private val ringCap = SAMPLE_RATE * 10
        private val ring = FloatArray(ringCap)
        private var totalFed = 0L
        private val pending = FloatArray(VAD_WINDOW * 8)
        private var pendingLen = 0

        fun feed(samples: FloatArray): List<FloatArray> {
            for (s in samples) {
                ring[(totalFed % ringCap).toInt()] = s
                totalFed++
            }
            var off = 0
            while (off < samples.size) {
                val space = pending.size - pendingLen
                val take = min(space, samples.size - off)
                System.arraycopy(samples, off, pending, pendingLen, take)
                pendingLen += take
                off += take
                while (pendingLen >= VAD_WINDOW) {
                    val win = pending.copyOfRange(0, VAD_WINDOW)
                    vad.acceptWaveform(win)
                    val rem = pendingLen - VAD_WINDOW
                    if (rem > 0) System.arraycopy(pending, VAD_WINDOW, pending, 0, rem)
                    pendingLen = rem
                }
            }

            val segs = ArrayList<FloatArray>()
            val minPrePad = SAMPLE_RATE * 45 / 100
            val maxBack = SAMPLE_RATE * 75 / 100
            val postPad = SAMPLE_RATE * 18 / 100
            val leadSil = SAMPLE_RATE * 15 / 100
            while (!vad.empty()) {
                val seg = vad.front()
                vad.pop()
                val segN = seg.samples.size
                if (segN in 1..(SAMPLE_RATE * 15)) {
                    var startIdx = seg.start.toLong() - minPrePad
                    val back = backtrackOnset(seg.start.toLong(), maxBack.toLong())
                    if (back < startIdx) startIdx = back
                    val endIdx = seg.start.toLong() + segN + postPad
                    val body = sliceRing(startIdx, endIdx) ?: seg.samples
                    val out = FloatArray(leadSil + body.size + leadSil)
                    System.arraycopy(body, 0, out, leadSil, body.size)
                    segs += out
                }
            }
            return segs
        }

        private fun sliceRing(startIn: Long, endIn: Long): FloatArray? {
            val minAvail = max(0L, totalFed - ringCap)
            val s = max(minAvail, startIn)
            val e = min(totalFed, endIn)
            if (e <= s || e - s > SAMPLE_RATE * 12L) return null
            val n = (e - s).toInt()
            val out = FloatArray(n)
            for (i in 0 until n) out[i] = ring[((s + i) % ringCap).toInt()]
            return out
        }

        private fun backtrackOnset(vadStart: Long, maxBack: Long): Long {
            val minAvail = max(0L, totalFed - ringCap)
            val winStart = max(minAvail, vadStart - maxBack)
            if (vadStart <= winStart + 320) return vadStart
            val raw = sliceRing(winStart, vadStart) ?: return vadStart
            val hop = 160
            val nHops = raw.size / hop
            for (h in 0 until nHops) {
                val s0 = h * hop
                var sum = 0.0
                for (i in s0 until s0 + hop) {
                    val f = raw[i].toDouble()
                    sum += f * f
                }
                if (sum / hop > 0.025 * 0.025) {
                    return max(minAvail, winStart + h * hop - SAMPLE_RATE * 8 / 100)
                }
            }
            return vadStart
        }
    }

    private data class BuiltInFiles(
        val asrModel: File,
        val asrTokens: File,
        val vadModel: File,
        val gtcrnModel: File,
    )

    private fun ensureBuiltInFilesExtracted(): BuiltInFiles {
        val sha = runCatching {
            appCtx.assets.open("asr/sha256.txt").bufferedReader().use { it.readText().trim() }
        }.getOrDefault("v1").ifEmpty { "v1" }
        val dir = File(appCtx.cacheDir, "voice-asr/$sha")
        val modelFile = File(dir, "model.int8.onnx")
        val tokensFile = File(dir, "tokens.txt")
        val vadFile = File(dir, "silero_vad.int8.onnx")
        val gtcrnFile = File(dir, "gtcrn_simple.onnx")
        val marker = File(dir, ".ready_v3")
        if (marker.isFile && modelFile.isFile && modelFile.length() > 1_000_000 &&
            tokensFile.isFile && tokensFile.length() > 100 &&
            vadFile.isFile && vadFile.length() > 10_000 &&
            gtcrnFile.isFile && gtcrnFile.length() > 100_000
        ) {
            pruneOldAsrCacheDirs(sha)
            return BuiltInFiles(modelFile, tokensFile, vadFile, gtcrnFile)
        }
        dir.mkdirs()
        val tmpTok = File(dir, "tokens.txt.tmp")
        appCtx.assets.open("asr/tokens.txt").use { inp -> FileOutputStream(tmpTok).use { out -> inp.copyTo(out) } }
        tmpTok.renameTo(tokensFile)

        runCatching {
            val tmpVad = File(dir, "silero_vad.int8.onnx.tmp")
            appCtx.assets.open("asr/silero_vad.int8.onnx").use { inp -> FileOutputStream(tmpVad).use { out -> inp.copyTo(out) } }
            tmpVad.renameTo(vadFile)
        }

        runCatching {
            val tmpGtcrn = File(dir, "gtcrn_simple.onnx.tmp")
            appCtx.assets.open("asr/gtcrn_simple.onnx").use { inp -> FileOutputStream(tmpGtcrn).use { out -> inp.copyTo(out) } }
            tmpGtcrn.renameTo(gtcrnFile)
        }

        if (!modelFile.isFile || modelFile.length() <= 1_000_000) {
            val tmpModel = File(dir, "model.int8.onnx.tmp")
            appCtx.assets.open("asr/model.int8.dat").use { raw ->
                GZIPInputStream(raw, 65536).use { gz ->
                    FileOutputStream(tmpModel).use { out -> gz.copyTo(out, 65536) }
                }
            }
            tmpModel.renameTo(modelFile)
        }
        marker.writeText("ok")
        pruneOldAsrCacheDirs(sha)
        return BuiltInFiles(modelFile, tokensFile, vadFile, gtcrnFile)
    }

    private fun pruneOldAsrCacheDirs(keepSha: String) {
        val parent = File(appCtx.cacheDir, "voice-asr")
        val children = parent.listFiles() ?: return
        for (c in children) {
            if (c.isDirectory && c.name != keepSha) {
                runCatching { c.deleteRecursively() }
            }
        }
    }

    private fun fireWithDebounce(cmd: VoiceCommand, spoken: String, nowMs: Long) {
        if (cmd.kind == VoiceCommandKind.NONE) return
        val debounceKey = if (cmd.kind == VoiceCommandKind.SCROLL_NAMED) VoiceCommandKind.SCROLL else cmd.kind
        val prev = lastSlotFireMs[debounceKey] ?: 0L
        if (nowMs - prev < currentDebounceMs) return
        lastSlotFireMs[debounceKey] = nowMs
        onCommand(cmd, spoken)
    }

    companion object {
        private const val TAG = "VoiceEngine"
        private const val SAMPLE_RATE = 16000
        private const val CHUNK_SAMPLES = 1600 // 100 ms per read
        private const val VAD_WINDOW = 512

        fun hasMicPermission(context: Context): Boolean =
            context.checkSelfPermission(Manifest.permission.RECORD_AUDIO) == PackageManager.PERMISSION_GRANTED

        fun listMicrophones(context: Context): List<MicDevice> {
            val out = ArrayList<MicDevice>()
            out += MicDevice(id = -1, label = "系统默认麦克风", info = null)
            val am = context.getSystemService(AudioManager::class.java) ?: return out
            val inputs = am.getDevices(AudioManager.GET_DEVICES_INPUTS)
            val seen = HashSet<String>()
            for (d in inputs) {
                val typeName = when (d.type) {
                    AudioDeviceInfo.TYPE_BUILTIN_MIC -> "机身麦克风"
                    AudioDeviceInfo.TYPE_WIRED_HEADSET -> "有线耳机麦克风"
                    AudioDeviceInfo.TYPE_BLUETOOTH_SCO -> "蓝牙耳机 (SCO)"
                    AudioDeviceInfo.TYPE_BLE_HEADSET -> "蓝牙 LE 耳机"
                    AudioDeviceInfo.TYPE_USB_HEADSET -> "USB 耳机麦克风"
                    AudioDeviceInfo.TYPE_USB_DEVICE -> "USB 外接麦克风"
                    AudioDeviceInfo.TYPE_TELEPHONY -> continue
                    AudioDeviceInfo.TYPE_REMOTE_SUBMIX -> continue
                    AudioDeviceInfo.TYPE_FM_TUNER -> continue
                    else -> "输入设备"
                }
                val prod = d.productName?.toString()?.trim().orEmpty()
                val addr = d.address?.trim().orEmpty()
                val base = if (prod.isNotEmpty() && !prod.equals(android.os.Build.MODEL, ignoreCase = true)) {
                    "$typeName · $prod"
                } else if (addr.isNotEmpty() && addr != "bottom" && addr != "back") {
                    "$typeName ($addr)"
                } else if (addr == "bottom") {
                    "$typeName (底部)"
                } else if (addr == "back") {
                    "$typeName (背部)"
                } else {
                    typeName
                }
                val label = if (seen.add(base)) base else "$base #${d.id}"
                out += MicDevice(id = d.id, label = label, info = d)
            }
            return out
        }
    }
}
