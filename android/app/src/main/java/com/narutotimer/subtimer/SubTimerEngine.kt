package com.narutotimer.subtimer

import android.os.SystemClock
import com.narutotimer.Settings
import kotlin.math.max

enum class SubSlot(val index: Int, val label: String) {
    SKILL1(0, "一技能"),
    SKILL2(1, "二技能"),
    SCROLL(2, "秘卷"),
    SUMMON(3, "通灵"),
}

data class SubSlotSnapshot(
    val slot: SubSlot,
    val title: String,
    val subtitle: String,
    val durationSec: Double,
    val estimated: Boolean,
    val running: Boolean,
    val remainingSec: Double,
    val displayText: String,
    val progress: Float,
    val source: String,
)

data class SubTimerSnapshot(
    val opponentNinja: String,
    val ninjaMatched: Boolean,
    val scrollShortName: String,
    val scrollFullName: String,
    val scrollSec: Double,
    val leadTimeEnabled: Boolean,
    val leadTimeSeconds: Double,
    val slots: List<SubSlotSnapshot>,
    val anyRunning: Boolean,
    val lastEvent: String,
)

/**
 * Thread-safe 4-slot opponent companion cooldown engine:
 *   - Skill 1 / Skill 2: auto-filled from official catalog + per-ninja user overrides
 *   - Secret Scroll: official Lv.30 max-level table + per-scroll user overrides
 *   - Summon: fixed 20s default (user-editable)
 *   - Optional Lead-Time Compensation ("提前冷却 X 秒", deducted on trigger, clamped >= 0.5s)
 */
class SubTimerEngine(private val book: SkillBook) {
    private val lock = Any()

    private var opponentNinja = ""
    private var ninjaInfo: NinjaSkills? = null
    private var activeScroll: SecretScroll = book.defaultScroll()

    private var leadEnabled = false
    private var leadSeconds = 0.8
    private var summonSec = book.summonDefaultSeconds
    private var ninjaOverrides: Map<String, NinjaOverride> = emptyMap()
    private var scrollOverrides: Map<String, ScrollOverride> = emptyMap()

    private class SlotRuntime {
        var running = false
        var startNanos = 0L
        var totalDurationSec = 0.0
        var effectiveSec = 0.0
        var source = ""
    }

    private val runtimes = Array(4) { SlotRuntime() }
    private var lastEvent = ""

    fun applySettings(settings: Settings) = synchronized(lock) {
        leadEnabled = settings.subTimerLeadEnabled
        leadSeconds = settings.subTimerLeadSeconds
        summonSec = settings.subTimerSummonSec
        ninjaOverrides = OverridesCodec.decodeNinjaOverrides(settings.subTimerNinjaOverridesJson)
        scrollOverrides = OverridesCodec.decodeScrollOverrides(settings.subTimerScrollOverridesJson)
        book.lookupScroll(settings.subTimerScroll)?.let { activeScroll = it }
    }

    fun setOpponentNinja(name: String): Boolean = synchronized(lock) {
        val clean = name.trim()
        if (clean == opponentNinja) return@synchronized false
        opponentNinja = clean
        ninjaInfo = if (clean.isNotEmpty()) book.lookupNinja(clean) else null
        true
    }

    fun setActiveScroll(name: String): SecretScroll = synchronized(lock) {
        book.lookupScroll(name)?.let { activeScroll = it }
        activeScroll
    }

    fun activeScroll(): SecretScroll = synchronized(lock) { activeScroll }

    fun effectiveScrollSeconds(shortName: String): Double = synchronized(lock) {
        val ov = scrollOverrides[shortName]
        if (ov != null && ov.seconds > 0) return@synchronized ov.seconds
        book.lookupScroll(shortName)?.maxLevelSeconds ?: 25.0
    }

    fun trigger(slot: SubSlot, source: String, nowNanos: Long = SystemClock.elapsedRealtimeNanos()): String = synchronized(lock) {
        val total = slotDurationLocked(slot)
        val eff = applyLeadLocked(total)
        val rt = runtimes[slot.index]
        rt.running = true
        rt.startNanos = nowNanos
        rt.totalDurationSec = total
        rt.effectiveSec = eff
        rt.source = source
        val leadNote = if (leadEnabled && leadSeconds > 0) " (提前-${SkillBook.formatSeconds(leadSeconds)})" else ""
        val msg = "$source · ${slot.label} ${SkillBook.formatSeconds(total)}$leadNote"
        lastEvent = msg
        msg
    }

    fun triggerScrollByName(scrollQuery: String, source: String, nowNanos: Long = SystemClock.elapsedRealtimeNanos()): String = synchronized(lock) {
        book.lookupScroll(scrollQuery)?.let { activeScroll = it }
        val total = slotDurationLocked(SubSlot.SCROLL)
        val eff = applyLeadLocked(total)
        val rt = runtimes[SubSlot.SCROLL.index]
        rt.running = true
        rt.startNanos = nowNanos
        rt.totalDurationSec = total
        rt.effectiveSec = eff
        rt.source = source
        val leadNote = if (leadEnabled && leadSeconds > 0) " (提前-${SkillBook.formatSeconds(leadSeconds)})" else ""
        val msg = "$source · 秘卷[${activeScroll.shortName}] ${SkillBook.formatSeconds(total)}$leadNote"
        lastEvent = msg
        msg
    }

