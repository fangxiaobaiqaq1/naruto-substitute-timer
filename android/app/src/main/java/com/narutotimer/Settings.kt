package com.narutotimer

import android.content.Context
import android.content.SharedPreferences
import java.util.concurrent.CopyOnWriteArrayList

/**
 * 持久化设置（architect 所有）。对应 Go config.UIConfig 中 Android 端仍有意义的字段，
 * 以及 config.Default() 里状态机要用的固定参数（Tracking / Scene / Layout.BeadsPerSide）。
 *
 * 线程：getter/setter 线程安全（SharedPreferences + @Synchronized）。setter 立即 apply() 落盘，
 * 然后在调用线程同步通知 [addListener] 注册的监听者（参数为键名，见 KEY_*）。
 * 侧别（playerSide/rememberSide）的语义规则在 tracker/Session 里（Go settings.go），这里只是存储。
 */
class Settings(context: Context) {
    private val prefs: SharedPreferences = context.applicationContext.getSharedPreferences("settings", Context.MODE_PRIVATE)
    private val listeners = CopyOnWriteArrayList<(String) -> Unit>()

    init {
        // Once, on the first start of a version where 自动认边 is a switch (default off) and both
        // sides are shown by default: someone who had typed 我的名字 was using automatic sides, so
        // they keep it, and whoever saw only the opponent (automatic or a remembered side) keeps
        // that view. Everyone else (no name: the side could never be found, the card said 待认边)
        // gets the new defaults. Writing the switch makes this run only once.
        if (!prefs.contains(KEY_AUTO_SIDE_RECOGNITION)) {
            val named = prefs.getString(KEY_PLAYER_NAMES, "")!!.isNotBlank()
            val pinned = prefs.getBoolean(KEY_REMEMBER_SIDE, true) &&
                prefs.getString(KEY_PLAYER_SIDE, "auto").let { it == "left" || it == "right" }
            prefs.edit().apply {
                putBoolean(KEY_AUTO_SIDE_RECOGNITION, named)
                if ((named || pinned) && !prefs.contains(KEY_SHOW_BOTH)) putBoolean(KEY_SHOW_BOTH, false)
            }.apply()
        }
        // v0.4.2 hotfix: official duel-arena summon cooldown is fixed 20s (v0.4.1 shipped 15s default).
        // Upgrade a saved v0.4.1 default (15s) to 20s once while respecting any future manual edits.
        if (prefs.getInt(KEY_SUB_SUMMON_SEC_VER, 0) < 2) {
            prefs.edit().apply {
                if (prefs.contains(KEY_SUB_SUMMON_SEC)) {
                    val saved = prefs.getFloat(KEY_SUB_SUMMON_SEC, 20.0f)
                    if (kotlin.math.abs(saved - 15.0f) < 0.01f) {
                        putFloat(KEY_SUB_SUMMON_SEC, 20.0f)
                    }
                }
                putInt(KEY_SUB_SUMMON_SEC_VER, 2)
            }.apply()
        }
    }

    // ---- 固定参数（Go config.Default()，Android 不提供修改入口） ----
    /** ui.idlePollIntervalMs：非对局时的间隔。 */
    val idlePollIntervalMs: Int = 400
    /** tracking.minimumConfirmFrames */
    val minimumConfirmFrames: Int = 2
    /** tracking.enterFightFrames */
    val enterFightFrames: Int = 1
    /** tracking.leaveFightFrames */
    val leaveFightFrames: Int = 10
    /** layout.beadsPerSide */
    val beadsPerSide: Int = 4
    /** scene.endScenes */
    val endScenes: List<String> = listOf("lobby", "result")
    /** scene.holdScenes */
    val holdScenes: List<String> = listOf("vs", "queue", "pick", "ban")
    /** ui.substituteCooldownSeconds（历史字段；当前策略恒为 15 秒，见 NinjaRules）。 */
    val substituteCooldownSeconds: Double = 15.0

    // ---- 用户设置 ----
    /**
     * ui.pollIntervalMs：对局中下一帧最早在上一帧开始后多少毫秒识别 ∈ [16, 1000]（默认 16 = 尽快）。
     * 实际间隔还受截图和识别耗时限制（Session.observedIntervalMillis）；无障碍截屏最快约 333 毫秒一次。
     */
    var pollIntervalMs: Int
        @Synchronized get() = prefs.getInt(KEY_POLL_INTERVAL, DEFAULT_POLL_INTERVAL_MS).coerceIn(POLL_INTERVAL_MIN_MS, POLL_INTERVAL_MAX_MS)
        set(value) = put(KEY_POLL_INTERVAL) { putInt(KEY_POLL_INTERVAL, value.coerceIn(POLL_INTERVAL_MIN_MS, POLL_INTERVAL_MAX_MS)) }

