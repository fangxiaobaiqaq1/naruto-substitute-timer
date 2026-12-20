package com.narutotimer.ui

import android.Manifest
import android.app.Activity
import android.app.AlertDialog
import android.content.Intent
import android.content.pm.PackageManager
import android.graphics.Color
import android.graphics.Typeface
import android.graphics.drawable.GradientDrawable
import android.net.Uri
import android.os.Bundle
import android.text.Editable
import android.text.InputType
import android.text.TextUtils
import android.text.TextWatcher
import android.view.Gravity
import android.view.View
import android.view.ViewGroup
import android.widget.AdapterView
import android.widget.ArrayAdapter
import android.widget.BaseAdapter
import android.widget.Button
import android.widget.CheckBox
import android.widget.EditText
import android.widget.FrameLayout
import android.widget.HorizontalScrollView
import android.widget.LinearLayout
import android.widget.ListView
import android.widget.ProgressBar
import android.widget.ScrollView
import android.widget.SeekBar
import android.widget.Spinner
import android.widget.TextView
import android.widget.Toast
import com.narutotimer.Settings
import com.narutotimer.TimerApp
import com.narutotimer.service.TimerAccessibilityService
import com.narutotimer.subtimer.AcousticTemplateStore
import com.narutotimer.subtimer.CloudAsrClient
import com.narutotimer.subtimer.CloudAsrConfig
import com.narutotimer.subtimer.CustomKeywords
import com.narutotimer.subtimer.DataCacheManager
import com.narutotimer.subtimer.MicDevice
import com.narutotimer.subtimer.NinjaOverride
import com.narutotimer.subtimer.NinjaSkills
import com.narutotimer.subtimer.OverridesCodec
import com.narutotimer.subtimer.ScrollOverride
import com.narutotimer.subtimer.SecretScroll
import com.narutotimer.subtimer.SenseVoiceManager
import com.narutotimer.subtimer.SkillBook
import com.narutotimer.subtimer.SubTimerRuntime
import com.narutotimer.subtimer.SummonBeast
import com.narutotimer.subtimer.SummonOverride
import com.narutotimer.subtimer.VoiceCommandKind
import com.narutotimer.subtimer.VoiceEngine
import java.text.SimpleDateFormat
import java.util.Date
import java.util.Locale
import java.util.concurrent.atomic.AtomicBoolean
import kotlin.math.roundToInt

/**
 * Modern 5-tab companion settings Activity (pure Android SDK, zero AndroidX):
 *   Tab 0: 基础（独立悬浮窗、提前冷却 X 秒、星标置顶默认秘卷）
 *   Tab 1: 声纹校准（独立分组：基础槽位 / 秘卷组 / 通灵组，名字旁 ★ 标星置顶，+ 添加通灵，原始母带防重录）
 *   Tab 2: 语音（SenseVoice 40万小时方言包、麦克风、实时音量、全局自定义触发词）
 *   Tab 3: 冷却表（忍者 / 秘卷 / 通灵三组全支持 ★ 标星置顶 + 虚拟列表 + 一键跳转录声纹）
 *   Tab 4: 数据缓存（声纹防重录保护状态、Windows↔Android 互通备份导入导出、安全清理过期缓存）
 */
class SubTimerSettingsActivity : Activity() {
    private lateinit var app: TimerApp
    private lateinit var settings: Settings
    private lateinit var runtime: SubTimerRuntime
    private lateinit var book: SkillBook

    private val tabButtons = arrayOfNulls<TextView>(6)
    private val tabViews = arrayOfNulls<View>(6)
    private var activeTab = 0

    // Header & Tab 0 (Basic)
    private lateinit var headerBadge: TextView
    private lateinit var overlayToggleBtn: Button
    private lateinit var defaultScrollBtn: Button
    private lateinit var leadChk: CheckBox
    private lateinit var leadEdit: EditText
    private lateinit var leadPreview: TextView

    // Tab 1 (Grouped Voiceprint Studio)
    private data class VpRow(
        val group: Int,
        val kind: VoiceCommandKind,
        val itemKey: String,
        val name: String,
        val subLabel: String,
        val starred: Boolean,
        val starrable: Boolean,
        val custom: Boolean,
        val cdText: String,
    )

    private var vpGroup = VP_SUMMON
    private val vpGroupButtons = arrayOfNulls<TextView>(3)
    private lateinit var vpSearchEdit: EditText
    private lateinit var vpFilterChk: CheckBox
    private lateinit var vpAddSummonBtn: Button
    private lateinit var vpCountLbl: TextView
    private lateinit var vpListView: ListView
    private lateinit var vpAdapter: VpAdapter
    private var vpRows: List<VpRow> = emptyList()
    private var vpSelectedIdx = 0
    private lateinit var vpSelectedTitleLbl: TextView
    private lateinit var vpCalStatusLbl: TextView
    private lateinit var vpSummaryLbl: TextView
    private lateinit var vpQuickHeardLbl: TextView
    private lateinit var vpQuickBindBtn: Button
    private lateinit var vpRec2Btn: Button
    private lateinit var vpRec1Btn: Button

    // Tab 2 (Voice & Mic)
    private lateinit var permNote: TextView
    private lateinit var permBtn: Button
    private lateinit var voiceChk: CheckBox
    private lateinit var micSpinner: Spinner
    private lateinit var micLevelBar: ProgressBar
    private lateinit var voiceStatusLbl: TextView
    private lateinit var voiceHitLbl: TextView
    private var svDlCancelled: AtomicBoolean? = null
    private var kwEditSkill1: EditText? = null
    private var kwEditSkill2: EditText? = null
    private var kwEditScroll: EditText? = null
    private var kwEditSummon: EditText? = null
    private var micDevices: List<MicDevice> = emptyList()
    private var syncingMic = false

    // Tab 3 (Virtualized Cooldown & Alias Tables)
    private var catalogMode = MODE_NINJA
    private val modeButtons = arrayOfNulls<TextView>(3)
    private lateinit var summonCdRow: LinearLayout
    private lateinit var summonEdit: EditText
    private lateinit var searchEdit: EditText
    private lateinit var onlyModChk: CheckBox
    private lateinit var countLbl: TextView
    private lateinit var catalogListView: ListView

    private var filteredNinjas: List<NinjaSkills> = emptyList()
    private var filteredScrolls: List<SecretScroll> = emptyList()
    private var filteredSummons: List<SummonBeast> = emptyList()
    private var ninjaOverrides: MutableMap<String, NinjaOverride> = LinkedHashMap()
    private var scrollOverrides: MutableMap<String, ScrollOverride> = LinkedHashMap()
    private var summonOverrides: MutableMap<String, SummonOverride> = LinkedHashMap()
    private lateinit var catalogAdapter: CatalogAdapter

    // Tab 4 (Data & Cache)
    private lateinit var dataVpHealthLbl: TextView
    private lateinit var dataUserLbl: TextView
    private lateinit var dataModelLbl: TextView
    private lateinit var dataCacheLbl: TextView

    private val runtimeListener: () -> Unit = { refreshLiveVoiceAndHeader() }
    private val levelListener: (Float) -> Unit = { lv ->
        if (::micLevelBar.isInitialized) {
            micLevelBar.progress = (lv * 1000f).roundToInt().coerceIn(0, 1000)
        }
    }

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        app = application as TimerApp
        settings = app.settings
        runtime = app.subTimerRuntime
        book = runtime.book
        reloadOverrideMaps()

