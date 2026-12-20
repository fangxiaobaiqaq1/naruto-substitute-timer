package voice

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"mime/multipart"
	"net/http"
	"strings"
	"time"
)

// CloudProviderPreset describes a Mimi-style preconfigured cloud ASR provider
// (users bring their own URL / API Key; local offline models always stay the default).
type CloudProviderPreset struct {
	ID           string // "siliconflow", "aliyun", "zhipu", "stepfun", "groq", "custom"
	Label        string // Chinese UI display label
	Protocol     string // "openai_multipart" or "chat_audio"
	DefaultURL   string
	DefaultModel string
	ConsoleHint  string
}

var cloudProviderPresets = []CloudProviderPreset{
	{
		ID:           "siliconflow",
		Label:        "硅基流动 SiliconFlow（SenseVoiceSmall · 免费/极低价）",
		Protocol:     "openai_multipart",
		DefaultURL:   "https://api.siliconflow.cn/v1/audio/transcriptions",
		DefaultModel: "FunAudioLLM/SenseVoiceSmall",
		ConsoleHint:  "cloud.siliconflow.cn 获取 API Key，可选模型 FunAudioLLM/SenseVoiceSmall 或 TeleAI/TeleSpeechASR",
	},
	{
		ID:           "aliyun",
		Label:        "阿里云百炼 DashScope（Qwen3-ASR-Flash · 强方言/热词）",
		Protocol:     "chat_audio",
		DefaultURL:   "https://dashscope.aliyuncs.com/compatible-mode/v1/chat/completions",
		DefaultModel: "qwen3-asr-flash",
		ConsoleHint:  "百炼控制台获取 API Key（也可填专属空间域名 https://<WorkspaceId>.cn-beijing.maas.aliyuncs.com/compatible-mode/v1/chat/completions）",
	},
	{
		ID:           "zhipu",
		Label:        "智谱 AI BigModel（GLM-ASR · 中文大模型识别）",
		Protocol:     "openai_multipart",
		DefaultURL:   "https://open.bigmodel.cn/api/paas/v4/audio/transcriptions",
		DefaultModel: "glm-asr-2512",
		ConsoleHint:  "open.bigmodel.cn 获取 API Key，默认模型 glm-asr-2512",
	},
	{
		ID:           "stepfun",
		Label:        "阶跃星辰 StepFun（Step-ASR · 中文高精度）",
		Protocol:     "openai_multipart",
		DefaultURL:   "https://api.stepfun.com/v1/audio/transcriptions",
		DefaultModel: "step-asr",
		ConsoleHint:  "platform.stepfun.com 获取 API Key，默认模型 step-asr",
	},
	{
		ID:           "groq",
		Label:        "Groq（Whisper-Large-V3-Turbo · 极速）",
		Protocol:     "openai_multipart",
		DefaultURL:   "https://api.groq.com/openai/v1/audio/transcriptions",
		DefaultModel: "whisper-large-v3-turbo",
		ConsoleHint:  "console.groq.com 获取 API Key，默认模型 whisper-large-v3-turbo",
	},
	{
		ID:           "custom",
		Label:        "自定义 OpenAI 兼容接口（任意 URL + API Key）",
		Protocol:     "auto",
		DefaultURL:   "",
		DefaultModel: "",
		ConsoleHint:  "支持 OneAPI / NewAPI / 自建 FunASR / Faster-Whisper 等；URL 以 /chat/completions 结尾自动走多模态音频协议，否则走标准 /audio/transcriptions",
	},
}

// CloudProviderPresets returns a copy of all built-in Mimi-style cloud ASR presets.
func CloudProviderPresets() []CloudProviderPreset {
	out := make([]CloudProviderPreset, len(cloudProviderPresets))
	copy(out, cloudProviderPresets)
	return out
}

// FindCloudPreset returns the preset matching id (defaults to siliconflow).
func FindCloudPreset(id string) CloudProviderPreset {
	id = strings.ToLower(strings.TrimSpace(id))
	for _, p := range cloudProviderPresets {
		if p.ID == id {
			return p
		}
	}
	return cloudProviderPresets[0]
}

