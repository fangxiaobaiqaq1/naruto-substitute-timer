package com.narutotimer.capture

/**
 * Size of the projection VirtualDisplay (pure Kotlin, checked on the host by android/tools/appcheck).
 *
 * The game only runs in landscape, so the capture is always landscape with its long side
 * [LONG_SIDE], whatever the phone's orientation when capture starts or when Android 14+ reports a
 * content resize (`MediaProjection.Callback.onCapturedContentResize`).
 *
 * Sizing from the current portrait bounds (at start on Android 12–13, or via `onCapturedContentResize`
 * right after a portrait start on Android 14+) flipped the VirtualDisplay to portrait (`S×L`). When
 * the game then rotated to landscape (`L×S`), Android 14+ `ContentRecorder` mirrored the landscape
 * game with a portrait letterbox transform (`scale = S/L`, `y = (L - S²/L)/2`) and kept that stale
 * transform even after `VirtualDisplay.resize(L, S)` + `setSurface`, leaving only a thin top strip of
 * the game clipped at the bottom-left corner of a mostly empty buffer. Keeping the VirtualDisplay
 * landscape at [LONG_SIDE] width avoids portrait↔landscape resizes altogether, while genuine aspect
 * ratio changes (foldable unfold, split-screen, single-app window resize) still resize cleanly.
 */
object CaptureSize {
    const val LONG_SIDE = 1280

    /** (width, height) of the capture for a screen of [boundsWidth]×[boundsHeight] px, either orientation. */
    fun landscape(boundsWidth: Int, boundsHeight: Int): Pair<Int, Int> {
        val long = maxOf(boundsWidth, boundsHeight, 1)
        val short = minOf(boundsWidth, boundsHeight).coerceAtLeast(0)
        val height = (LONG_SIDE.toLong() * short / long).toInt().coerceIn(1, LONG_SIDE)
        return LONG_SIDE to height
    }

    /**
     * Target capture size for `MediaProjection.Callback.onCapturedContentResize`.
     * Returns null on degenerate (<= 0) transient sizes so the existing display is kept.
     */
    fun forResize(contentWidth: Int, contentHeight: Int): Pair<Int, Int>? {
        if (contentWidth <= 0 || contentHeight <= 0) return null
        return landscape(contentWidth, contentHeight)
    }
}
