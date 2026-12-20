package com.narutotimer.subtimer

import android.content.Context
import android.os.Handler
import android.os.Looper
import com.narutotimer.Settings
import com.narutotimer.tracker.Session
import java.util.concurrent.CopyOnWriteArrayList

/**
 * Shared coordinator for the Android companion skill timer, synchronizing:
 *   - SubTimerEngine (4 slots, lead time, per-ninja/per-scroll overrides)
 *   - VoiceCommandParser (custom aliases + dialect soft matching + opponent skills)
 *   - AcousticTemplateStore (personal voiceprint CMVN MFCC+Delta Cosine-DTW)
 *   - VoiceEngine (Silero VAD + SenseVoiceSmall INT8 or built-in Zipformer CTC)
 *   - Session opponent ninja sync & match-end auto-reset
 */
class SubTimerRuntime(
    context: Context,
    private val settings: Settings,
    private val session: Session,
) {
    private val appCtx = context.applicationContext
    private val main = Handler(Looper.getMainLooper())

    val book: SkillBook = SkillBook.get(appCtx)
    val engine: SubTimerEngine = SubTimerEngine(book)
    val parser: VoiceCommandParser = VoiceCommandParser(book)
    val templates: AcousticTemplateStore = AcousticTemplateStore(appCtx)

    @Volatile var voiceReady: Boolean = false
        private set
    @Volatile var voiceStatusText: String = "离线语音未开启"
        private set
    @Volatile var voiceLastHit: String = ""
        private set
    @Volatile var voiceLastRawHeard: String = ""
        private set
    @Volatile var voiceLevel: Float = 0f
        private set

    private var overlayActive = false
    private var settingsActive = false

    private val stateListeners = CopyOnWriteArrayList<() -> Unit>()
    private val levelListeners = CopyOnWriteArrayList<(Float) -> Unit>()

    private val voice = VoiceEngine(
        context = appCtx,
        parser = parser,
        templates = templates,
        onCommand = { cmd, raw -> handleVoiceCommand(cmd, raw) },
        onStatus = { ready, msg ->
            voiceReady = ready
            voiceStatusText = msg
            notifyState()
        },
        onHeard = { displayMsg, rawTranscript ->
            voiceLastHit = displayMsg
            val clean = rawTranscript.trim().trim('。', '，', '、', '！', '？', '.', ',', '!', '?', ' ')
            if (clean.isNotEmpty()) voiceLastRawHeard = clean
            notifyState()
        },
        onLevel = { lv ->
            voiceLevel = lv
            main.post { for (l in levelListeners) l(lv) }
        },
    )

    private val settingsListener: (String) -> Unit = { key ->
        if (key.startsWith("subTimer")) {
            reloadFromSettings()
        }
    }

    init {
        engine.applySettings(settings)
        syncOpponentAndKeywords()
        settings.addListener(settingsListener)
        session.subTimerListener = { main.post { syncOpponentAndKeywords() } }
        session.matchEndListener = {
            if (settings.subTimerAutoReset) {
                engine.resetAll("对局结束自动重置")
                notifyState()
            }
        }
    }

    fun addStateListener(l: () -> Unit) { stateListeners += l }
    fun removeStateListener(l: () -> Unit) { stateListeners -= l }

    fun addLevelListener(l: (Float) -> Unit) { levelListeners += l }
    fun removeLevelListener(l: (Float) -> Unit) { levelListeners -= l }

    fun setOverlayActive(active: Boolean) {
        overlayActive = active
        syncVoiceLifecycle()
    }

    fun setSettingsActive(active: Boolean) {
        settingsActive = active
        syncVoiceLifecycle()
    }

    fun reloadFromSettings(forceVoiceRestart: Boolean = false) {
        engine.applySettings(settings)
        syncOpponentAndKeywords()
        syncVoiceLifecycle(forceVoiceRestart)
        notifyState()
    }

    fun syncOpponentAndKeywords() {
        val opp = session.currentOpponentNinja()
        val oppChanged = engine.setOpponentNinja(opp)
        val custom = OverridesCodec.decodeCustomKeywords(settings.subTimerCustomKeywordsJson)
        val nOvs = OverridesCodec.decodeNinjaOverrides(settings.subTimerNinjaOverridesJson)
        val sOvs = OverridesCodec.decodeScrollOverrides(settings.subTimerScrollOverridesJson)
        val customSums = OverridesCodec.decodeStringList(settings.subTimerCustomSummonsJson)
        val sumOvs = OverridesCodec.decodeSummonOverrides(settings.subTimerSummonOverridesJson)
        parser.configure(custom, opp, nOvs, sOvs, customSums, sumOvs)
        if (oppChanged) notifyState()
    }

    fun starredScrolls(): List<String> {
        if (!settings.subTimerStarredScrollsInit) {
            val def = book.defaultStarredScrolls()
            settings.subTimerStarredScrollsJson = OverridesCodec.encodeStringList(def)
            settings.subTimerStarredScrollsInit = true
            return def
        }
        return OverridesCodec.decodeStringList(settings.subTimerStarredScrollsJson)
    }

    fun starredSummons(): List<String> {
        if (!settings.subTimerStarredSummonsInit) {
            val def = book.defaultStarredSummons()
            settings.subTimerStarredSummonsJson = OverridesCodec.encodeStringList(def)
            settings.subTimerStarredSummonsInit = true
            return def
        }
        return OverridesCodec.decodeStringList(settings.subTimerStarredSummonsJson)
    }

    fun starredNinjas(): List<String> = OverridesCodec.decodeStringList(settings.subTimerStarredNinjasJson)

    fun customSummons(): List<String> = OverridesCodec.decodeStringList(settings.subTimerCustomSummonsJson)

    fun toggleScrollStar(shortName: String): Boolean {
        val cur = starredScrolls().toMutableList()
        val target = SkillBook.normKey(shortName)
        val existed = cur.removeAll { SkillBook.normKey(it) == target }
        if (!existed) cur += shortName.trim()
        settings.subTimerStarredScrollsInit = true
        settings.subTimerStarredScrollsJson = OverridesCodec.encodeStringList(cur)
        notifyState()
        return !existed
    }

    fun toggleSummonStar(name: String): Boolean {
        val cur = starredSummons().toMutableList()
        val target = SkillBook.normKey(name)
        val existed = cur.removeAll { SkillBook.normKey(it) == target }
        if (!existed) cur += name.trim()
        settings.subTimerStarredSummonsInit = true
        settings.subTimerStarredSummonsJson = OverridesCodec.encodeStringList(cur)
        notifyState()
        return !existed
    }

    fun toggleNinjaStar(name: String): Boolean {
        val cur = starredNinjas().toMutableList()
        val target = SkillBook.normKey(name)
        val existed = cur.removeAll { SkillBook.normKey(it) == target }
        if (!existed) cur += name.trim()
        settings.subTimerStarredNinjasJson = OverridesCodec.encodeStringList(cur)
        notifyState()
        return !existed
    }

    fun addCustomSummon(rawName: String): Pair<String, Boolean> {
        val name = rawName.trim()
        require(name.isNotEmpty()) { "通灵名称不能为空" }
        require(name.length <= 12) { "通灵名称请控制在 12 个字以内" }
        val existingAll = book.summons(customSummons())
        val match = existingAll.firstOrNull { SkillBook.normKey(it.name) == SkillBook.normKey(name) }
        val finalName = match?.name ?: name
        val isNew = match == null
        if (isNew) {
            val next = customSummons().toMutableList()
            next += finalName
            settings.subTimerCustomSummonsJson = OverridesCodec.encodeStringList(next)
        }
        val stars = starredSummons().toMutableList()
        if (stars.none { SkillBook.normKey(it) == SkillBook.normKey(finalName) }) {
            stars += finalName
            settings.subTimerStarredSummonsInit = true
            settings.subTimerStarredSummonsJson = OverridesCodec.encodeStringList(stars)
        }
        syncOpponentAndKeywords()
        notifyState()
        return finalName to isNew
    }

    fun removeCustomSummon(name: String) {
        val target = SkillBook.normKey(name)
        val next = customSummons().filterNot { SkillBook.normKey(it) == target }
        settings.subTimerCustomSummonsJson = OverridesCodec.encodeStringList(next)
        val ovs = OverridesCodec.decodeSummonOverrides(settings.subTimerSummonOverridesJson)
        ovs.remove(name)
        settings.subTimerSummonOverridesJson = OverridesCodec.encodeSummonOverrides(ovs)
        val stars = starredSummons().filterNot { SkillBook.normKey(it) == target }
        settings.subTimerStarredSummonsJson = OverridesCodec.encodeStringList(stars)
        templates.removeTarget(VoiceCommandKind.SUMMON, name)
        syncOpponentAndKeywords()
        notifyState()
    }

    fun sortScrollsByStar(list: List<SecretScroll>): List<SecretScroll> {
        val starSet = starredScrolls().map { SkillBook.normKey(it) }.toHashSet()
        val (s, r) = list.partition { SkillBook.normKey(it.shortName) in starSet }
        return s + r
    }

    fun sortSummonsByStar(list: List<SummonBeast>): List<SummonBeast> {
        val starSet = starredSummons().map { SkillBook.normKey(it) }.toHashSet()
        val (s, r) = list.partition { SkillBook.normKey(it.name) in starSet }
        return s + r
    }

    fun sortNinjasByStar(list: List<NinjaSkills>): List<NinjaSkills> {
        val starSet = starredNinjas().map { SkillBook.normKey(it) }.toHashSet()
        val (s, r) = list.partition { SkillBook.normKey(it.ninjaName) in starSet }
        return s + r
    }

    fun selectScroll(shortName: String) {
        val sc = engine.setActiveScroll(shortName)
        settings.subTimerScroll = sc.shortName
        syncOpponentAndKeywords()
        notifyState()
    }

    fun triggerManual(slot: SubSlot) {
        engine.trigger(slot, "手动")
        notifyState()
    }

    fun clearSlot(slot: SubSlot) {
        engine.clear(slot, "清除")
        notifyState()
    }

    fun resetAll(reason: String = "重置") {
        engine.resetAll(reason)
        notifyState()
    }

    fun toggleVoice(): Boolean {
        val next = !settings.subTimerVoiceEnabled
        settings.subTimerVoiceEnabled = next
        syncVoiceLifecycle()
        notifyState()
        return next
    }

    fun isVoiceRunning(): Boolean = voice.isRunning

    fun setLiveMicGain(gain: Float) = voice.setMicGain(gain)

    fun pauseVoiceTemporarily() {
        if (voice.isRunning) voice.stop()
    }

    fun resumeVoiceIfConfigured() = syncVoiceLifecycle()

    fun enhanceAudio(raw: FloatArray): FloatArray = voice.enhanceAudio(raw)

    fun beginCalibration(cb: (rawSamples: FloatArray, cleanSamples: FloatArray, heardText: String) -> Unit) {
        voice.beginCalibration(cb)
    }

    fun cancelCalibration() {
        voice.cancelCalibration()
    }

    /** Appends an ASR-heard phrase (e.g. accented "把地" -> 霸体, "旁蟹" -> 螃蟹) into persistent custom aliases. */
    fun bindHeardPhrase(phrase: String, kind: VoiceCommandKind, scrollName: String = ""): Boolean {
        val clean = phrase.trim().trim('。', '，', '、', '！', '？', '.', ',', '!', '?', ' ')
        if (clean.isEmpty() || clean.length > 10) return false
        if (kind == VoiceCommandKind.SUMMON && scrollName.isNotEmpty() && scrollName != "通灵") {
            val map = OverridesCodec.decodeSummonOverrides(settings.subTimerSummonOverridesJson).toMutableMap()
            val ov = map[scrollName] ?: SummonOverride()
            if (ov.aliases.any { it.equals(clean, ignoreCase = true) }) return false
            map[scrollName] = ov.copy(aliases = ov.aliases + clean)
            settings.subTimerSummonOverridesJson = OverridesCodec.encodeSummonOverrides(map)
            syncOpponentAndKeywords()
            return true
        }
        when (kind) {
            VoiceCommandKind.SKILL1, VoiceCommandKind.SKILL2, VoiceCommandKind.SCROLL, VoiceCommandKind.SUMMON -> {
                val cur = OverridesCodec.decodeCustomKeywords(settings.subTimerCustomKeywordsJson)
                fun addUniq(list: List<String>): Pair<List<String>, Boolean> {
                    if (list.any { it.equals(clean, ignoreCase = true) }) return list to false
                    return (list + clean) to true
                }
                val (next, changed) = when (kind) {
                    VoiceCommandKind.SKILL1 -> addUniq(cur.skill1).let { (l, c) -> cur.copy(skill1 = l) to c }
                    VoiceCommandKind.SKILL2 -> addUniq(cur.skill2).let { (l, c) -> cur.copy(skill2 = l) to c }
                    VoiceCommandKind.SCROLL -> addUniq(cur.scroll).let { (l, c) -> cur.copy(scroll = l) to c }
                    VoiceCommandKind.SUMMON -> addUniq(cur.summon).let { (l, c) -> cur.copy(summon = l) to c }
                    else -> cur to false
                }
                if (!changed) return false
                settings.subTimerCustomKeywordsJson = OverridesCodec.encodeCustomKeywords(next)
                syncOpponentAndKeywords()
                return true
            }
            VoiceCommandKind.SCROLL_NAMED -> {
                val targetScroll = scrollName.ifEmpty { settings.subTimerScroll }
                val map = OverridesCodec.decodeScrollOverrides(settings.subTimerScrollOverridesJson).toMutableMap()
                val ov = map[targetScroll] ?: ScrollOverride()
                if (ov.aliases.any { it.equals(clean, ignoreCase = true) }) return false
                map[targetScroll] = ov.copy(aliases = ov.aliases + clean)
                settings.subTimerScrollOverridesJson = OverridesCodec.encodeScrollOverrides(map)
                syncOpponentAndKeywords()
                return true
            }
            else -> return false
        }
    }

    private fun syncVoiceLifecycle(forceRestart: Boolean = false) {
        val shouldRun = settings.subTimerVoiceEnabled && (overlayActive || settingsActive)
        if (shouldRun) {
            voice.start(
                micId = settings.subTimerVoiceMicId,
                threshold = settings.subTimerVoiceThreshold,
                debounceMs = settings.subTimerVoiceDebounceMs,
                engineMode = settings.subTimerVoiceEngine,
                language = settings.subTimerVoiceLanguage,
                micGain = settings.subTimerVoiceMicGain,
                cloudConfig = CloudAsrConfig(
                    provider = settings.subTimerVoiceCloudProvider,
                    url = settings.subTimerVoiceCloudUrl,
                    apiKey = settings.subTimerVoiceCloudApiKey,
                    model = settings.subTimerVoiceCloudModel,
                    language = settings.subTimerVoiceLanguage,
                ),
                forceRestart = forceRestart,
            )
        } else {
            if (voice.isRunning) {
                voice.stop()
            } else {
                voiceReady = false
                voiceStatusText = if (settings.subTimerVoiceEnabled) "待开启副计时悬浮窗后监听" else "离线语音已关闭"
            }
        }
    }

    private fun handleVoiceCommand(cmd: VoiceCommand, raw: String) {
        val msg = when (cmd.kind) {
            VoiceCommandKind.SKILL1 -> engine.trigger(SubSlot.SKILL1, "语音[$raw]")
            VoiceCommandKind.SKILL2 -> engine.trigger(SubSlot.SKILL2, "语音[$raw]")
            VoiceCommandKind.SCROLL -> engine.trigger(SubSlot.SCROLL, "语音[$raw]")
            VoiceCommandKind.SCROLL_NAMED -> {
                val r = engine.triggerScrollByName(cmd.scrollName, "语音[$raw]")
                settings.subTimerScroll = engine.activeScroll().shortName
                r
            }
            VoiceCommandKind.SUMMON -> engine.trigger(SubSlot.SUMMON, "语音[$raw]")
            VoiceCommandKind.RESET -> {
                engine.resetAll("语音重置[$raw]")
                "语音重置[$raw]"
            }
            VoiceCommandKind.NONE -> return
        }
        voiceLastHit = msg
        notifyState()
    }

    private fun notifyState() {
        main.post { for (l in stateListeners) l() }
    }
}