// CloudASRConfig holds the optional BYOK cloud ASR endpoint configuration.
type CloudASRConfig struct {
	Provider string
	URL      string
	APIKey   string
	Model    string
	Language string
}

// DefaultNarutoHotwordPrompt primes cloud ASR models with Naruto Mobile domain terminology
// so rare skill/scroll/summon callouts (霸体/散/蛞蝓/梦貘/蜃/螃蟹) transcribe with high accuracy.
const DefaultNarutoHotwordPrompt = "火影忍者手游决斗场语音报点：一技能、二技能、秘卷、通灵、霸体、解术散、气旋、解术复、查克拉、冻雪、扦插、地动、雷电击、风杀阵、真空波、宇智波反弹、熊猫、螃蟹、猿魔、二尾、梦貘、蜃、贝壳、蛞蝓、万蛇、乌鸦、蛤蟆仙人、镰鼬、守鹤、辛牙。"

// CloudASRClient calls OpenAI-compatible /audio/transcriptions or Aliyun DashScope
// /chat/completions (input_audio) endpoints over keep-alive HTTP/1.1 using 16 kHz mono WAV clips.
type CloudASRClient struct {
	cfg    CloudASRConfig
	httpCl *http.Client
}

// NewCloudASRClient validates and constructs a persistent HTTP CloudASRClient.
func NewCloudASRClient(cfg CloudASRConfig) (*CloudASRClient, error) {
	preset := FindCloudPreset(cfg.Provider)
	cfg.Provider = preset.ID
	cfg.URL = strings.TrimSpace(cfg.URL)
	if cfg.URL == "" {
		cfg.URL = preset.DefaultURL
	}
	cfg.Model = strings.TrimSpace(cfg.Model)
	if cfg.Model == "" {
		cfg.Model = preset.DefaultModel
	}
	cfg.APIKey = strings.TrimSpace(cfg.APIKey)
	if cfg.URL == "" {
		return nil, errors.New("请先填写云端语音 API URL")
	}
	if !strings.HasPrefix(cfg.URL, "https://") && !strings.HasPrefix(cfg.URL, "http://") {
		return nil, errors.New("云端语音 API URL 必须以 https:// 或 http:// 开头")
	}
	if cfg.APIKey == "" {
		return nil, errors.New("请先填写云端语音 API Key")
	}
	if cfg.Model == "" {
		return nil, errors.New("请先填写云端语音模型名称（如 FunAudioLLM/SenseVoiceSmall 或 qwen3-asr-flash）")
	}
	return &CloudASRClient{
		cfg: cfg,
		httpCl: &http.Client{
			Timeout: 3500 * time.Millisecond,
			Transport: &http.Transport{
				Proxy:               http.ProxyFromEnvironment,
				MaxIdleConns:        4,
				MaxIdleConnsPerHost: 4,
				IdleConnTimeout:     60 * time.Second,
			},
		},
	}, nil
}

func (c *CloudASRClient) Config() CloudASRConfig { return c.cfg }

func (c *CloudASRClient) useChatAudioProtocol() bool {
	if strings.HasSuffix(strings.ToLower(strings.TrimRight(c.cfg.URL, "/")), "/chat/completions") {
		return true
	}
	return FindCloudPreset(c.cfg.Provider).Protocol == "chat_audio" &&
		!strings.Contains(strings.ToLower(c.cfg.URL), "/audio/transcriptions")
}

