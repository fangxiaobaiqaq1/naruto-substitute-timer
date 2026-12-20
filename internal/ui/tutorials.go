package ui

import (
	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/widget"
)

// tutorialSection defines one clean, easy-to-edit tutorial card shown in Settings / Sub-Timer Settings.
// 文案集中放在此文件，后续精修教程只需直接改这里的标题和正文即可。
type tutorialSection struct {
	Title string
	Body  string
}

var mainSettingsTutorialSections = []tutorialSection{
	{
		Title: "一、30 秒快速上手（主替身计时器）",
		Body: "1. 先打开模拟器（支持 MuMu / 雷电等常见模拟器，建议 16:9 横屏分辨率）。\n" +
			"2. 点击主窗口「设置 → 模拟器」，自动扫描或选择正在运行的模拟器窗口并保存。\n" +
			"3. 回到决斗场开局即可自动识别双方奥义豆变化并在对面交替身时自动开启 15 秒倒计时。\n" +
			"4. 点击主窗口「换边」可随时切换我方在左边 / 右边 / 自动认边。",
	},
	{
		Title: "二、端侧 AI 智能识别与显卡加速",
		Body: "• v0.4 默认开启端侧 AI 引擎（场景防误触 + 特殊能量条/6豆识别 + 242位高招头像识别），全本地推理不联网。\n" +
			"• 如果模拟器本身较吃 CPU，可在「常规」里把 AI 推理设备切换为「纯独显 DirectML」或「GPU + CPU 混合」，显著降低 CPU 占用。\n" +
			"• 如需切回纯代码 RGB 模式，关闭「启用 AI 智能识别」即可立即释放模型内存。",
	},
	{
		Title: "三、自动认边与「我的名字」填写技巧",
		Body: "• 选「自动认边」时，在「常规 → 我的名字」填入你的游戏账号名（多个号用逗号隔开，装饰符号可填可省）。\n" +
			"• 如希望开局 VS 画面或死亡换人画面就提前认边，可勾选「开局/换人画面也认边」。\n" +
			"• 任何时候遇到遮挡或特殊活动界面，直接点主浮窗「换边」手动锁定左/右即可，手动优先级最高。",
	},
	{
		Title: "四、独立模型更新 & 识别不准怎么排查",
		Body: "• AI 模型托管在独立模型仓库，支持「常规 → 检查模型更新 / 切换历史版本」热更新，无需等软件大版本，也不满意随时一键回滚。\n" +
			"• 如果某位特殊忍者或画面识别有偏差，可在「常规」开启「即时回放」或点「诊断 → 区域校准」微调框位。",
	},
}

