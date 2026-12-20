package com.narutotimer.overlay

import android.content.Context
import android.graphics.Typeface
import android.graphics.drawable.GradientDrawable
import android.text.TextUtils
import android.view.Gravity
import android.view.MotionEvent
import android.view.View
import android.view.ViewConfiguration
import android.view.ViewGroup
import android.widget.FrameLayout
import android.widget.HorizontalScrollView
import android.widget.LinearLayout
import android.widget.ProgressBar
import android.widget.TextView
import com.narutotimer.subtimer.SkillBook
import com.narutotimer.subtimer.SubSlot
import com.narutotimer.subtimer.SubSlotSnapshot
import com.narutotimer.subtimer.SubTimerSnapshot
import com.narutotimer.tracker.TimerColors
import com.narutotimer.ui.Ui
import kotlin.math.abs
import kotlin.math.roundToInt

/**
 * Independent floating companion card (second TYPE_ACCESSIBILITY_OVERLAY window)
 * displaying opponent's 4 skills (一技能 / 二技能 / 满级秘卷 / 固定20s通灵)
 * with tap-to-trigger, long-press-to-clear, inline scroll quick switcher, and live voice status.
 */
class SubTimerOverlayView(context: Context) : LinearLayout(context) {
    interface Listener {
        fun onTrigger(slot: SubSlot)
        fun onClear(slot: SubSlot)
        fun onSelectScroll(shortName: String)
        fun onToggleVoice()
        fun onResetAll()
        fun onOpenSettings()
        fun onClose()
        fun onDrag(dx: Int, dy: Int)
        fun onDragEnd()
    }

    var listener: Listener? = null
    var onConfigChanged: (() -> Unit)? = null

    private val oppTitle: TextView
    private val leadBadge: TextView
    private val voiceBtn: TextView
    private val scrollBarText: TextView
    private val scrollDrawer: HorizontalScrollView
    private val scrollDrawerRow: LinearLayout
    private val footerText: TextView
    private val tileViews = arrayOfNulls<SlotTileView>(4)
    private var scrollDrawerOpen = false

    private val touchSlop = ViewConfiguration.get(context).scaledTouchSlop

    init {
        orientation = VERTICAL
        val pad = dp(8f)
        setPadding(pad, dp(7f), pad, dp(7f))
        background = GradientDrawable().apply {
            setColor(0xF2081922.toInt())
            cornerRadius = dp(12f).toFloat()
            setStroke(dp(1f), TimerColors.PANEL_BORDER)
        }

        // ---- Header (draggable handle + opponent name + lead badge + compact action buttons) ----
        val header = LinearLayout(context).apply {
            orientation = HORIZONTAL
            gravity = Gravity.CENTER_VERTICAL
        }
        oppTitle = TextView(context).apply {
            text = "副计时 · 待识别"
            textSize = 11.5f
            setTextColor(TimerColors.TAG_MINE)
            typeface = Typeface.create(Typeface.DEFAULT, 600, false)
            maxLines = 1
            ellipsize = TextUtils.TruncateAt.END
        }
        header.addView(oppTitle, LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f))

        leadBadge = TextView(context).apply {
            text = ""
            textSize = 9.5f
            setTextColor(TimerColors.CLOCK_WARN)
            typeface = Typeface.create(Typeface.DEFAULT, 600, false)
            background = pillBg(0xFF332612.toInt(), 0xFF6B4C1D.toInt())
            setPadding(dp(5f), dp(1.5f), dp(5f), dp(1.5f))
            visibility = View.GONE
        }
        header.addView(leadBadge, LayoutParams(ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT).apply {
            marginStart = dp(4f)
        })

        voiceBtn = miniBtn("麦", 0xFF15303F.toInt(), TimerColors.TAG_IDLE) { listener?.onToggleVoice() }
        val resetBtn = miniBtn("重", 0xFF15303F.toInt(), TimerColors.TAG_MINE) { listener?.onResetAll() }
        val settingsBtn = miniBtn("设", 0xFF15303F.toInt(), TimerColors.CLOCK_LIVE) { listener?.onOpenSettings() }
        val closeBtn = miniBtn("×", TimerColors.EXIT_BG, TimerColors.EXIT_TEXT) { listener?.onClose() }