    fun clear(slot: SubSlot, reason: String = "清除") = synchronized(lock) {
        val rt = runtimes[slot.index]
        rt.running = false
        rt.startNanos = 0L
        rt.source = ""
        lastEvent = "$reason · ${slot.label}"
    }

    fun resetAll(reason: String = "重置") = synchronized(lock) {
        for (rt in runtimes) {
            rt.running = false
            rt.startNanos = 0L
            rt.source = ""
        }
        lastEvent = reason
    }

    fun anyRunning(nowNanos: Long = SystemClock.elapsedRealtimeNanos()): Boolean = synchronized(lock) {
        runtimes.any { rt ->
            if (!rt.running) false
            else {
                val rem = rt.effectiveSec - (nowNanos - rt.startNanos) / 1e9
                if (rem <= 0.0) {
                    rt.running = false
                    false
                } else true
            }
        }
    }

    fun snapshot(nowNanos: Long = SystemClock.elapsedRealtimeNanos()): SubTimerSnapshot = synchronized(lock) {
        val list = ArrayList<SubSlotSnapshot>(4)
        var anyRun = false
        for (slot in SubSlot.values()) {
            val rt = runtimes[slot.index]
            var running = rt.running
            var rem = 0.0
            if (running) {
                rem = rt.effectiveSec - (nowNanos - rt.startNanos) / 1e9
                if (rem <= 0.0) {
                    rt.running = false
                    running = false
                    rem = 0.0
                }
            }
            if (running) anyRun = true
            val baseDur = if (running && rt.totalDurationSec > 0) rt.totalDurationSec else slotDurationLocked(slot)
            val denom = if (running && rt.effectiveSec > 0) rt.effectiveSec else max(0.5, baseDur)
            val progress = if (running) (rem / denom).toFloat().coerceIn(0f, 1f) else 0f
            val display = if (running) {
                if (rem >= 10.0) String.format(java.util.Locale.US, "%.0f", Math.ceil(rem - 0.05))
                else String.format(java.util.Locale.US, "%.1f", rem)
            } else {
                "就绪"
            }
            list += SubSlotSnapshot(
                slot = slot,
                title = slot.label,
                subtitle = slotSubtitleLocked(slot),
                durationSec = baseDur,
                estimated = slotEstimatedLocked(slot),
                running = running,
                remainingSec = rem,
                displayText = display,
                progress = progress,
                source = rt.source,
            )
        }
        SubTimerSnapshot(
            opponentNinja = opponentNinja,
            ninjaMatched = ninjaInfo != null,
            scrollShortName = activeScroll.shortName,
            scrollFullName = activeScroll.name,
            scrollSec = slotDurationLocked(SubSlot.SCROLL),
            leadTimeEnabled = leadEnabled,
            leadTimeSeconds = leadSeconds,
            slots = list,
            anyRunning = anyRun,
            lastEvent = lastEvent,
        )
    }

    private fun applyLeadLocked(totalSec: Double): Double {
        if (!leadEnabled || leadSeconds <= 0.0) return max(0.5, totalSec)
        return max(0.5, totalSec - leadSeconds)
    }

    private fun currentNinjaOverrideLocked(): NinjaOverride? {
        val key = ninjaInfo?.ninjaName ?: opponentNinja
        if (key.isEmpty()) return null
        return ninjaOverrides[key] ?: ninjaOverrides[opponentNinja]
    }

    private fun slotDurationLocked(slot: SubSlot): Double = when (slot) {
        SubSlot.SKILL1 -> {
            val ov = currentNinjaOverrideLocked()
            when {
                ov != null && ov.skill1Sec > 0 -> ov.skill1Sec
                ninjaInfo != null -> ninjaInfo!!.skill1Seconds
                else -> SkillBook.DEFAULT_SKILL1_SECONDS
            }
        }
        SubSlot.SKILL2 -> {
            val ov = currentNinjaOverrideLocked()
            when {
                ov != null && ov.skill2Sec > 0 -> ov.skill2Sec
                ninjaInfo != null -> ninjaInfo!!.skill2Seconds
                else -> SkillBook.DEFAULT_SKILL2_SECONDS
            }
        }
        SubSlot.SCROLL -> {
            val ov = scrollOverrides[activeScroll.shortName]
            if (ov != null && ov.seconds > 0) ov.seconds else activeScroll.maxLevelSeconds
        }
        SubSlot.SUMMON -> if (summonSec > 0) summonSec else SkillBook.DEFAULT_SUMMON_SECONDS
    }

    private fun slotSubtitleLocked(slot: SubSlot): String = when (slot) {
        SubSlot.SKILL1 -> ninjaInfo?.skill1Name?.ifEmpty { "默认" } ?: "默认"
        SubSlot.SKILL2 -> ninjaInfo?.skill2Name?.ifEmpty { "默认" } ?: "默认"
        SubSlot.SCROLL -> activeScroll.shortName
        SubSlot.SUMMON -> "固定${SkillBook.formatSeconds(slotDurationLocked(SubSlot.SUMMON))}"
    }

    private fun slotEstimatedLocked(slot: SubSlot): Boolean = when (slot) {
        SubSlot.SKILL1 -> currentNinjaOverrideLocked()?.skill1Sec?.let { it > 0 } != true && (ninjaInfo == null || ninjaInfo!!.estimated1)
        SubSlot.SKILL2 -> currentNinjaOverrideLocked()?.skill2Sec?.let { it > 0 } != true && (ninjaInfo == null || ninjaInfo!!.estimated2)
        else -> false
    }
}