// EncodeWAV16kMono converts normalized 16 kHz mono float32 PCM to a standard 16-bit RIFF WAV byte slice.
func EncodeWAV16kMono(samples []float32) []byte {
	n := len(samples)
	dataLen := n * 2
	buf := make([]byte, 44+dataLen)
	copy(buf[0:4], "RIFF")
	binary.LittleEndian.PutUint32(buf[4:8], uint32(36+dataLen))
	copy(buf[8:12], "WAVE")
	copy(buf[12:16], "fmt ")
	binary.LittleEndian.PutUint32(buf[16:20], 16)    // PCM subchunk size
	binary.LittleEndian.PutUint16(buf[20:22], 1)     // PCM format
	binary.LittleEndian.PutUint16(buf[22:24], 1)     // mono
	binary.LittleEndian.PutUint32(buf[24:28], 16000) // sample rate
	binary.LittleEndian.PutUint32(buf[28:32], 32000) // byte rate
	binary.LittleEndian.PutUint16(buf[32:34], 2)     // block align
	binary.LittleEndian.PutUint16(buf[34:36], 16)    // bits per sample
	copy(buf[36:40], "data")
	binary.LittleEndian.PutUint32(buf[40:44], uint32(dataLen))
	for i, v := range samples {
		if v > 1 {
			v = 1
		} else if v < -1 {
			v = -1
		}
		s16 := int16(math.Round(float64(v) * 32767.0))
		binary.LittleEndian.PutUint16(buf[44+i*2:], uint16(s16))
	}
	return buf
}

// Transcribe sends a trimmed 16 kHz VAD speech clip to the configured cloud ASR API.
func (c *CloudASRClient) Transcribe(ctx context.Context, samples []float32, extraHotwords string) (string, error) {
	if len(samples) < 800 {
		return "", nil
	}
	trimmed := trimAudioMaster(samples)
	wav := EncodeWAV16kMono(trimmed)
	prompt := DefaultNarutoHotwordPrompt
	if ex := strings.TrimSpace(extraHotwords); ex != "" {
		prompt = prompt + " " + ex
	}
	if c.useChatAudioProtocol() {
		return c.transcribeChatAudio(ctx, wav, prompt)
	}
	return c.transcribeOpenAIMultipart(ctx, wav, prompt)
}

func (c *CloudASRClient) transcribeOpenAIMultipart(ctx context.Context, wav []byte, prompt string) (string, error) {
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	fw, err := mw.CreateFormFile("file", "speech.wav")
	if err != nil {
		return "", err
	}
	if _, err := fw.Write(wav); err != nil {
		return "", err
	}
	_ = mw.WriteField("model", c.cfg.Model)
	if lang := cloudLanguageCode(c.cfg.Language); lang != "" {
		_ = mw.WriteField("language", lang)
	}
	if prompt != "" && c.cfg.Provider != "siliconflow" {
		// Standard OpenAI/Groq/Zhipu/StepFun prompt field for domain vocabulary biasing.
		_ = mw.WriteField("prompt", prompt)
	}
	if err := mw.Close(); err != nil {
		return "", err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.cfg.URL, &body)
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+c.cfg.APIKey)
	req.Header.Set("Content-Type", mw.FormDataContentType())

	resp, err := c.httpCl.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 256*1024))
	if err != nil {
		return "", err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", formatCloudHTTPError(resp.StatusCode, raw)
	}
	var parsed struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		// Some custom gateways return plain text directly.
		plain := strings.TrimSpace(string(raw))
		if plain != "" && !strings.HasPrefix(plain, "{") {
			return cleanASRTranscript(plain), nil
		}
		return "", fmt.Errorf("解析云端识别响应失败: %w", err)
	}
	return cleanASRTranscript(parsed.Text), nil
}