    /** ui.playerNames：我方账号名（已 trim，去空）。 */
    var playerNames: List<String>
        @Synchronized get() = prefs.getString(KEY_PLAYER_NAMES, "")!!.split('\n').map { it.trim() }.filter { it.isNotEmpty() }
        set(value) = put(KEY_PLAYER_NAMES) { putString(KEY_PLAYER_NAMES, value.map { it.trim() }.filter { it.isNotEmpty() }.joinToString("\n")) }

    /** ui.playerSide："left" / "right" = 手动选的我方；"auto" = 没有手动选（是否自动认边看 [autoSideRecognition]）。 */
    var playerSide: String
        @Synchronized get() = when (val v = prefs.getString(KEY_PLAYER_SIDE, "auto")) { "left", "right" -> v; else -> "auto" }
        set(value) = put(KEY_PLAYER_SIDE) { putString(KEY_PLAYER_SIDE, if (value == "left" || value == "right") value else "auto") }

    /**
     * 自动认边（Android）：没有手动选边时，对局中读血条上方的账号名找我方。默认关——两边计时不需要
     * 知道我方在哪边；关着时不读文字，也不采用任何自动认出的边。
     */
    var autoSideRecognition: Boolean
        @Synchronized get() = prefs.getBoolean(KEY_AUTO_SIDE_RECOGNITION, false)
        set(value) = put(KEY_AUTO_SIDE_RECOGNITION) { putBoolean(KEY_AUTO_SIDE_RECOGNITION, value) }

    /** Optional opening/death-swap VS footer recognition; independent of battle title OCR. */
    var preMatchSideRecognition: Boolean
        @Synchronized get() = prefs.getBoolean(KEY_PRE_MATCH_SIDE_RECOGNITION, false)
        set(value) = put(KEY_PRE_MATCH_SIDE_RECOGNITION) { putBoolean(KEY_PRE_MATCH_SIDE_RECOGNITION, value) }

    /** What the native core is told: the VS footer is only read for [autoSideRecognition]. */
    val preMatchSideActive: Boolean
        @Synchronized get() = autoSideRecognition && preMatchSideRecognition

    /** ui.rememberSide */
    var rememberSide: Boolean
        @Synchronized get() = prefs.getBoolean(KEY_REMEMBER_SIDE, true)
        set(value) = put(KEY_REMEMBER_SIDE) { putBoolean(KEY_REMEMBER_SIDE, value) }

    /** ui.ninjaQuery：完整的对面忍者变体名覆盖；空 = 视觉识别。 */
    var ninjaQuery: String
        @Synchronized get() = prefs.getString(KEY_NINJA_QUERY, "")!!
        set(value) = put(KEY_NINJA_QUERY) { putString(KEY_NINJA_QUERY, value.trim()) }

    /** ui.showBothSides：左右两边都显示（Android 默认开；关 = 知道我方在哪边时只显示对面）。 */
    var showBothSides: Boolean
        @Synchronized get() = prefs.getBoolean(KEY_SHOW_BOTH, true)
        set(value) = put(KEY_SHOW_BOTH) { putBoolean(KEY_SHOW_BOTH, value) }

    /** ui.overlayMode："full" / "mini"。 */
    var overlayMode: String
        @Synchronized get() = if (prefs.getString(KEY_OVERLAY_MODE, "full") == "mini") "mini" else "full"
        set(value) = put(KEY_OVERLAY_MODE) { putString(KEY_OVERLAY_MODE, if (value == "mini") "mini" else "full") }

    /** Whether the user explicitly started the game overlay (default: off). */
    var overlayEnabled: Boolean
        @Synchronized get() = prefs.getBoolean(KEY_OVERLAY_ENABLED, false)
        set(value) = put(KEY_OVERLAY_ENABLED) { putBoolean(KEY_OVERLAY_ENABLED, value) }

    /** ui.showNotice：每次打开应用显示公告（默认开）。 */
    var showNotice: Boolean
        @Synchronized get() = prefs.getBoolean(KEY_SHOW_NOTICE, true)
        set(value) = put(KEY_SHOW_NOTICE) { putBoolean(KEY_SHOW_NOTICE, value) }