        setContentView(buildRoot())
        selectTab(intent.getIntExtra(EXTRA_TAB, 0).coerceIn(0, 5))
        refreshLiveVoiceAndHeader()
    }

    override fun onResume() {
        super.onResume()
        runtime.addStateListener(runtimeListener)
        runtime.addLevelListener(levelListener)
        runtime.setSettingsActive(true)
        refreshMicPermissionUi()
        refreshLiveVoiceAndHeader()
        refreshDataSummary()
    }

    override fun onPause() {
        super.onPause()
        runtime.cancelCalibration()
        runtime.removeStateListener(runtimeListener)
        runtime.removeLevelListener(levelListener)
        runtime.setSettingsActive(false)
    }

    override fun onDestroy() {
        svDlCancelled?.set(true)
        super.onDestroy()
    }

    override fun onRequestPermissionsResult(requestCode: Int, permissions: Array<out String>, grantResults: IntArray) {
        super.onRequestPermissionsResult(requestCode, permissions, grantResults)
        if (requestCode == REQ_MIC) {
            val granted = grantResults.isNotEmpty() && grantResults[0] == PackageManager.PERMISSION_GRANTED
            refreshMicPermissionUi()
            if (granted) {
                populateMicSpinner()
                if (settings.subTimerVoiceEnabled) runtime.reloadFromSettings(forceVoiceRestart = true)
                toast("已获得麦克风权限，可开启离线语音与声纹校准")
            } else {
                toast("未授予麦克风权限，离线语音暂不可用")
            }
        }
    }

    override fun onActivityResult(requestCode: Int, resultCode: Int, data: Intent?) {
        super.onActivityResult(requestCode, resultCode, data)
        if (resultCode != RESULT_OK) return
        val uri: Uri = data?.data ?: return
        when (requestCode) {
            REQ_EXPORT_BACKUP -> handleExportBackup(uri)
            REQ_IMPORT_BACKUP -> handleImportBackup(uri)
        }
    }

    // ==================== Root Layout & 5-Tab Bar ====================

    private fun buildRoot(): View {
        val root = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            setBackgroundColor(Ui.BG)
            fitsSystemWindows = true
        }

        // Top bar
        val header = LinearLayout(this).apply {
            orientation = LinearLayout.HORIZONTAL
            gravity = Gravity.CENTER_VERTICAL
            setPadding(dp(14f), dp(10f), dp(14f), dp(6f))
        }
        val backBtn = TextView(this).apply {
            text = "‹ 返回"
            textSize = 15f
            setTextColor(Ui.ACCENT)
            setPadding(dp(4f), dp(6f), dp(10f), dp(6f))
            setOnClickListener { finish() }
        }
        val title = TextView(this).apply {
            text = "副计时设置"
            textSize = 17f
            typeface = Typeface.create(Typeface.DEFAULT, 700, false)
            setTextColor(Ui.TEXT)
        }
        headerBadge = TextView(this).apply {
            text = ""
            textSize = 11.5f
            setTextColor(Ui.TEXT_2)
        }
        header.addView(backBtn)
        header.addView(title, LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f))
        header.addView(headerBadge)
        root.addView(header)

        // Horizontally scrollable 6-tab segmented bar (never cramped on small phones!)
        val tabStrip = LinearLayout(this).apply {
            orientation = LinearLayout.HORIZONTAL
            setPadding(dp(12f), dp(4f), dp(12f), dp(8f))
        }
        val tabNames = arrayOf("基础", "声纹校准", "语音", "冷却表", "数据缓存", "使用教程")
        for (i in tabNames.indices) {
            val idx = i
            val btn = TextView(this).apply {
                text = tabNames[i]
                textSize = 13f
                gravity = Gravity.CENTER
                typeface = Typeface.create(Typeface.DEFAULT, 600, false)
                setPadding(dp(14f), dp(8f), dp(14f), dp(8f))
                setOnClickListener { selectTab(idx) }
            }
            tabButtons[i] = btn
            tabStrip.addView(btn, LinearLayout.LayoutParams(ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT).apply {
                if (i > 0) marginStart = dp(6f)
            })
        }
        val tabScroller = HorizontalScrollView(this).apply {
            isHorizontalScrollBarEnabled = false
            addView(tabStrip)
        }
        root.addView(tabScroller)

        val contentHost = FrameLayout(this)
        tabViews[0] = buildBasicTab()
        tabViews[1] = buildVoiceprintTab()
        tabViews[2] = buildVoiceTab()
        tabViews[3] = buildCatalogTab()
        tabViews[4] = buildDataTab()
        tabViews[5] = Tutorials.buildScrollView(
            this,
            "副计时、麦克风增益试听、通灵/秘卷词声纹以及可选云端 API 扩展上手指引（后续可随时精修）。",
            Tutorials.SUBTIMER_SECTIONS,
        )
        for (v in tabViews) {
            if (v != null) contentHost.addView(v, FrameLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.MATCH_PARENT))
        }
        root.addView(contentHost, LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, 0, 1f))
        return root
    }

    private fun selectTab(idx: Int) {
        activeTab = idx.coerceIn(0, 5)
        for (i in 0..5) {
            val active = i == activeTab
            tabViews[i]?.visibility = if (active) View.VISIBLE else View.GONE
            tabButtons[i]?.apply {
                setTextColor(if (active) Ui.ON_ACCENT else Ui.TEXT_2)
                background = Ui.rounded(this@SubTimerSettingsActivity, if (active) Ui.ACCENT else Ui.SURFACE, 10f, if (active) 0 else Ui.OUTLINE)
            }
        }
        when (activeTab) {
            1 -> refilterVoiceprint()
            3 -> {
                reloadOverrideMaps()
                refilterCatalog()
            }
            4 -> refreshDataSummary()
        }
    }

    private fun jumpToVoiceprint(group: Int, itemKey: String) {
        selectTab(1)
        vpSearchEdit.setText("")
        vpFilterChk.isChecked = false
        selectVpGroup(group)
        val idx = vpRows.indexOfFirst { it.itemKey == itemKey || it.name == itemKey }
        if (idx >= 0) {
            vpSelectedIdx = idx
            vpAdapter.notifyDataSetChanged()
            vpListView.setSelection(idx)
            updateVpSelectedBar()
        }
    }

    private fun refreshAllTabsAfterDataChange() {
        reloadOverrideMaps()
        if (::defaultScrollBtn.isInitialized) defaultScrollBtn.text = formatActiveScrollLabel()
        if (::vpAdapter.isInitialized) refilterVoiceprint()
        if (::catalogAdapter.isInitialized) refilterCatalog()
        refreshCustomKeywordEdits()
        refreshDataSummary()
    }

    // ==================== Tab 0: 基础与提前冷却 ====================

    private fun buildBasicTab(): View {
        val scroll = ScrollView(this)
        val col = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            setPadding(dp(14f), dp(4f), dp(14f), dp(24f))
        }

        val winCard = Ui.card(this)
        Ui.add(winCard, Ui.title(this, "独立副计时悬浮窗"), 0f)
        Ui.add(winCard, Ui.note(this, "单独悬浮在游戏画面上，与主替身计时窗互不拥挤；可拖动顶栏自由摆放，点击卡片触发，长按清空单槽。"), 4f)

        overlayToggleBtn = Ui.button(this, "开启独立副计时悬浮窗", Ui.Kind.PRIMARY) {
            val svc = TimerAccessibilityService.instance
            if (svc == null) {
                toast("请先在主页开启无障碍服务")
                return@button
            }
            if (svc.isSubTimerRunning) svc.stopSubTimerOverlay() else svc.startSubTimerOverlay()
            window.decorView.postDelayed({ refreshLiveVoiceAndHeader() }, 180)
        }
        Ui.add(winCard, overlayToggleBtn, 10f)

        val autoResetChk = styledCheck("对局结束自动清空副计时", settings.subTimerAutoReset) { on ->
            settings.subTimerAutoReset = on
        }
        Ui.add(winCard, autoResetChk, 6f)

        val opText = Ui.note(this, "副计时不透明度：${(settings.subTimerOpacity * 100).roundToInt()}%")
        val opBar = SeekBar(this).apply {
            max = 60
            progress = ((settings.subTimerOpacity - 0.40f) * 100f).roundToInt().coerceIn(0, 60)
            setOnSeekBarChangeListener(simpleSeek { p ->
                val v = (40 + p) / 100f
                opText.text = "副计时不透明度：${40 + p}%"
                settings.subTimerOpacity = v
            })
        }
        Ui.add(winCard, opText, 8f)
        Ui.add(winCard, opBar, 2f)

        val resetPosBtn = Ui.button(this, "恢复副计时默认位置", Ui.Kind.TONAL) {
            settings.subTimerX = Int.MIN_VALUE
            settings.subTimerY = Int.MIN_VALUE
            toast("已重置副计时悬浮窗位置")
        }
        Ui.add(winCard, resetPosBtn, 8f)
        Ui.add(col, winCard, 0f)

        val leadCard = Ui.card(this)
        Ui.add(leadCard, Ui.title(this, "提前冷却补偿（推荐）"), 0f)
        leadChk = styledCheck("开启提前冷却（抵消反应/语音播报延迟）", settings.subTimerLeadEnabled) {}
        Ui.add(leadCard, leadChk, 6f)

        leadEdit = darkEdit(
            text = formatDecimal(settings.subTimerLeadSeconds),
            hint = "如 0.8（支持 0.0 ~ 10.0 秒）",
            inputType = InputType.TYPE_CLASS_NUMBER or InputType.TYPE_NUMBER_FLAG_DECIMAL,
        )
        Ui.add(leadCard, Ui.note(this, "提前秒数（秒）："), 6f)
        Ui.add(leadCard, leadEdit, 4f)

        leadPreview = Ui.note(this, "")
        Ui.add(leadCard, leadPreview, 4f)

        val updatePreview = {
            val sec = leadEdit.text.toString().trim().toDoubleOrNull() ?: settings.subTimerLeadSeconds
            leadPreview.text = if (leadChk.isChecked && sec > 0) {
                "示例：10s 技能触发后直接从 ${SkillBook.formatSeconds((10.0 - sec).coerceAtLeast(0.5))} 开始倒计时"
            } else {
                "当前未开启提前冷却：触发后按完整冷却倒计时"
            }
        }
        leadChk.setOnCheckedChangeListener { _, _ -> updatePreview() }
        leadEdit.addTextChangedListener(simpleTextWatcher { updatePreview() })
        updatePreview()

        val saveLeadBtn = Ui.button(this, "保存提前冷却设置", Ui.Kind.PRIMARY) {
            val raw = leadEdit.text.toString().trim()
            val v = if (raw.isEmpty()) 0.0 else raw.toDoubleOrNull()
            if (v == null || v < 0.0 || v > 10.0) {
                toast("请输入 0.0 到 10.0 之间的秒数")
                return@button
            }
            settings.subTimerLeadEnabled = leadChk.isChecked
            settings.subTimerLeadSeconds = v
            runtime.reloadFromSettings()
            toast("提前冷却设置已保存并立即生效")
        }
        Ui.add(leadCard, saveLeadBtn, 10f)
        Ui.add(col, leadCard, 12f)

        val scrollCard = Ui.card(this)
        Ui.add(scrollCard, Ui.title(this, "默认对面秘卷（★ 标星热门自动置顶）"), 0f)
        Ui.add(scrollCard, Ui.note(this, "对局中也可直接语音报秘卷名或点悬浮窗秘卷条切换（悬浮窗快捷条自动同步你的 ★ 星标秘卷）。"), 4f)
        defaultScrollBtn = Ui.button(this, formatActiveScrollLabel(), Ui.Kind.TONAL) { showScrollPickerDialog() }
        Ui.add(scrollCard, defaultScrollBtn, 10f)
        Ui.add(col, scrollCard, 12f)

        scroll.addView(col)
        return scroll
    }

    private fun formatActiveScrollLabel(): String {
        val sc = runtime.engine.activeScroll()
        val eff = runtime.engine.effectiveScrollSeconds(sc.shortName)
        return "当前秘卷：${sc.shortName}（${sc.name} · ${SkillBook.formatSeconds(eff)}） ▾"
    }

    private fun showScrollPickerDialog() {
        val starSet = runtime.starredScrolls().map { SkillBook.normKey(it) }.toHashSet()
        val all = runtime.sortScrollsByStar(book.scrolls())
        val labels = all.map { sc ->
            val eff = runtime.engine.effectiveScrollSeconds(sc.shortName)
            val prefix = if (SkillBook.normKey(sc.shortName) in starSet) "★ " else ""
            "$prefix${sc.shortName} · ${sc.name} (${SkillBook.formatSeconds(eff)})"
        }.toTypedArray()
        AlertDialog.Builder(this)
            .setTitle("选择默认对面秘卷")
            .setItems(labels) { _, which ->
                val chosen = all[which]
                runtime.selectScroll(chosen.shortName)
                defaultScrollBtn.text = formatActiveScrollLabel()
                toast("已切换秘卷：${chosen.shortName}")
            }
            .setNegativeButton("取消", null)
            .show()
    }

    // ==================== Tab 1: 分组式个人词声纹校准（基础槽位 / 秘卷组 / 通灵组 + ★星标） ====================

    private fun buildVoiceprintTab(): View {
        val root = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            setPadding(dp(12f), dp(2f), dp(12f), dp(10f))
        }

        // 3 group switcher pills
        val groupBar = LinearLayout(this).apply { orientation = LinearLayout.HORIZONTAL }
        val groupNames = arrayOf("基础槽位", "秘卷组(54)", "通灵组(35+)")
        for (i in 0..2) {
            val g = i
            val btn = TextView(this).apply {
                text = groupNames[i]
                textSize = 12.5f
                gravity = Gravity.CENTER
                typeface = Typeface.create(Typeface.DEFAULT, 600, false)
                setPadding(dp(6f), dp(8f), dp(6f), dp(8f))
                setOnClickListener { selectVpGroup(g) }
            }
            vpGroupButtons[i] = btn
            groupBar.addView(btn, LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f).apply {
                if (i > 0) marginStart = dp(6f)
            })
        }
        Ui.add(root, groupBar, 0f)

        // Search + "+添加通灵" + filter row
        val searchRow = LinearLayout(this).apply {
            orientation = LinearLayout.HORIZONTAL
            gravity = Gravity.CENTER_VERTICAL
        }
        vpSearchEdit = darkEdit("", "搜索秘卷/通灵（如 霸体、散、螃蟹、熊猫）…").apply {
            addTextChangedListener(simpleTextWatcher { refilterVoiceprint() })
        }
        vpAddSummonBtn = Ui.button(this, "+通灵", Ui.Kind.TONAL) { showAddCustomSummonDialog() }
        searchRow.addView(vpSearchEdit, LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f))
        searchRow.addView(vpAddSummonBtn, LinearLayout.LayoutParams(ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT).apply {
            marginStart = dp(6f)
        })
        Ui.add(root, searchRow, 6f)

        val filterRow = LinearLayout(this).apply {
            orientation = LinearLayout.HORIZONTAL
            gravity = Gravity.CENTER_VERTICAL
        }
        vpCountLbl = Ui.note(this, "")
        vpFilterChk = styledCheck("仅星标/已录", false) { refilterVoiceprint() }
        filterRow.addView(vpCountLbl, LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f))
        filterRow.addView(vpFilterChk)
        Ui.add(root, filterRow, 2f)

        // Virtualized list with inline ★/☆ star toggle right next to each name
        vpAdapter = VpAdapter()
        vpListView = ListView(this).apply {
            adapter = vpAdapter
            divider = GradientDrawable().apply { setColor(Ui.OUTLINE) }
            dividerHeight = dp(1f)
            background = Ui.rounded(this@SubTimerSettingsActivity, Ui.SURFACE, 12f, Ui.OUTLINE)
            setOnItemClickListener { _, _, position, _ ->
                vpSelectedIdx = position
                vpAdapter.notifyDataSetChanged()
                updateVpSelectedBar()
            }
        }
        root.addView(vpListView, LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, 0, 1f).apply {
            topMargin = dp(4f)
            bottomMargin = dp(6f)
        })

        // Bottom fixed recording & quick-bind card
        val actionCard = Ui.card(this)
        vpSelectedTitleLbl = Ui.text(this, "请从上方选择目标词", 13.5f, Ui.TEXT, bold = true)
        Ui.add(actionCard, vpSelectedTitleLbl, 0f)

        vpRec2Btn = Ui.button(this, "🎙️ 连录2遍", Ui.Kind.PRIMARY) { startGuidedCalib(2) }
        vpRec1Btn = Ui.button(this, "补录1遍", Ui.Kind.TONAL) { startGuidedCalib(1) }
        val playTplBtn = Ui.button(this, "▶试听", Ui.Kind.TONAL) {
            val target = vpRows.getOrNull(vpSelectedIdx) ?: return@button
            val rawEnc = runtime.templates.list()
                .lastOrNull { it.targetKind == target.kind && it.scrollName == target.itemKey && it.rawPcm16Gz.isNotBlank() }
                ?.rawPcm16Gz
            if (rawEnc.isNullOrBlank()) {
                toast("「${target.name}」暂无可试听母带，请先录一遍")
                return@button
            }
            val pcm = AcousticTemplateStore.decodeRawAudioPcm16Gz(rawEnc)
            if (pcm == null) {
                toast("音频母带解码失败")
                return@button
            }
            vpCalStatusLbl.text = "🔊 正在试听「${target.name}」最近一条声纹母带…"
            vpCalStatusLbl.setTextColor(Ui.ACCENT)
            Thread({
                val res = CloudAsrClient.playPcm16k(pcm)
                runOnUiThread {
                    if (res.isSuccess) {
                        vpCalStatusLbl.text = "✅ 已播放「${target.name}」声纹录音（声音偏小可在「语音」页调高麦克风增益）"
                        vpCalStatusLbl.setTextColor(Ui.OK)
                    } else {
                        vpCalStatusLbl.text = "❌ 试听失败：${res.exceptionOrNull()?.message}"
                        vpCalStatusLbl.setTextColor(Ui.WARN)
                    }
                }
            }, "nt-vp-play").start()
        }
        val delBtn = Ui.button(this, "删当前", Ui.Kind.TONAL) {
            val target = vpRows.getOrNull(vpSelectedIdx) ?: return@button
            val n = runtime.templates.removeTarget(target.kind, target.itemKey)
            refilterVoiceprint()
            toast(if (n > 0) "已删除「${target.name}」的 $n 条词声纹" else "「${target.name}」暂无模板")
        }
        val btnRow = LinearLayout(this).apply { orientation = LinearLayout.HORIZONTAL }
        btnRow.addView(vpRec2Btn, LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1.2f))
        btnRow.addView(vpRec1Btn, LinearLayout.LayoutParams(ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT).apply { marginStart = dp(4f) })
        btnRow.addView(playTplBtn, LinearLayout.LayoutParams(ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT).apply { marginStart = dp(4f) })
        btnRow.addView(delBtn, LinearLayout.LayoutParams(ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT).apply { marginStart = dp(4f) })
        Ui.add(actionCard, btnRow, 6f)

        vpCalStatusLbl = Ui.note(this, "已内置 GTCRN 降噪 + 音频母带防重录：选中任意秘卷或通灵即可录制。")
        vpSummaryLbl = Ui.note(this, runtime.templates.summaryText())
        Ui.add(actionCard, vpCalStatusLbl, 4f)
        Ui.add(actionCard, vpSummaryLbl, 2f)

        val quickRow = LinearLayout(this).apply {
            orientation = LinearLayout.HORIZONTAL
            gravity = Gravity.CENTER_VERTICAL
        }
        vpQuickHeardLbl = Ui.note(this, formatQuickHeardLabel())
        vpQuickBindBtn = Ui.button(this, "记作当前词", Ui.Kind.TONAL) {
            val target = vpRows.getOrNull(vpSelectedIdx) ?: return@button
            val raw = runtime.voiceLastRawHeard
            if (raw.isEmpty()) {
                toast("请先开启语音对着麦说一遍，再点一键记住")
                return@button
            }
            val bindKey = if (target.kind == VoiceCommandKind.SUMMON && target.name != "通灵" && target.name != "通灵（通用）") target.name else target.itemKey
            val added = runtime.bindHeardPhrase(raw, target.kind, bindKey)
            if (added) {
                refreshAllTabsAfterDataChange()
                vpCalStatusLbl.text = "✅ 已记住听写：「$raw」→ ${target.name}（立即生效）"
                vpCalStatusLbl.setTextColor(Ui.OK)
                toast("已记住「$raw」→ ${target.name}")
            } else {
                toast("「$raw」已在「${target.name}」词库中")
            }
        }
        quickRow.addView(vpQuickHeardLbl, LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f))
        quickRow.addView(vpQuickBindBtn, LinearLayout.LayoutParams(ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT).apply { marginStart = dp(6f) })
        Ui.add(actionCard, quickRow, 6f)

        root.addView(actionCard)
        selectVpGroup(VP_SUMMON)
        return root
    }

    private fun selectVpGroup(group: Int) {
        vpGroup = group
        for (i in 0..2) {
            val active = i == group
            vpGroupButtons[i]?.apply {
                setTextColor(if (active) Ui.ON_ACCENT else Ui.TEXT_2)
                background = Ui.rounded(this@SubTimerSettingsActivity, if (active) Ui.ACCENT else Ui.SURFACE_2, 10f)
            }
        }
        vpAddSummonBtn.visibility = if (group == VP_SUMMON) View.VISIBLE else View.GONE
        refilterVoiceprint()
    }

    private fun refilterVoiceprint() {
        if (!::vpAdapter.isInitialized) return
        val q = vpSearchEdit.text.toString().trim()
        val onlyFilt = vpFilterChk.isChecked
        val summonCd = SkillBook.formatSeconds(settings.subTimerSummonSec)
        val prev = vpRows.getOrNull(vpSelectedIdx)
        val out = ArrayList<VpRow>()

        when (vpGroup) {
            VP_BASE -> {
                val base = listOf(
                    VpRow(VP_BASE, VoiceCommandKind.SKILL1, "", "一技能", "触发对面一技能倒计时", false, false, false, "按忍者CD"),
                    VpRow(VP_BASE, VoiceCommandKind.SKILL2, "", "二技能", "触发对面二技能倒计时", false, false, false, "按忍者CD"),
                    VpRow(VP_BASE, VoiceCommandKind.SCROLL, "", "秘卷（通用）", "喊「秘卷」触发当前选中秘卷", false, false, false, "当前秘卷CD"),
                    VpRow(VP_BASE, VoiceCommandKind.SUMMON, "", "通灵（通用）", "喊「通灵 / 交通灵」触发固定冷却", false, false, false, "固定 $summonCd"),
                )
                for (it in base) {
                    if (q.isNotEmpty() && !SkillBook.normKey(it.name + it.subLabel).contains(SkillBook.normKey(q))) continue
                    if (onlyFilt && runtime.templates.countForTarget(it.kind, it.itemKey) == 0) continue
                    out += it
                }
                vpCountLbl.text = "基础槽位：${out.size} 项（点选后直接录声纹）"
            }
            VP_SCROLL -> {
                val starSet = runtime.starredScrolls().map { SkillBook.normKey(it) }.toHashSet()
                val scrolls = runtime.sortScrollsByStar(book.searchScrolls(q))
                for (sc in scrolls) {
                    val isStar = SkillBook.normKey(sc.shortName) in starSet
                    val cnt = runtime.templates.countForTarget(VoiceCommandKind.SCROLL_NAMED, sc.shortName)
                    if (onlyFilt && !isStar && cnt == 0) continue
                    val eff = runtime.engine.effectiveScrollSeconds(sc.shortName)
                    out += VpRow(
                        VP_SCROLL, VoiceCommandKind.SCROLL_NAMED, sc.shortName, sc.shortName, sc.name,
                        isStar, true, false, SkillBook.formatSeconds(eff),
                    )
                }
                vpCountLbl.text = "秘卷组：${out.size} / 54（点 ★/☆ 置顶或取消）"
            }
            VP_SUMMON -> {
                val starSet = runtime.starredSummons().map { SkillBook.normKey(it) }.toHashSet()
                val summons = runtime.sortSummonsByStar(book.searchSummons(q, runtime.customSummons()))
                for (sm in summons) {
                    val isStar = SkillBook.normKey(sm.name) in starSet
                    val itemKey = if (sm.name == "通灵") "" else sm.name
                    val cnt = runtime.templates.countForTarget(VoiceCommandKind.SUMMON, itemKey)
                    if (onlyFilt && !isStar && cnt == 0) continue
                    val sub = if (sm.custom) "自定义通灵 · 统一固定 $summonCd"
                    else if (sm.aliases.size > 1) "别名：${sm.aliases.drop(1).joinToString("/")} · $summonCd"
                    else "喊出统一触发通灵冷却 · 固定 $summonCd"
                    out += VpRow(
                        VP_SUMMON, VoiceCommandKind.SUMMON, itemKey, sm.name, sub,
                        isStar, true, sm.custom, "固定 $summonCd",
                    )
                }
                vpCountLbl.text = "通灵组：${out.size} 项（全部 $summonCd · 点 ★/☆ 置顶）"
            }
        }

        vpRows = out
        vpSelectedIdx = if (prev != null) {
            vpRows.indexOfFirst { it.kind == prev.kind && it.itemKey == prev.itemKey }.takeIf { it >= 0 } ?: 0
        } else 0
        if (vpSelectedIdx >= vpRows.size) vpSelectedIdx = 0
        vpAdapter.notifyDataSetChanged()
        updateVpSelectedBar()
        vpSummaryLbl.text = runtime.templates.summaryText()
    }

    private fun updateVpSelectedBar() {
        val target = vpRows.getOrNull(vpSelectedIdx)
        if (target == null) {
            vpSelectedTitleLbl.text = "未选中目标词（请调整筛选条件）"
            vpQuickBindBtn.isEnabled = false
            return
        }
        val cnt = runtime.templates.countForTarget(target.kind, target.itemKey)
        val star = if (target.starred) "★ " else ""
        vpSelectedTitleLbl.text = "当前目标：$star${target.name}（${target.cdText} · 已录 $cnt/5 遍）"
        vpQuickBindBtn.text = "记作「${target.name}」"
        vpQuickBindBtn.isEnabled = true
    }

    private fun startGuidedCalib(rounds: Int) {
        if (!VoiceEngine.hasMicPermission(this)) {
            requestPermissions(arrayOf(Manifest.permission.RECORD_AUDIO), REQ_MIC)
            toast("请先授予麦克风权限")
            return
        }
        val target = vpRows.getOrNull(vpSelectedIdx) ?: run {
            toast("请先从列表中选中一个目标词")
            return
        }
        val shortLbl = target.name
        if (!settings.subTimerVoiceEnabled) {
            settings.subTimerVoiceEnabled = true
            if (::voiceChk.isInitialized) voiceChk.isChecked = true
            runtime.reloadFromSettings()
        }
        vpRec2Btn.isEnabled = false
        vpRec1Btn.isEnabled = false
        vpCalStatusLbl.text = "🔴 准备录音：即将为「$shortLbl」录制 $rounds 遍降噪声纹（含音频母带）…"
        vpCalStatusLbl.setTextColor(Ui.WARN)

        Thread({
            try {
                var waited = 0
                while (!runtime.isVoiceRunning() && waited < 40) {
                    Thread.sleep(100)
                    waited++
                }
                if (!runtime.isVoiceRunning()) {
                    runOnUiThread { vpCalStatusLbl.text = "❌ 语音引擎未就绪，请检查麦克风权限后重试。" }
                    return@Thread
                }
                var savedCount = 0
                val heardList = ArrayList<String>()
                for (r in 1..rounds) {
                    val prompt = if (rounds >= 2 && r == 2) {
                        "🔴 第 $r/$rounds 遍：很好！请再用实战快语速说一遍「$shortLbl」…"
                    } else {
                        "🔴 第 $r/$rounds 遍：请用平时正常语速清晰说一遍「$shortLbl」…（说完自动停录）"
                    }
                    runOnUiThread {
                        vpCalStatusLbl.text = prompt
                        vpCalStatusLbl.setTextColor(Ui.WARN)
                    }
                    val latch = java.util.concurrent.CountDownLatch(1)
                    var capRaw: FloatArray? = null
                    var capClean: FloatArray? = null
                    var capHeard = ""
                    runtime.beginCalibration { rawS, cleanS, heard ->
                        capRaw = rawS
                        capClean = cleanS
                        capHeard = heard
                        latch.countDown()
                    }
                    val ok = latch.await(10, java.util.concurrent.TimeUnit.SECONDS)
                    if (!ok || capClean == null) {
                        runtime.cancelCalibration()
                        runOnUiThread {
                            vpCalStatusLbl.text = if (savedCount > 0) {
                                "⏱️ 第 $r 遍超时，但前 $savedCount 遍「$shortLbl」词声纹已保存。"
                            } else {
                                "⏱️ 等待超时（未检测到说话声），请点击按钮后直接说一遍。"
                            }
                            vpCalStatusLbl.setTextColor(Ui.TEXT_2)
                        }
                        return@Thread
                    }
                    val res = runtime.templates.addFromSamplesWithRaw(
                        rawSamples = capRaw ?: capClean!!,
                        denoisedSamples = capClean!!,
                        kind = target.kind,
                        itemKey = target.itemKey,
                        label = shortLbl,
                        heardText = capHeard,
                    )
                    if (res.isFailure) {
                        runOnUiThread {
                            vpCalStatusLbl.text = "❌ 第 $r/$rounds 遍失败：${res.exceptionOrNull()?.message ?: "声音过短"}"
                            vpCalStatusLbl.setTextColor(Ui.WARN)
                        }
                        return@Thread
                    }
                    savedCount++
                    val cleanHeard = capHeard.trim().trim('。', '，', '、', '！', '？', '.', ',', '!', '?', ' ')
                    if (cleanHeard.isNotEmpty() && cleanHeard.length <= 6 && cleanHeard !in GENERIC_STOP_WORDS) {
                        val bindKey = if (target.kind == VoiceCommandKind.SUMMON && target.name != "通灵" && target.name != "通灵（通用）") target.name else target.itemKey
                        runtime.bindHeardPhrase(cleanHeard, target.kind, bindKey)
                        heardList += cleanHeard
                    }
                    runOnUiThread {
                        vpAdapter.notifyDataSetChanged()
                        updateVpSelectedBar()
                        vpSummaryLbl.text = runtime.templates.summaryText()
                    }
                    if (r < rounds) Thread.sleep(380)
                }
                val extra = if (heardList.isNotEmpty()) "（同步记住听写：「${heardList.joinToString(" / ")}」）" else ""
                runOnUiThread {
                    vpCalStatusLbl.text = "✅ 完成！已为「$shortLbl」保存 $savedCount 遍降噪声纹 + 音频母带$extra。直接对着麦喊即可测分！"
                    vpCalStatusLbl.setTextColor(Ui.OK)
                    refreshAllTabsAfterDataChange()
                }
            } finally {
                runOnUiThread {
                    vpRec2Btn.isEnabled = true
                    vpRec1Btn.isEnabled = true
                    vpAdapter.notifyDataSetChanged()
                    updateVpSelectedBar()
                    vpSummaryLbl.text = runtime.templates.summaryText()
                }
            }
        }, "nt-voice-calib").start()
    }

    private fun showAddCustomSummonDialog() {
        val edit = darkEdit("", "如：贝壳、大螃蟹、小熊猫")
        val box = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            setPadding(dp(18f), dp(12f), dp(18f), dp(4f))
            addView(Ui.note(this@SubTimerSettingsActivity, "任意通灵名称喊出都统一触发固定通灵冷却（默认 15s），添加后自动 ★ 标星置顶。"))
            addView(edit, LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT).apply { topMargin = dp(8f) })
        }
        AlertDialog.Builder(this)
            .setTitle("添加自定义通灵")
            .setView(box)
            .setPositiveButton("添加并置顶") { _, _ ->
                runCatching { runtime.addCustomSummon(edit.text.toString()) }
                    .onSuccess { (name, isNew) ->
                        refreshAllTabsAfterDataChange()
                        if (activeTab == 1) {
                            selectVpGroup(VP_SUMMON)
                            val idx = vpRows.indexOfFirst { it.name == name }
                            if (idx >= 0) {
                                vpSelectedIdx = idx
                                vpAdapter.notifyDataSetChanged()
                                vpListView.setSelection(idx)
                                updateVpSelectedBar()
                            }
                        }
                        toast(if (isNew) "已添加「$name」并 ★ 置顶" else "「$name」已为你 ★ 置顶")
                    }
                    .onFailure { toast(it.message ?: "添加失败") }
            }
            .setNegativeButton("取消", null)
            .show()
    }

    private inner class VpAdapter : BaseAdapter() {
        override fun getCount(): Int = vpRows.size
        override fun getItem(position: Int): Any = vpRows[position]
        override fun getItemId(position: Int): Long = position.toLong()

        override fun getView(position: Int, convertView: View?, parent: ViewGroup?): View {
            val row: LinearLayout
            val vh: VpHolder
            if (convertView != null) {
                row = convertView as LinearLayout
                vh = row.tag as VpHolder
            } else {
                row = LinearLayout(this@SubTimerSettingsActivity).apply {
                    orientation = LinearLayout.HORIZONTAL
                    gravity = Gravity.CENTER_VERTICAL
                    setPadding(dp(8f), dp(8f), dp(12f), dp(8f))
                }
                val star = TextView(this@SubTimerSettingsActivity).apply {
                    textSize = 18f
                    gravity = Gravity.CENTER
                    setPadding(dp(6f), dp(4f), dp(8f), dp(4f))
                }
                val mid = LinearLayout(this@SubTimerSettingsActivity).apply { orientation = LinearLayout.VERTICAL }
                val title = Ui.text(this@SubTimerSettingsActivity, "", 14f, Ui.TEXT, bold = true).apply {
                    maxLines = 1
                    ellipsize = TextUtils.TruncateAt.END
                }
                val sub = Ui.note(this@SubTimerSettingsActivity, "").apply {
                    maxLines = 1
                    ellipsize = TextUtils.TruncateAt.END
                }
                mid.addView(title)
                mid.addView(sub)
                val badge = Ui.text(this@SubTimerSettingsActivity, "", 12f, Ui.TEXT_2, bold = true)
                row.addView(star)
                row.addView(mid, LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f))
                row.addView(badge, LinearLayout.LayoutParams(ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT).apply { marginStart = dp(6f) })
                vh = VpHolder(star, title, sub, badge)
                row.tag = vh
            }

            val item = vpRows[position]
            val selected = position == vpSelectedIdx
            row.setBackgroundColor(if (selected) Color.parseColor("#22384C") else Color.TRANSPARENT)

            if (item.starrable) {
                vh.star.visibility = View.VISIBLE
                vh.star.text = if (item.starred) "★" else "☆"
                vh.star.setTextColor(if (item.starred) Color.parseColor("#F5B841") else Ui.TEXT_2)
                vh.star.setOnClickListener {
                    if (item.group == VP_SCROLL) runtime.toggleScrollStar(item.name)
                    else if (item.group == VP_SUMMON) runtime.toggleSummonStar(item.name)
                    refreshAllTabsAfterDataChange()
                }
            } else {
                vh.star.visibility = View.GONE
            }

            vh.title.text = item.name + if (item.custom) " [自建]" else ""
            vh.sub.text = item.subLabel
            val cnt = runtime.templates.countForTarget(item.kind, item.itemKey)
            if (cnt > 0) {
                vh.badge.text = "🎙×$cnt · ${item.cdText}"
                vh.badge.setTextColor(Ui.OK)
            } else {
                vh.badge.text = "未录 · ${item.cdText}"
                vh.badge.setTextColor(Ui.TEXT_2)
            }
            return row
        }
    }

    private class VpHolder(val star: TextView, val title: TextView, val sub: TextView, val badge: TextView)

    // ==================== Tab 2: 语音、方言高精度包与麦克风 ====================

    private fun buildVoiceTab(): View {
        val scroll = ScrollView(this)
        val col = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            setPadding(dp(14f), dp(4f), dp(14f), dp(24f))
        }

        val svCard = Ui.card(this)
        Ui.add(svCard, Ui.title(this, "高精度方言语音包（强烈推荐 · 专治口音/粤语）"), 0f)
        val svStatus = Ui.note(this, "")
        fun updateSvStatus(installed: Boolean) {
            svStatus.text = if (installed) {
                "✅ 已安装 SenseVoiceSmall（40万小时中文/各省口音/粤语，覆盖更新免重下）"
            } else {
                "未安装高精度方言包（当前使用内置 20MB 轻量模型；如带口音或霸体/散识别不稳，建议一键下载）"
            }
            svStatus.setTextColor(if (installed) Ui.OK else Ui.TEXT_2)
        }
        val initSvReady = SenseVoiceManager.isInstalled(this)
        updateSvStatus(initSvReady)
        Ui.add(svCard, svStatus, 4f)

        val svProg = ProgressBar(this, null, android.R.attr.progressBarStyleHorizontal).apply {
            max = 1000
            progress = 0
            visibility = View.GONE
            progressTintList = android.content.res.ColorStateList.valueOf(Ui.ACCENT)
        }
        Ui.add(svCard, svProg, 6f)

        lateinit var svDlBtn: Button
        svDlBtn = Ui.button(
            this,
            if (initSvReady) "高精度方言包已安装（点击可校验）" else "一键下载高精度方言模型（国内镜像 · 226MB）",
            if (initSvReady) Ui.Kind.TONAL else Ui.Kind.PRIMARY,
        ) {
            val activeCancel = svDlCancelled
            if (activeCancel != null) {
                activeCancel.set(true)
                svDlCancelled = null
                svDlBtn.text = "一键下载高精度方言模型（国内镜像 · 226MB）"
                Ui.style(svDlBtn, Ui.Kind.PRIMARY)
                svProg.visibility = View.GONE
                svStatus.text = "已取消下载，随时可重新点击下载。"
                return@button
            }
            val cancelFlag = AtomicBoolean(false)
            svDlCancelled = cancelFlag
            svDlBtn.text = "取消下载"
            Ui.style(svDlBtn, Ui.Kind.DANGER)
            svProg.progress = 0
            svProg.visibility = View.VISIBLE
            svStatus.text = "正在连接国内高速镜像 (hf-mirror.com)…"
            svStatus.setTextColor(Ui.ACCENT)

            Thread({
                val res = SenseVoiceManager.download(this, cancelFlag) { done, total, stage ->
                    val frac = if (total > 0L) (done * 1000L / total).toInt().coerceIn(0, 1000) else 0
                    runOnUiThread {
                        svProg.progress = frac
                        svStatus.text = stage
                    }
                }
                runOnUiThread {
                    svDlCancelled = null
                    svProg.visibility = View.GONE
                    if (res.isSuccess) {
                        updateSvStatus(true)
                        svDlBtn.text = "高精度方言包已安装（点击可校验）"
                        Ui.style(svDlBtn, Ui.Kind.TONAL)
                        settings.subTimerVoiceEngine = "sensevoice"
                        runtime.reloadFromSettings(forceVoiceRestart = true)
                        toast("SenseVoice 方言高精度模型已就绪并自动启用！")
                    } else {
                        svDlBtn.text = "重新下载高精度方言模型（国内镜像 · 226MB）"
                        Ui.style(svDlBtn, Ui.Kind.PRIMARY)
                        svStatus.text = "下载失败：${res.exceptionOrNull()?.message ?: "网络异常"}"
                        svStatus.setTextColor(Ui.WARN)
                    }
                }
            }, "nt-sensevoice-dl").start()
        }
        Ui.add(svCard, svDlBtn, 8f)

        val langOptions = arrayOf("普通话与各省口音（推荐）", "粤语模式（广东/广西/港澳）", "中粤英自动混合")
        val langCodes = arrayOf("zh", "yue", "multi")
        val langSpinner = Spinner(this).apply {
            background = Ui.rounded(this@SubTimerSettingsActivity, Ui.SURFACE_2, 10f, Ui.OUTLINE)
            setPadding(dp(8f), dp(6f), dp(8f), dp(6f))
            adapter = darkSpinnerAdapter(langOptions.toList())
            val curIdx = langCodes.indexOf(settings.subTimerVoiceLanguage).takeIf { it >= 0 } ?: 0
            setSelection(curIdx, false)
            onItemSelectedListener = object : AdapterView.OnItemSelectedListener {
                override fun onItemSelected(parent: AdapterView<*>?, view: View?, position: Int, id: Long) {
                    val code = langCodes.getOrNull(position) ?: return
                    if (settings.subTimerVoiceLanguage != code) {
                        settings.subTimerVoiceLanguage = code
                        runtime.reloadFromSettings(forceVoiceRestart = true)
                        toast("已切换口音偏好：${langOptions[position]}")
                    }
                }
                override fun onNothingSelected(parent: AdapterView<*>?) {}
            }
        }
        Ui.add(svCard, Ui.text(this, "口音/方言偏好", 12.5f, Ui.TEXT_2), 8f)
        Ui.add(svCard, langSpinner, 4f)
        Ui.add(col, svCard, 0f)

        // Mic & Engine card
        val micCard = Ui.card(this)
        Ui.add(micCard, Ui.title(this, "麦克风设备与离线语音引擎"), 0f)
        Ui.add(micCard, Ui.note(this, "需要为单个秘卷或通灵（如霸体/散/螃蟹/熊猫）录声纹，请切到「声纹校准」标签页。"), 4f)

        permNote = Ui.note(this, "")
        permBtn = Ui.button(this, "授予麦克风权限", Ui.Kind.PRIMARY) {
            requestPermissions(arrayOf(Manifest.permission.RECORD_AUDIO), REQ_MIC)
        }
        Ui.add(micCard, permNote, 8f)
        Ui.add(micCard, permBtn, 6f)

        voiceChk = styledCheck("开启本地离线中文语音识别", settings.subTimerVoiceEnabled) { on ->
            if (on && !VoiceEngine.hasMicPermission(this)) {
                voiceChk.isChecked = false
                requestPermissions(arrayOf(Manifest.permission.RECORD_AUDIO), REQ_MIC)
                return@styledCheck
            }
            settings.subTimerVoiceEnabled = on
            runtime.reloadFromSettings()
            refreshLiveVoiceAndHeader()
        }
        Ui.add(micCard, voiceChk, 8f)

        Ui.add(micCard, Ui.text(this, "麦克风输入设备", 13f, Ui.TEXT_2), 8f)
        val micRow = LinearLayout(this).apply {
            orientation = LinearLayout.HORIZONTAL
            gravity = Gravity.CENTER_VERTICAL
        }
        micSpinner = Spinner(this).apply {
            background = Ui.rounded(this@SubTimerSettingsActivity, Ui.SURFACE_2, 10f, Ui.OUTLINE)
            setPadding(dp(8f), dp(6f), dp(8f), dp(6f))
        }
        val refreshMicBtn = Ui.button(this, "刷新", Ui.Kind.TONAL) {
            populateMicSpinner()
            toast("已刷新麦克风列表（共 ${micDevices.size} 项）")
        }
        micRow.addView(micSpinner, LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f))
        micRow.addView(refreshMicBtn, LinearLayout.LayoutParams(ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT).apply { marginStart = dp(8f) })
        Ui.add(micCard, micRow, 4f)
        populateMicSpinner()

        Ui.add(micCard, Ui.note(this, "麦克风实时输入音量："), 8f)
        micLevelBar = ProgressBar(this, null, android.R.attr.progressBarStyleHorizontal).apply {
            max = 1000
            progress = 0
            progressTintList = android.content.res.ColorStateList.valueOf(Ui.OK)
        }
        Ui.add(micCard, micLevelBar, 4f)

        // ---- 麦克风音量增益（加大声音）+ 3 秒录音试听 ----
        val gainLbl = Ui.note(this, "麦克风音量增益（加大声音）：${formatDecimal(settings.subTimerVoiceMicGain.toDouble())}x（1.0x 原声 · 声音小可拉到 2.0x~4.0x）")
        val gainBar = SeekBar(this).apply {
            max = 11 // 0.5x .. 6.0x step 0.5x
            progress = ((settings.subTimerVoiceMicGain - 0.5f) / 0.5f).roundToInt().coerceIn(0, 11)
            setOnSeekBarChangeListener(simpleSeek { p ->
                val g = 0.5f + p * 0.5f
                val tag = when {
                    g > 1.05f -> "已放大"
                    g < 0.95f -> "已衰减"
                    else -> "原声"
                }
                gainLbl.text = "麦克风音量增益（加大声音）：${formatDecimal(g.toDouble())}x（$tag · 内置防爆麦限幅）"
                settings.subTimerVoiceMicGain = g
                runtime.setLiveMicGain(g)
            })
        }
        Ui.add(micCard, gainLbl, 10f)
        Ui.add(micCard, gainBar, 2f)

        var lastAuditionClip: FloatArray? = null
        val auditionStatus = Ui.note(this, "试听提示：点「录音试听 3 秒」说两句，将按当前增益回放并给出音量体检。")
        lateinit var audRecBtn: Button
        lateinit var audPlayBtn: Button
        audPlayBtn = Ui.button(this, "▶ 重放", Ui.Kind.TONAL) {
            val clip = lastAuditionClip ?: run { toast("请先录音试听 3 秒"); return@button }
            audPlayBtn.isEnabled = false
            auditionStatus.text = "🔊 正在重放刚才的试听录音…"
            Thread({
                val res = CloudAsrClient.playPcm16k(clip)
                runOnUiThread {
                    audPlayBtn.isEnabled = true
                    if (res.isSuccess) {
                        val st = CloudAsrClient.analyzeAuditionClip(clip)
                        auditionStatus.text = "回放完成（峰值 ${(st.peak * 100).roundToInt()}%）· ${st.advice}"
                    } else {
                        auditionStatus.text = "❌ 回放失败：${res.exceptionOrNull()?.message}"
                    }
                }
            }, "nt-aud-play").start()
        }
        audPlayBtn.isEnabled = false

        audRecBtn = Ui.button(this, "🎧 录音试听 3 秒（测麦+测增益）", Ui.Kind.PRIMARY) {
            if (!VoiceEngine.hasMicPermission(this)) {
                requestPermissions(arrayOf(Manifest.permission.RECORD_AUDIO), REQ_MIC)
                toast("请先授予麦克风权限")
                return@button
            }
            val curGain = settings.subTimerVoiceMicGain
            val micId = settings.subTimerVoiceMicId
            audRecBtn.isEnabled = false
            audPlayBtn.isEnabled = false
            auditionStatus.text = "🔴 正在录音（3 秒 · 增益 ${formatDecimal(curGain.toDouble())}x）：请说“霸体、螃蟹、一技能”…"
            auditionStatus.setTextColor(Ui.WARN)
            runtime.pauseVoiceTemporarily()
            Thread({
                val recRes = CloudAsrClient.recordAuditionClip(this, micId, curGain, 3000L) { lv ->
                    runOnUiThread { micLevelBar.progress = (lv * 1000f).roundToInt().coerceIn(0, 1000) }
                }
                if (recRes.isFailure) {
                    runOnUiThread {
                        audRecBtn.isEnabled = true
                        auditionStatus.text = "❌ 录音失败：${recRes.exceptionOrNull()?.message}"
                        auditionStatus.setTextColor(Ui.WARN)
                        runtime.resumeVoiceIfConfigured()
                    }
                    return@Thread
                }
                val clip = recRes.getOrThrow()
                val stats = CloudAsrClient.analyzeAuditionClip(clip)
                runOnUiThread {
                    lastAuditionClip = clip
                    auditionStatus.text = "🔊 录音完成（峰值 ${(stats.peak * 100).roundToInt()}%），正在回放试听…"
                    auditionStatus.setTextColor(Ui.ACCENT)
                }
                val playRes = CloudAsrClient.playPcm16k(clip)
                runOnUiThread {
                    audRecBtn.isEnabled = true
                    audPlayBtn.isEnabled = true
                    if (playRes.isSuccess) {
                        auditionStatus.text = "试听完成（增益 ${formatDecimal(curGain.toDouble())}x · 峰值 ${(stats.peak * 100).roundToInt()}%）· ${stats.advice}"
                        auditionStatus.setTextColor(Ui.OK)
                    } else {
                        auditionStatus.text = "录音完成（峰值 ${(stats.peak * 100).roundToInt()}%），播放失败：${playRes.exceptionOrNull()?.message}"
                        auditionStatus.setTextColor(Ui.WARN)
                    }
                    runtime.resumeVoiceIfConfigured()
                }
            }, "nt-aud-rec").start()
        }
        val audRow = LinearLayout(this).apply { orientation = LinearLayout.HORIZONTAL }
        audRow.addView(audRecBtn, LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f))
        audRow.addView(audPlayBtn, LinearLayout.LayoutParams(ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT).apply { marginStart = dp(6f) })
        Ui.add(micCard, audRow, 8f)
        Ui.add(micCard, auditionStatus, 4f)

        // Engine selector (Local default vs Optional Cloud BYOK)
        val engOptions = arrayOf(
            "本地离线自动优选（默认免费 · 优先 SenseVoice）",
            "仅内置轻量流式（Zipformer 20MB）",
            "云端高精度 API 扩展（自填下方 URL/Key · 断网回退本地）",
        )
        val engCodes = arrayOf("auto", "sherpa", "cloud")
        val engSpinner = Spinner(this).apply {
            background = Ui.rounded(this@SubTimerSettingsActivity, Ui.SURFACE_2, 10f, Ui.OUTLINE)
            setPadding(dp(8f), dp(6f), dp(8f), dp(6f))
            adapter = darkSpinnerAdapter(engOptions.toList())
            val cur = when (settings.subTimerVoiceEngine) {
                "sherpa" -> 1
                "cloud" -> 2
                else -> 0
            }
            setSelection(cur, false)
            onItemSelectedListener = object : AdapterView.OnItemSelectedListener {
                override fun onItemSelected(parent: AdapterView<*>?, view: View?, position: Int, id: Long) {
                    val code = engCodes.getOrNull(position) ?: return
                    if (settings.subTimerVoiceEngine != code) {
                        if (code == "cloud" && settings.subTimerVoiceCloudApiKey.isBlank()) {
                            toast("请先在下方填写云端 API Key 并点击「保存云端配置」")
                        }
                        settings.subTimerVoiceEngine = code
                        runtime.reloadFromSettings(forceVoiceRestart = true)
                    }
                }
                override fun onNothingSelected(parent: AdapterView<*>?) {}
            }
        }
        Ui.add(micCard, Ui.text(this, "识别引擎（默认本地免费）", 12.5f, Ui.TEXT_2), 10f)
        Ui.add(micCard, engSpinner, 4f)

        voiceStatusLbl = Ui.text(this, "状态：离线语音未开启", 13f, Ui.ACCENT)
        voiceHitLbl = Ui.note(this, "最近命中：暂无（开启后说“曼波 / 一技能 / 霸体 / 散 / 螃蟹”可实时验证）")
        Ui.add(micCard, voiceStatusLbl, 8f)
        Ui.add(micCard, voiceHitLbl, 4f)

        val threshLbl = Ui.note(this, "收音抗噪门限：${formatDecimal(settings.subTimerVoiceThreshold.toDouble())}（0.15~0.25 推荐）")
        val threshBar = SeekBar(this).apply {
            max = 11
            progress = ((settings.subTimerVoiceThreshold - 0.10f) / 0.05f).roundToInt().coerceIn(0, 11)
            setOnSeekBarChangeListener(simpleSeek { p ->
                val v = 0.10f + p * 0.05f
                threshLbl.text = "收音抗噪门限：${formatDecimal(v.toDouble())}（0.15~0.25 推荐）"
                settings.subTimerVoiceThreshold = v
            })
        }
        Ui.add(micCard, threshLbl, 10f)
        Ui.add(micCard, threshBar, 2f)

        val debLbl = Ui.note(this, "同槽位防抖间隔：${settings.subTimerVoiceDebounceMs} 毫秒")
        val debBar = SeekBar(this).apply {
            max = 26
            progress = ((settings.subTimerVoiceDebounceMs - 400) / 100).coerceIn(0, 26)
            setOnSeekBarChangeListener(simpleSeek { p ->
                val ms = 400 + p * 100
                debLbl.text = "同槽位防抖间隔：$ms 毫秒"
                settings.subTimerVoiceDebounceMs = ms
            })
        }
        Ui.add(micCard, debLbl, 8f)
        Ui.add(micCard, debBar, 2f)
        Ui.add(col, micCard, 12f)

        // ---- Optional Cloud High-Accuracy ASR Card (Mimi-style presets: SiliconFlow/Aliyun/Zhipu/StepFun/Groq/Custom) ----
        val cloudCard = Ui.card(this)
        Ui.add(cloudCard, Ui.title(this, "云端高精度 API 扩展（可选 · 自填 URL / API Key）"), 0f)
        Ui.add(cloudCard, Ui.note(this, "本地免费模型始终为默认。如需更极限识别，可按需选择硅基流动/阿里云百炼/智谱/阶跃等大厂接口，API Key 仅存本机。"), 4f)

        val presets = CloudAsrClient.PRESETS
        val cloudUrlEdit = darkEdit(settings.subTimerVoiceCloudUrl, "https://api.siliconflow.cn/v1/audio/transcriptions")
        val cloudKeyEdit = darkEdit(
            settings.subTimerVoiceCloudApiKey,
            "粘贴你的 API Key（不上传、不打入备份）",
            InputType.TYPE_CLASS_TEXT or InputType.TYPE_TEXT_VARIATION_PASSWORD,
        )
        val cloudModelEdit = darkEdit(settings.subTimerVoiceCloudModel, "如 FunAudioLLM/SenseVoiceSmall 或 qwen3-asr-flash")
        val cloudHint = Ui.note(this, "说明：${CloudAsrClient.findPreset(settings.subTimerVoiceCloudProvider).consoleHint}")
        var syncingPreset = true
        val presetSpinner = Spinner(this).apply {
            background = Ui.rounded(this@SubTimerSettingsActivity, Ui.SURFACE_2, 10f, Ui.OUTLINE)
            setPadding(dp(8f), dp(6f), dp(8f), dp(6f))
            adapter = darkSpinnerAdapter(presets.map { it.label })
            val initIdx = presets.indexOfFirst { it.id == settings.subTimerVoiceCloudProvider }.takeIf { it >= 0 } ?: 0
            setSelection(initIdx, false)
            onItemSelectedListener = object : AdapterView.OnItemSelectedListener {
                override fun onItemSelected(parent: AdapterView<*>?, view: View?, position: Int, id: Long) {
                    val p = presets.getOrNull(position) ?: return
                    cloudHint.text = "说明：${p.consoleHint}"
                    if (syncingPreset) return
                    if (p.defaultUrl.isNotEmpty()) cloudUrlEdit.setText(p.defaultUrl)
                    if (p.defaultModel.isNotEmpty()) cloudModelEdit.setText(p.defaultModel)
                }
                override fun onNothingSelected(parent: AdapterView<*>?) {}
            }
        }
        syncingPreset = false

        Ui.add(cloudCard, Ui.text(this, "服务商预设", 12.5f, Ui.TEXT_2), 8f)
        Ui.add(cloudCard, presetSpinner, 3f)
        Ui.add(cloudCard, Ui.text(this, "接口 URL", 12.5f, Ui.TEXT_2), 8f)
        Ui.add(cloudCard, cloudUrlEdit, 3f)
        Ui.add(cloudCard, Ui.text(this, "API Key", 12.5f, Ui.TEXT_2), 8f)
        Ui.add(cloudCard, cloudKeyEdit, 3f)
        Ui.add(cloudCard, Ui.text(this, "模型名称", 12.5f, Ui.TEXT_2), 8f)
        Ui.add(cloudCard, cloudModelEdit, 3f)
        Ui.add(cloudCard, cloudHint, 6f)

        val cloudTestLbl = Ui.note(this, "")
        lateinit var cloudTestBtn: Button
        cloudTestBtn = Ui.button(this, "测试连通性", Ui.Kind.TONAL) {
            val p = presets.getOrElse(presetSpinner.selectedItemPosition) { presets[0] }
            val clRes = CloudAsrClient.create(
                CloudAsrConfig(
                    provider = p.id,
                    url = cloudUrlEdit.text.toString(),
                    apiKey = cloudKeyEdit.text.toString(),
                    model = cloudModelEdit.text.toString(),
                    language = settings.subTimerVoiceLanguage,
                ),
            )
            if (clRes.isFailure) {
                cloudTestLbl.text = "❌ ${clRes.exceptionOrNull()?.message}"
                cloudTestLbl.setTextColor(Ui.WARN)
                return@button
            }
            cloudTestBtn.isEnabled = false
            cloudTestLbl.text = "正在测试 URL / Key / 模型连通性…"
            cloudTestLbl.setTextColor(Ui.ACCENT)
            Thread({
                val r = clRes.getOrThrow().testConnection()
                runOnUiThread {
                    cloudTestBtn.isEnabled = true
                    if (r.isSuccess) {
                        cloudTestLbl.text = "✅ 连通成功！往返延迟 ${r.getOrNull()} ms"
                        cloudTestLbl.setTextColor(Ui.OK)
                    } else {
                        cloudTestLbl.text = "❌ 失败：${r.exceptionOrNull()?.message}"
                        cloudTestLbl.setTextColor(Ui.WARN)
                    }
                }
            }, "nt-cloud-test").start()
        }
        val cloudSaveBtn = Ui.button(this, "保存云端配置", Ui.Kind.PRIMARY) {
            val p = presets.getOrElse(presetSpinner.selectedItemPosition) { presets[0] }
            settings.subTimerVoiceCloudProvider = p.id
            settings.subTimerVoiceCloudUrl = cloudUrlEdit.text.toString().trim()
            settings.subTimerVoiceCloudApiKey = cloudKeyEdit.text.toString().trim()
            settings.subTimerVoiceCloudModel = cloudModelEdit.text.toString().trim()
            runtime.reloadFromSettings(forceVoiceRestart = settings.subTimerVoiceEngine == "cloud")
            toast("云端 API 扩展配置已保存（在上方引擎选「云端高精度 API 扩展」即可启用）")
        }
        Ui.add(cloudCard, Ui.row(this, cloudSaveBtn, cloudTestBtn), 10f)
        Ui.add(cloudCard, cloudTestLbl, 4f)
        Ui.add(col, cloudCard, 12f)

        // Global custom keywords
        val kwCard = Ui.card(this)
        Ui.add(kwCard, Ui.title(this, "全局自定义触发词（任意词即可触发）"), 0f)
        Ui.add(kwCard, Ui.note(this, "多个词用逗号分隔。例：在一技能填入“曼波，1”，对局中说“曼波”或“1”就会立刻计时。"), 4f)

        val curKw = OverridesCodec.decodeCustomKeywords(settings.subTimerCustomKeywordsJson)
        val e1 = darkEdit(OverridesCodec.formatAliasList(curKw.skill1), "一技能自定义词，如：曼波，1，1技能")
        val e2 = darkEdit(OverridesCodec.formatAliasList(curKw.skill2), "二技能自定义词，如：2，2技能")
        val eSc = darkEdit(OverridesCodec.formatAliasList(curKw.scroll), "秘卷自定义词，如：放秘卷，卷")
        val eSum = darkEdit(OverridesCodec.formatAliasList(curKw.summon), "通灵自定义词，如：叫通灵，放通灵")
        val eRst = darkEdit(OverridesCodec.formatAliasList(curKw.reset), "重置自定义词，如：清空，重来")
        kwEditSkill1 = e1; kwEditSkill2 = e2; kwEditScroll = eSc; kwEditSummon = eSum

        fun addKwField(label: String, edit: EditText) {
            Ui.add(kwCard, Ui.text(this, label, 12.5f, Ui.TEXT_2), 8f)
            Ui.add(kwCard, edit, 3f)
        }
        addKwField("一技能触发词", e1)
        addKwField("二技能触发词", e2)
        addKwField("秘卷触发词", eSc)
        addKwField("通灵触发词", eSum)
        addKwField("重置触发词", eRst)

        val saveKwBtn = Ui.button(this, "保存并热更新语音词库", Ui.Kind.PRIMARY) {
            val next = CustomKeywords(
                skill1 = OverridesCodec.parseAliasList(e1.text.toString()),
                skill2 = OverridesCodec.parseAliasList(e2.text.toString()),
                scroll = OverridesCodec.parseAliasList(eSc.text.toString()),
                summon = OverridesCodec.parseAliasList(eSum.text.toString()),
                reset = OverridesCodec.parseAliasList(eRst.text.toString()),
            )
            settings.subTimerCustomKeywordsJson = OverridesCodec.encodeCustomKeywords(next)
            runtime.reloadFromSettings()
            toast("自定义语音触发词已保存并热更新生效")
        }
        Ui.add(kwCard, saveKwBtn, 12f)
        Ui.add(col, kwCard, 12f)

        scroll.addView(col)
        return scroll
    }

    private fun formatQuickHeardLabel(): String {
        val raw = runtime.voiceLastRawHeard
        return if (raw.isNotEmpty()) "刚听到：「$raw」" else "刚听到：暂无（说话后可一键记住）"
    }

    private fun refreshCustomKeywordEdits() {
        val cur = OverridesCodec.decodeCustomKeywords(settings.subTimerCustomKeywordsJson)
        kwEditSkill1?.setText(OverridesCodec.formatAliasList(cur.skill1))
        kwEditSkill2?.setText(OverridesCodec.formatAliasList(cur.skill2))
        kwEditScroll?.setText(OverridesCodec.formatAliasList(cur.scroll))
        kwEditSummon?.setText(OverridesCodec.formatAliasList(cur.summon))
    }

    private fun darkSpinnerAdapter(labels: List<String>): ArrayAdapter<String> =
        object : ArrayAdapter<String>(this, android.R.layout.simple_spinner_item, labels) {
            override fun getView(position: Int, convertView: View?, parent: ViewGroup): View =
                (super.getView(position, convertView, parent) as TextView).apply {
                    setTextColor(Ui.TEXT)
                    textSize = 13.5f
                    setPadding(dp(8f), dp(8f), dp(8f), dp(8f))
                }

            override fun getDropDownView(position: Int, convertView: View?, parent: ViewGroup): View =
                (super.getDropDownView(position, convertView, parent) as TextView).apply {
                    setBackgroundColor(Ui.SURFACE)
                    setTextColor(Ui.TEXT)
                    textSize = 14f
                    setPadding(dp(14f), dp(12f), dp(14f), dp(12f))
                }
        }

    private fun populateMicSpinner() {
        syncingMic = true
        micDevices = VoiceEngine.listMicrophones(this)
        val labels = micDevices.map { it.label }
        micSpinner.adapter = darkSpinnerAdapter(labels)
        val savedId = settings.subTimerVoiceMicId
        val idx = micDevices.indexOfFirst { it.id == savedId }.takeIf { it >= 0 } ?: 0
        micSpinner.setSelection(idx, false)
        micSpinner.onItemSelectedListener = object : AdapterView.OnItemSelectedListener {
            override fun onItemSelected(parent: AdapterView<*>?, view: View?, position: Int, id: Long) {
                if (syncingMic) return
                val dev = micDevices.getOrNull(position) ?: return
                if (settings.subTimerVoiceMicId != dev.id) {
                    settings.subTimerVoiceMicId = dev.id
                    runtime.reloadFromSettings()
                    toast("已切换麦克风：${dev.label}")
                }
            }
            override fun onNothingSelected(parent: AdapterView<*>?) {}
        }
        syncingMic = false
    }

    private fun refreshMicPermissionUi() {
        if (!::permNote.isInitialized) return
        val ok = VoiceEngine.hasMicPermission(this)
        permNote.text = if (ok) "麦克风权限：已授权（可随时启用离线语音）" else "麦克风权限：未授权（语音计时需要麦克风权限）"
        permNote.setTextColor(if (ok) Ui.OK else Ui.WARN)
        permBtn.visibility = if (ok) View.GONE else View.VISIBLE
    }

    // ==================== Tab 3: 虚拟滚动搜索冷却表与简称（忍者 / 秘卷 / 通灵，全支持 ★ 标星） ====================

    private fun buildCatalogTab(): View {
        val root = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            setPadding(dp(14f), dp(4f), dp(14f), dp(12f))
        }

        val modeBar = LinearLayout(this).apply { orientation = LinearLayout.HORIZONTAL }
        val modeLabels = arrayOf("忍者技能表", "秘卷满级表", "通灵表与冷却")
        for (i in 0..2) {
            val m = i
            val btn = TextView(this).apply {
                text = modeLabels[i]
                textSize = 13f
                gravity = Gravity.CENTER
                typeface = Typeface.create(Typeface.DEFAULT, 600, false)
                setPadding(dp(6f), dp(8f), dp(6f), dp(8f))
                setOnClickListener { selectCatalogMode(m) }
            }
            modeButtons[i] = btn
            modeBar.addView(btn, LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f).apply {
                if (i > 0) marginStart = dp(6f)
            })
        }
        Ui.add(root, modeBar, 0f)

        // Inline fixed summon CD + "+通灵" bar (shown in MODE_SUMMON)
        summonCdRow = LinearLayout(this).apply {
            orientation = LinearLayout.HORIZONTAL
            gravity = Gravity.CENTER_VERTICAL
            visibility = View.GONE
        }
        summonEdit = darkEdit(
            text = formatDecimal(settings.subTimerSummonSec),
            hint = "固定15s",
            inputType = InputType.TYPE_CLASS_NUMBER or InputType.TYPE_NUMBER_FLAG_DECIMAL,
        )
        val saveSumBtn = Ui.button(this, "改CD", Ui.Kind.PRIMARY) {
            val v = summonEdit.text.toString().trim().toDoubleOrNull()
            if (v == null || v < 1.0 || v > 120.0) {
                toast("请输入 1 到 120 之间的秒数")
                return@button
            }
            settings.subTimerSummonSec = v
            runtime.reloadFromSettings()
            refreshAllTabsAfterDataChange()
            toast("通灵固定冷却已更新为 ${SkillBook.formatSeconds(v)}")
        }
        val addSumBtn = Ui.button(this, "+通灵", Ui.Kind.TONAL) { showAddCustomSummonDialog() }
        summonCdRow.addView(Ui.text(this, "固定冷却(s) ", 12.5f, Ui.TEXT_2))
        summonCdRow.addView(summonEdit, LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f))
        summonCdRow.addView(saveSumBtn, LinearLayout.LayoutParams(ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT).apply { marginStart = dp(6f) })
        summonCdRow.addView(addSumBtn, LinearLayout.LayoutParams(ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT).apply { marginStart = dp(6f) })
        Ui.add(root, summonCdRow, 8f)

        // Search box + clear + "仅看星标/已改"
        val searchRow = LinearLayout(this).apply {
            orientation = LinearLayout.HORIZONTAL
            gravity = Gravity.CENTER_VERTICAL
        }
        searchEdit = darkEdit("", "搜索忍者 / 秘卷 / 通灵（如 螃蟹、熊猫、霸体）…").apply {
            addTextChangedListener(simpleTextWatcher { refilterCatalog() })
        }
        val clearBtn = Ui.button(this, "清空", Ui.Kind.TONAL) { searchEdit.setText("") }
        searchRow.addView(searchEdit, LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f))
        searchRow.addView(clearBtn, LinearLayout.LayoutParams(ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT).apply { marginStart = dp(6f) })
        Ui.add(root, searchRow, 8f)

        val filterRow = LinearLayout(this).apply {
            orientation = LinearLayout.HORIZONTAL
            gravity = Gravity.CENTER_VERTICAL
        }
        countLbl = Ui.note(this, "")
        onlyModChk = styledCheck("仅星标/已改", false) { refilterCatalog() }
        filterRow.addView(countLbl, LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f))
        filterRow.addView(onlyModChk)
        Ui.add(root, filterRow, 4f)

        catalogAdapter = CatalogAdapter()
        catalogListView = ListView(this).apply {
            adapter = catalogAdapter
            divider = GradientDrawable().apply { setColor(Ui.OUTLINE) }
            dividerHeight = dp(1f)
            background = Ui.rounded(this@SubTimerSettingsActivity, Ui.SURFACE, 14f, Ui.OUTLINE)
            setOnItemClickListener { _, _, position, _ ->
                when (catalogMode) {
                    MODE_NINJA -> filteredNinjas.getOrNull(position)?.let { showNinjaEditDialog(it) }
                    MODE_SCROLL -> filteredScrolls.getOrNull(position)?.let { showScrollEditDialog(it) }
                    MODE_SUMMON -> filteredSummons.getOrNull(position)?.let { showSummonEditDialog(it) }
                }
            }
        }
        root.addView(catalogListView, LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, 0, 1f).apply { topMargin = dp(6f) })

        selectCatalogMode(MODE_NINJA)
        return root
    }

    private fun selectCatalogMode(mode: Int) {
        catalogMode = mode
        for (i in 0..2) {
            val active = i == mode
            modeButtons[i]?.apply {
                setTextColor(if (active) Ui.ON_ACCENT else Ui.TEXT_2)
                background = Ui.rounded(this@SubTimerSettingsActivity, if (active) Ui.ACCENT else Ui.SURFACE_2, 10f)
            }
        }
        summonCdRow.visibility = if (mode == MODE_SUMMON) View.VISIBLE else View.GONE
        if (mode == MODE_SUMMON) summonEdit.setText(formatDecimal(settings.subTimerSummonSec))
        refilterCatalog()
    }

    private fun reloadOverrideMaps() {
        ninjaOverrides = OverridesCodec.decodeNinjaOverrides(settings.subTimerNinjaOverridesJson)
        scrollOverrides = OverridesCodec.decodeScrollOverrides(settings.subTimerScrollOverridesJson)
        summonOverrides = OverridesCodec.decodeSummonOverrides(settings.subTimerSummonOverridesJson)
    }

    private fun refilterCatalog() {
        if (!::catalogAdapter.isInitialized) return
        val q = searchEdit.text.toString().trim()
        val onlyMod = onlyModChk.isChecked
        when (catalogMode) {
            MODE_NINJA -> {
                val starSet = runtime.starredNinjas().map { SkillBook.normKey(it) }.toHashSet()
                val raw = runtime.sortNinjasByStar(book.searchNinjas(q))
                filteredNinjas = if (onlyMod) raw.filter { ninjaOverrides.containsKey(it.ninjaName) || SkillBook.normKey(it.ninjaName) in starSet } else raw
                countLbl.text = "忍者表：${filteredNinjas.size} 位（点 ★ 置顶，点行编辑冷却）"
            }
            MODE_SCROLL -> {
                val starSet = runtime.starredScrolls().map { SkillBook.normKey(it) }.toHashSet()
                val raw = runtime.sortScrollsByStar(book.searchScrolls(q))
                filteredScrolls = if (onlyMod) raw.filter { scrollOverrides.containsKey(it.shortName) || SkillBook.normKey(it.shortName) in starSet } else raw
                countLbl.text = "秘卷满级表：${filteredScrolls.size} 种（★ 热门自动置顶）"
            }
            MODE_SUMMON -> {
                val starSet = runtime.starredSummons().map { SkillBook.normKey(it) }.toHashSet()
                val raw = runtime.sortSummonsByStar(book.searchSummons(q, runtime.customSummons()))
                filteredSummons = if (onlyMod) raw.filter { it.custom || summonOverrides.containsKey(it.name) || SkillBook.normKey(it.name) in starSet } else raw
                countLbl.text = "通灵表：${filteredSummons.size} 项（全统一 ${SkillBook.formatSeconds(settings.subTimerSummonSec)} · 点行改别名/录声纹）"
            }
        }
        catalogAdapter.notifyDataSetChanged()
    }

    private fun showNinjaEditDialog(n: NinjaSkills) {
        val ov = ninjaOverrides[n.ninjaName] ?: NinjaOverride()
        val box = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            setPadding(dp(18f), dp(12f), dp(18f), dp(6f))
        }
        Ui.add(box, Ui.note(this, "官方原表：一「${n.skill1Name}」${SkillBook.formatSeconds(n.skill1Seconds)} / 二「${n.skill2Name}」${SkillBook.formatSeconds(n.skill2Seconds)}"), 0f)
        val s1Sec = darkEdit(if (ov.skill1Sec > 0) formatDecimal(ov.skill1Sec) else "", "留空 = 原表 (${SkillBook.formatSeconds(n.skill1Seconds)})", InputType.TYPE_CLASS_NUMBER or InputType.TYPE_NUMBER_FLAG_DECIMAL)
        val s1Alias = darkEdit(OverridesCodec.formatAliasList(ov.skill1Aliases), "如：飞雷神，曼波")
        val s2Sec = darkEdit(if (ov.skill2Sec > 0) formatDecimal(ov.skill2Sec) else "", "留空 = 原表 (${SkillBook.formatSeconds(n.skill2Seconds)})", InputType.TYPE_CLASS_NUMBER or InputType.TYPE_NUMBER_FLAG_DECIMAL)
        val s2Alias = darkEdit(OverridesCodec.formatAliasList(ov.skill2Aliases), "如：螺旋丸，抓取")

        Ui.add(box, Ui.text(this, "一技能冷却覆盖（秒）", 12.5f, Ui.TEXT_2), 10f); Ui.add(box, s1Sec, 3f)
        Ui.add(box, Ui.text(this, "一技能专属语音简称", 12.5f, Ui.TEXT_2), 8f); Ui.add(box, s1Alias, 3f)
        Ui.add(box, Ui.text(this, "二技能冷却覆盖（秒）", 12.5f, Ui.TEXT_2), 8f); Ui.add(box, s2Sec, 3f)
        Ui.add(box, Ui.text(this, "二技能专属语音简称", 12.5f, Ui.TEXT_2), 8f); Ui.add(box, s2Alias, 3f)

        AlertDialog.Builder(this)
            .setTitle("${n.ninjaName}（ID ${n.ninjaId}）")
            .setView(ScrollView(this).apply { addView(box) })
            .setPositiveButton("保存") { _, _ ->
                val v1 = parseOptionalCd(s1Sec.text.toString())
                val v2 = parseOptionalCd(s2Sec.text.toString())
                if (v1 == null || v2 == null) { toast("冷却秒数请留空或输入 0 ~ 120"); return@setPositiveButton }
                val nextOv = NinjaOverride(v1, v2, OverridesCodec.parseAliasList(s1Alias.text.toString()), OverridesCodec.parseAliasList(s2Alias.text.toString()))
                if (nextOv.isEmpty()) ninjaOverrides.remove(n.ninjaName) else ninjaOverrides[n.ninjaName] = nextOv
                settings.subTimerNinjaOverridesJson = OverridesCodec.encodeNinjaOverrides(ninjaOverrides)
                runtime.reloadFromSettings()
                refilterCatalog()
                toast("已保存 ${n.ninjaName}")
            }
            .setNeutralButton("恢复默认") { _, _ ->
                ninjaOverrides.remove(n.ninjaName)
                settings.subTimerNinjaOverridesJson = OverridesCodec.encodeNinjaOverrides(ninjaOverrides)
                runtime.reloadFromSettings()
                refilterCatalog()
                toast("已恢复默认")
            }
            .setNegativeButton("取消", null)
            .show()
    }

    private fun showScrollEditDialog(sc: SecretScroll) {
        val ov = scrollOverrides[sc.shortName] ?: ScrollOverride()
        val box = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            setPadding(dp(18f), dp(12f), dp(18f), dp(6f))
        }
        Ui.add(box, Ui.note(this, "官方 1.78.78.8 满级冷却：${SkillBook.formatSeconds(sc.maxLevelSeconds)}（1 级 ${SkillBook.formatSeconds(sc.lv1Seconds)}）"), 0f)
        val secEdit = darkEdit(if (ov.seconds > 0) formatDecimal(ov.seconds) else "", "留空 = 官方满级", InputType.TYPE_CLASS_NUMBER or InputType.TYPE_NUMBER_FLAG_DECIMAL)
        val aliasEdit = darkEdit(OverridesCodec.formatAliasList(ov.aliases), "如：金身，防反（逗号分隔）")
        Ui.add(box, Ui.text(this, "满级冷却覆盖（秒）", 12.5f, Ui.TEXT_2), 10f); Ui.add(box, secEdit, 3f)
        Ui.add(box, Ui.text(this, "自定义语音别名", 12.5f, Ui.TEXT_2), 8f); Ui.add(box, aliasEdit, 3f)

        AlertDialog.Builder(this)
            .setTitle("${sc.shortName}（${sc.name}）")
            .setView(box)
            .setPositiveButton("保存") { _, _ ->
                val v = parseOptionalCd(secEdit.text.toString())
                if (v == null) { toast("请输入 0 ~ 120 秒"); return@setPositiveButton }
                val nextOv = ScrollOverride(v, OverridesCodec.parseAliasList(aliasEdit.text.toString()))
                if (nextOv.isEmpty()) scrollOverrides.remove(sc.shortName) else scrollOverrides[sc.shortName] = nextOv
                settings.subTimerScrollOverridesJson = OverridesCodec.encodeScrollOverrides(scrollOverrides)
                runtime.reloadFromSettings()
                refreshAllTabsAfterDataChange()
                toast("已保存秘卷 ${sc.shortName}")
            }
            .setNeutralButton("🎙️ 去录声纹") { _, _ -> jumpToVoiceprint(VP_SCROLL, sc.shortName) }
            .setNegativeButton("取消", null)
            .show()
    }

    private fun showSummonEditDialog(sm: SummonBeast) {
        val ov = summonOverrides[sm.name] ?: SummonOverride()
        val sumCd = SkillBook.formatSeconds(settings.subTimerSummonSec)
        val box = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            setPadding(dp(18f), dp(12f), dp(18f), dp(6f))
        }
        Ui.add(box, Ui.note(this, "内置识别词：${sm.aliases.joinToString("、").ifEmpty { sm.name }}（喊出统一触发固定 $sumCd 通灵冷却）"), 0f)
        val aliasEdit = darkEdit(OverridesCodec.formatAliasList(ov.aliases), "如：旁蟹，大螃蟹（逗号分隔）")
        Ui.add(box, Ui.text(this, "自定义口音/语音别名", 12.5f, Ui.TEXT_2), 10f)
        Ui.add(box, aliasEdit, 3f)
        if (sm.custom) {
            val delCustom = Ui.button(this, "删除此自建通灵", Ui.Kind.DANGER) {
                runtime.removeCustomSummon(sm.name)
                refreshAllTabsAfterDataChange()
                toast("已删除自建通灵「${sm.name}」")
            }
            Ui.add(box, delCustom, 10f)
        }
        val itemKey = if (sm.name == "通灵") "" else sm.name
        AlertDialog.Builder(this)
            .setTitle("通灵：${sm.name}（固定 $sumCd）")
            .setView(box)
            .setPositiveButton("保存别名") { _, _ ->
                val aliases = OverridesCodec.parseAliasList(aliasEdit.text.toString())
                if (aliases.isEmpty()) summonOverrides.remove(sm.name) else summonOverrides[sm.name] = SummonOverride(aliases)
                settings.subTimerSummonOverridesJson = OverridesCodec.encodeSummonOverrides(summonOverrides)
                runtime.reloadFromSettings()
                refreshAllTabsAfterDataChange()
                toast("已保存通灵「${sm.name}」别名")
            }
            .setNeutralButton("🎙️ 去录声纹") { _, _ -> jumpToVoiceprint(VP_SUMMON, itemKey) }
            .setNegativeButton("取消", null)
            .show()
    }

    private inner class CatalogAdapter : BaseAdapter() {
        override fun getCount(): Int = when (catalogMode) {
            MODE_SCROLL -> filteredScrolls.size
            MODE_SUMMON -> filteredSummons.size
            else -> filteredNinjas.size
        }
        override fun getItem(position: Int): Any = when (catalogMode) {
            MODE_SCROLL -> filteredScrolls[position]
            MODE_SUMMON -> filteredSummons[position]
            else -> filteredNinjas[position]
        }
        override fun getItemId(position: Int): Long = position.toLong()

        override fun getView(position: Int, convertView: View?, parent: ViewGroup?): View {
            val row: LinearLayout
            val vh: RowHolder
            if (convertView != null) {
                row = convertView as LinearLayout
                vh = row.tag as RowHolder
            } else {
                row = LinearLayout(this@SubTimerSettingsActivity).apply {
                    orientation = LinearLayout.HORIZONTAL
                    gravity = Gravity.CENTER_VERTICAL
                    setPadding(dp(8f), dp(9f), dp(12f), dp(9f))
                }
                val star = TextView(this@SubTimerSettingsActivity).apply {
                    textSize = 18f
                    gravity = Gravity.CENTER
                    setPadding(dp(6f), dp(4f), dp(8f), dp(4f))
                }
                val body = LinearLayout(this@SubTimerSettingsActivity).apply { orientation = LinearLayout.VERTICAL }
                val top = LinearLayout(this@SubTimerSettingsActivity).apply {
                    orientation = LinearLayout.HORIZONTAL
                    gravity = Gravity.CENTER_VERTICAL
                }
                val title = Ui.text(this@SubTimerSettingsActivity, "", 14.5f, Ui.TEXT, bold = true).apply {
                    maxLines = 1
                    ellipsize = TextUtils.TruncateAt.END
                }
                val right = Ui.text(this@SubTimerSettingsActivity, "", 12.5f, Ui.ACCENT, bold = true)
                top.addView(title, LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f))
                top.addView(right)
                val sub = Ui.note(this@SubTimerSettingsActivity, "").apply {
                    maxLines = 1
                    ellipsize = TextUtils.TruncateAt.END
                }
                body.addView(top)
                body.addView(sub, LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT).apply { topMargin = dp(2f) })
                row.addView(star)
                row.addView(body, LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f))
                vh = RowHolder(star, title, right, sub)
                row.tag = vh
            }

            when (catalogMode) {
                MODE_SCROLL -> {
                    val sc = filteredScrolls[position]
                    val isStar = SkillBook.normKey(sc.shortName) in runtime.starredScrolls().map { SkillBook.normKey(it) }.toHashSet()
                    vh.star.text = if (isStar) "★" else "☆"
                    vh.star.setTextColor(if (isStar) Color.parseColor("#F5B841") else Ui.TEXT_2)
                    vh.star.setOnClickListener { runtime.toggleScrollStar(sc.shortName); refreshAllTabsAfterDataChange() }

                    val ov = scrollOverrides[sc.shortName]
                    val eff = if (ov != null && ov.seconds > 0) ov.seconds else sc.maxLevelSeconds
                    val vpCnt = runtime.templates.countForTarget(VoiceCommandKind.SCROLL_NAMED, sc.shortName)
                    val mark = if (ov != null) " [已改]" else ""
                    vh.title.text = sc.shortName + mark
                    vh.right.text = SkillBook.formatSeconds(eff) + if (vpCnt > 0) " 🎙×$vpCnt" else ""
                    val aliasNote = if (ov != null && ov.aliases.isNotEmpty()) " · 别名:${ov.aliases.joinToString("/")}" else ""
                    vh.sub.text = "${sc.name}$aliasNote"
                }
                MODE_SUMMON -> {
                    val sm = filteredSummons[position]
                    val isStar = SkillBook.normKey(sm.name) in runtime.starredSummons().map { SkillBook.normKey(it) }.toHashSet()
                    vh.star.text = if (isStar) "★" else "☆"
                    vh.star.setTextColor(if (isStar) Color.parseColor("#F5B841") else Ui.TEXT_2)
                    vh.star.setOnClickListener { runtime.toggleSummonStar(sm.name); refreshAllTabsAfterDataChange() }

                    val ov = summonOverrides[sm.name]
                    val itemKey = if (sm.name == "通灵") "" else sm.name
                    val vpCnt = runtime.templates.countForTarget(VoiceCommandKind.SUMMON, itemKey)
                    val mark = if (sm.custom) " [自建]" else if (ov != null) " [已改]" else ""
                    vh.title.text = sm.name + mark
                    vh.right.text = "固定 ${SkillBook.formatSeconds(settings.subTimerSummonSec)}" + if (vpCnt > 0) " 🎙×$vpCnt" else ""
                    val aliasPart = if (ov != null && ov.aliases.isNotEmpty()) "自建别名:${ov.aliases.joinToString("/")}" else "内置:${sm.aliases.joinToString("/")}"
                    vh.sub.text = aliasPart
                }
                else -> {
                    val n = filteredNinjas[position]
                    val isStar = SkillBook.normKey(n.ninjaName) in runtime.starredNinjas().map { SkillBook.normKey(it) }.toHashSet()
                    vh.star.text = if (isStar) "★" else "☆"
                    vh.star.setTextColor(if (isStar) Color.parseColor("#F5B841") else Ui.TEXT_2)
                    vh.star.setOnClickListener { runtime.toggleNinjaStar(n.ninjaName); refilterCatalog() }

                    val ov = ninjaOverrides[n.ninjaName]
                    val s1 = if (ov != null && ov.skill1Sec > 0) ov.skill1Sec else n.skill1Seconds
                    val s2 = if (ov != null && ov.skill2Sec > 0) ov.skill2Sec else n.skill2Seconds
                    val mark = if (ov != null) " [已改]" else ""
                    vh.title.text = n.ninjaName + mark
                    vh.right.text = "1:${SkillBook.formatSeconds(s1)} 2:${SkillBook.formatSeconds(s2)}"
                    val aliasPart = buildString {
                        if (ov != null && ov.skill1Aliases.isNotEmpty()) append(" · 1词:${ov.skill1Aliases.joinToString("/")}")
                        if (ov != null && ov.skill2Aliases.isNotEmpty()) append(" · 2词:${ov.skill2Aliases.joinToString("/")}")
                    }
                    vh.sub.text = "一:${n.skill1Name} / 二:${n.skill2Name}$aliasPart"
                }
            }
            return row
        }
    }

    private class RowHolder(val star: TextView, val title: TextView, val right: TextView, val sub: TextView)

    // ==================== Tab 4: 数据安全、跨端备份与缓存清理 ====================

    private fun buildDataTab(): View {
        val scroll = ScrollView(this)
        val col = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            setPadding(dp(14f), dp(4f), dp(14f), dp(24f))
        }

        val vpCard = Ui.card(this)
        Ui.add(vpCard, Ui.title(this, "声纹防重录保护（音频母带 + .bak 自动容灾）"), 0f)
        dataVpHealthLbl = Ui.note(this, "")
        Ui.add(vpCard, dataVpHealthLbl, 6f)
        Ui.add(vpCard, Ui.note(this, "隐私承诺：个人声纹母带严格保存在本地私有目录，绝不上传云端，也不会包含在诊断导出包中。"), 6f)
        Ui.add(col, vpCard, 0f)

        val backupCard = Ui.card(this)
        Ui.add(backupCard, Ui.title(this, "跨设备个人备份（电脑 ↔ 手机互通）"), 0f)
        Ui.add(backupCard, Ui.note(this, "一键打包导出你的词声纹母带、★ 标星收藏、自定义通灵和冷却/口音别名。换手机、卸载重装或与 Windows 电脑互通，一键导入无需重录！"), 4f)
        val exportBtn = Ui.button(this, "一键导出个人备份 (.ntbackup.json)", Ui.Kind.PRIMARY) {
            val stamp = SimpleDateFormat("yyyyMMdd-HHmm", Locale.US).format(Date())
            val intent = Intent(Intent.ACTION_CREATE_DOCUMENT).apply {
                addCategory(Intent.CATEGORY_OPENABLE)
                type = "application/json"
                putExtra(Intent.EXTRA_TITLE, "naruto-timer-backup-$stamp.ntbackup.json")
            }
            runCatching { startActivityForResult(intent, REQ_EXPORT_BACKUP) }
                .onFailure { toast("无法打开系统文件保存器：${it.message}") }
        }
        val importBtn = Ui.button(this, "一键导入恢复备份（合并保留现有）", Ui.Kind.TONAL) {
            val intent = Intent(Intent.ACTION_OPEN_DOCUMENT).apply {
                addCategory(Intent.CATEGORY_OPENABLE)
                type = "*/*"
            }
            runCatching { startActivityForResult(intent, REQ_IMPORT_BACKUP) }
                .onFailure { toast("无法打开系统文件选择器：${it.message}") }
        }
        Ui.add(backupCard, exportBtn, 10f)
        Ui.add(backupCard, importBtn, 6f)
        Ui.add(col, backupCard, 12f)

        val cacheCard = Ui.card(this)
        Ui.add(cacheCard, Ui.title(this, "数据与缓存空间管理"), 0f)
        dataUserLbl = Ui.note(this, "")
        dataModelLbl = Ui.note(this, "")
        dataCacheLbl = Ui.note(this, "")
        Ui.add(cacheCard, dataUserLbl, 6f)
        Ui.add(cacheCard, dataModelLbl, 4f)
        Ui.add(cacheCard, dataCacheLbl, 4f)

        val cleanBtn = Ui.button(this, "清理过期缓存（绝不动声纹和配置）", Ui.Kind.TONAL) {
            val (dirs, freed) = DataCacheManager.cleanStaleCaches(this)
            refreshDataSummary()
            if (dirs == 0) toast("当前没有过期缓存需要清理")
            else toast("已清理 $dirs 项过期缓存，释放 ${DataCacheManager.formatBytes(freed)}")
        }
        val refreshBtn = Ui.button(this, "刷新空间统计", Ui.Kind.TONAL) {
            refreshDataSummary()
            toast("已刷新空间统计")
        }
        Ui.add(cacheCard, Ui.row(this, cleanBtn, refreshBtn), 10f)
        Ui.add(col, cacheCard, 12f)

        scroll.addView(col)
        refreshDataSummary()
        return scroll
    }

    private fun refreshDataSummary() {
        if (!::dataVpHealthLbl.isInitialized) return
        val sum = DataCacheManager.computeSummary(this)
        val totalVP = runtime.templates.count()
        val rawVP = runtime.templates.rawMasterCount()
        val rec = if (runtime.templates.recoveredFrom == "bak") "\n✨ 本次启动已自动从 .bak 备份修复了声纹文件。" else ""
        dataVpHealthLbl.text = "已录制词声纹：$totalVP 条（含防重录原始音频母带 $rawVP 条 —— 未来升级算法自动后台迁移，无需重录）\n覆盖更新 APK 自动保留，同时已开启 .bak 自动容灾备份。$rec"
        dataUserLbl.text = "核心用户数据（声纹母带 + 容灾备份 + 图鉴 · 永不自动删）：${DataCacheManager.formatBytes(sum.userDataBytes)}"
        dataModelLbl.text = "离线模型库（AI OTA 模型 + SenseVoice 方言包 · 覆盖更新免重下）：${DataCacheManager.formatBytes(sum.modelsBytes)}"
        dataCacheLbl.text = "运行缓存：当前 ${DataCacheManager.formatBytes(sum.runtimeCacheBytes)} | 可安全清理的旧缓存：${DataCacheManager.formatBytes(sum.cleanableCacheBytes)}（${sum.staleDirCount} 项）"
    }

    private fun handleExportBackup(uri: Uri) {
        runCatching {
            val payload = DataCacheManager.exportBackupJson(settings, runtime.templates, runtime)
            contentResolver.openOutputStream(uri)?.use { out ->
                out.write(payload.toByteArray(Charsets.UTF_8))
                out.flush()
            } ?: throw IllegalStateException("无法写入目标文件")
        }.onSuccess {
            toast("导出成功！共备份 ${runtime.templates.count()} 条声纹母带及所有标星/自定义设置（可与电脑互通）")
        }.onFailure {
            toast("导出失败：${it.message}")
        }
    }

    private fun handleImportBackup(uri: Uri) {
        runCatching {
            val text = contentResolver.openInputStream(uri)?.bufferedReader(Charsets.UTF_8)?.use { it.readText() }
                ?: throw IllegalStateException("无法读取所选文件")
            DataCacheManager.importBackupJson(text, settings, runtime).getOrThrow()
        }.onSuccess { res ->
            refreshAllTabsAfterDataChange()
            toast("导入成功！已合并 ${res.addedTemplates} 条声纹（含音频母带）及标星/通灵/别名设置")
        }.onFailure {
            toast("导入失败：${it.message}")
        }
    }

    // ==================== Helpers ====================

    private fun refreshLiveVoiceAndHeader() {
        val running = TimerAccessibilityService.instance?.isSubTimerRunning == true
        if (::headerBadge.isInitialized) {
            headerBadge.text = if (running) "悬浮窗运行中" else "悬浮窗未开启"
            headerBadge.setTextColor(if (running) Ui.OK else Ui.TEXT_2)
        }
        if (::overlayToggleBtn.isInitialized) {
            overlayToggleBtn.text = if (running) "关闭独立副计时悬浮窗" else "开启独立副计时悬浮窗"
            Ui.style(overlayToggleBtn, if (running) Ui.Kind.DANGER else Ui.Kind.PRIMARY)
        }
        if (::defaultScrollBtn.isInitialized) defaultScrollBtn.text = formatActiveScrollLabel()
        if (::voiceStatusLbl.isInitialized) {
            voiceStatusLbl.text = "状态：${runtime.voiceStatusText}"
            voiceStatusLbl.setTextColor(if (runtime.voiceReady) Ui.OK else Ui.ACCENT)
        }
        if (::voiceHitLbl.isInitialized) {
            voiceHitLbl.text = if (runtime.voiceLastHit.isNotEmpty()) "最近命中：${runtime.voiceLastHit}" else "最近命中：暂无"
        }
        if (::vpQuickHeardLbl.isInitialized) vpQuickHeardLbl.text = formatQuickHeardLabel()
    }

    private fun parseOptionalCd(raw: String): Double? {
        val t = raw.trim()
        if (t.isEmpty() || t == "0") return 0.0
        val v = t.toDoubleOrNull() ?: return null
        if (!v.isFinite() || v < 0.0 || v > 120.0) return null
        return Math.round(v * 10.0) / 10.0
    }

    private fun formatDecimal(v: Double): String {
        val r = Math.round(v * 10.0) / 10.0
        return if (kotlin.math.abs(r - Math.round(r)) < 0.05) Math.round(r).toString()
        else String.format(Locale.US, "%.1f", r)
    }

    private fun styledCheck(label: String, checked: Boolean, onChanged: (Boolean) -> Unit): CheckBox =
        CheckBox(this).apply {
            text = label
            textSize = 13.5f
            setTextColor(Ui.TEXT)
            isChecked = checked
            setOnCheckedChangeListener { _, isChecked -> onChanged(isChecked) }
        }

    private fun darkEdit(text: String, hint: String, inputType: Int = InputType.TYPE_CLASS_TEXT): EditText =
        EditText(this).apply {
            setText(text)
            this.hint = hint
            this.inputType = inputType
            setTextColor(Ui.TEXT)
            setHintTextColor(Ui.TEXT_2)
            textSize = 14f
            background = Ui.rounded(this@SubTimerSettingsActivity, Ui.SURFACE_2, 10f, Ui.OUTLINE)
            setPadding(dp(12f), dp(9f), dp(12f), dp(9f))
            isSingleLine = true
        }

    private fun simpleSeek(onProgress: (Int) -> Unit) = object : SeekBar.OnSeekBarChangeListener {
        override fun onProgressChanged(seekBar: SeekBar?, progress: Int, fromUser: Boolean) {
            if (fromUser) onProgress(progress)
        }
        override fun onStartTrackingTouch(seekBar: SeekBar?) {}
        override fun onStopTrackingTouch(seekBar: SeekBar?) {}
    }

    private fun simpleTextWatcher(onChange: () -> Unit) = object : TextWatcher {
        override fun beforeTextChanged(s: CharSequence?, start: Int, count: Int, after: Int) {}
        override fun onTextChanged(s: CharSequence?, start: Int, before: Int, count: Int) {}
        override fun afterTextChanged(s: Editable?) = onChange()
    }

    private fun dp(v: Float): Int = Ui.dp(this, v)
    private fun toast(msg: String) = Toast.makeText(this, msg, Toast.LENGTH_SHORT).show()

    companion object {
        const val EXTRA_TAB = "tab"
        private const val REQ_MIC = 4102
        private const val REQ_EXPORT_BACKUP = 4103
        private const val REQ_IMPORT_BACKUP = 4104
        private const val VP_BASE = 0
        private const val VP_SCROLL = 1
        private const val VP_SUMMON = 2
        private const val MODE_NINJA = 0
        private const val MODE_SCROLL = 1
        private const val MODE_SUMMON = 2
        private val GENERIC_STOP_WORDS = setOf("的", "了", "啊", "嗯", "哦", "呃", "是", "我", "你", "他", "好", "对", "不", "有", "这", "那")
    }
}