var subTimerTutorialSections = []tutorialSection{
	{
		Title: "一、副计时窗口是干什么的？",
		Body: "• 副计时是一个独立小窗，专门用来记对面忍者的「一技能 / 二技能 / 秘卷（官方满级表）/ 通灵（固定 20 秒）」，和主替身窗口分开摆放，不挡视野。\n" +
			"• 支持 3 种触发方式：鼠标点卡片、全局键盘快捷键（默认 F1–F6，模拟器在前台也生效）、以及离线/云端语音报点。",
	},
	{
		Title: "二、提前冷却 X 秒怎么调最顺手？",
		Body: "• 人眼看到对面交技能再到张口喊出/按键通常有 0.5~1.0 秒延迟。\n" +
			"• 在「基础与热键」开启「提前冷却补偿」并填 0.8 秒后，触发 10 秒技能会直接从 9.2 秒开始倒计时，实战掐点更准。",
	},
	{
		Title: "三、麦克风音量放大 + 3 秒试听怎么用？",
		Body: "• 切到「语音与麦克风」，选好你的耳机/外接麦克风。\n" +
			"• 点击「🎧 录音试听 3 秒」对着麦说两句，松手后软件会直接回放你刚录的声音，并给出音量体检提示：\n" +
			"  - 如果听着声音太小，把「麦克风音量增益（加大声音）」往右拉到 2.0x ~ 4.0x 再试听；\n" +
			"  - 如果听着有爆麦/破音，往回调低一点直到清晰不破音即可。",
	},
	{
		Title: "四、词声纹分组（秘卷组 / 通灵组）与 ★ 标星置顶",
		Body: "• 切到「声纹校准」，顶部按「基础槽位 / 秘卷组 / 通灵组」分组，不再在一堆列表里翻找。\n" +
			"• 热门秘卷（霸体、解术·散、气旋…）和热门通灵（通灵、熊猫、螃蟹、猿魔、二尾、梦貘、蜃…）已默认带金色 ★ 自动置顶；点名字旁 ★/☆ 可随时置顶或取消。\n" +
			"• 在通灵组点「+ 添加通灵」可自由新增顺口名字（例如「贝壳」「大螃蟹」），不管喊哪个通灵名都统一触发固定 20 秒倒计时。\n" +
			"• 遇到口音不稳的短词（如霸体/散/螃蟹），选中后点「连录 2 遍（正常 + 快语速）」，录完还可点「▶ 试听当前词」检查录音是否清晰。",
	},
	{
		Title: "五、本地免费模型 vs 可选云端付费 API 怎么选？",
		Body: "• 【默认免费方案（推荐大多数人）】本地离线模型（内置 20MB 轻量模型 + 可一键下载的 226MB SenseVoice 40万小时方言包）+ 个人词声纹，完全免费、纯本地不联网。\n" +
			"• 【可选云端高精度扩展】如果带重口音或想追求极限准确率，可在「语音与麦克风」最下方展开「云端高精度语音 API」：\n" +
			"  - 内置硅基流动（SenseVoiceSmall 免费/极低价）、阿里云百炼（Qwen3-ASR-Flash 强方言/热词）、智谱 GLM-ASR、阶跃 Step-ASR、Groq 及任意 OpenAI 兼容 URL；\n" +
			"  - 填入自己的 API Key 点「测试连通性」通过后，在上方识别引擎勾选「云端扩展 API」即可启用；\n" +
			"  - 云端模式下个人词声纹仍在本地 <5ms 优先命中（0 延迟不花钱），且断网或超时会自动回退本地离线模型，绝不掉链子。",
	},
	{
		Title: "六、声纹防丢保护 & 电脑/手机互通备份",
		Body: "• 每次录制的词声纹都会同时保存极轻量的原始音频母带（约 15–22 KB/条），未来软件更新算法会自动后台迁移，永远不用重录。\n" +
			"• 切到「数据与缓存」可随时一键导出 `.ntbackup.json` 备份文件（不含 API Key），换电脑、重装或导入安卓手机都能直接通用；旧版本残留运行缓存也可在这里一键安全清理。",
	},
}

func renderTutorialTab(intro string, sections []tutorialSection) fyne.CanvasObject {
	items := make([]fyne.CanvasObject, 0, len(sections)+1)
	if intro != "" {
		items = append(items, subWrappedNote(intro))
	}
	for _, sec := range sections {
		body := widget.NewLabel(sec.Body)
		body.Wrapping = fyne.TextWrapWord
		items = append(items, sectionCard(sec.Title, body))
	}
	return scrollableTab(container.NewVBox(items...))
}

func (s *session) buildMainTutorialTab() fyne.CanvasObject {
	return renderTutorialTab(
		"这里汇总了主替身计时器的常用配置步骤与排查技巧（后续可随时继续补充精修）。",
		mainSettingsTutorialSections,
	)
}

func (s *session) buildSubTimerTutorialTab() fyne.CanvasObject {
	return renderTutorialTab(
		"这里汇总了独立副计时、麦克风增益试听、通灵/秘卷词声纹以及可选云端 API 扩展的上手指引。",
		subTimerTutorialSections,
	)
}