    /** ui.warnSeconds：提醒秒数 ∈ [0.1, 15.0]，一位小数（默认 3.0）。 */
    var warnSeconds: Double
        @Synchronized get() = clampWarnSeconds(prefs.getFloat(KEY_WARN_SECONDS, 3f).toDouble())
        set(value) = put(KEY_WARN_SECONDS) { putFloat(KEY_WARN_SECONDS, clampWarnSeconds(value).toFloat()) }

    /** ui.warnRed：最后 3 秒显示红色而不是琥珀色（默认关）。 */
    var warnRed: Boolean
        @Synchronized get() = prefs.getBoolean(KEY_WARN_RED, false)
        set(value) = put(KEY_WARN_RED) { putBoolean(KEY_WARN_RED, value) }

    /** ui.warnSound：倒计时进入最后 3 秒时响一次（默认关）。 */
    var warnSound: Boolean
        @Synchronized get() = prefs.getBoolean(KEY_WARN_SOUND, false)
        set(value) = put(KEY_WARN_SOUND) { putBoolean(KEY_WARN_SOUND, value) }

    /** 导入音效在 filesDir/sounds 下的文件名；空 = 内置提示音。 */
    var warnSoundFile: String
        @Synchronized get() = prefs.getString(KEY_WARN_SOUND_FILE, "")!!
        set(value) = put(KEY_WARN_SOUND_FILE) { putString(KEY_WARN_SOUND_FILE, value) }

    /** ui.windowOpacity ∈ [0.40, 1.00]（完整悬浮窗）。 */
    var windowOpacity: Float
        @Synchronized get() = prefs.getFloat(KEY_WINDOW_OPACITY, 1f).coerceIn(0.40f, 1f)
        set(value) = put(KEY_WINDOW_OPACITY) { putFloat(KEY_WINDOW_OPACITY, value.coerceIn(0.40f, 1f)) }

    /** ui.miniOpacity ∈ [0.20, 1.00]（迷你悬浮窗）。 */
    var miniOpacity: Float
        @Synchronized get() = prefs.getFloat(KEY_MINI_OPACITY, 0.85f).coerceIn(0.20f, 1f)
        set(value) = put(KEY_MINI_OPACITY) { putFloat(KEY_MINI_OPACITY, value.coerceIn(0.20f, 1f)) }

    /** Android overlay scale ∈ [0.25, 3.00], with 1% slider precision. */
    var fontScale: Float
        @Synchronized get() = prefs.getFloat(KEY_FONT_SCALE, DEFAULT_FONT_SCALE).coerceIn(FONT_SCALE_MIN, FONT_SCALE_MAX)
        set(value) = put(KEY_FONT_SCALE) { putFloat(KEY_FONT_SCALE, value.coerceIn(FONT_SCALE_MIN, FONT_SCALE_MAX)) }

    /** Card width / height as a multiple of its content ∈ [1, 3]; text keeps [fontScale]. */
    var cardWidth: Float
        @Synchronized get() = prefs.getFloat(KEY_CARD_WIDTH, 1f).coerceIn(1f, CARD_STRETCH_MAX)
        set(value) = put(KEY_CARD_WIDTH) { putFloat(KEY_CARD_WIDTH, value.coerceIn(1f, CARD_STRETCH_MAX)) }
    var cardHeight: Float
        @Synchronized get() = prefs.getFloat(KEY_CARD_HEIGHT, 1f).coerceIn(1f, CARD_STRETCH_MAX)
        set(value) = put(KEY_CARD_HEIGHT) { putFloat(KEY_CARD_HEIGHT, value.coerceIn(1f, CARD_STRETCH_MAX)) }

    /** 悬浮窗位置（px，相对屏幕左上；Int.MIN_VALUE = 未设置，用默认位置）。 */
    var overlayX: Int
        @Synchronized get() = prefs.getInt(KEY_OVERLAY_X, Int.MIN_VALUE)
        set(value) = put(KEY_OVERLAY_X) { putInt(KEY_OVERLAY_X, value) }
    var overlayY: Int
        @Synchronized get() = prefs.getInt(KEY_OVERLAY_Y, Int.MIN_VALUE)
        set(value) = put(KEY_OVERLAY_Y) { putInt(KEY_OVERLAY_Y, value) }

    /** 区域校准（docs/区域校准.md）：画框时画面的布局，"camp" / "duel"。 */
    var calibProfile: String
        @Synchronized get() = if (prefs.getString(KEY_CALIB_PROFILE, "duel") == "camp") "camp" else "duel"
        set(value) = put(KEY_CALIB_PROFILE) { putString(KEY_CALIB_PROFILE, if (value == "camp") "camp" else "duel") }

