package com.narutotimer.ui

import android.app.AlertDialog
import android.content.Context
import android.view.View
import android.widget.LinearLayout
import android.widget.ScrollView

/**
 * Centralized, easy-to-edit tutorial copy for both Main Settings and Sub-Timer Settings on Android.
 * 后续精修文案只需修改此文件中的标题与正文。
 */
object Tutorials {
    data class Section(val title: String, val body: String)

    val MAIN_SECTIONS = listOf(
        Section(
            "一、30 秒快速上手（主替身计时器）",
            "1. 按主页「开始使用」三步依次开启：无障碍服务 → 悬浮计时 → 录屏识别（推荐，约 60 帧/秒更稳）。\n" +
                "2. 点「调整位置」后切回火影忍者手游，把悬浮计时卡拖到顺手的位置再轻点卡片保存。\n" +
                "3. 进入决斗场后会自动识别奥义豆变化，并在对面交替身时立刻倒计时 15 秒。",
        ),
        Section(
            "二、端侧 AI 智能识别与独立模型更新",
            "• v0.4 默认开启端侧 NEON AI 识别（特殊能量条、6 豆忍者、242 位高招头像、弹窗防误触），纯本地推理且更省电。\n" +
                "• 在主页点「AI 模型独立更新 / 历史版本回滚」可随时热更新最新模型，不用等 APK 大版本；不满意也能一键回滚旧版模型。",
        ),
        Section(
            "三、自动认边与「我的名字」",
            "• 在「对局设置 → 我方所在边」选「自动」时，在「我的名字」填入你的游戏账号名（多个号用逗号隔开，装饰符号可填可省）。\n" +
                "• 如遇到遮挡或特殊模式，点悬浮窗直接手动切左边 / 右边即可，手动锁定始终优先。",
        ),
    )

    val SUBTIMER_SECTIONS = listOf(
        Section(
            "一、独立副计时悬浮窗 & 提前冷却 X 秒",
            "• 副计时是独立于主替身卡的第二悬浮窗，用来记对面「一技能 / 二技能 / 秘卷（满级表）/ 通灵（固定 15s）」，点击卡片触发、长按清空。\n" +
                "• 推荐在「基础」页开启「提前冷却补偿」（例如 0.8 秒），抵消人眼反应和喊词延迟，实战掐点更准。",
        ),
        Section(
            "二、麦克风加大声音（增益）+ 3 秒试听",
            "• 切到「语音」页，选好机身/耳机麦克风。\n" +
                "• 点「🎧 录音试听 3 秒」说两句，松手后直接外放回听并显示音量体检：\n" +
                "  - 听着声音偏小 → 把「麦克风音量增益」拉到 2.0x ~ 4.0x 再试听；\n" +
                "  - 听着有破音/爆麦 → 适当往回调低一点。",
        ),
        Section(
            "三、秘卷组 / 通灵组声纹校准与 ★ 标星置顶",
            "• 切到「声纹校准」，顶部按「基础槽位 / 秘卷组 / 通灵组」分组，不再在一长串列表里翻找。\n" +
                "• 热门秘卷（霸体、解术·散、气旋…）和热门通灵（通灵、熊猫、螃蟹、猿魔、二尾、梦貘、蜃…）已默认带金色 ★ 自动置顶；点名字旁 ★/☆ 随时切换。\n" +
                "• 在通灵组点「+通灵」可自由新增顺口名字（如「贝壳」「大螃蟹」），喊出任何通灵名都统一计时 15 秒。\n" +
                "• 口音易偏的词点「连录 2 遍（正常 + 快语速）」，录完还可点「▶ 试听」直接回听录音母带！",
        ),
        Section(
            "四、本地免费模型 vs 可选云端大厂 API",
            "• 【默认免费方案】纯本地离线模型（内置 20MB 轻量 + 可一键下载的 226MB SenseVoice 40万小时方言包）+ 本地声纹，免费且不联网。\n" +
                "• 【可选云端高精度扩展】在「语音」页下方支持填入硅基流动（SenseVoiceSmall 免费/极低价）、阿里云百炼（Qwen3-ASR-Flash）、智谱 GLM-ASR、阶跃 Step-ASR、Groq 或自定义 OpenAI 兼容 URL 与 API Key。\n" +
                "• 开启云端模式后，本地词声纹依然 <5ms 优先命中（零花费），且断网或超时会自动回退本地模型。",
        ),
        Section(
            "五、声纹防重录保护 & 电脑/手机互通备份",
            "• 每次录制的词声纹都会同时保存极轻量的原始音频母带，以后软件更新升级算法会自动无感迁移，不用重录。\n" +
                "• 在「数据缓存」页可一键导出 `.ntbackup.json` 备份（不含 API Key），换手机、卸载重装或与 Windows 电脑互通都能一键导入！",
        ),
    )

    fun buildScrollView(context: Context, intro: String, sections: List<Section>): View {
        val scroll = ScrollView(context)
        val col = LinearLayout(context).apply {
            orientation = LinearLayout.VERTICAL
            setPadding(Ui.dp(context, 14f), Ui.dp(context, 4f), Ui.dp(context, 14f), Ui.dp(context, 24f))
        }
        Ui.add(col, Ui.note(context, intro), 0f)
        for (sec in sections) {
            val card = Ui.card(context)
            Ui.add(card, Ui.title(context, sec.title), 0f)
            Ui.add(card, Ui.note(context, sec.body), 6f)
            Ui.add(col, card, 10f)
        }
        scroll.addView(col)
        return scroll
    }

    fun showMainTutorialDialog(context: Context) {
        val view = buildScrollView(
            context,
            "主替身计时器快速上手与常见问题排查（后续可随时继续精修补充）。",
            MAIN_SECTIONS,
        )
        AlertDialog.Builder(context)
            .setTitle("主计时器使用教程")
            .setView(view)
            .setPositiveButton("知道了", null)
            .show()
    }
}
