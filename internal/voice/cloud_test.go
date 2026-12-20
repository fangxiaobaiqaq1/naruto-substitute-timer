package voice

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCloudASROpenAIMultipartAndAliyunChatAudio(t *testing.T) {
	// 1. Mock OpenAI / SiliconFlow / Zhipu / StepFun multipart server
	var gotAuth, gotModel string
	var gotWavBytes int
	srvOpenAI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		if err := r.ParseMultipartForm(4 << 20); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		gotModel = r.FormValue("model")
		f, _, err := r.FormFile("file")
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		defer f.Close()
		b, _ := io.ReadAll(f)
		gotWavBytes = len(b)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"text":"<|zh|><|Speech|>霸体"}`))
	}))
	defer srvOpenAI.Close()

	cl1, err := NewCloudASRClient(CloudASRConfig{
		Provider: "siliconflow",
		URL:      srvOpenAI.URL + "/v1/audio/transcriptions",
		APIKey:   "sk-test-123",
		Model:    "FunAudioLLM/SenseVoiceSmall",
		Language: "zh",
	})
	if err != nil {
		t.Fatal(err)
	}
	clip := synthSpeechTone(300, 500, 0.5)
	txt, err := cl1.Transcribe(context.Background(), clip, "")
	if err != nil {
		t.Fatalf("multipart transcribe failed: %v", err)
	}
	if txt != "霸体" || gotAuth != "Bearer sk-test-123" || gotModel != "FunAudioLLM/SenseVoiceSmall" || gotWavBytes < 44 {
		t.Fatalf("unexpected multipart result: txt=%q auth=%q model=%q wav=%d", txt, gotAuth, gotModel, gotWavBytes)
	}

	// 2. Mock Aliyun DashScope /compatible-mode/v1/chat/completions (input_audio Data URI)
	var gotAliModel string
	var gotDataURI bool
	var gotHotwordSys bool
	srvAli := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Model    string `json:"model"`
			Messages []struct {
				Role    string          `json:"role"`
				Content json.RawMessage `json:"content"`
			} `json:"messages"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		gotAliModel = body.Model
		for _, m := range body.Messages {
			if m.Role == "system" && strings.Contains(string(m.Content), "霸体") {
				gotHotwordSys = true
			}
			if m.Role == "user" && strings.Contains(string(m.Content), "data:audio/wav;base64,") {
				gotDataURI = true
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"螃蟹"}}]}`))
	}))
	defer srvAli.Close()

	cl2, err := NewCloudASRClient(CloudASRConfig{
		Provider: "aliyun",
		URL:      srvAli.URL + "/compatible-mode/v1/chat/completions",
		APIKey:   "sk-dash-456",
		Model:    "qwen3-asr-flash",
		Language: "zh",
	})
	if err != nil {
		t.Fatal(err)
	}
	txt2, err := cl2.Transcribe(context.Background(), clip, "曼波")
	if err != nil {
		t.Fatalf("aliyun chat_audio transcribe failed: %v", err)
	}
	if txt2 != "螃蟹" || gotAliModel != "qwen3-asr-flash" || !gotDataURI || !gotHotwordSys {
		t.Fatalf("unexpected aliyun result: txt=%q model=%q uri=%v sys=%v", txt2, gotAliModel, gotDataURI, gotHotwordSys)
	}
}