    /**
     * One calibration box ([KEY_CALIB_RECTS]) as x,y,w,h fractions of the frame; null = automatic.
     * Only boxes the native core uses: inside the frame and within [CalibrationLimits] (a stored
     * box outside them stays automatic, see [calibRectIssue]).
     */
    @Synchronized
    fun calibRect(key: String): FloatArray? {
        val b = storedCalibRect(key) ?: return null
        return b.takeIf { CalibrationLimits.issue(isAvatarKey(key), it) == null }
    }

    /** Why the stored box of [key] is not used (size limits), or null: none stored, or used. */
    @Synchronized
    fun calibRectIssue(key: String): String? {
        val b = storedCalibRect(key) ?: return null
        return CalibrationLimits.issue(isAvatarKey(key), b)
    }

    /** The stored box when it lies inside the frame (whatever its size). */
    private fun storedCalibRect(key: String): FloatArray? {
        val v = prefs.getString(key, "")!!.split(',').mapNotNull { it.trim().toFloatOrNull() }
        if (v.size != 4) return null
        return v.toFloatArray().takeIf(CalibrationLimits::inFrame)
    }

    private fun isAvatarKey(key: String) = key == KEY_CALIB_LEFT_AVATAR || key == KEY_CALIB_RIGHT_AVATAR

    /**
     * The 16 floats nativeSetCalibration takes: x,y,w,h per [KEY_CALIB_RECTS], NaN = automatic. Only
     * usable boxes ([calibRect]): one stored by a version without the size limits (v0.24beta, v0.25)
     * stays automatic; it is never an error, the core would drop it as well.
     */
    @Synchronized
    fun nativeCalibrationRects(): FloatArray {
        val rects = FloatArray(16) { Float.NaN }
        KEY_CALIB_RECTS.forEachIndexed { i, key -> calibRect(key)?.copyInto(rects, i * 4) }
        return rects
    }

    /** Whether any box is stored, used or not ([calibRectIssue]): what 恢复自动 clears. */
    @Synchronized
    fun hasStoredCalibration(): Boolean = KEY_CALIB_RECTS.any { storedCalibRect(it) != null }

    fun setCalibRect(key: String, rect: FloatArray?) =
        put(key) { putString(key, rect?.joinToString(",") ?: "") }

    /** 是否优先使用 MediaProjection（false = 只用无障碍截屏）。 */
    var preferProjection: Boolean
        @Synchronized get() = prefs.getBoolean(KEY_PREFER_PROJECTION, true)
        set(value) = put(KEY_PREFER_PROJECTION) { putBoolean(KEY_PREFER_PROJECTION, value) }

    /** v0.4.0 端侧 AI 智能识别（默认开启；关闭后切回纯代码 RGB 模式并释放 AI 模型内存）。 */
    var aiEnabled: Boolean
        @Synchronized get() = prefs.getBoolean(KEY_AI_ENABLED, true)
        set(value) = put(KEY_AI_ENABLED) { putBoolean(KEY_AI_ENABLED, value) }

    /** 在线更新源：gitee / github。 */
    var updateSource: String
        @Synchronized get() = if (prefs.getString(KEY_UPDATE_SOURCE, "gitee") == "github") "github" else "gitee"
        set(value) = put(KEY_UPDATE_SOURCE) { putString(KEY_UPDATE_SOURCE, if (value == "github") "github" else "gitee") }

    var autoCheckUpdates: Boolean
        @Synchronized get() = prefs.getBoolean(KEY_AUTO_UPDATES, true)
        set(value) = put(KEY_AUTO_UPDATES) { putBoolean(KEY_AUTO_UPDATES, value) }

    /** debug.enabled：输出 [timer] 调试日志。 */
    var debug: Boolean
        @Synchronized get() = prefs.getBoolean(KEY_DEBUG, false)
        set(value) = put(KEY_DEBUG) { putBoolean(KEY_DEBUG, value) }

    // ---- 独立副计时（对面技能 / 满级秘卷 / 固定 20s 通灵 / 提前冷却 / 离线语音） ----
    var subTimerEnabled: Boolean
        @Synchronized get() = prefs.getBoolean(KEY_SUB_ENABLED, false)
        set(value) = put(KEY_SUB_ENABLED) { putBoolean(KEY_SUB_ENABLED, value) }