func (c *CloudASRClient) transcribeChatAudio(ctx context.Context, wav []byte, prompt string) (string, error) {
	dataURI := "data:audio/wav;base64," + base64.StdEncoding.EncodeToString(wav)
	payload := map[string]any{
		"model": c.cfg.Model,
		"messages": []map[string]any{
			{
				"role":    "system",
				"content": prompt,
			},
			{
				"role": "user",
				"content": []map[string]any{
					{
						"type": "input_audio",
						"input_audio": map[string]string{
							"data": dataURI,
						},
					},
				},
			},
		},
		"asr_options": map[string]any{
			"enable_itn": true,
		},
	}
	if lang := cloudLanguageCode(c.cfg.Language); lang != "" {
		payload["asr_options"].(map[string]any)["language"] = lang
	}
	rawBody, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.cfg.URL, bytes.NewReader(rawBody))
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+c.cfg.APIKey)
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.httpCl.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 256*1024))
	if err != nil {
		return "", err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", formatCloudHTTPError(resp.StatusCode, raw)
	}
	var parsed struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
		Text string `json:"text"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return "", fmt.Errorf("解析阿里云/多模态响应失败: %w", err)
	}
	if len(parsed.Choices) > 0 {
		return cleanASRTranscript(parsed.Choices[0].Message.Content), nil
	}
	return cleanASRTranscript(parsed.Text), nil
}

// TestConnection verifies URL, API Key, and model validity with a tiny 0.4s synthetic WAV clip.
func (c *CloudASRClient) TestConnection(ctx context.Context) (time.Duration, string, error) {
	testClip := make([]float32, 6400) // 0.4s quiet tone
	for i := range testClip {
		testClip[i] = float32(0.01 * math.Sin(2*math.Pi*440*float64(i)/16000.0))
	}
	t0 := time.Now()
	txt, err := c.Transcribe(ctx, testClip, "")
	dur := time.Since(t0)
	return dur, txt, err
}

func cloudLanguageCode(lang string) string {
	switch strings.ToLower(strings.TrimSpace(lang)) {
	case "yue":
		return "yue"
	case "multi", "auto":
		return ""
	default:
		return "zh"
	}
}

func formatCloudHTTPError(code int, body []byte) error {
	snippet := strings.TrimSpace(string(body))
	if len(snippet) > 180 {
		snippet = snippet[:180] + "…"
	}
	switch code {
	case http.StatusUnauthorized:
		return fmt.Errorf("云端 API 鉴权失败 (HTTP 401)：请检查 API Key 是否正确")
	case http.StatusPaymentRequired, http.StatusForbidden:
		return fmt.Errorf("云端 API 权限或余额不足 (HTTP %d)：%s", code, snippet)
	case http.StatusNotFound:
		return fmt.Errorf("云端 API 地址或模型名无效 (HTTP 404)：请检查 URL 与模型名称")
	case http.StatusTooManyRequests:
		return fmt.Errorf("云端 API 触发限流 (HTTP 429)：请稍后重试或检查配额")
	default:
		return fmt.Errorf("云端 API 返回 HTTP %d：%s", code, snippet)
	}
}

func cleanASRTranscript(s string) string {
	s = strings.TrimSpace(s)
	// Strip occasional SenseVoice/Qwen inline tags like <|zh|><|NEUTRAL|><|Speech|>.
	for {
		lo := strings.Index(s, "<|")
		if lo < 0 {
			break
		}
		hi := strings.Index(s[lo:], "|>")
		if hi < 0 {
			break
		}
		s = s[:lo] + s[lo+hi+2:]
	}
	return strings.TrimSpace(s)
}

// AuditionStats summarizes a recorded audition clip's volume health so users know how to set MicGain.
type AuditionStats struct {
	Peak   float32
	RMS    float32
	Advice string
}

// AnalyzeAuditionClip evaluates peak & RMS volume of a recorded clip and returns an actionable gain tip.
func AnalyzeAuditionClip(samples []float32) AuditionStats {
	if len(samples) == 0 {
		return AuditionStats{Advice: "未采集到声音，请检查麦克风设备或系统隐私权限"}
	}
	var peak float32
	var sumSq float64
	for _, s := range samples {
		a := float32(math.Abs(float64(s)))
		if a > peak {
			peak = a
		}
		sumSq += float64(s) * float64(s)
	}
	rms := float32(math.Sqrt(sumSq / float64(len(samples))))
	advice := "✅ 音量清晰适中，可以直接使用！"
	switch {
	case peak < 0.03:
		advice = "⚠️ 几乎没录到声音，请检查是否选错麦克风、物理静音开关，或把「麦克风音量增益」调高到 3.0x 以上"
	case peak < 0.14 || rms < 0.015:
		advice = "🔉 声音偏小：建议把「麦克风音量增益」调高 0.5x ~ 1.5x 后再试听"
	case peak > 0.93 && rms > 0.25:
		advice = "🔊 音量偏大略有爆麦：建议把「麦克风音量增益」适当调低一点"
	}
	return AuditionStats{Peak: peak, RMS: rms, Advice: advice}
}