        for (b in listOf(voiceBtn, resetBtn, settingsBtn, closeBtn)) {
            header.addView(b, LayoutParams(ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT).apply {
                marginStart = dp(4f)
            })
        }
        attachHeaderDrag(header)
        attachHeaderDrag(oppTitle)
        addView(header, LayoutParams(dp(236f), ViewGroup.LayoutParams.WRAP_CONTENT))

        // ---- Quick secret-scroll selector row ----
        val scrollRow = LinearLayout(context).apply {
            orientation = HORIZONTAL
            gravity = Gravity.CENTER_VERTICAL
            background = pillBg(0xFF0E2330.toInt(), 0xFF1F3E50.toInt())
            setPadding(dp(7f), dp(3.5f), dp(7f), dp(3.5f))
            setOnClickListener { toggleScrollDrawer() }
        }
        scrollBarText = TextView(context).apply {
            text = "秘卷：霸体 (35s) ▾"
            textSize = 10.5f
            setTextColor(0xFFCDE9F4.toInt())
            maxLines = 1
            ellipsize = TextUtils.TruncateAt.END
        }
        scrollRow.addView(scrollBarText, LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f))
        scrollRow.addView(TextView(context).apply {
            text = "切换"
            textSize = 10f
            setTextColor(TimerColors.CLOCK_LIVE)
        })
        addView(scrollRow, LayoutParams(dp(236f), ViewGroup.LayoutParams.WRAP_CONTENT).apply {
            topMargin = dp(5f)
        })

        // Collapsible quick-pick chips for common scrolls + "全部…" button to settings.
        scrollDrawerRow = LinearLayout(context).apply {
            orientation = HORIZONTAL
            gravity = Gravity.CENTER_VERTICAL
        }
        scrollDrawer = HorizontalScrollView(context).apply {
            isHorizontalScrollBarEnabled = false
            visibility = View.GONE
            addView(scrollDrawerRow)
        }
        populateQuickScrollChips(DEFAULT_QUICK_SCROLLS)
        addView(scrollDrawer, LayoutParams(dp(236f), ViewGroup.LayoutParams.WRAP_CONTENT).apply {
            topMargin = dp(4f)
        })

        // ---- 2x2 tactile skill countdown grid ----
        val row1 = LinearLayout(context).apply { orientation = HORIZONTAL }
        val row2 = LinearLayout(context).apply { orientation = HORIZONTAL }
        for (slot in SubSlot.values()) {
            val tile = SlotTileView(context, slot)
            tile.setOnClickListener { listener?.onTrigger(slot) }
            tile.setOnLongClickListener {
                listener?.onClear(slot)
                true
            }
            tileViews[slot.index] = tile
            val targetRow = if (slot.index < 2) row1 else row2
            targetRow.addView(tile, LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f).apply {
                if (slot.index % 2 == 1) marginStart = dp(6f)
            })
        }
        addView(row1, LayoutParams(dp(236f), ViewGroup.LayoutParams.WRAP_CONTENT).apply { topMargin = dp(6f) })
        addView(row2, LayoutParams(dp(236f), ViewGroup.LayoutParams.WRAP_CONTENT).apply { topMargin = dp(6f) })

        // ---- Footer status ----
        footerText = TextView(context).apply {
            text = "点击卡片计时 · 长按清空"
            textSize = 9.5f
            setTextColor(TimerColors.TAG_IDLE)
            maxLines = 1
            ellipsize = TextUtils.TruncateAt.END
        }
        addView(footerText, LayoutParams(dp(236f), ViewGroup.LayoutParams.WRAP_CONTENT).apply {
            topMargin = dp(5f)
        })
    }

    override fun onConfigurationChanged(newConfig: android.content.res.Configuration?) {
        super.onConfigurationChanged(newConfig)
        onConfigChanged?.invoke()
    }

    fun populateQuickScrollChips(names: List<String>) {
        scrollDrawerRow.removeAllViews()
        for (name in names) {
            val chip = miniBtn(name, 0xFF132D3D.toInt(), TimerColors.TAG_MINE) {
                scrollDrawerOpen = false
                scrollDrawer.visibility = View.GONE
                listener?.onSelectScroll(name)
            }
            scrollDrawerRow.addView(chip, LayoutParams(ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT).apply {
                marginEnd = dp(4f)
            })
        }
        val moreChip = miniBtn("全部秘卷…", 0xFF1B3C50.toInt(), TimerColors.CLOCK_LIVE) {
            scrollDrawerOpen = false
            scrollDrawer.visibility = View.GONE
            listener?.onOpenSettings()
        }
        scrollDrawerRow.addView(moreChip)
    }

    fun render(
        snap: SubTimerSnapshot,
        voiceEnabled: Boolean,
        voiceReady: Boolean,
        voiceInfo: String,
        voiceLastHit: String,
        warnRed: Boolean,
    ) {
        val opp = snap.opponentNinja
        oppTitle.text = if (opp.isNotEmpty()) {
            "对面 · $opp"
        } else {
            "副计时 · 待识别忍者"
        }

        if (snap.leadTimeEnabled && snap.leadTimeSeconds > 0.0) {
            leadBadge.text = "提前-${SkillBook.formatSeconds(snap.leadTimeSeconds)}"
            leadBadge.visibility = View.VISIBLE
        } else {
            leadBadge.visibility = View.GONE
        }

        when {
            voiceEnabled && voiceReady -> {
                voiceBtn.text = "麦●"
                voiceBtn.setTextColor(Ui.OK)
                voiceBtn.background = pillBg(0xFF103A2A.toInt(), 0xFF287454.toInt())
            }
            voiceEnabled -> {
                voiceBtn.text = "麦…"
                voiceBtn.setTextColor(TimerColors.CLOCK_WARN)
                voiceBtn.background = pillBg(0xFF332712.toInt(), 0xFF6B4C1D.toInt())
            }
            else -> {
                voiceBtn.text = "麦"
                voiceBtn.setTextColor(TimerColors.TAG_IDLE)
                voiceBtn.background = pillBg(0xFF15303F.toInt(), 0xFF24485A.toInt())
            }
        }

        scrollBarText.text = "秘卷：${snap.scrollShortName} (${SkillBook.formatSeconds(snap.scrollSec)}) ${if (scrollDrawerOpen) "▴" else "▾"}"

        for (slotSnap in snap.slots) {
            tileViews[slotSnap.slot.index]?.render(slotSnap, warnRed)
        }

        footerText.text = when {
            voiceEnabled && voiceLastHit.isNotEmpty() -> voiceLastHit
            snap.lastEvent.isNotEmpty() -> snap.lastEvent
            voiceEnabled && voiceInfo.isNotEmpty() -> voiceInfo
            else -> "点击卡片计时 · 长按清空 · 拖动顶栏移动"
        }
    }

    private fun toggleScrollDrawer() {
        scrollDrawerOpen = !scrollDrawerOpen
        scrollDrawer.visibility = if (scrollDrawerOpen) View.VISIBLE else View.GONE
    }

    private fun attachHeaderDrag(target: View) {
        var downX = 0f
        var downY = 0f
        var lastX = 0f
        var lastY = 0f
        var dragging = false
        target.setOnTouchListener { _, ev ->
            when (ev.actionMasked) {
                MotionEvent.ACTION_DOWN -> {
                    downX = ev.rawX
                    downY = ev.rawY
                    lastX = ev.rawX
                    lastY = ev.rawY
                    dragging = false
                    true
                }
                MotionEvent.ACTION_MOVE -> {
                    val dxTot = ev.rawX - downX
                    val dyTot = ev.rawY - downY
                    if (!dragging && (abs(dxTot) > touchSlop || abs(dyTot) > touchSlop)) {
                        dragging = true
                    }
                    if (dragging) {
                        val dx = (ev.rawX - lastX).roundToInt()
                        val dy = (ev.rawY - lastY).roundToInt()
                        if (dx != 0 || dy != 0) {
                            lastX = ev.rawX
                            lastY = ev.rawY
                            listener?.onDrag(dx, dy)
                        }
                    }
                    true
                }
                MotionEvent.ACTION_UP, MotionEvent.ACTION_CANCEL -> {
                    if (dragging) listener?.onDragEnd()
                    dragging = false
                    true
                }
                else -> false
            }
        }
    }

    private fun miniBtn(label: String, bgColor: Int, fgColor: Int, onClick: () -> Unit): TextView =
        TextView(context).apply {
            text = label
            textSize = 10.5f
            setTextColor(fgColor)
            typeface = Typeface.create(Typeface.DEFAULT, 600, false)
            gravity = Gravity.CENTER
            background = pillBg(bgColor, TimerColors.PANEL_BORDER)
            setPadding(dp(6f), dp(2.5f), dp(6f), dp(2.5f))
            setOnClickListener { onClick() }
        }

    private fun pillBg(fill: Int, stroke: Int): GradientDrawable = GradientDrawable().apply {
        setColor(fill)
        cornerRadius = dp(6f).toFloat()
        setStroke(dp(0.8f).coerceAtLeast(1), stroke)
    }

    private fun dp(v: Float): Int = (v * resources.displayMetrics.density).roundToInt()

    private inner class SlotTileView(context: Context, slot: SubSlot) : LinearLayout(context) {
        private val headerLbl: TextView
        private val cdLbl: TextView
        private val clockLbl: TextView
        private val progressBar: ProgressBar
        private val bgDrawable = GradientDrawable().apply {
            cornerRadius = dp(8f).toFloat()
        }

        init {
            orientation = VERTICAL
            setPadding(dp(7f), dp(5f), dp(7f), dp(5f))
            background = bgDrawable

            val topRow = LinearLayout(context).apply {
                orientation = HORIZONTAL
                gravity = Gravity.CENTER_VERTICAL
            }
            headerLbl = TextView(context).apply {
                text = slot.label
                textSize = 10.5f
                setTextColor(TimerColors.TAG_MINE)
                typeface = Typeface.create(Typeface.DEFAULT, 600, false)
                maxLines = 1
                ellipsize = TextUtils.TruncateAt.END
            }
            cdLbl = TextView(context).apply {
                text = "10s"
                textSize = 9.5f
                setTextColor(TimerColors.TAG_IDLE)
                maxLines = 1
            }
            topRow.addView(headerLbl, LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f))
            topRow.addView(cdLbl)
            addView(topRow)

            clockLbl = TextView(context).apply {
                text = "就绪"
                textSize = 18f
                typeface = Typeface.create(Typeface.MONOSPACE, Typeface.BOLD)
                setTextColor(TimerColors.CLOCK_IDLE)
                gravity = Gravity.CENTER_HORIZONTAL
            }
            addView(clockLbl, LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT).apply {
                topMargin = dp(1f)
            })

            progressBar = ProgressBar(context, null, android.R.attr.progressBarStyleHorizontal).apply {
                max = 1000
                progress = 0
            }
            addView(progressBar, LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, dp(3f)).apply {
                topMargin = dp(2f)
            })
        }

        fun render(s: SubSlotSnapshot, warnRed: Boolean) {
            val shortSub = if (s.subtitle.length > 5 && s.slot != SubSlot.SUMMON) s.subtitle.take(5) else s.subtitle
            headerLbl.text = if (s.slot == SubSlot.SUMMON) s.title else "${s.title}·$shortSub"
            cdLbl.text = if (s.estimated) "~${SkillBook.formatSeconds(s.durationSec)}" else SkillBook.formatSeconds(s.durationSec)
            clockLbl.text = s.displayText
            progressBar.progress = (s.progress * 1000f).roundToInt().coerceIn(0, 1000)

            val warn = s.running && s.remainingSec <= 3.0
            when {
                warn -> {
                    val col = if (warnRed) TimerColors.CLOCK_ALERT else TimerColors.CLOCK_WARN
                    clockLbl.setTextColor(col)
                    bgDrawable.setColor(0xFF332414.toInt())
                    bgDrawable.setStroke(dp(1f), col)
                    progressBar.progressTintList = android.content.res.ColorStateList.valueOf(col)
                }
                s.running -> {
                    clockLbl.setTextColor(TimerColors.CLOCK_LIVE)
                    bgDrawable.setColor(0xFF0E2F3F.toInt())
                    bgDrawable.setStroke(dp(1f), TimerColors.CLOCK_LIVE)
                    progressBar.progressTintList = android.content.res.ColorStateList.valueOf(TimerColors.CLOCK_LIVE)
                }
                else -> {
                    clockLbl.setTextColor(TimerColors.CLOCK_IDLE)
                    bgDrawable.setColor(0xFF0F2430.toInt())
                    bgDrawable.setStroke(dp(1f), 0xFF1F3E50.toInt())
                    progressBar.progressTintList = android.content.res.ColorStateList.valueOf(0xFF2B566C.toInt())
                }
            }
        }
    }

    companion object {
        private val DEFAULT_QUICK_SCROLLS = listOf("霸体", "气旋", "解术·散", "查克拉", "冻雪", "雷电击", "地动", "扦插")
    }
}