    var subTimerOpacity: Float
        @Synchronized get() = prefs.getFloat(KEY_SUB_OPACITY, 0.94f).coerceIn(0.40f, 1.00f)
        set(value) = put(KEY_SUB_OPACITY) { putFloat(KEY_SUB_OPACITY, value.coerceIn(0.40f, 1.00f)) }

    var subTimerX: Int
        @Synchronized get() = prefs.getInt(KEY_SUB_X, Int.MIN_VALUE)
        set(value) = put(KEY_SUB_X) { putInt(KEY_SUB_X, value) }

    var subTimerY: Int
        @Synchronized get() = prefs.getInt(KEY_SUB_Y, Int.MIN_VALUE)
        set(value) = put(KEY_SUB_Y) { putInt(KEY_SUB_Y, value) }

    var subTimerAutoReset: Boolean
        @Synchronized get() = prefs.getBoolean(KEY_SUB_AUTO_RESET, true)
        set(value) = put(KEY_SUB_AUTO_RESET) { putBoolean(KEY_SUB_AUTO_RESET, value) }

    var subTimerScroll: String
        @Synchronized get() = prefs.getString(KEY_SUB_SCROLL, "霸体")!!.ifBlank { "霸体" }
        set(value) = put(KEY_SUB_SCROLL) { putString(KEY_SUB_SCROLL, value.trim().ifEmpty { "霸体" }) }

    var subTimerLeadEnabled: Boolean
        @Synchronized get() = prefs.getBoolean(KEY_SUB_LEAD_ENABLED, false)
        set(value) = put(KEY_SUB_LEAD_ENABLED) { putBoolean(KEY_SUB_LEAD_ENABLED, value) }

    var subTimerLeadSeconds: Double
        @Synchronized get() = clampLeadSeconds(prefs.getFloat(KEY_SUB_LEAD_SECONDS, 0.8f).toDouble())
        set(value) = put(KEY_SUB_LEAD_SECONDS) { putFloat(KEY_SUB_LEAD_SECONDS, clampLeadSeconds(value).toFloat()) }

    var subTimerSummonSec: Double
        @Synchronized get() = clampSummonSeconds(prefs.getFloat(KEY_SUB_SUMMON_SEC, 20.0f).toDouble())
        set(value) = put(KEY_SUB_SUMMON_SEC) { putFloat(KEY_SUB_SUMMON_SEC, clampSummonSeconds(value).toFloat()) }

    var subTimerVoiceEnabled: Boolean
        @Synchronized get() = prefs.getBoolean(KEY_SUB_VOICE_ENABLED, false)
        set(value) = put(KEY_SUB_VOICE_ENABLED) { putBoolean(KEY_SUB_VOICE_ENABLED, value) }

    /** -1 = 系统默认麦克风，否则为 AudioDeviceInfo.id。 */
    var subTimerVoiceMicId: Int
        @Synchronized get() = prefs.getInt(KEY_SUB_VOICE_MIC_ID, -1)
        set(value) = put(KEY_SUB_VOICE_MIC_ID) { putInt(KEY_SUB_VOICE_MIC_ID, value) }

    var subTimerVoiceThreshold: Float
        @Synchronized get() = prefs.getFloat(KEY_SUB_VOICE_THRESHOLD, 0.25f).coerceIn(0.10f, 0.65f)
        set(value) = put(KEY_SUB_VOICE_THRESHOLD) { putFloat(KEY_SUB_VOICE_THRESHOLD, value.coerceIn(0.10f, 0.65f)) }

    var subTimerVoiceDebounceMs: Int
        @Synchronized get() = prefs.getInt(KEY_SUB_VOICE_DEBOUNCE_MS, 1200).coerceIn(400, 3000)
        set(value) = put(KEY_SUB_VOICE_DEBOUNCE_MS) { putInt(KEY_SUB_VOICE_DEBOUNCE_MS, value.coerceIn(400, 3000)) }

    /** "auto" (本地免费默认：已装 SenseVoice 时优先) / "sensevoice" / "sherpa" / "cloud" (可选云端 BYOK) */
    var subTimerVoiceEngine: String
        @Synchronized get() = prefs.getString(KEY_SUB_VOICE_ENGINE, "auto")!!
        set(value) = put(KEY_SUB_VOICE_ENGINE) { putString(KEY_SUB_VOICE_ENGINE, value) }

