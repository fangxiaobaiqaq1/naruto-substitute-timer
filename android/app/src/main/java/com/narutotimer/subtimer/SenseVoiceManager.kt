package com.narutotimer.subtimer

import android.content.Context
import java.io.File
import java.io.FileInputStream
import java.io.FileOutputStream
import java.net.HttpURLConnection
import java.net.URL
import java.security.MessageDigest
import java.util.concurrent.atomic.AtomicBoolean

/**
 * Manages the optional 400,000-hour SenseVoiceSmall INT8 dialect/accent voice pack on Android:
 *   - Downloads via fast mainland China mirror (hf-mirror.com) with HuggingFace fallback
 *   - Strict SHA-256 verification before atomic install into filesDir/voice-models/sensevoice-2025-09-09/
 *   - Keeps the base APK strictly < 100 MB while giving Android users 1-click dialect-grade ASR!
 */
object SenseVoiceManager {
    private const val VERSION_ID = "sensevoice-2025-09-09"
    private const val MODEL_SHA = "12ca1a2ae7ecf3e0019ef2822307ee0b5cadc9196569e379b4c4026f8205276d"
    private const val TOKENS_SHA = "f449eb28dc567533d7fa59be34e2abca8784f771850c78a47fb731a31429a1dc"
    private const val MODEL_BYTES = 237115547L

    private data class Spec(val name: String, val sha: String, val urls: List<String>)

    private val specs = listOf(
        Spec(
            name = "tokens.txt",
            sha = TOKENS_SHA,
            urls = listOf(
                "https://hf-mirror.com/csukuangfj/sherpa-onnx-sense-voice-zh-en-ja-ko-yue-int8-2025-09-09/resolve/main/tokens.txt",
                "https://huggingface.co/csukuangfj/sherpa-onnx-sense-voice-zh-en-ja-ko-yue-int8-2025-09-09/resolve/main/tokens.txt",
            ),
        ),
        Spec(
            name = "model.int8.onnx",
            sha = MODEL_SHA,
            urls = listOf(
                "https://hf-mirror.com/csukuangfj/sherpa-onnx-sense-voice-zh-en-ja-ko-yue-int8-2025-09-09/resolve/main/model.int8.onnx",
                "https://huggingface.co/csukuangfj/sherpa-onnx-sense-voice-zh-en-ja-ko-yue-int8-2025-09-09/resolve/main/model.int8.onnx",
            ),
        ),
    )

    fun installDir(context: Context): File =
        File(context.applicationContext.filesDir, "voice-models/$VERSION_ID")

    fun isInstalled(context: Context): Boolean {
        val dir = installDir(context)
        val model = File(dir, "model.int8.onnx")
        val tokens = File(dir, "tokens.txt")
        return model.isFile && model.length() > 100_000_000L && tokens.isFile && tokens.length() > 1000L
    }

    fun download(
        context: Context,
        cancelled: AtomicBoolean,
        onProgress: (doneBytes: Long, totalBytes: Long, stage: String) -> Unit,
    ): Result<File> {
        val dir = installDir(context)
        if (isInstalled(context)) {
            onProgress(MODEL_BYTES, MODEL_BYTES, "SenseVoice 方言高精度模型已就绪")
            return Result.success(dir)
        }
        dir.mkdirs()

        for (spec in specs) {
            val target = File(dir, spec.name)
            if (target.isFile && target.length() > 0 && sha256Hex(target) == spec.sha) {
                continue
            }
            var lastErr: Throwable? = null
            var ok = false
            for ((idx, urlStr) in spec.urls.withIndex()) {
                if (cancelled.get()) return Result.failure(IllegalStateException("已取消下载"))
                val mirror = if (idx == 0) "国内高速镜像 (hf-mirror)" else "备用源 (HuggingFace)"
                onProgress(0L, MODEL_BYTES, "正在通过$mirror 下载 ${spec.name}…")
                val r = runCatching {
                    downloadOne(urlStr, target, spec.sha, cancelled) { done, total ->
                        if (spec.name == "model.int8.onnx") {
                            val tot = if (total > 0L) total else MODEL_BYTES
                            val pct = (done * 100.0 / tot).coerceIn(0.0, 100.0)
                            val mbDone = done / 1048576.0
                            val mbTot = tot / 1048576.0
                            onProgress(
                                done,
                                tot,
                                String.format(java.util.Locale.US, "下载 SenseVoice 方言模型：%.1f / %.1f MB (%.0f%%)", mbDone, mbTot, pct),
                            )
                        }
                    }
                }
                if (r.isSuccess) {
                    ok = true
                    break
                }
                lastErr = r.exceptionOrNull()
                if (cancelled.get()) return Result.failure(IllegalStateException("已取消下载"))
            }
            if (!ok) {
                return Result.failure(lastErr ?: IllegalStateException("下载 ${spec.name} 失败"))
            }
        }
        File(dir, ".ready").writeText("ok\n")
        onProgress(MODEL_BYTES, MODEL_BYTES, "SenseVoice 方言高精度模型下载并校验完成！")
        return Result.success(dir)
    }

    private fun downloadOne(
        urlStr: String,
        target: File,
        wantSha: String,
        cancelled: AtomicBoolean,
        onProg: (Long, Long) -> Unit,
    ) {
        val conn = (URL(urlStr).openConnection() as HttpURLConnection).apply {
            connectTimeout = 20_000
            readTimeout = 30_000
            instanceFollowRedirects = true
            setRequestProperty("User-Agent", "NarutoTimer-Android/0.4.1")
        }
        try {
            val code = conn.responseCode
            if (code != HttpURLConnection.HTTP_OK) {
                throw IllegalStateException("HTTP $code")
            }
            val total = conn.contentLengthLong
            val tmp = File(target.parentFile, target.name + ".tmp")
            val digest = MessageDigest.getInstance("SHA-256")
            var done = 0L
            var lastTick = 0L
            conn.inputStream.use { inp ->
                FileOutputStream(tmp).use { out ->
                    val buf = ByteArray(64 * 1024)
                    while (true) {
                        if (cancelled.get()) {
                            tmp.delete()
                            throw IllegalStateException("已取消下载")
                        }
                        val n = inp.read(buf)
                        if (n <= 0) break
                        out.write(buf, 0, n)
                        digest.update(buf, 0, n)
                        done += n
                        val now = System.currentTimeMillis()
                        if (now - lastTick >= 200L) {
                            lastTick = now
                            onProg(done, total)
                        }
                    }
                }
            }
            val gotSha = digest.digest().joinToString("") { "%02x".format(it) }
            if (wantSha.isNotEmpty() && gotSha != wantSha) {
                tmp.delete()
                throw IllegalStateException("SHA-256 校验失败（文件可能损坏）")
            }
            if (!tmp.renameTo(target)) {
                target.delete()
                if (!tmp.renameTo(target)) {
                    tmp.delete()
                    throw IllegalStateException("保存模型文件失败")
                }
            }
            onProg(done, done)
        } finally {
            conn.disconnect()
        }
    }

    private fun sha256Hex(file: File): String = runCatching {
        val digest = MessageDigest.getInstance("SHA-256")
        FileInputStream(file).use { inp ->
            val buf = ByteArray(64 * 1024)
            while (true) {
                val n = inp.read(buf)
                if (n <= 0) break
                digest.update(buf, 0, n)
            }
        }
        digest.digest().joinToString("") { "%02x".format(it) }
    }.getOrDefault("")
}
