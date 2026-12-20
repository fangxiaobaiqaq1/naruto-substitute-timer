package com.narutotimer.overlay

import android.accessibilityservice.AccessibilityService
import android.content.Intent
import android.graphics.PixelFormat
import android.graphics.Rect
import android.os.Handler
import android.os.Looper
import android.util.Log
import android.view.Gravity
import android.view.View
import android.view.WindowInsets
import android.view.WindowManager
import android.widget.Toast
import com.narutotimer.Settings
import com.narutotimer.subtimer.SubSlot
import com.narutotimer.subtimer.SubTimerRuntime
import com.narutotimer.subtimer.VoiceEngine
import com.narutotimer.ui.SubTimerSettingsActivity
import kotlin.math.max
import kotlin.math.roundToInt

/**
 * Owns the SECOND independent TYPE_ACCESSIBILITY_OVERLAY floating window for the
 * companion opponent-skill timer (never crammed into the main substitute overlay).
 */
class SubTimerOverlayController(
    private val service: AccessibilityService,
    private val runtime: SubTimerRuntime,
    private val settings: Settings,
    private val onRequestClose: () -> Unit,
) {
    private val wm: WindowManager = service.getSystemService(WindowManager::class.java)
    private val main = Handler(Looper.getMainLooper())
    private val params = buildParams()

    private var view: SubTimerOverlayView? = null
    private var showing = false
    private var destroyed = false
    private var hiddenForEditor = false

    val isShowing: Boolean get() = showing

    private val tick = Runnable { renderAndSchedule() }
    private val runtimeListener: () -> Unit = { if (showing) renderAndSchedule() }
    private val settingsListener: (String) -> Unit = { key ->
        if (key == Settings.KEY_SUB_OPACITY) {
            main.post { applyOpacity() }
        } else if (key == Settings.KEY_SUB_STARRED_SCROLLS) {
            main.post { syncQuickScrollChips() }
        }
    }

    private fun syncQuickScrollChips() {
        val v = view ?: return
        val stars = runtime.starredScrolls()
        if (stars.isNotEmpty()) {
            v.populateQuickScrollChips(stars.take(12))
        }
    }

    fun show() {
        if (destroyed || showing) return
        val v = SubTimerOverlayView(service)
        v.listener = object : SubTimerOverlayView.Listener {
            override fun onTrigger(slot: SubSlot) = runtime.triggerManual(slot)
            override fun onClear(slot: SubSlot) = runtime.clearSlot(slot)
            override fun onSelectScroll(shortName: String) = runtime.selectScroll(shortName)
            override fun onToggleVoice() {
                if (!settings.subTimerVoiceEnabled && !VoiceEngine.hasMicPermission(service)) {
                    Toast.makeText(service, "请先在副计时设置中授予麦克风权限", Toast.LENGTH_SHORT).show()
                    openSettings()
                    return
                }
                val on = runtime.toggleVoice()
                Toast.makeText(service, if (on) "离线语音已开启" else "离线语音已关闭", Toast.LENGTH_SHORT).show()
            }
            override fun onResetAll() = runtime.resetAll("手动重置")
            override fun onOpenSettings() = openSettings()
            override fun onClose() = onRequestClose()
            override fun onDrag(dx: Int, dy: Int) = moveBy(dx, dy)
            override fun onDragEnd() = savePosition()
        }
        v.onConfigChanged = { main.post { reclamp() } }

        val snap = runtime.engine.snapshot()
        v.render(snap, settings.subTimerVoiceEnabled, runtime.voiceReady, runtime.voiceStatusText, runtime.voiceLastHit, settings.warnRed)
        params.alpha = settings.subTimerOpacity
        v.measure(View.MeasureSpec.UNSPECIFIED, View.MeasureSpec.UNSPECIFIED)
        placeFromSettings(safeRect(), v.measuredWidth, v.measuredHeight)
        v.visibility = if (hiddenForEditor) View.INVISIBLE else View.VISIBLE

        try {
            wm.addView(v, params)
        } catch (e: RuntimeException) {
            Log.e(TAG, "add sub-timer overlay failed", e)
            return
        }
        view = v
        showing = true
        syncQuickScrollChips()
        runtime.addStateListener(runtimeListener)
        settings.addListener(settingsListener)
        runtime.setOverlayActive(true)
        renderAndSchedule()
    }

    fun hide() {
        if (!showing) return
        showing = false
        main.removeCallbacks(tick)
        runtime.removeStateListener(runtimeListener)
        settings.removeListener(settingsListener)
        runtime.setOverlayActive(false)
        view?.let { v ->
            v.listener = null
            v.onConfigChanged = null
            runCatching { wm.removeViewImmediate(v) }
        }
        view = null
    }

    fun destroy() {
        hide()
        destroyed = true
        main.removeCallbacksAndMessages(null)
    }

    fun setHiddenForEditor(hidden: Boolean) {
        hiddenForEditor = hidden
        view?.visibility = if (hidden) View.INVISIBLE else View.VISIBLE
    }

    private fun renderAndSchedule() {
        main.removeCallbacks(tick)
        if (!showing) return
        val snap = runtime.engine.snapshot()
        view?.render(snap, settings.subTimerVoiceEnabled, runtime.voiceReady, runtime.voiceStatusText, runtime.voiceLastHit, settings.warnRed)
        if (snap.anyRunning) {
            main.postDelayed(tick, ACTIVE_TICK_MS)
        }
    }

    private fun openSettings() {
        runCatching {
            val intent = Intent(service, SubTimerSettingsActivity::class.java).apply {
                addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
            }
            service.startActivity(intent)
        }.onFailure { Log.e(TAG, "open sub-timer settings failed", it) }
    }

    private fun applyOpacity() {
        if (!showing) return
        params.alpha = settings.subTimerOpacity
        updateLayout()
    }

    private fun moveBy(dx: Int, dy: Int) {
        val b = safeRect()
        params.x += dx
        params.y += dy
        clamp(b, viewW(), viewH())
        updateLayout()
    }

    private fun savePosition() {
        val b = safeRect()
        clamp(b, viewW(), viewH())
        updateLayout()
        settings.subTimerX = params.x
        settings.subTimerY = params.y
    }

    private fun reclamp() {
        if (!showing) return
        val b = safeRect()
        placeFromSettings(b, viewW(), viewH())
        updateLayout()
    }

    private fun placeFromSettings(b: Rect, w: Int, h: Int) {
        val sx = settings.subTimerX
        val sy = settings.subTimerY
        if (sx == Int.MIN_VALUE || sy == Int.MIN_VALUE) {
            // Default to upper-right area so it never overlaps the upper-center main substitute card.
            params.x = b.right - w - (16 * service.resources.displayMetrics.density).roundToInt()
            params.y = b.top + (b.height() * 0.24f).roundToInt()
        } else {
            params.x = sx
            params.y = sy
        }
        clamp(b, w, h)
    }

    private fun clamp(b: Rect, w: Int, h: Int) {
        params.x = params.x.coerceIn(b.left, max(b.left, b.right - w))
        params.y = params.y.coerceIn(b.top, max(b.top, b.bottom - h))
    }

    private fun viewW(): Int = view?.width?.takeIf { it > 0 } ?: view?.measuredWidth ?: 0
    private fun viewH(): Int = view?.height?.takeIf { it > 0 } ?: view?.measuredHeight ?: 0

    private fun updateLayout() {
        val v = view ?: return
        if (v.isAttachedToWindow) runCatching { wm.updateViewLayout(v, params) }
    }

    private fun safeRect(): Rect {
        val fallback = Rect(0, 0, service.resources.displayMetrics.widthPixels, service.resources.displayMetrics.heightPixels)
        return runCatching {
            val metrics = wm.currentWindowMetrics
            val bounds = Rect(metrics.bounds)
            val insets = metrics.windowInsets.getInsetsIgnoringVisibility(
                WindowInsets.Type.systemBars() or WindowInsets.Type.displayCutout(),
            )
            bounds.left += insets.left
            bounds.top += insets.top
            bounds.right -= insets.right
            bounds.bottom -= insets.bottom
            if (bounds.width() > 0 && bounds.height() > 0) bounds else fallback
        }.getOrElse { fallback }
    }

    private fun buildParams(): WindowManager.LayoutParams = WindowManager.LayoutParams(
        WindowManager.LayoutParams.WRAP_CONTENT,
        WindowManager.LayoutParams.WRAP_CONTENT,
        WindowManager.LayoutParams.TYPE_ACCESSIBILITY_OVERLAY,
        WindowManager.LayoutParams.FLAG_NOT_FOCUSABLE or
            WindowManager.LayoutParams.FLAG_NOT_TOUCH_MODAL or
            WindowManager.LayoutParams.FLAG_LAYOUT_IN_SCREEN,
        PixelFormat.TRANSLUCENT,
    ).apply {
        gravity = Gravity.TOP or Gravity.LEFT
        layoutInDisplayCutoutMode = WindowManager.LayoutParams.LAYOUT_IN_DISPLAY_CUTOUT_MODE_ALWAYS
        setFitInsetsTypes(0)
        title = "NarutoSubTimerOverlay"
    }

    companion object {
        private const val TAG = "SubTimerOverlay"
        private const val ACTIVE_TICK_MS = 100L
    }
}