    /** 0.5f..6.0f 麦克风音量增益（加大声音，1.0f 为原声）。 */
    var subTimerVoiceMicGain: Float
        @Synchronized get() = prefs.getFloat(KEY_SUB_VOICE_MIC_GAIN, 1.0f).coerceIn(0.5f, 6.0f)
        set(value) = put(KEY_SUB_VOICE_MIC_GAIN) { putFloat(KEY_SUB_VOICE_MIC_GAIN, value.coerceIn(0.5f, 6.0f)) }

    var subTimerVoiceCloudProvider: String
        @Synchronized get() = prefs.getString(KEY_SUB_VOICE_CLOUD_PROVIDER, "siliconflow")!!.ifBlank { "siliconflow" }
        set(value) = put(KEY_SUB_VOICE_CLOUD_PROVIDER) { putString(KEY_SUB_VOICE_CLOUD_PROVIDER, value.trim().ifEmpty { "siliconflow" }) }

    var subTimerVoiceCloudUrl: String
        @Synchronized get() = prefs.getString(KEY_SUB_VOICE_CLOUD_URL, "https://api.siliconflow.cn/v1/audio/transcriptions")!!
        set(value) = put(KEY_SUB_VOICE_CLOUD_URL) { putString(KEY_SUB_VOICE_CLOUD_URL, value.trim()) }

    var subTimerVoiceCloudApiKey: String
        @Synchronized get() = prefs.getString(KEY_SUB_VOICE_CLOUD_API_KEY, "")!!
        set(value) = put(KEY_SUB_VOICE_CLOUD_API_KEY) { putString(KEY_SUB_VOICE_CLOUD_API_KEY, value.trim()) }

    var subTimerVoiceCloudModel: String
        @Synchronized get() = prefs.getString(KEY_SUB_VOICE_CLOUD_MODEL, "FunAudioLLM/SenseVoiceSmall")!!
        set(value) = put(KEY_SUB_VOICE_CLOUD_MODEL) { putString(KEY_SUB_VOICE_CLOUD_MODEL, value.trim()) }

    /** "zh" (普通话与各省口音) / "yue" (粤语) / "multi" (中粤英自动) */
    var subTimerVoiceLanguage: String
        @Synchronized get() = prefs.getString(KEY_SUB_VOICE_LANGUAGE, "zh")!!
        set(value) = put(KEY_SUB_VOICE_LANGUAGE) { putString(KEY_SUB_VOICE_LANGUAGE, value) }

    /** JSON: {"skill1":[...],"skill2":[...],"scroll":[...],"summon":[...],"reset":[...]} */
    var subTimerCustomKeywordsJson: String
        @Synchronized get() = prefs.getString(KEY_SUB_CUSTOM_KEYWORDS, "")!!
        set(value) = put(KEY_SUB_CUSTOM_KEYWORDS) { putString(KEY_SUB_CUSTOM_KEYWORDS, value) }

    /** JSON: {"忍者名":{"skill1Sec":0,"skill2Sec":0,"skill1Aliases":[],"skill2Aliases":[]}} */
    var subTimerNinjaOverridesJson: String
        @Synchronized get() = prefs.getString(KEY_SUB_NINJA_OVERRIDES, "")!!
        set(value) = put(KEY_SUB_NINJA_OVERRIDES) { putString(KEY_SUB_NINJA_OVERRIDES, value) }

    /** JSON: {"霸体":{"seconds":0,"aliases":[]}} */
    var subTimerScrollOverridesJson: String
        @Synchronized get() = prefs.getString(KEY_SUB_SCROLL_OVERRIDES, "")!!
        set(value) = put(KEY_SUB_SCROLL_OVERRIDES) { putString(KEY_SUB_SCROLL_OVERRIDES, value) }

    /** JSON: {"螃蟹":{"aliases":["旁蟹"]}} */
    var subTimerSummonOverridesJson: String
        @Synchronized get() = prefs.getString(KEY_SUB_SUMMON_OVERRIDES, "")!!
        set(value) = put(KEY_SUB_SUMMON_OVERRIDES) { putString(KEY_SUB_SUMMON_OVERRIDES, value) }

    /** JSON string array of user-added custom summon names (all trigger fixed summon CD). */
    var subTimerCustomSummonsJson: String
        @Synchronized get() = prefs.getString(KEY_SUB_CUSTOM_SUMMONS, "")!!
        set(value) = put(KEY_SUB_CUSTOM_SUMMONS) { putString(KEY_SUB_CUSTOM_SUMMONS, value) }

    var subTimerStarredScrollsJson: String
        @Synchronized get() = prefs.getString(KEY_SUB_STARRED_SCROLLS, "")!!
        set(value) = put(KEY_SUB_STARRED_SCROLLS) { putString(KEY_SUB_STARRED_SCROLLS, value) }

    var subTimerStarredScrollsInit: Boolean
        @Synchronized get() = prefs.getBoolean(KEY_SUB_STARRED_SCROLLS_INIT, false)
        set(value) = put(KEY_SUB_STARRED_SCROLLS_INIT) { putBoolean(KEY_SUB_STARRED_SCROLLS_INIT, value) }

    var subTimerStarredSummonsJson: String
        @Synchronized get() = prefs.getString(KEY_SUB_STARRED_SUMMONS, "")!!
        set(value) = put(KEY_SUB_STARRED_SUMMONS) { putString(KEY_SUB_STARRED_SUMMONS, value) }

    var subTimerStarredSummonsInit: Boolean
        @Synchronized get() = prefs.getBoolean(KEY_SUB_STARRED_SUMMONS_INIT, false)
        set(value) = put(KEY_SUB_STARRED_SUMMONS_INIT) { putBoolean(KEY_SUB_STARRED_SUMMONS_INIT, value) }

    var subTimerStarredNinjasJson: String
        @Synchronized get() = prefs.getString(KEY_SUB_STARRED_NINJAS, "")!!
        set(value) = put(KEY_SUB_STARRED_NINJAS) { putString(KEY_SUB_STARRED_NINJAS, value) }

    fun addListener(l: (String) -> Unit) { listeners += l }
    fun removeListener(l: (String) -> Unit) { listeners -= l }

    private inline fun put(key: String, edit: SharedPreferences.Editor.() -> Unit) {
        synchronized(this) { prefs.edit().apply(edit).apply() }
        for (l in listeners) l(key)
    }

    companion object {
        const val KEY_PLAYER_NAMES = "playerNames"
        const val KEY_POLL_INTERVAL = "pollIntervalMs"
        const val KEY_PLAYER_SIDE = "playerSide"
        const val KEY_AUTO_SIDE_RECOGNITION = "autoSideRecognition"
        const val KEY_PRE_MATCH_SIDE_RECOGNITION = "preMatchSideRecognition"
        const val KEY_REMEMBER_SIDE = "rememberSide"
        const val KEY_NINJA_QUERY = "ninjaQuery"
        const val KEY_SHOW_BOTH = "showBothSides"
        const val KEY_OVERLAY_MODE = "overlayMode"
        const val KEY_OVERLAY_ENABLED = "overlayEnabled"
        const val KEY_WINDOW_OPACITY = "windowOpacity"
        const val KEY_MINI_OPACITY = "miniOpacity"
        const val KEY_FONT_SCALE = "fontScale"
        const val KEY_CARD_WIDTH = "cardWidth"
        const val KEY_CARD_HEIGHT = "cardHeight"
        const val KEY_OVERLAY_X = "overlayX"
        const val KEY_OVERLAY_Y = "overlayY"
        const val KEY_PREFER_PROJECTION = "preferProjection"
        const val KEY_AI_ENABLED = "aiEnabled"
        const val KEY_UPDATE_SOURCE = "updateSource"
        const val KEY_AUTO_UPDATES = "autoCheckUpdates"
        const val KEY_DEBUG = "debug"
        const val KEY_SHOW_NOTICE = "showNotice"
        const val KEY_WARN_RED = "warnRed"
        const val KEY_WARN_SECONDS = "warnSeconds"
        const val KEY_WARN_SOUND = "warnSound"
        const val KEY_WARN_SOUND_FILE = "warnSoundFile"
        const val KEY_CALIB_PROFILE = "calibProfile"
        const val KEY_CALIB_LEFT_BEADS = "calibLeftBeads"
        const val KEY_CALIB_RIGHT_BEADS = "calibRightBeads"
        const val KEY_CALIB_LEFT_AVATAR = "calibLeftAvatar"
        const val KEY_CALIB_RIGHT_AVATAR = "calibRightAvatar"
        const val KEY_SUB_ENABLED = "subTimerEnabled"
        const val KEY_SUB_OPACITY = "subTimerOpacity"
        const val KEY_SUB_X = "subTimerX"
        const val KEY_SUB_Y = "subTimerY"
        const val KEY_SUB_AUTO_RESET = "subTimerAutoReset"
        const val KEY_SUB_SCROLL = "subTimerScroll"
        const val KEY_SUB_LEAD_ENABLED = "subTimerLeadEnabled"
        const val KEY_SUB_LEAD_SECONDS = "subTimerLeadSeconds"
        const val KEY_SUB_SUMMON_SEC = "subTimerSummonSec"
        const val KEY_SUB_SUMMON_SEC_VER = "subTimerSummonSecVer"
        const val KEY_SUB_VOICE_ENABLED = "subTimerVoiceEnabled"
        const val KEY_SUB_VOICE_MIC_ID = "subTimerVoiceMicId"
        const val KEY_SUB_VOICE_THRESHOLD = "subTimerVoiceThreshold"
        const val KEY_SUB_VOICE_DEBOUNCE_MS = "subTimerVoiceDebounceMs"
        const val KEY_SUB_VOICE_ENGINE = "subTimerVoiceEngine"
        const val KEY_SUB_VOICE_MIC_GAIN = "subTimerVoiceMicGain"
        const val KEY_SUB_VOICE_CLOUD_PROVIDER = "subTimerVoiceCloudProvider"
        const val KEY_SUB_VOICE_CLOUD_URL = "subTimerVoiceCloudUrl"
        const val KEY_SUB_VOICE_CLOUD_API_KEY = "subTimerVoiceCloudApiKey"
        const val KEY_SUB_VOICE_CLOUD_MODEL = "subTimerVoiceCloudModel"
        const val KEY_SUB_VOICE_LANGUAGE = "subTimerVoiceLanguage"
        const val KEY_SUB_CUSTOM_KEYWORDS = "subTimerCustomKeywordsJson"
        const val KEY_SUB_NINJA_OVERRIDES = "subTimerNinjaOverridesJson"
        const val KEY_SUB_SCROLL_OVERRIDES = "subTimerScrollOverridesJson"
        const val KEY_SUB_SUMMON_OVERRIDES = "subTimerSummonOverridesJson"
        const val KEY_SUB_CUSTOM_SUMMONS = "subTimerCustomSummonsJson"
        const val KEY_SUB_STARRED_SCROLLS = "subTimerStarredScrollsJson"
        const val KEY_SUB_STARRED_SCROLLS_INIT = "subTimerStarredScrollsInit"
        const val KEY_SUB_STARRED_SUMMONS = "subTimerStarredSummonsJson"
        const val KEY_SUB_STARRED_SUMMONS_INIT = "subTimerStarredSummonsInit"
        const val KEY_SUB_STARRED_NINJAS = "subTimerStarredNinjasJson"
        /** Native order: left beads, right beads, left avatar, right avatar. */
        val KEY_CALIB_RECTS = listOf(KEY_CALIB_LEFT_BEADS, KEY_CALIB_RIGHT_BEADS, KEY_CALIB_LEFT_AVATAR, KEY_CALIB_RIGHT_AVATAR)
        /** The overlay card is designed at 100 %; the old one-line pill used 75 %. */
        const val DEFAULT_FONT_SCALE = 1.00f
        const val FONT_SCALE_MIN = 0.25f
        const val FONT_SCALE_MAX = 3.00f
        const val FONT_SCALE_STEP = 0.01f
        const val CARD_STRETCH_MAX = 3.00f
        const val CARD_STRETCH_STEP = 0.05f
        const val DEFAULT_POLL_INTERVAL_MS = 16
        const val POLL_INTERVAL_MIN_MS = 16
        const val POLL_INTERVAL_MAX_MS = 1000
        /** A whole number of milliseconds in [POLL_INTERVAL_MIN_MS, POLL_INTERVAL_MAX_MS]; null = invalid (Go parsePollInterval). */
        fun parsePollInterval(text: String): Int? =
            text.trim().toIntOrNull()?.takeIf { it in POLL_INTERVAL_MIN_MS..POLL_INTERVAL_MAX_MS }
        const val WARN_SECONDS_MIN = 0.1
        const val WARN_SECONDS_MAX = 15.0
        fun clampWarnSeconds(v: Double): Double =
            if (v.isNaN()) 3.0 else (Math.round(v * 10) / 10.0).coerceIn(WARN_SECONDS_MIN, WARN_SECONDS_MAX)
        fun clampLeadSeconds(v: Double): Double =
            if (v.isNaN() || v.isInfinite()) 0.8 else (Math.round(v * 10) / 10.0).coerceIn(0.0, 10.0)
        fun clampSummonSeconds(v: Double): Double =
            if (v.isNaN() || v.isInfinite()) 20.0 else (Math.round(v * 10) / 10.0).coerceIn(1.0, 120.0)
    }
}
